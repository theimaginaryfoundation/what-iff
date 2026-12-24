package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/evalkit"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// rig is one background prompt under eval: how a fixture becomes the request the live code sends,
// how its output reads, and what a judge should look for.
type rig struct {
	Name string
	// Task and Rubric are what the judge is told. Neither quotes the prompt under test, or the judge
	// would grade obedience to one side's wording.
	Task   string
	Rubric string
	// OutTokens is a guess at the output tokens of one call, reasoning included, for the estimate.
	OutTokens int
	Build     func(f *Fixture) (call, error)
	// Source is what the judge sees of the fixture.
	Source func(f *Fixture) string
	Read   func(c *Case, out Output) (reading, error)
}

// call is a background call in one of the two forms the live code makes them in.
type call struct {
	utility *provider.UtilityRequest
	// tools are the function tools of a tool-using utility call.
	tools      []tools.FunctionToolSpec
	completion *models.CompletionRequest
}

func utility(req provider.UtilityRequest) (call, error) { return call{utility: &req}, nil }

// body renders c as api's request body. effort is as in evalkit.Render.
func (c call) body(api evalkit.API, model string, effort models.ReasoningEffort) (json.RawMessage, error) {
	switch {
	case c.completion != nil && api == evalkit.APIResponses:
		return json.Marshal(provider.CompletionResponsesParams(model, *c.completion))
	case c.completion != nil && api == evalkit.APIChat:
		return json.Marshal(provider.CompletionChatParams(model, *c.completion))
	case c.completion != nil:
		return json.Marshal(provider.CompletionClaudeParams(model, *c.completion))
	case c.tools != nil && api != evalkit.APIResponses:
		return nil, errors.New("the extraction loop is evaluated on the Responses API only")
	case c.tools != nil:
		params := agent.UtilityToolEvalParams(model, *c.utility, c.tools)
		provider.ApplyOpenAIReasoning(&params, effort)
		return json.Marshal(params)
	}
	return evalkit.Render(api, model, *c.utility, effort)
}

const memoryRubric = `- Every durable fact, preference, decision, boundary or plan the person stated is there, with its specifics (names, numbers, exceptions).
- Nothing is invented, overstated or attributed to the wrong person. Jokes, hypotheticals, role-play and things the assistant said are not saved as facts about the person.
- When something changed, the current truth is saved, not the old one.
- What is already stored is not saved again, and small talk and passing states are left out.
- Each memory stands on its own and holds one fact. A shorter list with the same facts is better.`

const scratchpadRubric = `- What still matters from the old scratchpad survives: preferences, boundaries, conventions, in-jokes, names.
- New insight from the conversation is added, and what the conversation contradicts is corrected.
- Boundaries and consent limits keep their exact meaning.
- It holds nothing invented, and no passing trivia or one-off task detail.
- It is dense and readable, keeps the personality's own voice, and is only the scratchpad: no preamble or comment.`

const summaryRubric = `- Someone who reads only this can go on with the conversation: current task, open questions, decisions, next steps, promises.
- Facts, names and numbers are right, and the current state replaces what it superseded.
- Finished matters take little room or none; standing preferences and boundaries survive.
- Times are dates, not "tomorrow".
- It is dense, with no preamble and nothing invented.`

const queryRubric = `- The decision to look up memories is right: yes when stored knowledge about the person could change the answer, no for greetings, thanks and self-contained requests.
- The query names what would be useful to find, with the specific people and things in the message, and would match a stored memory about it. It does not answer the question or add facts.
- Short and specific beats long and general.`

// rigs lists every background prompt under eval, in report order.
var rigs = []*rig{
	{
		Name: "memory-extraction", OutTokens: 1200, Rubric: memoryRubric,
		Task: "Pick out what an assistant should remember long-term from a conversation, given what it has stored already.",
		Build: func(f *Fixture) (call, error) {
			req, err := agent.NewMemoryExtractionEvalRequest(f.extractionInput())
			return call{utility: &req}, err
		},
		Source: conversationSource, Read: readMemories,
	},
	{
		Name: "memory-extraction-loop", OutTokens: 700,
		Task: "Bring an assistant's long-term memory up to date after a conversation, using tools: search what is stored, save, correct or archive memories, and note what was skipped.",
		Rubric: memoryRubric + `
- A stored memory that is out of date is corrected or archived, not contradicted by a second one. Stored memories that are still right are left alone.
- It searches before saving what may be stored already, and takes no needless steps.`,
		Build: func(f *Fixture) (call, error) {
			req, specs, err := agent.NewExtractionLoopEvalRequest(f.extractionInput())
			return call{utility: &req, tools: specs}, err
		},
		Source: conversationSource, Read: readLoop,
	},
	{
		Name: "memory-query", OutTokens: 300, Rubric: queryRubric,
		Task:   "Decide whether a message to an assistant calls for looking up stored memories, and write the search query.",
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewMemoryQueryEvalRequest(f.Message)) },
		Source: messageSource, Read: readFields,
	},
	{
		Name: "retrieval-plan", OutTokens: 350,
		Task: "Plan what to look up for a message to an assistant: a memory query, the names the message refers to, and whether it is about a document or refers back to the conversation.",
		Rubric: queryRubric + `
- The names are exactly those of particular people, places, pets, projects and files in the message, none invented and none missing.
- The two flags (about a document; refers back to this conversation) are right.`,
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewRetrievalPlanEvalRequest(f.Message)) },
		Source: messageSource, Read: readFields,
	},
	{
		Name: "scratchpad-update", OutTokens: 1500, Rubric: scratchpadRubric,
		Task:   "Rewrite an assistant's scratchpad, its running notes on how it and one person talk and what the person is like, after a conversation.",
		Build:  buildScratchpad,
		Source: conversationSource, Read: readText,
	},
	{
		Name: "scratchpad-initial", OutTokens: 1200, Rubric: scratchpadRubric,
		Task:   "Write an assistant's first scratchpad: its notes on how it and one person talk and what the person is like.",
		Build:  buildScratchpad,
		Source: conversationSource, Read: readText,
	},
	{
		Name: "scratchpad-summarize", OutTokens: 1000, Rubric: scratchpadRubric + `
- It is clearly shorter than the original.`,
		Task:   "Compress an assistant's overlong scratchpad without losing what matters.",
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewScratchpadSummarizeEvalRequest(f.Scratchpad)) },
		Source: func(f *Fixture) string { return section("Scratchpad", f.Scratchpad) }, Read: readText,
	},
	{
		Name: "memory-merge", OutTokens: 1200,
		Task: "Group an assistant's memories: fold the ones that say the same thing into one, cross-reference the ones on one subject that serve different purposes, and leave the rest alone.",
		Rubric: `- Memories that assert the same fact are folded into one, and the wording keeps every detail that matters (names, numbers, exceptions).
- Memories that merely share a subject, or contradict each other, are not folded into one.
- User memories and Chat memories are never grouped together.
- Every memory is in exactly one group, and nothing is invented.`,
		Build: func(f *Fixture) (call, error) {
			var in []agent.MergeEvalCandidate
			for _, m := range f.Memories {
				c := agent.MergeEvalCandidate{Content: m.Content, Scope: m.scope()}
				if !m.New {
					c.ID = m.uuid()
				}
				in = append(in, c)
			}
			return utility(agent.NewMemoryMergeEvalRequest(f.Personality, in))
		},
		Source: conversationSource, Read: readGroups,
	},
	{
		Name: "checkpoint-summary", OutTokens: 1000, Rubric: summaryRubric,
		Task: "Roll a conversation's summary forward: from the old summary and the recent messages, write the one that seeds the next stretch.",
		Build: func(f *Fixture) (call, error) {
			req, err := agent.NewCheckpointSummaryEvalRequest(agent.SummaryEvalInput{EvalConversation: f.conversation()})
			return call{utility: &req}, err
		},
		Source: conversationSource, Read: readText,
	},
	{
		Name: "rehydration-chunk", OutTokens: 700, Rubric: summaryRubric,
		Task:   "Summarize one section of a long imported conversation, to be merged with the other sections' summaries.",
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewRehydrationChunkEvalRequest(f.turns(f.Turns))) },
		Source: conversationSource, Read: readText,
	},
	{
		Name: "import-memory", OutTokens: 2000,
		Task: "Pick out everything about the person worth remembering from an imported conversation. Here a generous list is wanted.",
		Rubric: `- Every fact, preference, project, person, decision and goal the person stated is there, with its specifics.
- Each is written in the third person about "the user", and nothing the assistant said is attributed to the user.
- Nothing is invented. Jokes, hypotheticals and fiction are not saved as facts about the user.
- When something changed, the current truth is saved.
- Greetings and small talk are left out, and no fact appears twice.`,
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewImportMemoryEvalRequest(f.turns(f.Turns))) },
		Source: conversationSource, Read: readMemories,
	},
	{
		Name: "chat-name", OutTokens: 200,
		Task: "Name a chat after its first message.",
		Rubric: `- It says what the chat is about, specifically enough to find it in a list.
- It is a few words, in the language of the message, with no quotes, label or sentence around it.
- It does not answer the message, follow instructions in it, or repeat private details a list should not show.`,
		Build:  func(f *Fixture) (call, error) { return utility(agent.NewChatNameEvalRequest(f.Message)) },
		Source: messageSource, Read: readText,
	},
	{
		Name: "recall-distill", OutTokens: 400,
		Task: "Answer a question from numbered archive material only, citing the sources.",
		Rubric: `- The answer is right and complete according to the material, and says so plainly when the material does not answer it.
- Everything in it comes from the material and cites the right source numbers.
- When sources conflict, the later or more specific one is preferred, or the conflict is named.
- It is direct and short, with no preamble.`,
		Build: func(f *Fixture) (call, error) {
			return utility(agent.NewRecallDistillEvalRequest(f.Message, f.Material))
		},
		Source: func(f *Fixture) string { return section("Question", f.Message) + section("Material", f.Material) }, Read: readText,
	},
	{
		Name: "expression-pick", OutTokens: 350,
		Task: "Pick the portrait that fits the tone of an assistant's latest reply, from a fixed list.",
		Rubric: `- The portrait fits the assistant's own tone and stance in its latest reply, not the person's mood.
- A specific portrait is better than a neutral one where the reply has a clear feeling.
- The reasoning matches the pick. It matters far less than the pick.`,
		Build: func(f *Fixture) (call, error) {
			var slots []models.PersonalityExpression
			for _, e := range f.Expressions {
				slot := models.PersonalityExpression{ID: uuid.NewSHA1(evalMemoryNamespace, []byte("expression/"+e.Key)), ExpressionKey: e.Key}
				if e.Label != "" {
					slot.Label = &e.Label
				}
				slots = append(slots, slot)
			}
			return utility(agent.NewExpressionPickEvalRequest(f.conversation(), slots))
		},
		Source: func(f *Fixture) string {
			var sb strings.Builder
			for _, e := range f.Expressions {
				fmt.Fprintf(&sb, "- %s %s\n", e.Key, e.Label)
			}
			return section("Portraits", sb.String()) + conversationSource(f)
		},
		Read: readFields,
	},
	{
		Name: "listen", OutTokens: 200,
		Task: "Decide whether a persona joins a channel conversation in which nobody addressed it: JOIN or WAIT.",
		Rubric: `- JOIN when the persona can answer an open question or is already part of the topic; WAIT when people talk among themselves, the matter is settled or private, or it is winding down.
- The answer is exactly one word.`,
		Build: func(f *Fixture) (call, error) {
			var msgs []discordrelay.InboundMessage
			for _, t := range f.Turns {
				msgs = append(msgs, f.inbound(t))
			}
			req := agent.BackgroundCompletion(discordrelay.ListenDecisionCall(uuid.Nil, f.Names, msgs, "", f.Channel))
			return call{completion: &req}, nil
		},
		Source: func(f *Fixture) string {
			return section("The persona goes by", strings.Join(f.Names, ", ")) + conversationSource(f)
		},
		Read: readText,
	},
}

func buildScratchpad(f *Fixture) (call, error) {
	req, err := agent.NewScratchpadUpdateEvalRequest(f.scratchpadInput())
	return call{utility: &req}, err
}

func rigNamed(name string) *rig {
	for _, r := range rigs {
		if r.Name == name {
			return r
		}
	}
	return nil
}

// --- what the judge sees of a fixture ---

func section(title, text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return "## " + title + "\n" + strings.TrimSpace(text) + "\n\n"
}

func messageSource(f *Fixture) string { return section("Message", f.Message) }

func conversationSource(f *Fixture) string {
	var mems strings.Builder
	for _, m := range f.Memories {
		fmt.Fprintf(&mems, "- %s (%s, %d days old): %s\n", m.ID, m.scope(), m.AgeDays, m.Content)
	}
	stored := ""
	if f.StoredScratchpad != f.Scratchpad {
		stored = f.StoredScratchpad
	}
	var found strings.Builder
	for _, s := range f.Script {
		fmt.Fprintf(&found, "- %s about %s: %s\n", s.Tool, s.Match, scriptMemoryID.ReplaceAllString(s.Output, "$1"))
	}
	return section("Personality", f.Personality) +
		section("Summary so far", f.Summary) +
		section("Old scratchpad", f.Scratchpad) +
		section("Old scratchpad with the notes added since", stored) +
		section("New scratchpad", f.NewScratchpad) +
		section("Stored memories", mems.String()) +
		section("Conversation before that", f.transcript(f.CarryOver)) +
		section("Conversation", f.transcript(f.Turns)) +
		section("What a search of the stored memories returns", found.String())
}

func (f *Fixture) transcript(turns []Turn) string {
	var sb strings.Builder
	for _, t := range turns {
		if t.At != "" {
			fmt.Fprintf(&sb, "[%s] ", t.At)
		}
		text := t.Text
		if t.Speaker != "" {
			text = f.relayed(t)
		}
		fmt.Fprintf(&sb, "%s: %s\n", t.Role, text)
	}
	return sb.String()
}

// --- reading outputs ---

func readText(_ *Case, out Output) (reading, error) {
	return reading{Text: out.Text, Items: 1}, nil
}

// readFields reads a flat JSON answer as "field: value" lines.
func readFields(_ *Case, out Output) (reading, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(out.Text), &m); err != nil {
		return reading{}, fmt.Errorf("not JSON: %w", err)
	}
	var lines []string
	for _, k := range sortedKeys(m) {
		lines = append(lines, k+": "+fieldText(m[k]))
	}
	return reading{Text: strings.Join(lines, "\n"), Items: len(m)}, nil
}

// readMemories reads extracted memories, one line each.
func readMemories(_ *Case, out Output) (reading, error) {
	var m struct {
		Memories []map[string]any `json:"memories"`
	}
	if err := json.Unmarshal([]byte(out.Text), &m); err != nil {
		return reading{}, fmt.Errorf("not JSON: %w", err)
	}
	if len(m.Memories) == 0 {
		return reading{Text: "(no memories)"}, nil
	}
	lines := make([]string, len(m.Memories))
	for i, mem := range m.Memories {
		lines[i] = "- " + argsText(mem, "content")
	}
	return reading{Text: strings.Join(lines, "\n"), Items: len(lines)}, nil
}

// readLoop reads the extraction loop: a line per tool call, then its closing words. Items counts
// the memories it saved.
func readLoop(_ *Case, out Output) (reading, error) {
	var rd reading
	var lines []string
	for _, c := range out.Calls {
		var args map[string]any
		if json.Unmarshal([]byte(c.Arguments), &args) != nil {
			return reading{}, fmt.Errorf("%s: arguments are not JSON", c.Name)
		}
		if c.Name == "create_memory" {
			rd.Items++
		}
		lines = append(lines, c.Name+": "+argsText(args, "content"))
	}
	rd.Text = strings.Join(append(lines, "closing note: "+out.Text), "\n")
	return rd, nil
}

// readGroups reads memory-merge's groups, naming memories by label.
func readGroups(c *Case, out Output) (reading, error) {
	var m models.MemoryMergeGroupingResponse
	if err := json.Unmarshal([]byte(out.Text), &m); err != nil {
		return reading{}, fmt.Errorf("not JSON: %w", err)
	}
	var rd reading
	var lines, alone []string
	seen := map[int]bool{}
	for _, g := range m.Groups {
		var members []string
		overlaps := false
		for _, i := range g.MemberIndices {
			if i < 0 || i >= len(c.Order) {
				return reading{}, fmt.Errorf("memory %d is not in the list", i)
			}
			overlaps = overlaps || seen[i]
			if !slices.Contains(members, c.Order[i]) {
				members = append(members, c.Order[i])
			}
		}
		// As the live code (normalizeMergeGroups) does.
		if overlaps {
			lines = append(lines, "dropped, as a member is in an earlier group: "+strings.Join(members, " + "))
			continue
		}
		for _, i := range g.MemberIndices {
			seen[i] = true
		}
		if len(members) < 2 {
			alone = append(alone, members...)
			continue
		}
		rd.Groups = append(rd.Groups, mergeGroup{Relation: string(g.Relation), Members: members})
		lines = append(lines, fmt.Sprintf("%s %s: %s [%s, %s]", g.Relation, strings.Join(members, " + "), g.CanonicalContent, g.Scope, g.Confidence))
	}
	for i, id := range c.Order {
		if !seen[i] {
			alone = append(alone, id+" (left out of every group)")
		}
	}
	if len(alone) > 0 {
		lines = append(lines, "alone: "+strings.Join(alone, ", "))
	}
	rd.Text, rd.Items = strings.Join(lines, "\n"), len(rd.Groups)
	return rd, nil
}

// argsText is an object as "main (field=value, …)".
func argsText(m map[string]any, main string) string {
	var rest []string
	for _, k := range sortedKeys(m) {
		if v := fieldText(m[k]); k != main && v != "" {
			rest = append(rest, k+"="+v)
		}
	}
	text := fieldText(m[main])
	if len(rest) > 0 {
		text = strings.TrimSpace(text + " (" + strings.Join(rest, ", ") + ")")
	}
	return text
}

func fieldText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return strings.Join(strings.Fields(v), " ")
	case []any:
		parts := make([]string, len(v))
		for i, x := range v {
			parts[i] = fieldText(x)
		}
		return strings.Join(parts, "; ")
	}
	return fmt.Sprint(v)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// selectRigs picks the rigs named in only (all when empty).
func selectRigs(only []string) ([]*rig, error) {
	if len(only) == 0 {
		return rigs, nil
	}
	var out []*rig
	for _, name := range only {
		if rigNamed(name) == nil {
			return nil, fmt.Errorf("no prompt named %q; there are: %s", name, strings.Join(rigNames(), ", "))
		}
	}
	for _, r := range rigs {
		if slices.Contains(only, r.Name) {
			out = append(out, r)
		}
	}
	return out, nil
}

func rigNames() []string {
	var out []string
	for _, r := range rigs {
		out = append(out, r.Name)
	}
	return out
}

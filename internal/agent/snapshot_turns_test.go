package agent

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/compactionevent"
	"github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider/modeltest"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// snapMeter is the build's meter, or one that allows everything, with a note of what it was asked
// and told.
type snapMeter struct {
	metering.Meter
	mu    sync.Mutex
	notes []string
	// checks is how many Checks were made; refuseFrom, when set, is the first one refused.
	checks, refuseFrom int
}

func (m *snapMeter) Check(ctx context.Context, userID uuid.UUID, tier, actionType string) metering.Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checks++
	if m.refuseFrom > 0 && m.checks >= m.refuseFrom {
		m.notes = append(m.notes, "check "+actionType+": refused")
		return metering.Decision{}
	}
	m.notes = append(m.notes, "check "+actionType)
	return m.Meter.Check(ctx, userID, tier, actionType)
}

func (m *snapMeter) Record(ctx context.Context, d metering.Decision, u metering.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	note := fmt.Sprintf("record %s on {{model}}", u.ActionType)
	if u.Step > 0 {
		note += fmt.Sprintf(", step %d", u.Step)
	}
	if u.SubagentRun {
		note += ", by a sub-agent"
	}
	var calls []string
	for _, c := range u.Calls {
		calls = append(calls, fmt.Sprintf("%d in, %d out", c.InputTokens, c.OutputTokens))
	}
	switch {
	case len(calls) > 0:
		note += fmt.Sprintf(": %d calls (%s)", len(calls), strings.Join(calls, "; "))
	case u.CallsReported:
		note += ": no calls left to charge"
	default:
		note += fmt.Sprintf(": %d tokens, calls not reported", u.Tokens)
	}
	if u.ActionType == models.ActionTypeImageGeneration {
		note += fmt.Sprintf(", %s quality %s", u.ImageProvider, u.ImageQuality)
	}
	if u.WebSearchCount > 0 {
		note += fmt.Sprintf(", %d web searches", u.WebSearchCount)
	}
	if u.AgentLoop != "" && u.AgentLoop != string(models.AgentLoopStandard) {
		note += ", " + u.AgentLoop
	}
	if u.MessageID == "" && u.Step == 0 && !u.SubagentRun {
		note += ", not tied to a reply"
	}
	m.notes = append(m.notes, note)
	m.Meter.Record(ctx, d, u)
}

func (m *snapMeter) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	notes := m.notes
	m.notes = nil
	return notes
}

// TestTurnSnapshots runs each scripted turn in turnCases through every vendor's API and compares
// what it leaves behind (calls, reply, tool rows, usage) with testdata/turns. The same script should
// come out the same whichever API carries it, so a case has one file, and one more for each vendor
// where it does not. `make contexts` accepts a change. See docs/context-snapshots.md.
func TestTurnSnapshots(t *testing.T) {
	type run struct {
		name, about string
		api         modeltest.Vendor
		story       string
	}
	var runs []*run
	t.Run("run", func(t *testing.T) {
		for _, c := range turnCases {
			for _, api := range modeltest.Vendors {
				r := &run{name: c.name, about: c.about, api: api}
				runs = append(runs, r)
				t.Run(c.name+"/"+apiFiles[api.Name], func(t *testing.T) {
					t.Parallel()
					defer func() {
						if p := recover(); p != nil {
							t.Fatalf("the case is wrong: %v", p)
						}
					}()
					w := newSnapWorld(t, api)
					c.run(w)
					r.story = strings.Join(w.story, "\n")
				})
			}
		}
	})
	if t.Failed() {
		return
	}
	if len(runs) == 0 || slices.ContainsFunc(runs, func(r *run) bool { return r.story == "" }) {
		t.Skip(onlySomeRan)
	}
	files := map[string]string{}
	for _, r := range runs {
		name, story := r.name+".txt", r.about+"\n"+r.story+"\n"
		if first, ok := files[name]; !ok {
			files[name] = story
		} else if story != first {
			files[r.name+"."+apiFiles[r.api.Name]+".txt"] = story
		}
	}
	compareSnapshots(t, "turns", files)
}

// tell notes what a turn did: the model's calls, then what the app kept.
func (w *snapWorld) tell(title string, answered []modeltest.Answer, rounds []modeltest.Round, job *models.Job) {
	say := func(format string, args ...any) { w.story = append(w.story, fmt.Sprintf(format, args...)) }
	say("\n======== turn %d: %s ========", w.turns, title)
	for i, r := range rounds {
		tools := ""
		if len(r.Tools) == 0 {
			tools = ", with no tools"
		}
		say("call %d%s", i+1, tools)
		for _, res := range r.Results {
			say("  shown %s", short(res.Text))
		}
		if i >= len(answered) {
			say("  gave no answer")
			continue
		}
		a := answered[i]
		if a.Status != 0 {
			say("  failed: %d %s", a.Status, a.Problem)
		}
		if a.Text != "" {
			say("  said %q", a.Text)
		}
		for _, c := range a.Calls {
			say("  called %s %s", c.Name, short(c.Args))
		}
	}

	say("job: %s", strings.TrimSpace(string(job.Status)+" "+job.Error))
	saved := w.db.ChatMessage.Query().Where(chatmessage.HasChatWith(entchat.ID(w.chatID)), chatmessage.IDNotIn(w.told...)).
		WithToolCalls().Order(ent.Asc(chatmessage.FieldSentAt)).AllX(w.ctx)
	for _, m := range saved {
		w.told = append(w.told, m.ID)
		say("%s message: %q", strings.ToLower(string(m.Origin)), m.Message)
		if m.LastErrorMessage != nil && *m.LastErrorMessage != "" {
			say("  error: %s", *m.LastErrorMessage)
		}
		if m.AgentRun != nil {
			say("  run: %d steps, ended %s", len(m.AgentRun.Steps), m.AgentRun.EndReason)
			for _, item := range m.AgentRun.Plan {
				say("  plan: %s, %s", item.Content, item.Status)
			}
		}
		rows := m.Edges.ToolCalls
		slices.SortStableFunc(rows, func(a, b *ent.ToolCall) int { return a.Step - b.Step })
		for _, tc := range rows {
			if tc.ToolError != "" {
				say("  tool row, step %d: %s %s failed: %s", tc.Step, tc.ToolName, short(tc.ToolInput), short(tc.ToolError))
				continue
			}
			say("  tool row, step %d: %s %s gave %s", tc.Step, tc.ToolName, short(tc.ToolInput), short(tc.ToolOutput))
		}
	}
	for _, e := range w.db.CompactionEvent.Query().Where(compactionevent.ChatID(w.chatID), compactionevent.IDNotIn(w.told...)).AllX(w.ctx) {
		w.told = append(w.told, e.ID)
		say("compaction, because %s", e.Reason)
		say("  summary: %s", short(w.db.Chat.GetX(w.ctx, w.chatID).CheckpointSummary))
		say("  scratchpad: %s", short(w.db.Personality.GetX(w.ctx, w.personalityID).Scratchpad))
	}
	for _, m := range w.db.Memory.Query().Where(memory.IDNotIn(w.told...)).Order(ent.Asc(memory.FieldContent)).AllX(w.ctx) {
		w.told = append(w.told, m.ID)
		say("new memory, %s: %s", strings.ToLower(string(m.Scope)), m.Content)
	}
	for _, note := range w.meter.take() {
		say("meter: %s", strings.ReplaceAll(note, "{{model}}", "the model"))
	}
	if chargedAfter != nil {
		for _, row := range chargedAfter(w) {
			say("charged: %s", row)
		}
	}
	for i := range w.story {
		w.story[i] = strings.ReplaceAll(w.story[i], w.api.Model, "{{model}}")
		w.story[i] = vendorError.ReplaceAllString(w.story[i], "{{vendor}} answered $1: $2")
		w.story[i] = anyUUID.ReplaceAllStringFunc(w.story[i], func(id string) string {
			if name, ok := w.names[id]; ok {
				return "{{id of the " + name + "}}"
			}
			return "{{new id}}"
		})
	}
}

// vendorError is a vendor's refusal as the app reports it, which names the vendor and its client.
var vendorError = regexp.MustCompile(`\w+ agent loop failed: .*? (\d{3}) [A-Z][A-Za-z ]+:? \{.*?"message":"([^"]*)".*`)

// tellFromHere leaves what the conversation already holds out of the next turn's story.
func (w *snapWorld) tellFromHere() {
	w.told = append(w.told, w.db.ChatMessage.Query().IDsX(w.ctx)...)
	w.told = append(w.told, w.db.Memory.Query().IDsX(w.ctx)...)
}

// short is text on one line, without its middle when it is long.
func short(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", " ⏎ ")
	if r := []rune(s); len(r) > 240 {
		return string(r[:160]) + " … " + string(r[len(r)-60:])
	}
	if s == "" {
		return "nothing"
	}
	return s
}

// The scripted turns: what the loop does when the model, the person or the vendor does something.
var turnCases = []struct {
	name, about string
	run         func(w *snapWorld)
}{
	{
		name: "reply", about: "The model just answers.",
		run: func(w *snapWorld) { w.says("Morning!") },
	},
	{
		name: "tool", about: "One tool call, then the answer.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What files do I have?"}, listFiles, modeltest.Says("None."))
		},
	},
	{
		name: "tools-together", about: "Three calls in one answer, one of which fails.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What do I have?"},
				modeltest.UsesEach(
					modeltest.NewCall("list", map[string]any{"kind": "files"}),
					modeltest.NewCall("list", map[string]any{"kind": "nests"}),
					modeltest.NewCall("list", map[string]any{"kind": "jobs"})),
				modeltest.Says("Nothing."))
		},
	},
	{
		name: "tool-unknown", about: "The model calls a tool that does not exist, is told, and recovers.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "Fly south."}, modeltest.Uses("migrate", nil), modeltest.Says("I can't."))
		},
	},
	{
		name: "loop-limit", about: "The model never stops calling tools. After ten rounds it is asked, without tools, for an answer.",
		run: func(w *snapWorld) {
			script := slices.Repeat([]modeltest.Step{listFiles}, maxToolCallRounds)
			w.send(models.ChatMessage{Message: "Keep looking."}, append(script, modeltest.Says("I give up."))...)
			w.says("Fine.")
		},
	},
	{
		name: "advanced", about: "An Advanced run that finishes its plan.",
		run: func(w *snapWorld) {
			w.advanced()
			w.send(models.ChatMessage{Message: "What files do I have?"}, plan("in_progress"), listFiles, plan("completed"), modeltest.Says("None."))
		},
	},
	{
		name: "advanced-past-ten", about: "An Advanced run takes more tool calls than a Standard turn may.",
		run: func(w *snapWorld) {
			w.advanced()
			script := slices.Repeat([]modeltest.Step{listFiles}, maxToolCallRounds+2)
			w.send(models.ChatMessage{Message: "Keep looking."}, append(script, modeltest.Says("Still nothing."))...)
		},
	},
	{
		name: "advanced-stalled", about: "An Advanced run that stops working with its plan open is asked to go on, twice, then ended.",
		run: func(w *snapWorld) {
			w.advanced()
			w.send(models.ChatMessage{Message: "What files do I have?"}, plan("in_progress"),
				modeltest.Says("I'll get to it."), modeltest.Says("Soon."), modeltest.Says("Really soon."))
		},
	},
	{
		name: "advanced-out-of-credits", about: "The account runs out in the middle of an Advanced run. What was done is kept.",
		run: func(w *snapWorld) {
			w.advanced()
			w.meter.refuseFrom = 3
			w.send(models.ChatMessage{Message: "What files do I have?"}, plan("in_progress"), listFiles)
		},
	},
	{
		name: "out-of-credits", about: "The account is out before the turn starts. No model is called.",
		run: func(w *snapWorld) {
			w.meter.refuseFrom = 1
			w.send(models.ChatMessage{Message: "Morning!"}, nothing...)
		},
	},
	{
		name: "stopped", about: "The person stops the turn while the model is on its second call.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What files do I have?"}, listFiles, func(modeltest.Round) modeltest.Answer {
				w.stop()
				return modeltest.Answer{Text: "Too late."}
			})
		},
	},
	{
		name: "stopped-at-once", about: "The person stops the turn while the model is on its first call.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What files do I have?"}, func(modeltest.Round) modeltest.Answer {
				w.stop()
				return modeltest.Answer{Text: "Too late."}
			})
		},
	},
	{
		name: "advanced-stopped", about: "The person stops an Advanced run while the model is on its third call. Its work so far is saved.",
		run: func(w *snapWorld) {
			w.advanced()
			w.send(models.ChatMessage{Message: "What files do I have?"}, plan("in_progress"), listFiles, func(modeltest.Round) modeltest.Answer {
				w.stop()
				return modeltest.Answer{Text: "Too late."}
			})
		},
	},
	{
		name: "steered", about: "The person adds something while the model works. The running turn takes it in.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What files do I have?"},
				func(modeltest.Round) modeltest.Answer {
					w.steer("Only the pictures.")
					return modeltest.Answer{Calls: []modeltest.Call{modeltest.NewCall("list", map[string]any{"kind": "files"})}}
				},
				func(r modeltest.Round) modeltest.Answer {
					assert.Contains(w.t, r.Body, "Only the pictures.", "the running turn did not get the follow-up")
					return modeltest.Answer{Text: "No pictures."}
				})
		},
	},
	{
		name: "provider-refuses", about: "The vendor refuses the request. The turn fails and nothing is charged.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "Morning!"}, modeltest.Fails(400, "the request is wrong"))
			w.says("Again?")
		},
	},
	{
		name: "provider-fails-midway", about: "The vendor refuses the second call of a turn that already used a tool.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "What files do I have?"}, listFiles, modeltest.Fails(400, "the request is wrong"))
		},
	},
	{
		name: "provider-busy", about: "The vendor is overloaded once. The call is made again.",
		run: func(w *snapWorld) {
			w.send(models.ChatMessage{Message: "Morning!"}, modeltest.Fails(503, "try again"), modeltest.Says("Morning."))
		},
	},
	{
		name: "job", about: "A scheduled job's turn is charged as a job.",
		run: func(w *snapWorld) {
			w.turn("a job", []modeltest.Step{listFiles, modeltest.Says("None today.")}, func(ctx context.Context) (*models.ChatMessageResponse, error) {
				return w.agent.HandleAgentJobPromptAsync(ctx, w.chatID, "List my files.", nil, nil, nil)
			})
		},
	},
	{
		name: "sub-agent", about: "The model hands work to a sub-agent, whose calls are charged too.",
		run: func(w *snapWorld) {
			w.load("run_subagent")
			w.send(models.ChatMessage{Message: "Ask around."},
				modeltest.Uses("run_subagent", map[string]any{"message": "Any herons?"}), modeltest.Says("Two herons."), modeltest.Says("Two, apparently."))
		},
	},
	{
		name: "image", about: "The model makes a picture. The picture is charged on top of the turn.",
		run: func(w *snapWorld) {
			w.load("generate_image")
			w.send(models.ChatMessage{Message: "Draw a wren."}, modeltest.Uses("generate_image", map[string]any{"prompt": "a wren"}), modeltest.Says("There."))
		},
	},
	{
		name: "summarized-by-count", about: "The fifth reply summarizes the conversation, updates the scratchpad and extracts memories.",
		run: func(w *snapWorld) {
			w.scratchpad()
			w.background()
			for range 4 {
				w.chatter()
			}
			w.says("And that's the hedge.")
			w.says("What now?")
		},
	},
	{
		name: "summarized-by-size", about: "A large turn summarizes the conversation early, but not within five replies of the start or the last summary.",
		run: func(w *snapWorld) {
			large := func(modeltest.Round) modeltest.Answer {
				return modeltest.Answer{Text: "That is a lot.", InputTokens: checkpointMaxLastInputTokens + 1}
			}
			w.scratchpad()
			w.background()
			w.send(models.ChatMessage{Message: "Here is everything. Too soon to summarize."}, large)
			for range 3 {
				w.chatter()
			}
			w.says("The fifth reply, so this one does.")
			w.send(models.ChatMessage{Message: "Everything again. Too soon after the summary."}, large)
			for range 3 {
				w.chatter()
			}
			w.send(models.ChatMessage{Message: "And again, five replies on."}, large)
		},
	},
	{
		name: "summary-fails", about: "The model that writes the summary is down. The reply stands and the conversation is left as it was.",
		run: func(w *snapWorld) {
			w.scratchpad()
			w.background()
			w.model.Background = func(modeltest.Round) modeltest.Answer {
				return modeltest.Answer{Status: 400, Problem: "no summaries today"}
			}
			for range 4 {
				w.chatter()
			}
			w.says("And that's the hedge.")
		},
	},
}

var (
	listFiles = modeltest.Uses("list", map[string]any{"kind": "files"})
	// nothing is a script for a turn that must not reach the model.
	nothing = []modeltest.Step{}
)

func plan(status string) modeltest.Step {
	return modeltest.Uses("update_plan", map[string]any{"items": []map[string]any{{"content": "Look at the files", "status": status}}})
}

func (w *snapWorld) advanced() {
	w.db.Chat.UpdateOneID(w.chatID).SetAgentLoop(entchat.AgentLoopAdvanced).ExecX(w.ctx)
}

func (w *snapWorld) load(names ...string) {
	require.NoError(w.t, w.ds.SetChatLoadedBuiltinTools(w.ctx, w.userID, w.chatID, names))
}

// stop is the person pressing Stop on whatever the conversation is running.
func (w *snapWorld) stop() {
	ids, err := w.ds.ListActiveChatJobIDsForChat(w.ctx, w.userID, w.chatID)
	assert.NoError(w.t, err)
	assert.Len(w.t, ids, 1, "running turns")
	for _, id := range ids {
		assert.NoError(w.t, w.agent.CancelJob(w.ctx, w.userID, id))
	}
}

// steer is the person sending a message while a turn runs.
func (w *snapWorld) steer(text string) {
	_, err := w.agent.HandleUserMessage(w.requestContext(), models.ChatMessage{
		ChatID: w.chatID, Origin: models.MessageOriginUser, Message: text, SentAt: w.clock.Add(30 * time.Second), Steer: true,
	})
	assert.NoError(w.t, err)
}

// background gives the app's own work a model, which answers each kind of request.
func (w *snapWorld) background() {
	w.backgroundModel("simple", "memory", "memory_merge")
	w.model.Background = func(r modeltest.Round) modeltest.Answer {
		switch {
		case strings.Contains(r.Body, "Memory Query JSON"):
			return modeltest.Answer{Text: `{}`}
		case strings.Contains(r.Body, "Memory Extraction JSON"):
			return modeltest.Answer{Text: `{"memories": [{"content": "They have a hedge with a wren in it.", "scope": "User", "confidence": "high", "about": []}]}`}
		case strings.Contains(r.Body, "MemoryMergeGrouping"):
			return modeltest.Answer{Text: `{"groups": []}`}
		case strings.Contains(r.Body, "You are writing a compact conversation summary"):
			return modeltest.Answer{Text: "They talked about the hedge."}
		case strings.Contains(r.Body, "updated scratchpad"):
			return modeltest.Answer{Text: "The hedge is worth another look."}
		}
		assert.Fail(w.t, "a background request the case does not know", short(r.Body))
		return modeltest.Answer{Text: "?"}
	}
}

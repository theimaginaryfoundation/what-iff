package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Personality tools (enforced approvals, ADR 0x042): the agent can create a personality for the
// user, or change the one it is speaking as. Both are catalog tools marked RequiresApproval, so
// the dispatcher shows the person the exact change and runs the tool only once they approve it.

// CreatePersonalityToolDescription tells the model what create_personality does.
const CreatePersonalityToolDescription = `Create a new personality (persona) for the user.

Use it only when the user asks for a new personality, or agrees to one you suggested. There are two ways to give it the personality:

- answers (usually best): what you know about the personality the user wants, as question-and-answer pairs. WhatIff's personality generator, the same one the app's "Create a personality" guide uses, turns them into a full system prompt and name ideas. The questions can be anything useful: who it is for, what it should help with, its tone, a place it might live, its values, quirks, things to avoid. Use the user's own words in the answers. If you don't know enough yet, ask the user a few short questions first with ask_user, then pass their answers here. name is optional: leave it empty to use the generator's first idea.
- system_prompt: write the whole prompt yourself (who the personality is, how it speaks, what it knows, how it behaves), with a name. Use it when the user gave you the prompt, or asked you to write it. Write only the personality's own prompt: the app's base instructions come with every personality automatically, so leave them out.

Send one of answers or system_prompt, not both.

The user always sees the exact name and prompt and must approve before anything is created. If they decline, or don't answer in time, nothing is created: do not call it again for the same personality unless they ask you to (their note may say what to change; then call it again with that).

It creates no portrait or expressions; the user can add those on the personality's page.`

// CreatePersonalityToolSpec is the create_personality tool.
var CreatePersonalityToolSpec = FunctionToolSpec{
	Name:        "create_personality",
	Description: CreatePersonalityToolDescription,
	Properties: map[string]interface{}{
		"name": map[string]interface{}{
			"type":        "string",
			"description": "The personality's name. Required with system_prompt; optional with answers.",
		},
		"answers": map[string]interface{}{
			"type":        "array",
			"description": "What the user wants, as question-and-answer pairs, for the personality generator to write the prompt from.",
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"question": map[string]interface{}{
						"type":        "string",
						"description": "The question, e.g. \"What should it help you with?\"",
					},
					"answer": map[string]interface{}{
						"type":        "string",
						"description": "The user's answer, in their words where you can.",
					},
				},
				"required":             []string{"question", "answer"},
				"additionalProperties": false,
			},
		},
		"system_prompt": map[string]interface{}{
			"type":        "string",
			"description": "The personality's full system prompt, written by you. Leave empty when sending answers.",
		},
	},
}

// UpdatePersonalityToolDescription tells the model what update_personality does.
const UpdatePersonalityToolDescription = `Change your own personality: the one you are speaking as in this conversation. It cannot change any other personality.

Use it when the user asks you to change how you behave for good, rename yourself, or relabel your expressions, or agrees to a change you suggested. For notes and preferences that should carry over, prefer update_scratchpad; this tool is for your actual instructions.

Your personality prompt is only the text written for this personality: who you are, how you speak, what you care about. In your instructions it is the part under the heading "Your personality prompt". Everything before that heading is the app's base instructions (how the app works, your tools, memory, formatting and safety): they come with every personality automatically, are not part of your personality prompt, and this tool can't change them. Never copy any of that into your prompt; edits that do are refused.

To change your prompt, edit it in place rather than rewriting it:
- prompt_edits replaces text: each find must match a passage of your personality prompt exactly once (copy it word for word, with enough of it to be unique); replace is the new text, or empty to delete it. Edits apply in order.
- prompt_append adds a new paragraph at the end.
- system_prompt replaces the whole prompt. Use it only when the user asks you to rewrite yourself from scratch, and never with prompt_edits or prompt_append.
If a find doesn't match, the error shows your current personality prompt so you can try again.

Only the fields you send change; leave the others out (or empty).
- expression_labels relabels expressions you already have, by key; an empty label clears it.

The user always sees exactly what will change (a before and after of your prompt) and must approve before anything is saved. If they decline, or don't answer in time, nothing changes: do not call it again for the same change unless they ask you to. An approved prompt change can be undone: tell the user to open Memory Manager > Compaction log > Personality prompt changes and choose Restore previous (the personality page itself has no history view).`

// UpdatePersonalityToolSpec is the update_personality tool.
var UpdatePersonalityToolSpec = FunctionToolSpec{
	Name:        "update_personality",
	Description: UpdatePersonalityToolDescription,
	Properties: map[string]interface{}{
		"prompt_edits": map[string]interface{}{
			"type":        "array",
			"description": "Find-and-replace edits to your personality prompt, applied in order.",
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"find": map[string]interface{}{
						"type":        "string",
						"description": "A passage of your personality prompt, copied exactly; it must occur once.",
					},
					"replace": map[string]interface{}{
						"type":        "string",
						"description": "The text to put in its place; empty deletes it.",
					},
				},
				"required":             []string{"find", "replace"},
				"additionalProperties": false,
			},
		},
		"prompt_append": map[string]interface{}{
			"type":        "string",
			"description": "A paragraph to add at the end of your personality prompt.",
		},
		"system_prompt": map[string]interface{}{
			"type":        "string",
			"description": "A whole new personality prompt, replacing the current one. Only when the user asks for a rewrite from scratch.",
		},
		"name": map[string]interface{}{
			"type":        "string",
			"description": "Your new name.",
		},
		"accent_color": map[string]interface{}{
			"type":        "string",
			"description": "New accent colour, as hex (#A1B2C3).",
		},
		"expressions": map[string]interface{}{
			"type":        "string",
			"enum":        []string{"on", "off"},
			"description": "\"off\" stops showing expression frames in chat; \"on\" shows them again.",
		},
		"expression_labels": map[string]interface{}{
			"type":        "array",
			"description": "New labels for expressions you already have.",
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"key": map[string]interface{}{
						"type":        "string",
						"description": "The expression's key, e.g. \"happy\".",
					},
					"label": map[string]interface{}{
						"type":        "string",
						"description": "Its new label; empty clears it.",
					},
				},
				"required":             []string{"key", "label"},
				"additionalProperties": false,
			},
		},
	},
}

// PersonalityAnswer is one question-and-answer pair for the personality generator.
type PersonalityAnswer struct {
	Question string
	Answer   string
}

// CreatePersonalityArgs is a parsed create_personality call: either SystemPrompt (written by the
// model) or Answers (for the personality generator), never both.
type CreatePersonalityArgs struct {
	Name         string
	SystemPrompt string
	Answers      []PersonalityAnswer
}

// Generate reports whether the prompt is to be generated from Answers.
func (a CreatePersonalityArgs) Generate() bool { return len(a.Answers) > 0 }

// Bounds on the generator's input: enough for a rich description, not a dumped document.
const (
	MaxPersonalityAnswers       = 20
	maxPersonalityQuestionChars = 300
	maxPersonalityAnswerChars   = 2000
	maxPersonalityAnswersTotal  = 12000
)

// ParseCreatePersonalityArgs reads create_personality input. The name is trimmed; the prompt is
// kept as written apart from surrounding blank space. A pair with no answer is dropped (models
// fill in empty items); a pair with an answer needs its question. Field rules for the prompt and
// name (required, length) are the shared ones (models.NormalizeAndValidatePersonality), checked by
// the caller once the prompt exists.
func ParseCreatePersonalityArgs(raw []byte) (CreatePersonalityArgs, error) {
	var in struct {
		Name         string `json:"name"`
		SystemPrompt string `json:"system_prompt"`
		Answers      []struct {
			Question string `json:"question"`
			Answer   string `json:"answer"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return CreatePersonalityArgs{}, fmt.Errorf("invalid create_personality arguments: %w", err)
	}
	out := CreatePersonalityArgs{
		Name:         strings.TrimSpace(in.Name),
		SystemPrompt: strings.TrimSpace(in.SystemPrompt),
	}
	total := 0
	for i, qa := range in.Answers {
		q, a := strings.TrimSpace(qa.Question), strings.TrimSpace(qa.Answer)
		if a == "" {
			continue
		}
		if q == "" {
			return CreatePersonalityArgs{}, fmt.Errorf("answers[%d] has an answer but no question", i)
		}
		q, a = TruncateRunes(q, maxPersonalityQuestionChars), TruncateRunes(a, maxPersonalityAnswerChars)
		total += len([]rune(q)) + len([]rune(a))
		out.Answers = append(out.Answers, PersonalityAnswer{Question: q, Answer: a})
	}
	switch {
	case len(out.Answers) > MaxPersonalityAnswers:
		return CreatePersonalityArgs{}, fmt.Errorf("send at most %d answers", MaxPersonalityAnswers)
	case total > maxPersonalityAnswersTotal:
		return CreatePersonalityArgs{}, fmt.Errorf("the answers are too long (%d characters; at most %d): keep them to what matters for the personality", total, maxPersonalityAnswersTotal)
	case out.Generate() && out.SystemPrompt != "":
		return CreatePersonalityArgs{}, errors.New("send either answers (for the generator) or system_prompt (written by you), not both")
	case !out.Generate() && out.SystemPrompt == "":
		return CreatePersonalityArgs{}, errors.New("send answers for the personality generator, or a system_prompt you wrote; if you don't know enough yet, ask the user first")
	}
	return out, nil
}

// ExpressionLabelChange is one expression relabel.
type ExpressionLabelChange struct {
	Key   string
	Label string
}

// PromptEdit is one find-and-replace on the personality prompt.
type PromptEdit struct {
	Find    string
	Replace string
}

// UpdatePersonalityArgs is a parsed update_personality call. A nil field is left unchanged.
type UpdatePersonalityArgs struct {
	Name *string
	// SystemPrompt replaces the whole prompt; PromptEdits and PromptAppend edit it in place. A
	// call has one or the other (the parser refuses both).
	SystemPrompt       *string
	PromptEdits        []PromptEdit
	PromptAppend       *string
	AccentColor        *string
	ExpressionsEnabled *bool
	ExpressionLabels   []ExpressionLabelChange
}

// Empty reports whether the call changes nothing.
func (a UpdatePersonalityArgs) Empty() bool {
	return a.Name == nil && !a.ChangesPrompt() && a.AccentColor == nil && a.ExpressionsEnabled == nil && len(a.ExpressionLabels) == 0
}

// ChangesPrompt reports whether the call touches the prompt, by replacement or edit.
func (a UpdatePersonalityArgs) ChangesPrompt() bool {
	return a.SystemPrompt != nil || len(a.PromptEdits) > 0 || a.PromptAppend != nil
}

// maxExpressionLabelChanges bounds one call's relabels.
const maxExpressionLabelChanges = 32

// maxPromptEdits bounds one call's find-and-replace edits.
const maxPromptEdits = 20

// ErrPromptEditNoMatch is the error ApplyPromptEdits wraps when a find is not in the prompt.
var ErrPromptEditNoMatch = errors.New("no match")

// ApplyPromptEdits applies a call's in-place edits to prompt: each find, in order, must occur
// exactly once in the text as edited so far; then append, if any, is added as a new paragraph.
// The error names the edit (prompt_edits[i]) so the model can fix that one.
func ApplyPromptEdits(prompt string, edits []PromptEdit, appendText *string) (string, error) {
	out, err := applyFindReplace(prompt, edits, "prompt_edits", "your personality prompt", false)
	if err != nil {
		return "", err
	}
	if appendText != nil {
		out = strings.TrimRight(out, " \t\n") + "\n\n" + *appendText
	}
	return strings.TrimSpace(out), nil
}

// applyFindReplace shares exact, ordered matching without changing each tool's append policy.
// field is the argument key and what names the edited text. showText is reserved for bounded,
// owner-authorized model correction responses; never enable it for logs or raw UI errors.
func applyFindReplace(text string, edits []PromptEdit, field, what string, showText bool) (string, error) {
	out := text
	for i, e := range edits {
		switch n := strings.Count(out, e.Find); {
		case n == 0:
			if showText {
				return "", fmt.Errorf("%s[%d]: %w for find %q. Copy the passage exactly from the current %s, which is:\n<<<\n%s\n>>>", field, i, ErrPromptEditNoMatch, abbreviate(e.Find, 80), what, abbreviate(text, 12000))
			}
			return "", fmt.Errorf("%s[%d]: %w for find %q", field, i, ErrPromptEditNoMatch, abbreviate(e.Find, 80))
		case n > 1:
			location := what
			if showText {
				location = "the " + what
			}
			return "", fmt.Errorf("%s[%d]: find %q occurs %d times in %s; include more of the surrounding text so it matches once", field, i, abbreviate(e.Find, 80), n, location)
		}
		out = strings.Replace(out, e.Find, e.Replace, 1)
	}
	return out, nil
}

// abbreviate shortens s to at most n runes for an error message.
func abbreviate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ParseUpdatePersonalityArgs reads update_personality input. An empty string means "leave it", as
// models fill in fields they aren't using; so does a missing expressions value.
func ParseUpdatePersonalityArgs(raw []byte) (UpdatePersonalityArgs, error) {
	var in struct {
		Name         string `json:"name"`
		SystemPrompt string `json:"system_prompt"`
		PromptEdits  []struct {
			Find    string `json:"find"`
			Replace string `json:"replace"`
		} `json:"prompt_edits"`
		PromptAppend     string `json:"prompt_append"`
		AccentColor      string `json:"accent_color"`
		Expressions      string `json:"expressions"`
		ExpressionLabels []struct {
			Key   string `json:"key"`
			Label string `json:"label"`
		} `json:"expression_labels"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return UpdatePersonalityArgs{}, fmt.Errorf("invalid update_personality arguments: %w", err)
	}
	var out UpdatePersonalityArgs
	if v := strings.TrimSpace(in.Name); v != "" {
		out.Name = &v
	}
	if v := strings.TrimSpace(in.SystemPrompt); v != "" {
		out.SystemPrompt = &v
	}
	if len(in.PromptEdits) > maxPromptEdits {
		return UpdatePersonalityArgs{}, fmt.Errorf("at most %d prompt_edits at once", maxPromptEdits)
	}
	for i, e := range in.PromptEdits {
		// The find is matched as written, less surrounding blank space (models often add a
		// trailing newline); the replacement is trimmed alike, so "" deletes the passage.
		find := strings.TrimSpace(e.Find)
		if find == "" {
			return UpdatePersonalityArgs{}, fmt.Errorf("prompt_edits[%d] has an empty find; copy the passage of your personality prompt to change", i)
		}
		out.PromptEdits = append(out.PromptEdits, PromptEdit{Find: find, Replace: strings.TrimSpace(e.Replace)})
	}
	if v := strings.TrimSpace(in.PromptAppend); v != "" {
		out.PromptAppend = &v
	}
	if out.SystemPrompt != nil && (len(out.PromptEdits) > 0 || out.PromptAppend != nil) {
		return UpdatePersonalityArgs{}, fmt.Errorf("send either system_prompt (a whole new prompt) or prompt_edits / prompt_append (changes to the current one), not both")
	}
	if v := strings.TrimSpace(in.AccentColor); v != "" {
		out.AccentColor = &v
	}
	switch strings.ToLower(strings.TrimSpace(in.Expressions)) {
	case "":
	case "on":
		on := true
		out.ExpressionsEnabled = &on
	case "off":
		off := false
		out.ExpressionsEnabled = &off
	default:
		return UpdatePersonalityArgs{}, fmt.Errorf("expressions must be \"on\" or \"off\"")
	}
	if len(in.ExpressionLabels) > maxExpressionLabelChanges {
		return UpdatePersonalityArgs{}, fmt.Errorf("relabel at most %d expressions at once", maxExpressionLabelChanges)
	}
	seen := map[string]bool{}
	for i, l := range in.ExpressionLabels {
		key := strings.TrimSpace(l.Key)
		if key == "" {
			return UpdatePersonalityArgs{}, fmt.Errorf("expression_labels[%d] has no key", i)
		}
		if seen[key] {
			return UpdatePersonalityArgs{}, fmt.Errorf("expression %q is relabelled twice", key)
		}
		seen[key] = true
		out.ExpressionLabels = append(out.ExpressionLabels, ExpressionLabelChange{Key: key, Label: strings.TrimSpace(l.Label)})
	}
	if out.Empty() {
		return UpdatePersonalityArgs{}, fmt.Errorf("nothing to change: send at least one of prompt_edits, prompt_append, system_prompt, name, accent_color, expressions or expression_labels")
	}
	return out, nil
}

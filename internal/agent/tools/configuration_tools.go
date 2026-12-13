package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Mode and skill authoring (enforced approvals, ADR 0x042). Agents keep the user's modes and skills
// current as they work: adding to one is free, so the model does it as it learns, while creating
// one or changing what is already there is shown to the person, who approves it first. All four
// tools are catalog tools marked RequiresApproval; a call that only adds (context_append,
// add_skills without connectors, content_append) is prepared as pre-approved and runs without a
// card (see the agent's prepare functions).

// CreateModeToolDescription tells the model what create_mode does and when to reach for it.
const CreateModeToolDescription = `Create a new mode for this personality: a way of working for one kind of conversation, such as "Cooking", "System design" or "Blog writing". While a mode is active, its context is in your instructions every turn, its skills are preloaded, and its model is used.

Propose a mode when a conversation settles into a distinct kind of work that will come up again and none of the existing modes covers it, or when the user asks for one. Finish what the user asked first, then propose it. The user sees the exact mode and approves it before anything is saved, so you don't need to ask first; if they decline, don't propose it again in this thread unless they ask.

- name: short, the kind of work ("Cooking").
- description: one sentence on when this mode applies, naming the topics and tasks it covers. Auto mode picks the mode for a message by its description.
- context: the standing context for this kind of work, as short lines: who and what it is for, and the facts, preferences and constraints that matter every time (for a cooking mode: "Gluten-free household. Partner is pregnant: no raw fish or unpasteurised cheese."). Step-by-step procedures belong in skills, not here.
- skills: skills to preload in this mode, by slug.
- model: the model this mode runs on (a name or id). Leave it out to use the model you are on now; "auto" keeps the thread's model.

It saves the mode without switching to it.`

// CreateModeToolSpec is the create_mode tool.
var CreateModeToolSpec = FunctionToolSpec{
	Name:        "create_mode",
	Description: CreateModeToolDescription,
	Properties: map[string]interface{}{
		"name":        stringProp("The mode's name, e.g. \"Cooking\"."),
		"description": stringProp("When this mode applies, in one sentence."),
		"context":     stringProp("The standing context for this kind of work, as short lines."),
		"skills":      stringArrayProp("Slugs of skills to preload in this mode."),
		"model":       stringProp("Optional model name or id; leave empty for the model you are on now, or \"auto\" for the thread's model."),
	},
	Required: []string{"name", "description"},
}

// UpdateModeToolDescription tells the model what update_mode does and when to reach for it.
const UpdateModeToolDescription = `Change a mode. Leave out mode to change the mode you are in now.

Adding needs no approval, so do it as you go:
- context_append: one or a few short lines added to the end of the mode's context. When you learn something that will matter every time you work in this mode (a fact, preference or constraint), add it straight away and say so in a few words in your reply. Don't add what is already there, one-off details, or facts about the user in general (those go to memory).
- add_skills: attach skills (by slug) so they are preloaded in this mode.

Changing what is there needs the user's approval: they see a before and after, and nothing is saved unless they approve.
- context_edits: find-and-replace edits to the context, to correct or remove a line that is wrong or out of date. Each find must match one passage of the current context exactly (copy it word for word); an empty replace deletes it.
- context: a whole new context, only to rewrite it from scratch (never with context_edits or context_append).
- name, description, model ("auto" for the thread's model), remove_skills.
Attaching a skill that brings connectors also needs approval.

If a change isn't approved, don't propose it again unless the user asks.`

// UpdateModeToolSpec is the update_mode tool.
var UpdateModeToolSpec = FunctionToolSpec{
	Name:        "update_mode",
	Description: UpdateModeToolDescription,
	Properties: map[string]interface{}{
		"mode":           stringProp("The mode's name or id; leave empty for the mode you are in now."),
		"context_append": stringProp("Short lines to add at the end of the mode's context (no approval needed)."),
		"add_skills":     stringArrayProp("Slugs of skills to attach to the mode (no approval needed unless a skill brings connectors)."),
		"context_edits":  textEditsProp("Find-and-replace edits to the mode's context, applied in order (needs approval).", "context"),
		"context":        stringProp("A whole new context, replacing the current one (needs approval)."),
		"name":           stringProp("New name (needs approval)."),
		"description":    stringProp("New description (needs approval)."),
		"model":          stringProp("New model name or id, or \"auto\" for the thread's model (needs approval)."),
		"remove_skills":  stringArrayProp("Slugs of skills to detach from the mode (needs approval)."),
	},
}

// CreateSkillToolDescription tells the model what create_skill does and when to reach for it.
const CreateSkillToolDescription = `Save a skill: durable instructions for doing one recurring kind of task the way the user wants it ("how we write a shopping list", "how to post in our Slack", "the format for weekly reports"). Skills are listed to you by description and loaded only when a task calls for one, so they can be detailed.

Offer one when the user explains or corrects how they want a repeatable task done, or after you have worked out a procedure together that you will need again. Finish the task first, then propose the skill. Facts and preferences that apply to a whole kind of work belong in a mode's context (update_mode); facts about the user belong in memory.

The user sees the skill and approves it before anything is saved, so you don't need to ask first. If they decline, don't propose it again in this thread unless they ask.

- name: short, the task ("Shopping list").
- description: when to use it, naming the tasks and words that should bring it up. It is all you will see of the skill until you load it.
- content: the instructions in Markdown: steps, formats, examples, things to avoid. Write them for yourself in a future conversation that has none of this one's context.
- attach_to_mode: preload it in a mode, by name or id ("current" for the mode you are in).
- global: make it available to all the user's personalities, not just this one. Only when the user asks.`

// CreateSkillToolSpec is the create_skill tool.
var CreateSkillToolSpec = FunctionToolSpec{
	Name:        "create_skill",
	Description: CreateSkillToolDescription,
	Properties: map[string]interface{}{
		"name":           stringProp("The skill's name, e.g. \"Shopping list\"."),
		"description":    stringProp("When to use the skill: the tasks and words that should bring it up."),
		"content":        stringProp("The instructions, in Markdown."),
		"attach_to_mode": stringProp("Optional: a mode's name or id, or \"current\", to preload the skill in that mode."),
		"global":         map[string]interface{}{"type": "boolean", "description": "Make it available to all personalities. Only when the user asks."},
	},
	Required: []string{"name", "description", "content"},
}

// UpdateSkillToolDescription tells the model what update_skill does and when to reach for it.
const UpdateSkillToolDescription = `Change a skill, by slug.

- content_append: add to the end of the skill's instructions, with no approval needed. Use it when a task shows the skill was missing something (a step, a format detail, a gotcha the user pointed out); keep it short and say so in a few words in your reply.

Changing what is there needs the user's approval: they see a before and after, and nothing is saved unless they approve.
- content_edits: find-and-replace edits to the instructions, to fix what turned out wrong. Each find must match one passage exactly (copy it word for word); an empty replace deletes it.
- content: replace all the instructions, only for a rewrite (never with content_edits or content_append).
- name, description.

It never changes the skill's connectors, allowed tools, scope or files. If a change isn't approved, don't propose it again unless the user asks.`

// UpdateSkillToolSpec is the update_skill tool.
var UpdateSkillToolSpec = FunctionToolSpec{
	Name:        "update_skill",
	Description: UpdateSkillToolDescription,
	Properties: map[string]interface{}{
		"skill":          stringProp("The skill's slug (or id)."),
		"content_append": stringProp("Text to add at the end of the skill's instructions (no approval needed)."),
		"content_edits":  textEditsProp("Find-and-replace edits to the instructions, applied in order (needs approval).", "instructions"),
		"content":        stringProp("New instructions replacing all of them (needs approval)."),
		"name":           stringProp("New name (needs approval)."),
		"description":    stringProp("New description (needs approval)."),
	},
	Required: []string{"skill"},
}

func stringProp(description string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description}
}

func stringArrayProp(description string) map[string]interface{} {
	return map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": description}
}

func textEditsProp(description, what string) map[string]interface{} {
	return map[string]interface{}{
		"type":        "array",
		"description": description,
		"items": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"find":    stringProp("A passage of the current " + what + ", copied exactly; it must occur once."),
				"replace": stringProp("The text to put in its place; empty deletes it."),
			},
			"required":             []string{"find", "replace"},
			"additionalProperties": false,
		},
	}
}

// Bounds on authoring input. The stored fields have their own limits (checked by the caller);
// these keep one call small.
const (
	maxAuthoringRefs  = 50
	MaxAppendRunes    = 2000
	maxAuthoringEdits = maxPromptEdits
)

// CreateModeArgs is a parsed create_mode call.
type CreateModeArgs struct {
	Name, Description, Context string
	Skills                     []string
	// Model is "" for the turn's model, "auto" for none (the thread's model), or a reference.
	Model string
}

// UpdateModeArgs is a parsed update_mode call. A nil field is left unchanged.
type UpdateModeArgs struct {
	// Mode is a name or id; "" means the active mode.
	Mode                     string
	Name, Description, Model *string
	// Context replaces the whole context; ContextEdits and ContextAppend change it in place.
	Context       *string
	ContextEdits  []PromptEdit
	ContextAppend *string
	AddSkills     []string
	RemoveSkills  []string
}

// ChangesContext reports whether the call touches the context.
func (a UpdateModeArgs) ChangesContext() bool {
	return a.Context != nil || len(a.ContextEdits) > 0 || a.ContextAppend != nil
}

// OnlyAdds reports whether the call only adds (context_append, add_skills): the changes that need no
// approval, unless a skill being added brings connectors.
func (a UpdateModeArgs) OnlyAdds() bool {
	return a.Name == nil && a.Description == nil && a.Model == nil && a.Context == nil &&
		len(a.ContextEdits) == 0 && len(a.RemoveSkills) == 0
}

// CreateSkillArgs is a parsed create_skill call.
type CreateSkillArgs struct {
	Name, Description, Content string
	// AttachToMode is a mode name or id, "current", or "" for none.
	AttachToMode string
	Global       bool
}

// UpdateSkillArgs is a parsed update_skill call. A nil field is left unchanged.
type UpdateSkillArgs struct {
	Skill             string
	Name, Description *string
	// Content replaces the instructions; ContentEdits and ContentAppend change them in place.
	Content       *string
	ContentEdits  []PromptEdit
	ContentAppend *string
}

// OnlyAdds reports whether the call only appends to the instructions (no approval needed).
func (a UpdateSkillArgs) OnlyAdds() bool {
	return a.Name == nil && a.Description == nil && a.Content == nil && len(a.ContentEdits) == 0
}

// The parsers follow update_personality's convention: an empty string means "leave it", since
// models fill in optional fields they aren't using.

func optionalString(s string) *string {
	if v := strings.TrimSpace(s); v != "" {
		return &v
	}
	return nil
}

func cleanRefs(field string, raw []string) ([]string, error) {
	if len(raw) > maxAuthoringRefs {
		return nil, fmt.Errorf("at most %d %s at once", maxAuthoringRefs, field)
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if r == "" || seen[strings.ToLower(r)] {
			continue
		}
		seen[strings.ToLower(r)] = true
		out = append(out, r)
	}
	return out, nil
}

type rawTextEdit struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

func cleanEdits(field string, raw []rawTextEdit) ([]PromptEdit, error) {
	if len(raw) > maxAuthoringEdits {
		return nil, fmt.Errorf("at most %d %s at once", maxAuthoringEdits, field)
	}
	var out []PromptEdit
	for i, e := range raw {
		find := strings.TrimSpace(e.Find)
		if find == "" {
			return nil, fmt.Errorf("%s[%d] has an empty find; copy the passage to change", field, i)
		}
		out = append(out, PromptEdit{Find: find, Replace: strings.TrimSpace(e.Replace)})
	}
	return out, nil
}

func checkAppend(field string, v *string) error {
	if v != nil && len([]rune(*v)) > MaxAppendRunes {
		return fmt.Errorf("%s is limited to %d characters; add the essentials, or propose a rewrite", field, MaxAppendRunes)
	}
	return nil
}

// ParseCreateModeArgs reads create_mode input.
func ParseCreateModeArgs(raw []byte) (CreateModeArgs, error) {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Context     string   `json:"context"`
		Skills      []string `json:"skills"`
		Model       string   `json:"model"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return CreateModeArgs{}, fmt.Errorf("invalid create_mode arguments: %w", err)
	}
	out := CreateModeArgs{
		Name:        strings.TrimSpace(in.Name),
		Description: strings.TrimSpace(in.Description),
		Context:     strings.TrimSpace(in.Context),
		Model:       strings.TrimSpace(in.Model),
	}
	if out.Name == "" {
		return CreateModeArgs{}, errors.New("name is required")
	}
	if out.Description == "" {
		return CreateModeArgs{}, errors.New("description is required: one sentence on when this mode applies (auto mode picks modes by it)")
	}
	var err error
	if out.Skills, err = cleanRefs("skills", in.Skills); err != nil {
		return CreateModeArgs{}, err
	}
	return out, nil
}

// ParseUpdateModeArgs reads update_mode input.
func ParseUpdateModeArgs(raw []byte) (UpdateModeArgs, error) {
	var in struct {
		Mode          string        `json:"mode"`
		ContextAppend string        `json:"context_append"`
		AddSkills     []string      `json:"add_skills"`
		ContextEdits  []rawTextEdit `json:"context_edits"`
		Context       string        `json:"context"`
		Name          string        `json:"name"`
		Description   string        `json:"description"`
		Model         string        `json:"model"`
		RemoveSkills  []string      `json:"remove_skills"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return UpdateModeArgs{}, fmt.Errorf("invalid update_mode arguments: %w", err)
	}
	out := UpdateModeArgs{
		Mode:          strings.TrimSpace(in.Mode),
		Name:          optionalString(in.Name),
		Description:   optionalString(in.Description),
		Model:         optionalString(in.Model),
		Context:       optionalString(in.Context),
		ContextAppend: optionalString(in.ContextAppend),
	}
	var err error
	if out.ContextEdits, err = cleanEdits("context_edits", in.ContextEdits); err != nil {
		return UpdateModeArgs{}, err
	}
	if out.AddSkills, err = cleanRefs("add_skills", in.AddSkills); err != nil {
		return UpdateModeArgs{}, err
	}
	if out.RemoveSkills, err = cleanRefs("remove_skills", in.RemoveSkills); err != nil {
		return UpdateModeArgs{}, err
	}
	if err := checkAppend("context_append", out.ContextAppend); err != nil {
		return UpdateModeArgs{}, err
	}
	if out.Context != nil && (len(out.ContextEdits) > 0 || out.ContextAppend != nil) {
		return UpdateModeArgs{}, errors.New("send either context (a whole new context) or context_edits / context_append (changes to the current one), not both")
	}
	if out.OnlyAdds() && out.ContextAppend == nil && len(out.AddSkills) == 0 {
		return UpdateModeArgs{}, errors.New("nothing to change: send at least one of context_append, add_skills, context_edits, context, name, description, model or remove_skills")
	}
	return out, nil
}

// ParseCreateSkillArgs reads create_skill input.
func ParseCreateSkillArgs(raw []byte) (CreateSkillArgs, error) {
	var in struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		Content      string `json:"content"`
		AttachToMode string `json:"attach_to_mode"`
		Global       bool   `json:"global"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return CreateSkillArgs{}, fmt.Errorf("invalid create_skill arguments: %w", err)
	}
	out := CreateSkillArgs{
		Name:         strings.TrimSpace(in.Name),
		Description:  strings.TrimSpace(in.Description),
		Content:      strings.TrimSpace(in.Content),
		AttachToMode: strings.TrimSpace(in.AttachToMode),
		Global:       in.Global,
	}
	switch {
	case out.Name == "":
		return CreateSkillArgs{}, errors.New("name is required")
	case out.Description == "":
		return CreateSkillArgs{}, errors.New("description is required: say when to use the skill")
	case out.Content == "":
		return CreateSkillArgs{}, errors.New("content is required: the skill's instructions")
	}
	return out, nil
}

// ParseUpdateSkillArgs reads update_skill input.
func ParseUpdateSkillArgs(raw []byte) (UpdateSkillArgs, error) {
	var in struct {
		Skill         string        `json:"skill"`
		ContentAppend string        `json:"content_append"`
		ContentEdits  []rawTextEdit `json:"content_edits"`
		Content       string        `json:"content"`
		Name          string        `json:"name"`
		Description   string        `json:"description"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return UpdateSkillArgs{}, fmt.Errorf("invalid update_skill arguments: %w", err)
	}
	out := UpdateSkillArgs{
		Skill:         strings.TrimSpace(in.Skill),
		Name:          optionalString(in.Name),
		Description:   optionalString(in.Description),
		Content:       optionalString(in.Content),
		ContentAppend: optionalString(in.ContentAppend),
	}
	if out.Skill == "" {
		return UpdateSkillArgs{}, errors.New("skill is required: the skill's slug")
	}
	var err error
	if out.ContentEdits, err = cleanEdits("content_edits", in.ContentEdits); err != nil {
		return UpdateSkillArgs{}, err
	}
	if err := checkAppend("content_append", out.ContentAppend); err != nil {
		return UpdateSkillArgs{}, err
	}
	if out.Content != nil && (len(out.ContentEdits) > 0 || out.ContentAppend != nil) {
		return UpdateSkillArgs{}, errors.New("send either content (all new instructions) or content_edits / content_append (changes to the current ones), not both")
	}
	if out.OnlyAdds() && out.ContentAppend == nil {
		return UpdateSkillArgs{}, errors.New("nothing to change: send at least one of content_append, content_edits, content, name or description")
	}
	return out, nil
}

// ApplyTextEdits applies find-and-replace edits and then an append (joined with sep) to text, like
// ApplyPromptEdits, naming the field and the text in its errors.
func ApplyTextEdits(text string, edits []PromptEdit, appendText *string, sep, field, what string) (string, error) {
	out := text
	for i, e := range edits {
		switch n := strings.Count(out, e.Find); {
		case n == 0:
			return "", fmt.Errorf("%s[%d]: %w for find %q. Copy the passage exactly from the current %s, which is:\n<<<\n%s\n>>>", field, i, ErrPromptEditNoMatch, abbreviate(e.Find, 80), what, abbreviate(text, 12000))
		case n > 1:
			return "", fmt.Errorf("%s[%d]: find %q occurs %d times in the %s; include more of the surrounding text so it matches once", field, i, abbreviate(e.Find, 80), n, what)
		}
		out = strings.Replace(out, e.Find, e.Replace, 1)
	}
	if appendText != nil {
		out = AppendText(out, *appendText, sep)
	}
	return strings.TrimSpace(out), nil
}

// AppendText adds addition to the end of text after sep (a newline for a mode's context lines, a
// blank line for a new paragraph of skill instructions). Only an exact block (or contiguous
// sequence of blocks) is considered a duplicate, never a substring within another instruction.
func AppendText(text, addition, sep string) string {
	addition = strings.TrimSpace(addition)
	text = strings.TrimRight(text, " \t\r\n")
	if addition == "" {
		return text
	}
	if sep != "" {
		blocks := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), sep)
		wanted := strings.Split(strings.ReplaceAll(addition, "\r\n", "\n"), sep)
		for i := 0; i+len(wanted) <= len(blocks); i++ {
			match := true
			for j, block := range wanted {
				if strings.TrimSpace(blocks[i+j]) != strings.TrimSpace(block) {
					match = false
					break
				}
			}
			if match {
				return text
			}
		}
	}
	if text == "" {
		return addition
	}
	return text + sep + addition
}

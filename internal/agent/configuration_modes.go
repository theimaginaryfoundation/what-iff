package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ── create_mode ─────────────────────────────────────────────────────────────────────────────────

func (a *Agent) prepareCreateMode(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	if err := a.configurationPreconditions(chatCtx); err != nil {
		return nil, err
	}
	personalityID := chatCtx.chat.PersonalityID
	if personalityID == uuid.Nil {
		return nil, fmt.Errorf("this conversation has no personality to attach a mode to")
	}
	args, err := tools.ParseCreateModeArgs(input)
	if err != nil {
		return nil, err
	}
	if err := checkModeFields(args.Name, args.Description, args.Context); err != nil {
		return nil, err
	}
	if err := a.checkModeName(ctx, chatCtx, args.Name, uuid.Nil); err != nil {
		return nil, err
	}
	model, modelLabel, values := a.turnModeDefaults(ctx, chatCtx)
	if args.Model != "" {
		if model, modelLabel, err = a.resolveModeModel(ctx, chatCtx, args.Model); err != nil {
			return nil, err
		}
		// An explicitly selected model must not inherit another model's reasoning effort. The agent
		// loop is not a model setting, and a mode always pins one (CreateAgentMood requires it).
		values.ReasoningEffort = nil
	}
	var skillIDs []uuid.UUID
	var skillLabels []string
	for _, ref := range args.Skills {
		r, err := a.resolveSkill(ctx, chatCtx, ref)
		if err != nil {
			return nil, err
		}
		if r.PersonalityID != uuid.Nil && r.PersonalityID != chatCtx.chat.PersonalityID {
			return nil, fmt.Errorf("skill %q belongs to another personality; attach it manually in mode settings", r.Slug)
		}
		if !slices.Contains(skillIDs, r.ID) {
			skillIDs = append(skillIDs, r.ID)
			skillLabels = append(skillLabels, skillLabel(r))
		}
	}
	changes := []models.AgentPromptChange{
		{Field: "name", Label: "Name", After: args.Name},
		{Field: "description", Label: "When to use it", After: args.Description},
		{Field: "context", Label: "Context", After: args.Context, Long: true},
		{Field: "model", Label: "Model", After: modelLabel},
		{Field: "agent_loop", Label: "Agent loop", After: loopLabel(values)},
	}
	effort := "Default (not pinned)"
	if values.ReasoningEffort != nil {
		effort = string(*values.ReasoningEffort)
	}
	changes = append(changes, models.AgentPromptChange{Field: "reasoning_effort", Label: "Reasoning effort", After: effort})
	if len(skillLabels) > 0 {
		changes = append(changes, models.AgentPromptChange{Field: "skills", Label: "Skills", After: strings.Join(skillLabels, ", ")})
	}
	req := models.CreateMoodRequest{
		Name:              args.Name,
		Description:       args.Description,
		PromptSnippet:     args.Context,
		RitualIDs:         skillIDs,
		TurnSettingValues: values,
	}
	return &pendingApproval{
		title:   fmt.Sprintf("Create the mode “%s”", args.Name),
		message: "Nothing is created unless you approve. It is added to this personality's modes but not switched on; you can edit or delete it on the Modes page.",
		changes: changes,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			if err := a.checkModeName(ctx, chatCtx, args.Name, uuid.Nil); err != nil {
				return "", err
			}
			saved, err := a.configurationStore().CreateAgentMood(ctx, chatCtx.chat.UserID, personalityID, model, req)
			if err != nil {
				return "", a.configurationSaveError(err)
			}
			a.auditConfiguration(ctx, chatCtx, saved.ID, approval, tools.CreateModeToolSpec.Name, models.AgentConfigurationMode, changeFields(changes))
			instruction := "Created. It is not active yet: the user can switch to it from the mode picker"
			if chatCtx.chat.IsAutoMood {
				instruction += ", and auto mode picks it when a message fits its description. If you made it to work in now, switch to it with change_mode"
			}
			res := map[string]any{
				"status":      "created",
				"approved":    true,
				"mode_id":     saved.ID.String(),
				"name":        saved.Name,
				"instruction": instruction + ".",
			}
			if approval.note != "" {
				res["note"] = approval.note
			}
			return marshalToolJSON(res)
		},
	}, nil
}

// ── update_mode ─────────────────────────────────────────────────────────────────────────────────

// modeUpdatePlan is a prepared update_mode.
type modeUpdatePlan struct {
	before *models.Mood
	args   tools.UpdateModeArgs
	// context is the whole new context for a gated context change (edits or a replacement); nil
	// when the call only appends, which applies to the fresh context at execute.
	context *string
	model   *string
	add     []uuid.UUID
	remove  []uuid.UUID
	changes []models.AgentPromptChange
}

func (a *Agent) prepareUpdateMode(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	if err := a.configurationPreconditions(chatCtx); err != nil {
		return nil, err
	}
	args, err := tools.ParseUpdateModeArgs(input)
	if err != nil {
		return nil, err
	}
	mood, err := a.resolveMode(ctx, chatCtx, args.Mode)
	if err != nil {
		return nil, err
	}
	plan := &modeUpdatePlan{before: mood, args: args}
	// Gating may only escalate during prepare (a new connector-bearing attachment).
	// Finalize it before showing the card; execute uses that same decision and must
	// never recompute or downgrade it. A gated context write is the exact approved
	// before/after; only an ungated append may apply to the freshly read context.
	gated := !args.OnlyAdds()

	if args.Name != nil && *args.Name != mood.Name {
		if err := a.checkModeName(ctx, chatCtx, *args.Name, mood.ID); err != nil {
			return nil, err
		}
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: "name", Label: "Name", Before: ptr(mood.Name), After: *args.Name})
	}
	if args.Description != nil && *args.Description != mood.Description {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: "description", Label: "When to use it", Before: ptr(mood.Description), After: *args.Description})
	}
	if args.Model != nil {
		stored, label, err := a.resolveModeModel(ctx, chatCtx, *args.Model)
		if err != nil {
			return nil, err
		}
		if stored != mood.RecommendedModel {
			plan.model = &stored
			plan.changes = append(plan.changes, models.AgentPromptChange{Field: "model", Label: "Model", Before: ptr(a.modeModelLabel(ctx, chatCtx, mood.RecommendedModel)), After: label})
		}
	}
	if args.ChangesContext() {
		var next string
		if args.Context != nil {
			next = *args.Context
		} else {
			next, err = tools.ApplyTextEdits(mood.PromptSnippet, args.ContextEdits, args.ContextAppend, "\n", "context_edits", "mode context")
			if err != nil {
				return nil, err
			}
		}
		if next != strings.TrimSpace(mood.PromptSnippet) {
			if gated {
				plan.context = &next
			}
			plan.changes = append(plan.changes, models.AgentPromptChange{Field: "context", Label: "Context", Before: ptr(mood.PromptSnippet), After: next, Long: true})
		}
	}
	var addLabels, removeLabels []string
	for _, ref := range args.AddSkills {
		r, err := a.resolveSkill(ctx, chatCtx, ref)
		if err != nil {
			return nil, err
		}
		if slices.Contains(mood.RitualIDs, r.ID) || slices.Contains(plan.add, r.ID) {
			continue
		}
		if r.PersonalityID != uuid.Nil && r.PersonalityID != chatCtx.chat.PersonalityID {
			return nil, fmt.Errorf("skill %q belongs to another personality; attach it manually in mode settings", r.Slug)
		}
		if hasConnectors(r) {
			gated = true
		}
		plan.add = append(plan.add, r.ID)
		addLabels = append(addLabels, skillLabel(r))
	}
	for _, ref := range args.RemoveSkills {
		r, err := a.resolveSkill(ctx, chatCtx, ref)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(mood.RitualIDs, r.ID) {
			return nil, fmt.Errorf("skill %q isn't attached to the mode %q", r.Slug, mood.Name)
		}
		if !slices.Contains(plan.remove, r.ID) {
			plan.remove = append(plan.remove, r.ID)
			removeLabels = append(removeLabels, skillLabel(r))
		}
	}
	if len(plan.add) > 0 || len(plan.remove) > 0 {
		if _, err := applyModeSkillChanges(mood.RitualIDs, plan.add, plan.remove); err != nil {
			return nil, err
		}
	}
	if len(addLabels) > 0 {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: "add_skills", Label: "Attach skills", After: strings.Join(addLabels, ", ")})
	}
	if len(removeLabels) > 0 {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: "remove_skills", Label: "Detach skills", After: strings.Join(removeLabels, ", ")})
	}
	// A connector attachment may have made this plan gated after computing its context.
	// Pin the exact context shown on the approval card in that case, too.
	if gated {
		plan.context = changeAfter(plan.changes, "context")
	}
	if len(plan.changes) == 0 {
		return nil, fmt.Errorf("nothing would change in the mode %q: it already has what you sent", mood.Name)
	}
	// Only what this call changes is checked: a mode written on the Modes page may already be over
	// these limits, which should not stop an edit to something else.
	changed := func(field string) string {
		if after := changeAfter(plan.changes, field); after != nil {
			return *after
		}
		return ""
	}
	if err := checkModeFields(changed("name"), changed("description"), changed("context")); err != nil {
		return nil, err
	}
	return &pendingApproval{
		title:       fmt.Sprintf("Change the mode “%s”", mood.Name),
		message:     "Nothing changes unless you approve. You can edit the mode yourself on the Modes page at any time.",
		changes:     plan.changes,
		preApproved: !gated,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			return a.executeUpdateMode(ctx, chatCtx, plan, gated, approval)
		},
	}, nil
}

func (a *Agent) executeUpdateMode(ctx context.Context, chatCtx *chatContext, plan *modeUpdatePlan, gated bool, approval approvalRecord) (string, error) {
	userID := chatCtx.chat.UserID
	fresh, err := a.resolveMode(ctx, chatCtx, plan.before.ID.String())
	if err != nil {
		return "", err
	}
	var stale []string
	if plan.args.Name != nil && fresh.Name != plan.before.Name {
		stale = append(stale, "name")
	}
	if plan.args.Description != nil && fresh.Description != plan.before.Description {
		stale = append(stale, "description")
	}
	if plan.model != nil && fresh.RecommendedModel != plan.before.RecommendedModel {
		stale = append(stale, "model")
	}
	if plan.context != nil && fresh.PromptSnippet != plan.before.PromptSnippet {
		stale = append(stale, "context")
	}
	if len(stale) > 0 {
		return marshalToolJSON(map[string]any{
			"status":      "conflict",
			"changed":     false,
			"fields":      stale,
			"instruction": "The mode was changed elsewhere while the user was deciding, so nothing was saved. Tell the user; propose the change again only if they still want it.",
		})
	}

	var patch models.AgentModePatch
	var fields []string
	if plan.args.Name != nil && *plan.args.Name != fresh.Name {
		if err := a.checkModeName(ctx, chatCtx, *plan.args.Name, fresh.ID); err != nil {
			return "", err
		}
		patch.Name, fields = plan.args.Name, append(fields, "name")
	}
	if plan.args.Description != nil && *plan.args.Description != fresh.Description {
		patch.Description, fields = plan.args.Description, append(fields, "description")
	}
	if plan.model != nil {
		patch.RecommendedModel, fields = plan.model, append(fields, "model")
	}
	switch {
	case plan.context != nil:
		patch.PromptSnippet, fields = plan.context, append(fields, "context")
	case plan.args.ContextAppend != nil && !gated:
		next := tools.AppendText(fresh.PromptSnippet, *plan.args.ContextAppend, "\n")
		if next != strings.TrimSpace(fresh.PromptSnippet) {
			if len(next) > maxModeContextBytes {
				return "", fmt.Errorf("the mode's context is full (%d KB); condense it with context_edits before adding more", maxModeContextBytes>>10)
			}
			patch.PromptSnippet, fields = &next, append(fields, "context")
		}
	}
	if len(plan.add) > 0 || len(plan.remove) > 0 {
		ids, err := applyModeSkillChanges(fresh.RitualIDs, plan.add, plan.remove)
		if err != nil {
			return "", err
		}
		if !slices.Equal(ids, fresh.RitualIDs) {
			patch.RitualIDs, fields = &ids, append(fields, "skills")
		}
	}
	if len(fields) == 0 {
		return marshalToolJSON(map[string]any{"status": "unchanged", "changed": false, "instruction": "The mode already had this, so nothing was saved."})
	}
	// Every field written is guarded by the value it was planned against (models.AgentModePatch).
	if patch.Name != nil {
		patch.ExpectedName = &fresh.Name
	}
	if patch.Description != nil {
		patch.ExpectedDescription = &fresh.Description
	}
	if patch.PromptSnippet != nil {
		patch.ExpectedPromptSnippet = &fresh.PromptSnippet
	}
	if patch.RecommendedModel != nil {
		patch.ExpectedRecommendedModel = &fresh.RecommendedModel
	}
	if patch.RitualIDs != nil {
		expected := slices.Clone(fresh.RitualIDs)
		patch.ExpectedRitualIDs = &expected
	}
	saved, err := a.configurationStore().UpdateAgentMood(ctx, userID, fresh.ID, patch, gated)
	if err != nil {
		return "", a.configurationSaveError(err)
	}
	a.auditConfiguration(ctx, chatCtx, saved.ID, approval, tools.UpdateModeToolSpec.Name, models.AgentConfigurationMode, fields)
	if chatCtx.activeMood != nil && chatCtx.activeMood.ID == saved.ID {
		chatCtx.activeMood = saved
	}
	res := map[string]any{
		"status":            "updated",
		"saved":             true,
		"mode":              saved.Name,
		"fields":            fields,
		"approval_required": gated,
	}
	if gated {
		// Only when the user was asked: "approved": false on a saved change reads as a refusal (#666).
		res["approved"] = true
		res["instruction"] = "Saved. The change applies from your next reply."
	} else {
		res["instruction"] = "Saved without asking, as it only adds. Mention what you added in a few words in your reply."
	}
	if approval.note != "" {
		res["note"] = approval.note
	}
	return marshalToolJSON(res)
}

// applyModeSkillChanges applies the same bounded attachment plan at prepare and execute.
// It preserves unrelated attachments and never mutates the caller's current slice.
func applyModeSkillChanges(current, add, remove []uuid.UUID) ([]uuid.UUID, error) {
	ids := slices.DeleteFunc(slices.Clone(current), func(id uuid.UUID) bool {
		return slices.Contains(remove, id)
	})
	for _, id := range add {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > models.MaxAgentModeSkillIDs {
		return nil, fmt.Errorf("a mode can have at most %d skills", models.MaxAgentModeSkillIDs)
	}
	return ids, nil
}

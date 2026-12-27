package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
)

// ── create_skill ────────────────────────────────────────────────────────────────────────────────

func (a *Agent) prepareCreateSkill(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	if err := a.configurationPreconditions(chatCtx); err != nil {
		return nil, err
	}
	args, err := tools.ParseCreateSkillArgs(input)
	if err != nil {
		return nil, err
	}
	userID := chatCtx.chat.UserID
	skill := models.Ritual{Name: args.Name, Description: args.Description, Content: args.Content}
	scope := "All personalities"
	if !args.Global && chatCtx.chat.PersonalityID != uuid.Nil {
		skill.PersonalityID = chatCtx.chat.PersonalityID
		scope = "This personality"
	}
	// The same normalisation as the skills API (it derives the slug from the name); its errors
	// describe what to fix.
	if err := skills.Normalize(&skill, true); err != nil {
		return nil, err
	}
	taken, err := a.configurationStore().RitualSlugTaken(ctx, userID, skill.Slug, uuid.Nil)
	if err != nil {
		return nil, a.configurationLookupError(err, "could not check the skill name")
	}
	if taken {
		return nil, fmt.Errorf("there is already a skill with the slug %q; change it with update_skill, or pick another name", skill.Slug)
	}
	var mode *models.Mood
	if args.AttachToMode != "" {
		if mode, err = a.resolveMode(ctx, chatCtx, args.AttachToMode); err != nil {
			return nil, err
		}
	}
	changes := []models.AgentPromptChange{
		{Field: "name", Label: "Name", After: skill.Name},
		{Field: "description", Label: "When to use it", After: skill.Description},
		{Field: "content", Label: "Instructions", After: skill.Content, Long: true},
		{Field: "scope", Label: "Available to", After: scope},
	}
	if mode != nil {
		changes = append(changes, models.AgentPromptChange{Field: "mode", Label: "Preloaded in mode", After: mode.Name})
	}
	return &pendingApproval{
		title:   fmt.Sprintf("Save the skill “%s”", skill.Name),
		message: "Nothing is saved unless you approve. You can edit or delete it on the Skills page.",
		changes: changes,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			saved, err := a.configurationStore().CreateRitual(ctx, userID, skill)
			if err != nil {
				return "", a.configurationSaveError(err)
			}
			a.auditConfiguration(ctx, chatCtx, saved.ID, approval, tools.CreateSkillToolSpec.Name, models.AgentConfigurationSkill, changeFields(changes))
			res := map[string]any{
				"status":      "created",
				"skill_id":    saved.ID.String(),
				"slug":        saved.Slug,
				"instruction": "Saved. It is listed among your skills from your next reply; load it with load_skill when a task calls for it.",
			}
			if mode != nil {
				if err := a.attachSkillToMode(ctx, chatCtx, mode.ID, saved.ID, approval); err != nil {
					res["attachment_status"] = "unconfirmed"
					res["instruction"] = "The skill was saved, but its attachment to the mode could not be confirmed. Tell the user to check the mode on the Modes page and attach the skill there if it is missing. Do not create the skill again."
				} else {
					res["mode"] = mode.Name
				}
			}
			approval.addTo(res)
			return marshalToolJSON(res)
		},
	}, nil
}

// attachSkillToMode adds a skill to a mode's skills, as read now. The write is guarded by that read
// (ExpectedRitualIDs), so a skill attached or removed elsewhere meanwhile is kept; it reads again
// once when that happens.
func (a *Agent) attachSkillToMode(ctx context.Context, chatCtx *chatContext, modeID, skillID uuid.UUID, approval approvalRecord) error {
	for attempt := 0; ; attempt++ {
		mood, err := a.resolveMode(ctx, chatCtx, modeID.String())
		if err != nil {
			return err
		}
		if slices.Contains(mood.RitualIDs, skillID) {
			return nil
		}
		ids := append(slices.Clone(mood.RitualIDs), skillID)
		expected := slices.Clone(mood.RitualIDs)
		_, err = a.configurationStore().UpdateAgentMood(ctx, chatCtx.chat.UserID, modeID, models.AgentModePatch{RitualIDs: &ids, ExpectedRitualIDs: &expected}, false)
		if errors.Is(err, datastore.ErrAgentConfigurationConflict) && attempt == 0 {
			continue
		}
		if err != nil {
			return a.configurationSaveError(err)
		}
		a.auditConfiguration(ctx, chatCtx, modeID, approval, tools.CreateSkillToolSpec.Name, models.AgentConfigurationMode, []string{"skills"})
		return nil
	}
}

// ── update_skill ────────────────────────────────────────────────────────────────────────────────

func (a *Agent) prepareUpdateSkill(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	if err := a.configurationPreconditions(chatCtx); err != nil {
		return nil, err
	}
	args, err := tools.ParseUpdateSkillArgs(input)
	if err != nil {
		return nil, err
	}
	skill, err := a.resolveSkill(ctx, chatCtx, args.Skill)
	if err != nil {
		return nil, err
	}
	gated := !args.OnlyAdds()
	var changes []models.AgentPromptChange
	if args.Name != nil && *args.Name != skill.Name {
		changes = append(changes, models.AgentPromptChange{Field: "name", Label: "Name", Before: ptr(skill.Name), After: *args.Name})
	}
	if args.Description != nil && *args.Description != skill.Description {
		changes = append(changes, models.AgentPromptChange{Field: "description", Label: "When to use it", Before: ptr(skill.Description), After: *args.Description})
	}
	var content *string
	if args.Content != nil || len(args.ContentEdits) > 0 || args.ContentAppend != nil {
		next := ""
		if args.Content != nil {
			next = *args.Content
		} else if next, err = tools.ApplyTextEdits(skill.Content, args.ContentEdits, args.ContentAppend, "\n\n", "content_edits", "skill instructions"); err != nil {
			return nil, err
		}
		if next != strings.TrimSpace(skill.Content) {
			if gated {
				content = &next
			}
			changes = append(changes, models.AgentPromptChange{Field: "content", Label: "Instructions", Before: ptr(skill.Content), After: next, Long: true})
		}
	}
	if len(changes) == 0 {
		return nil, fmt.Errorf("nothing would change in the skill %q: it already has what you sent", skill.Slug)
	}
	// Check the result against the skills API's rules now, so a bad call fails before anyone is asked.
	check := *skill
	if args.Name != nil {
		check.Name = *args.Name
	}
	if args.Description != nil {
		check.Description = *args.Description
	}
	if c := changeAfter(changes, "content"); c != nil {
		check.Content = *c
	}
	// Validate the proposed name, description and content using the existing skill rules.
	// Execution and datastore persistence must remain limited to these instruction fields;
	// scope, connectors, allowed tools and files belong to their existing APIs.
	if err := skills.Normalize(&check, false); err != nil {
		return nil, err
	}
	return &pendingApproval{
		title:       fmt.Sprintf("Change the skill “%s”", skill.Name),
		message:     "Nothing changes unless you approve. You can edit the skill yourself on the Skills page at any time.",
		changes:     changes,
		preApproved: !gated,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			return a.executeUpdateSkill(ctx, chatCtx, skill, args, content, gated, approval)
		},
	}, nil
}

func (a *Agent) executeUpdateSkill(ctx context.Context, chatCtx *chatContext, before *models.Ritual, args tools.UpdateSkillArgs, content *string, gated bool, approval approvalRecord) (string, error) {
	userID := chatCtx.chat.UserID
	fresh, err := a.configurationStore().GetRitual(ctx, userID, before.ID)
	if err != nil {
		return "", a.configurationLookupError(err, "the skill no longer exists")
	}
	var stale []string
	if args.Name != nil && fresh.Name != before.Name {
		stale = append(stale, "name")
	}
	if args.Description != nil && fresh.Description != before.Description {
		stale = append(stale, "description")
	}
	if content != nil && fresh.Content != before.Content {
		stale = append(stale, "content")
	}
	if len(stale) > 0 {
		return marshalToolJSON(map[string]any{
			"status":      "conflict",
			"changed":     false,
			"fields":      stale,
			"instruction": "The skill was changed elsewhere while the user was deciding, so nothing was saved. Tell the user; propose the change again only if they still want it.",
		})
	}
	var patch models.AgentSkillPatch
	var fields []string
	if args.Name != nil && *args.Name != fresh.Name {
		patch.Name, fields = args.Name, append(fields, "name")
	}
	if args.Description != nil && *args.Description != fresh.Description {
		patch.Description, fields = args.Description, append(fields, "description")
	}
	switch {
	case content != nil:
		patch.Content, fields = content, append(fields, "content")
	case args.ContentAppend != nil:
		next := tools.AppendText(fresh.Content, *args.ContentAppend, "\n\n")
		if next != strings.TrimSpace(fresh.Content) {
			patch.Content, fields = &next, append(fields, "content")
		}
	}
	if len(fields) == 0 {
		return marshalToolJSON(map[string]any{"status": "unchanged", "changed": false, "instruction": "The skill already had this, so nothing was saved."})
	}
	// Every field written is guarded by the value it was planned against (models.AgentSkillPatch).
	if patch.Name != nil {
		patch.ExpectedName = &fresh.Name
	}
	if patch.Description != nil {
		patch.ExpectedDescription = &fresh.Description
	}
	if patch.Content != nil {
		patch.ExpectedContent = &fresh.Content
	}
	saved, err := a.configurationStore().UpdateAgentSkill(ctx, userID, fresh.ID, patch)
	if err != nil {
		if errors.Is(err, skills.ErrInvalid) {
			return "", err
		}
		return "", a.configurationSaveError(err)
	}
	a.auditConfiguration(ctx, chatCtx, saved.ID, approval, tools.UpdateSkillToolSpec.Name, models.AgentConfigurationSkill, fields)
	res := map[string]any{
		"status":            "updated",
		"saved":             true,
		"skill":             saved.Slug,
		"fields":            fields,
		"approval_required": approval.asked(),
	}
	switch {
	case approval.asked():
		res["instruction"] = "Saved. Load the skill again (load_skill) if you need its new instructions in this thread."
	case gated:
		res["instruction"] = "Saved without asking. Load the skill again (load_skill) if you need its new instructions in this thread. Mention what you changed in a few words in your reply."
	default:
		res["instruction"] = "Saved without asking, as it only adds. Mention what you added in a few words in your reply."
	}
	approval.addTo(res)
	return marshalToolJSON(res)
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
)

// Mode and skill authoring: create_mode, update_mode, create_skill and update_skill. All four are
// approval-required catalog tools (tool_approval.go). Creating a mode or skill, and changing what
// one already holds (its name, description, model, a context or instruction edit, detaching a
// skill), is shown to the person on an approval card. A call that only adds (context_append,
// add_skills, content_append) is prepared as pre-approved and runs straight away, so agents can
// keep a mode or skill current as they learn without asking each time; attaching a skill that
// brings connectors is the exception, as it widens what the mode can reach.
//
// Every prepare reads the current record and works out the change; every execute reads it again
// and refuses a gated change whose "before" moved on meanwhile (the person approved that change,
// not one over different text). Adds apply to the fresh record.

// Bounds on what an agent can store in a mode. Skill fields use the skills package's limits.
const (
	maxModeNameRunes        = 100
	maxModeDescriptionRunes = 1000
	maxModeContextBytes     = 64 * 1024
)

const configurationAuditTimeout = 2 * time.Second

// configurationToolStore is the slice of the datastore the authoring tools need (a test hook can
// replace it).
type configurationToolStore interface {
	GetMood(ctx context.Context, userID, id uuid.UUID) (*models.Mood, error)
	GetMoodsForPersonality(ctx context.Context, userID, personalityID uuid.UUID) ([]*models.Mood, error)
	CreateAgentMood(ctx context.Context, userID, personalityID uuid.UUID, model string, req models.CreateMoodRequest) (*models.Mood, error)
	UpdateAgentMood(ctx context.Context, userID, id uuid.UUID, patch models.AgentModePatch, allowConnectorSkills bool) (*models.Mood, error)
	GetRitual(ctx context.Context, userID, id uuid.UUID) (*models.Ritual, error)
	GetRitualBySlug(ctx context.Context, userID uuid.UUID, slug string) (*models.Ritual, error)
	ListRitualsInChatScope(ctx context.Context, userID, personalityID uuid.UUID) ([]*models.Ritual, error)
	RitualSlugTaken(ctx context.Context, userID uuid.UUID, slug string, excludeID uuid.UUID) (bool, error)
	CreateRitual(ctx context.Context, userID uuid.UUID, ritual models.Ritual) (*models.Ritual, error)
	UpdateAgentSkill(ctx context.Context, userID, id uuid.UUID, patch models.AgentSkillPatch) (*models.Ritual, error)
	CheckUserCanUseModel(ctx context.Context, userID, modelID uuid.UUID) error
	AuditAgentConfiguration(ctx context.Context, userID, chatID, id, promptID uuid.UUID, turnID, tool string, kind models.AgentConfigurationKind, fields []string)
}

func (a *Agent) configurationStore() configurationToolStore {
	if a.testHooks.ConfigurationStore != nil {
		return a.testHooks.ConfigurationStore
	}
	if a.ds == nil {
		return nil
	}
	return a.ds
}

var errConfigurationSandboxed = errors.New("modes and skills can't be created or changed from a sandboxed conversation")

// configurationPreconditions are what every authoring tool needs before anything else.
func (a *Agent) configurationPreconditions(chatCtx *chatContext) error {
	if chatCtx == nil || chatCtx.chat == nil {
		return fmt.Errorf("this tool needs an active conversation")
	}
	if chatCtx.chat.IsSandboxed() {
		return errConfigurationSandboxed
	}
	if a.configurationStore() == nil {
		return fmt.Errorf("modes and skills are not available")
	}
	return nil
}

// auditConfiguration records a committed save. It is best-effort and bounded independently of the
// turn: an audit outage must not turn a committed save into a failed tool call.
func (a *Agent) auditConfiguration(ctx context.Context, chatCtx *chatContext, id uuid.UUID, approval approvalRecord, tool string, kind models.AgentConfigurationKind, fields []string) {
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), configurationAuditTimeout)
	defer cancel()
	a.configurationStore().AuditAgentConfiguration(auditCtx, chatCtx.chat.UserID, chatCtx.chat.ID, id, approval.promptID, chatCtx.turnID, tool, kind, fields)
}

// ── Lookups ─────────────────────────────────────────────────────────────────────────────────────

// personalityModes are the modes attached to the chat's personality (what list_modes shows).
func (a *Agent) personalityModes(ctx context.Context, chatCtx *chatContext) ([]*models.Mood, error) {
	if chatCtx.chat.PersonalityID == uuid.Nil {
		return nil, nil
	}
	moods, err := a.configurationStore().GetMoodsForPersonality(ctx, chatCtx.chat.UserID, chatCtx.chat.PersonalityID)
	if err != nil {
		return nil, a.configurationLookupError(err, "this personality no longer exists")
	}
	return moods, nil
}

// checkModeName rejects ambiguous names, including a rename after an approval delay.
func (a *Agent) checkModeName(ctx context.Context, chatCtx *chatContext, name string, excludeID uuid.UUID) error {
	moods, err := a.personalityModes(ctx, chatCtx)
	if err != nil {
		return err
	}
	for _, m := range moods {
		if m.ID != excludeID && strings.EqualFold(strings.TrimSpace(m.Name), strings.TrimSpace(name)) {
			return fmt.Errorf("this personality already has a mode named %q; change it with update_mode instead", m.Name)
		}
	}
	return nil
}

func modeNames(moods []*models.Mood) string {
	names := make([]string, 0, len(moods))
	for _, m := range moods {
		names = append(names, fmt.Sprintf("%q", m.Name))
	}
	if len(names) == 0 {
		return "this personality has no modes yet (create one with create_mode)"
	}
	return "this personality's modes are " + strings.Join(names, ", ")
}

// resolveMode finds only modes attached to this personality, or the active mode.
func (a *Agent) resolveMode(ctx context.Context, chatCtx *chatContext, ref string) (*models.Mood, error) {
	ref = strings.TrimSpace(ref)
	moods, err := a.personalityModes(ctx, chatCtx)
	if err != nil {
		return nil, err
	}
	if ref == "" || strings.EqualFold(ref, "current") {
		if chatCtx.activeMood == nil {
			return nil, fmt.Errorf("you are not in a mode right now, so name the mode to change; %s", modeNames(moods))
		}
		ref = chatCtx.activeMood.ID.String()
	}
	id, idErr := uuid.Parse(ref)
	var match uuid.UUID
	if idErr == nil {
		if chatCtx.activeMood != nil && chatCtx.activeMood.ID == id {
			match = id
		}
		for _, m := range moods {
			if m.ID == id {
				match = id
				break
			}
		}
	} else {
		for _, m := range moods {
			if strings.EqualFold(strings.TrimSpace(m.Name), ref) {
				if match != uuid.Nil && match != m.ID {
					return nil, fmt.Errorf("more than one mode is named %q; use its id", ref)
				}
				match = m.ID
			}
		}
	}
	if match == uuid.Nil {
		return nil, fmt.Errorf("no mode named or identified by %q in this personality; %s", ref, modeNames(moods))
	}
	mood, err := a.configurationStore().GetMood(ctx, chatCtx.chat.UserID, match)
	if err != nil {
		return nil, a.configurationLookupError(err, "mode not found; "+modeNames(moods))
	}
	return mood, nil
}

// resolveSkill finds a skill by id, or by slug or name among the skills this chat can use, then by
// slug among all the user's skills.
func (a *Agent) resolveSkill(ctx context.Context, chatCtx *chatContext, ref string) (*models.Ritual, error) {
	ref = strings.TrimSpace(ref)
	userID := chatCtx.chat.UserID
	if id, err := uuid.Parse(ref); err == nil {
		r, err := a.configurationStore().GetRitual(ctx, userID, id)
		if err != nil {
			return nil, a.configurationLookupError(err, fmt.Sprintf("no skill with id %s; list(kind=\"skills\") shows them", ref))
		}
		return r, nil
	}
	inScope, err := a.configurationStore().ListRitualsInChatScope(ctx, userID, chatCtx.chat.PersonalityID)
	if err != nil {
		// A failed read must not turn into "no skill": the agent would tell the person it's gone.
		return nil, a.configurationLookupError(err, fmt.Sprintf("no skill %q; use the slug from the skills list in your instructions or list(kind=\"skills\")", ref))
	}
	for _, r := range inScope {
		if strings.EqualFold(r.Slug, ref) || strings.EqualFold(strings.TrimSpace(r.Name), ref) {
			skill, err := a.configurationStore().GetRitual(ctx, userID, r.ID)
			if err != nil {
				return nil, a.configurationLookupError(err, fmt.Sprintf("no skill %q; use the slug from the skills list in your instructions or list(kind=\"skills\")", ref))
			}
			return skill, nil
		}
	}
	r, err := a.configurationStore().GetRitualBySlug(ctx, userID, strings.ToLower(ref))
	if err != nil {
		return nil, a.configurationLookupError(err, fmt.Sprintf("no skill %q; use the slug from the skills list in your instructions or list(kind=\"skills\")", ref))
	}
	return r, nil
}

func skillLabel(r *models.Ritual) string {
	if name := strings.TrimSpace(r.Name); name != "" && !strings.EqualFold(name, r.Slug) {
		return fmt.Sprintf("%s (%s)", name, r.Slug)
	}
	return r.Slug
}

func hasConnectors(r *models.Ritual) bool {
	return r.MCPServerIDs != nil && len(*r.MCPServerIDs) > 0
}

// modelAuto is the model value meaning "no model of its own": the mode keeps the thread's model.
const modelAuto = "auto"

// resolveModeModel turns a call's model into the value stored on the mode ("" for Auto) and the
// label the approval card shows.
func (a *Agent) resolveModeModel(ctx context.Context, chatCtx *chatContext, ref string) (stored, label string, err error) {
	if strings.EqualFold(strings.TrimSpace(ref), modelAuto) {
		return "", "Auto (the thread's model)", nil
	}
	m, err := a.resolveModelByReference(ctx, ref, modelResolverOptions{AllowDisplayName: true, AllowPrefixMatch: true, UserID: chatCtx.chat.UserID})
	if err == nil {
		err = a.configurationStore().CheckUserCanUseModel(ctx, chatCtx.chat.UserID, m.ID)
	}
	if err != nil {
		return "", "", fmt.Errorf("model %q isn't available to this account; use list(kind=\"models\") to pick one, or \"auto\"", ref)
	}
	return m.ID.String(), modelDisplayName(m), nil
}

// modeModelLabel describes a mode's stored model for the approval card.
func (a *Agent) modeModelLabel(ctx context.Context, chatCtx *chatContext, stored string) string {
	if strings.TrimSpace(stored) == "" {
		return "Auto (the thread's model)"
	}
	if m, err := a.resolveModelByReference(ctx, stored, modelResolverOptions{AllowDisplayName: true, UserID: chatCtx.chat.UserID}); err == nil {
		return modelDisplayName(m)
	}
	return stored
}

func modelDisplayName(m *models.Model) string {
	if d := strings.TrimSpace(m.DisplayName); d != "" {
		return d
	}
	return m.Name
}

// turnModeDefaults are the model and turn settings a new mode takes when the call names no model:
// the ones this turn runs on.
func (a *Agent) turnModeDefaults(ctx context.Context, chatCtx *chatContext) (stored, label string, values models.TurnSettingValues) {
	loop := models.AgentLoopStandard
	if chatCtx.turnSettings.Advanced() {
		loop = models.AgentLoopAdvanced
	}
	values.AgentLoop = &loop
	if effort := chatCtx.turnSettings.ReasoningEffort; effort != "" {
		values.ReasoningEffort = &effort
	}
	if chatCtx.resolvedModelID == uuid.Nil {
		// A model with no stored row (a fallback route) can't be saved: the mode keeps the
		// thread's model instead, and the card says so.
		return "", "Auto (the thread's model)", values
	}
	stored = chatCtx.resolvedModelID.String()
	return stored, a.modeModelLabel(ctx, chatCtx, stored), values
}

func loopLabel(v models.TurnSettingValues) string {
	if v.AgentLoop == nil {
		return "Default (not pinned)"
	}
	if *v.AgentLoop == models.AgentLoopAdvanced {
		return "Advanced"
	}
	return "Standard"
}

func checkModeFields(name, description, context string) error {
	switch {
	case utf8.RuneCountInString(name) > maxModeNameRunes:
		return fmt.Errorf("name is at most %d characters", maxModeNameRunes)
	case utf8.RuneCountInString(description) > maxModeDescriptionRunes:
		return fmt.Errorf("description is at most %d characters", maxModeDescriptionRunes)
	case len(context) > maxModeContextBytes:
		return fmt.Errorf("the mode's context is at most %d KB; condense it with context_edits", maxModeContextBytes>>10)
	}
	return nil
}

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
		// An explicitly selected model must not inherit another model's reasoning settings.
		values = models.TurnSettingValues{}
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
		effort = *values.ReasoningEffort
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
	name, description := mood.Name, mood.Description
	if args.Name != nil {
		name = *args.Name
	}
	if args.Description != nil {
		description = *args.Description
	}
	contextAfter := mood.PromptSnippet
	if c := changeAfter(plan.changes, "context"); c != nil {
		contextAfter = *c
	}
	if err := checkModeFields(name, description, contextAfter); err != nil {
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

// changeAfter is the planned value of a field, or nil when the plan doesn't change it.
func changeAfter(changes []models.AgentPromptChange, field string) *string {
	for _, c := range changes {
		if c.Field == field {
			v := c.After
			return &v
		}
	}
	return nil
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
		ids := slices.DeleteFunc(slices.Clone(fresh.RitualIDs), func(id uuid.UUID) bool { return slices.Contains(plan.remove, id) })
		for _, id := range plan.add {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if !slices.Equal(ids, fresh.RitualIDs) {
			patch.RitualIDs, fields = &ids, append(fields, "skills")
		}
	}
	if len(fields) == 0 {
		return marshalToolJSON(map[string]any{"status": "unchanged", "changed": false, "instruction": "The mode already had this, so nothing was saved."})
	}
	if patch.PromptSnippet != nil {
		patch.ExpectedPromptSnippet = &fresh.PromptSnippet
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
		"status":   "updated",
		"mode":     saved.Name,
		"fields":   fields,
		"approved": gated,
	}
	if gated {
		res["instruction"] = "Saved. The change applies from your next reply."
	} else {
		res["instruction"] = "Saved without asking, as it only adds. Mention what you added in a few words in your reply."
	}
	if approval.note != "" {
		res["note"] = approval.note
	}
	return marshalToolJSON(res)
}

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
				"approved":    true,
				"skill_id":    saved.ID.String(),
				"slug":        saved.Slug,
				"instruction": "Saved. It is listed among your skills from your next reply; load it with load_skill when a task calls for it.",
			}
			if mode != nil {
				if err := a.attachSkillToMode(ctx, chatCtx, mode.ID, saved.ID, approval); err != nil {
					res["instruction"] = fmt.Sprintf("The skill was saved, but attaching it to the mode %q failed (%v). Tell the user; they can attach it on the Modes page.", mode.Name, err)
				} else {
					res["mode"] = mode.Name
				}
			}
			if approval.note != "" {
				res["note"] = approval.note
			}
			return marshalToolJSON(res)
		},
	}, nil
}

// attachSkillToMode adds a skill to a mode's skills, as read now.
func (a *Agent) attachSkillToMode(ctx context.Context, chatCtx *chatContext, modeID, skillID uuid.UUID, approval approvalRecord) error {
	mood, err := a.resolveMode(ctx, chatCtx, modeID.String())
	if err != nil {
		return err
	}
	if slices.Contains(mood.RitualIDs, skillID) {
		return nil
	}
	ids := append(slices.Clone(mood.RitualIDs), skillID)
	if _, err := a.configurationStore().UpdateAgentMood(ctx, chatCtx.chat.UserID, modeID, models.AgentModePatch{RitualIDs: &ids}, false); err != nil {
		return a.configurationSaveError(err)
	}
	a.auditConfiguration(ctx, chatCtx, modeID, approval, tools.CreateSkillToolSpec.Name, models.AgentConfigurationMode, []string{"skills"})
	return nil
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
		"status":   "updated",
		"skill":    saved.Slug,
		"fields":   fields,
		"approved": gated,
	}
	if gated {
		res["instruction"] = "Saved. Load the skill again (load_skill) if you need its new instructions in this thread."
	} else {
		res["instruction"] = "Saved without asking, as it only adds. Mention what you added in a few words in your reply."
	}
	if approval.note != "" {
		res["note"] = approval.note
	}
	return marshalToolJSON(res)
}

// ── Nudges ──────────────────────────────────────────────────────────────────────────────────────

// configurationDeveloperNote tells the model, on a turn that offers the authoring tools, when to
// reach for them. Without it agents never think to: modes and skills read as the user's settings,
// not something the agent maintains. The active mode's own block carries the "keep this mode
// current" note (modeUpkeepNote); this one covers proposing new skills and modes.
func configurationDeveloperNote(policy turnToolPolicy, chatCtx *chatContext) string {
	skillsOffered := policy.offersTool(tools.CreateSkillToolSpec.Name)
	modesOffered := policy.offersTool(tools.CreateModeToolSpec.Name) && chatCtx != nil && chatCtx.chat != nil &&
		(chatCtx.chat.IsAutoMood || chatCtx.activeMood != nil)
	if !skillsOffered && !modesOffered {
		return ""
	}
	var b strings.Builder
	b.WriteString("Skills and modes: you help maintain how you work with this user. ")
	if skillsOffered {
		b.WriteString("A skill is a saved how-to for one recurring task. When the user explains or corrects how they want a repeatable task done, or you work out a procedure together that you'll need again, offer to save it with create_skill once the task is done. When a skill you loaded turns out to be missing something, add it with update_skill (content_append). ")
	}
	if modesOffered {
		b.WriteString("A mode is a way of working for one kind of conversation, with its own standing context, skills and model. When this conversation settles into a recurring kind of work that none of this personality's modes covers, propose one with create_mode. ")
	}
	b.WriteString("Creating one, or changing what one holds, shows the user an approval card, so propose it with the tool rather than asking first; adding to one needs no approval. Don't propose for one-off tasks, and don't repeat a proposal the user declined. Load these tools with load_tools when you need them.")
	return b.String()
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// create_personality and update_personality: approval-required tools (tool_approval.go). Each
// prepare checks the call with the REST handlers' rules (models.NormalizeAndValidatePersonality)
// and describes the change for the approval card; execute saves it once approved, through the
// same datastore calls the REST API uses (a prompt edit lands in the prompt history, where the
// person can revert it), and writes an audit log entry.

// personalityToolStore is the slice of the datastore the personality tools need (a test hook can
// replace it).
type personalityToolStore interface {
	GetPersonality(ctx context.Context, userID, id uuid.UUID) (*models.Personality, error)
	ListPersonalities(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.PersonalityFilters) (*models.PaginatedResponse, error)
	CreatePersonality(ctx context.Context, userID uuid.UUID, p models.Personality) (*models.Personality, error)
	UpdatePersonalityWithPromptHistory(ctx context.Context, userID uuid.UUID, p models.Personality) (*models.Personality, error)
	ListPersonalityExpressions(ctx context.Context, userID, personalityID uuid.UUID) ([]models.PersonalityExpression, error)
	UpsertPersonalityExpression(ctx context.Context, userID, personalityID uuid.UUID, key string, req models.UpdatePersonalityExpressionRequest) (*models.PersonalityExpression, error)
	SetDefaultPersonality(ctx context.Context, userID, personalityID uuid.UUID) error
	AuditAgentPersonalityChange(ctx context.Context, change models.AgentPersonalityChange)
}

func (a *Agent) personalityStore() personalityToolStore {
	if a.testHooks.PersonalityStore != nil {
		return a.testHooks.PersonalityStore
	}
	if a.ds == nil {
		return nil
	}
	return a.ds
}

var errPersonalityToolsSandboxed = errors.New("personalities can't be created or changed from a sandboxed conversation")

// personalityToolPreconditions are what both tools need before anything else.
func (a *Agent) personalityToolPreconditions(chatCtx *chatContext) (personalityToolStore, error) {
	if chatCtx == nil || chatCtx.chat == nil {
		return nil, fmt.Errorf("this tool needs an active conversation")
	}
	if chatCtx.chat.IsSandboxed() {
		return nil, errPersonalityToolsSandboxed
	}
	store := a.personalityStore()
	if store == nil {
		return nil, fmt.Errorf("personalities are not available")
	}
	return store, nil
}

// Field names and labels the approval card shows.
const (
	fieldName         = "name"
	fieldSystemPrompt = "system_prompt"
	fieldAccentColor  = "accent_color"
	fieldExpressions  = "expressions_enabled"
	// An expression label is "expression_label:<key>".
	fieldExpressionLabelPrefix = "expression_label:"
)

func (a *Agent) prepareCreatePersonality(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	store, err := a.personalityToolPreconditions(chatCtx)
	if err != nil {
		return nil, err
	}
	args, err := agenttools.ParseCreatePersonalityArgs(input)
	if err != nil {
		return nil, err
	}
	// What the personality editor's create sends, less what this tool leaves out (portrait,
	// framing, accent colour, turn settings): the schema defaults for the rest.
	p := models.Personality{
		Name:               args.Name,
		SystemPrompt:       args.SystemPrompt,
		ExpressionsEnabled: true,
		ImageStyle:         "auto",
	}
	message := "Nothing is created unless you approve. You can edit or delete it later on its page."
	var generated *GeneratePersonalityResult
	if args.Generate() {
		// The wizard's generator writes the prompt now, before the person is asked, so the card
		// shows exactly what will be saved.
		generated, err = a.generatePersonalityForTool(ctx, args.Answers)
		if err != nil {
			return nil, err
		}
		p.SystemPrompt = strings.TrimSpace(generated.SystemPrompt)
		if p.Name == "" {
			p.Name = firstName(generated.Names)
		}
		message = "WhatIff's personality generator wrote this prompt from what you shared in this conversation. " + message
		if others := otherNames(generated.Names, p.Name); len(others) > 0 {
			message += " Other name ideas: " + strings.Join(others, ", ") + " (deny with a note to pick one)."
		}
	}
	if err := models.NormalizeAndValidatePersonality(&p); err != nil {
		return nil, err
	}
	changes := []models.AgentPromptChange{
		{Field: fieldName, Label: "Name", After: p.Name},
		{Field: fieldSystemPrompt, Label: "Prompt", After: p.SystemPrompt, Long: true},
	}
	userID, chatID := chatCtx.userID, chatCtx.chat.ID
	return &pendingApproval{
		title:   fmt.Sprintf("Create a new personality, “%s”", p.Name),
		message: message,
		changes: changes,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			first := a.hasNoPersonalities(ctx, store, userID)
			created, err := store.CreatePersonality(ctx, userID, p)
			if err != nil {
				return "", fmt.Errorf("could not create the personality: %w", err)
			}
			if first {
				if err := store.SetDefaultPersonality(ctx, userID, created.ID); err != nil {
					a.logger.Warn("failed to make the agent-created personality the default",
						zap.String("personality_id", created.ID.String()), zap.Error(err))
				}
			}
			store.AuditAgentPersonalityChange(ctx, models.AgentPersonalityChange{
				UserID:          userID,
				PersonalityID:   created.ID,
				PersonalityName: created.Name,
				Action:          models.AgentPersonalityActionCreate,
				Fields:          changeFields(changes),
				ChatID:          chatID,
				PromptID:        approval.promptID,
				Tool:            agenttools.CreatePersonalityToolSpec.Name,
			})
			res := map[string]any{
				"status":         "created",
				"approved":       true,
				"personality_id": created.ID.String(),
				"name":           created.Name,
				"instruction":    "Tell the user it was created. They can start a thread with it from the personality picker; it has no portrait yet.",
			}
			if generated != nil {
				res["generated"] = true
				if about := strings.TrimSpace(generated.AboutMe); about != "" {
					res["about"] = about
				}
			}
			if approval.note != "" {
				res["note"] = approval.note
			}
			return marshalToolJSON(res)
		},
	}, nil
}

// generatePersonalityForTool runs the personality generator (the guide's) on the agent's answers,
// bounded like the guide's generation job. Its errors are written for the model: what failed and
// what to do instead.
func (a *Agent) generatePersonalityForTool(ctx context.Context, answers []agenttools.PersonalityAnswer) (*GeneratePersonalityResult, error) {
	genCtx, cancel := context.WithTimeout(ctx, personalityGenerationJobTimeout)
	defer cancel()
	result, err := a.GeneratePersonalityFromAnswers(genCtx, answers)
	switch {
	case errors.Is(err, errPersonalityGenerationUnavailable):
		return nil, fmt.Errorf("the personality generator isn't available on this server; write the system_prompt yourself and call create_personality again with it and a name")
	case err != nil && ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		a.logger.Warn("create_personality: generation failed", zap.Error(err))
		return nil, fmt.Errorf("the personality generator failed (%v); try again once, or write the system_prompt yourself", err)
	case strings.TrimSpace(result.SystemPrompt) == "":
		return nil, fmt.Errorf("the personality generator returned no prompt; try again once, or write the system_prompt yourself")
	}
	return result, nil
}

// firstName is the generator's first usable name idea ("" when it gave none).
func firstName(names []string) string {
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	return ""
}

// otherNames are the generator's name ideas other than chosen, at most five.
func otherNames(names []string, chosen string) []string {
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || strings.EqualFold(n, chosen) || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
		if len(out) == 5 {
			break
		}
	}
	return out
}

// hasNoPersonalities mirrors the create handler: the first personality becomes the default. A
// listing error reads as "not first".
func (a *Agent) hasNoPersonalities(ctx context.Context, store personalityToolStore, userID uuid.UUID) bool {
	page, err := store.ListPersonalities(ctx, userID, 1, 1, models.PersonalityFilters{})
	if err != nil || page == nil {
		return false
	}
	return page.TotalCount == 0
}

// personalityUpdatePlan is a prepared update_personality: the fields it sets, as they were when
// the person was asked.
type personalityUpdatePlan struct {
	personalityID uuid.UUID
	// before is the personality as read at prepare time.
	before *models.Personality
	args   agenttools.UpdatePersonalityArgs
	// labelsBefore are the current labels of the expressions being relabelled.
	labelsBefore map[string]string
	changes      []models.AgentPromptChange
}

func (a *Agent) prepareUpdatePersonality(ctx context.Context, chatCtx *chatContext, input []byte) (*pendingApproval, error) {
	store, err := a.personalityToolPreconditions(chatCtx)
	if err != nil {
		return nil, err
	}
	personalityID := chatCtx.chat.PersonalityID
	if personalityID == uuid.Nil {
		return nil, fmt.Errorf("this conversation has no personality, so there is none to update")
	}
	args, err := agenttools.ParseUpdatePersonalityArgs(input)
	if err != nil {
		return nil, err
	}
	userID := chatCtx.userID
	current, err := store.GetPersonality(ctx, userID, personalityID)
	if err != nil {
		if errors.Is(err, datastore.ErrPersonalityNotFound) {
			return nil, fmt.Errorf("the personality of this conversation no longer exists")
		}
		return nil, fmt.Errorf("could not read your personality: %w", err)
	}
	if args.ChangesPrompt() {
		// Resolve edits into the whole new prompt now, against the text the person will see as
		// "before"; execute saves exactly that (or nothing, if the prompt moved on meanwhile).
		next, err := resolvePersonalityPrompt(current.SystemPrompt, a.baseSystemPromptForChat(ctx, chatCtx.chat), args)
		if err != nil {
			return nil, err
		}
		args.SystemPrompt, args.PromptEdits, args.PromptAppend = &next, nil, nil
	}
	plan := &personalityUpdatePlan{personalityID: personalityID, before: current, args: args}

	next := applyPersonalityUpdate(*current, args)
	if err := models.NormalizeAndValidatePersonality(&next); err != nil {
		return nil, err
	}
	if next.Name != current.Name {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: fieldName, Label: "Name", Before: ptr(current.Name), After: next.Name})
	}
	if next.SystemPrompt != current.SystemPrompt {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: fieldSystemPrompt, Label: "Prompt", Before: ptr(current.SystemPrompt), After: next.SystemPrompt, Long: true})
	}
	if deref(next.AccentColor) != deref(current.AccentColor) {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: fieldAccentColor, Label: "Accent colour", Before: ptr(deref(current.AccentColor)), After: deref(next.AccentColor)})
	}
	if next.ExpressionsEnabled != current.ExpressionsEnabled {
		plan.changes = append(plan.changes, models.AgentPromptChange{Field: fieldExpressions, Label: "Expressions", Before: ptr(onOff(current.ExpressionsEnabled)), After: onOff(next.ExpressionsEnabled)})
	}
	if len(args.ExpressionLabels) > 0 {
		labels, err := a.expressionLabelChanges(ctx, store, userID, personalityID, args.ExpressionLabels)
		if err != nil {
			return nil, err
		}
		plan.labelsBefore = labels.before
		plan.changes = append(plan.changes, labels.changes...)
	}
	if len(plan.changes) == 0 {
		return nil, fmt.Errorf("nothing would change: the values you sent are the current ones")
	}
	return &pendingApproval{
		title:   fmt.Sprintf("Change the personality “%s”", current.Name),
		message: "The personality you are talking to wants to change itself. Nothing changes unless you approve; a prompt change can be undone later in Memory Manager > Compaction log > Personality prompt changes (Restore previous).",
		changes: plan.changes,
		execute: func(ctx context.Context, approval approvalRecord) (string, error) {
			return a.executeUpdatePersonality(ctx, store, chatCtx, plan, approval)
		},
	}, nil
}

// resolvePersonalityPrompt works out the personality prompt a call leaves: its replacement, or the
// current prompt with its edits applied. It refuses text copied from the app's base instructions
// (base), which every personality gets anyway: a model that sees its whole system prompt can't
// tell where the base ends and its own prompt starts, and tends to paste the lot.
func resolvePersonalityPrompt(current, base string, args agenttools.UpdatePersonalityArgs) (string, error) {
	next := current
	if args.SystemPrompt != nil {
		next = *args.SystemPrompt
	} else {
		var err error
		next, err = agenttools.ApplyPromptEdits(current, args.PromptEdits, args.PromptAppend)
		if errors.Is(err, agenttools.ErrPromptEditNoMatch) {
			return "", promptEditMissError(err, current, base, args.PromptEdits)
		}
		if err != nil {
			return "", err
		}
	}
	if copied := copiedBaseInstructionLines(base, current, next); len(copied) >= minCopiedBaseLines {
		return "", fmt.Errorf("your new prompt copies the app's base instructions (for example %q). Those come with every personality automatically and are not part of your personality prompt: leave them out and send only what is specific to you", copied[0])
	}
	return next, nil
}

// promptEditMissError explains a find that matched nothing. A passage from the base instructions
// gets its own answer; otherwise the model is shown its personality prompt to copy from.
func promptEditMissError(err error, current, base string, edits []agenttools.PromptEdit) error {
	for _, e := range edits {
		if !strings.Contains(current, e.Find) && strings.Contains(base, e.Find) {
			return fmt.Errorf("%w. That passage is in the app's base instructions, which come with every personality: they are not part of your personality prompt and you can't change them", err)
		}
	}
	return fmt.Errorf("%w. Copy the passage exactly from your current personality prompt, which is:\n<<<\n%s\n>>>", err, abbreviateRunes(current, maxPromptInError))
}

// maxPromptInError bounds the personality prompt quoted back in a missed edit's error.
const maxPromptInError = 12000

// Base-instruction copy check: a base line counts once normalised (bullets and bold stripped) and
// at least minBaseLineRunes long, and a prompt is refused when minCopiedBaseLines of them appear
// in it that were not there before. One shared sentence can be chance; two lines are a paste.
const (
	minBaseLineRunes   = 24
	minCopiedBaseLines = 2
)

// copiedBaseInstructionLines lists the base prompt's lines that next contains and current did not.
func copiedBaseInstructionLines(base, current, next string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range strings.Split(base, "\n") {
		line := strings.TrimSpace(strings.Trim(strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "-*#>")), "*"))
		if utf8.RuneCountInString(line) < minBaseLineRunes || seen[line] {
			continue
		}
		seen[line] = true
		if strings.Contains(next, line) && !strings.Contains(current, line) {
			out = append(out, line)
		}
	}
	return out
}

func abbreviateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "\n…(cut)"
}

// applyPersonalityUpdate returns p with the call's fields set. Everything else is kept, as the
// datastore update replaces the whole personality.
func applyPersonalityUpdate(p models.Personality, args agenttools.UpdatePersonalityArgs) models.Personality {
	if args.Name != nil {
		p.Name = *args.Name
	}
	if args.SystemPrompt != nil {
		p.SystemPrompt = *args.SystemPrompt
	}
	if args.AccentColor != nil {
		c := *args.AccentColor
		p.AccentColor = &c
	}
	if args.ExpressionsEnabled != nil {
		p.ExpressionsEnabled = *args.ExpressionsEnabled
	}
	return p
}

type expressionLabelPlan struct {
	before  map[string]string
	changes []models.AgentPromptChange
}

// expressionLabelChanges checks relabels against the personality's expressions: each key must be
// one it has, and each label pass the API's rule. Unchanged labels are dropped.
func (a *Agent) expressionLabelChanges(ctx context.Context, store personalityToolStore, userID, personalityID uuid.UUID, relabels []agenttools.ExpressionLabelChange) (expressionLabelPlan, error) {
	existing, err := store.ListPersonalityExpressions(ctx, userID, personalityID)
	if err != nil {
		return expressionLabelPlan{}, fmt.Errorf("could not read your expressions: %w", err)
	}
	current := map[string]string{}
	for _, e := range existing {
		current[e.ExpressionKey] = deref(e.Label)
	}
	out := expressionLabelPlan{before: map[string]string{}}
	for _, r := range relabels {
		before, ok := current[r.Key]
		if !ok {
			if len(current) == 0 {
				return expressionLabelPlan{}, fmt.Errorf("you have no expression %q: you have no expressions yet (the user can generate them on your personality page)", r.Key)
			}
			return expressionLabelPlan{}, fmt.Errorf("you have no expression %q; your expressions are: %s", r.Key, strings.Join(sortedKeys(current), ", "))
		}
		if err := models.ValidatePersonalityExpressionLabel(r.Label); err != nil {
			return expressionLabelPlan{}, fmt.Errorf("expression %q: %w", r.Key, err)
		}
		if before == r.Label {
			continue
		}
		out.before[r.Key] = before
		out.changes = append(out.changes, models.AgentPromptChange{
			Field:  fieldExpressionLabelPrefix + r.Key,
			Label:  fmt.Sprintf("Label of the “%s” expression", r.Key),
			Before: ptr(before),
			After:  r.Label,
		})
	}
	return out, nil
}

// executeUpdatePersonality saves an approved update. The personality is read again first: if a
// field being changed is no longer what the person saw, nothing is saved, since they approved
// that change and not one over different text.
func (a *Agent) executeUpdatePersonality(ctx context.Context, store personalityToolStore, chatCtx *chatContext, plan *personalityUpdatePlan, approval approvalRecord) (string, error) {
	userID := chatCtx.userID
	fresh, err := store.GetPersonality(ctx, userID, plan.personalityID)
	if err != nil {
		return "", fmt.Errorf("could not read your personality again before saving: %w", err)
	}
	if stale := stalePersonalityFields(plan, fresh); len(stale) > 0 {
		return marshalToolJSON(map[string]any{
			"status":      "conflict",
			"changed":     false,
			"fields":      stale,
			"instruction": "Your personality was changed elsewhere while the user was deciding, so nothing was saved. Tell the user; propose the change again only if they still want it.",
		})
	}
	if len(plan.labelsBefore) > 0 {
		existing, err := store.ListPersonalityExpressions(ctx, userID, plan.personalityID)
		if err != nil {
			return "", fmt.Errorf("could not read your expressions again before saving: %w", err)
		}
		if stale := staleExpressionLabels(plan.labelsBefore, existing); len(stale) > 0 {
			return marshalToolJSON(map[string]any{
				"status":      "conflict",
				"changed":     false,
				"fields":      stale,
				"instruction": "An expression was relabelled or deleted elsewhere while the user was deciding, so nothing was saved. Tell the user; propose the change again only if they still want it.",
			})
		}
	}

	fields := changeFields(plan.changes)
	personaFields := slices.DeleteFunc(slices.Clone(fields), func(f string) bool { return strings.HasPrefix(f, fieldExpressionLabelPrefix) })
	name := fresh.Name
	// audit records the fields actually saved: all of them, or the ones saved before a label
	// write failed part-way (the label writes are not one transaction with the personality's).
	audit := func(saved []string) {
		if len(saved) == 0 {
			return
		}
		store.AuditAgentPersonalityChange(ctx, models.AgentPersonalityChange{
			UserID:          userID,
			PersonalityID:   plan.personalityID,
			PersonalityName: name,
			Action:          models.AgentPersonalityActionUpdate,
			Fields:          saved,
			ChatID:          chatCtx.chat.ID,
			PromptID:        approval.promptID,
			Tool:            agenttools.UpdatePersonalityToolSpec.Name,
		})
	}
	var saved []string
	if len(personaFields) > 0 {
		next := applyPersonalityUpdate(*fresh, plan.args)
		if err := models.NormalizeAndValidatePersonality(&next); err != nil {
			return "", err
		}
		updated, err := store.UpdatePersonalityWithPromptHistory(ctx, userID, next)
		if err != nil {
			return "", fmt.Errorf("could not save your personality: %w", err)
		}
		name = updated.Name
		saved = append(saved, personaFields...)
	}
	for _, r := range plan.args.ExpressionLabels {
		if _, ok := plan.labelsBefore[r.Key]; !ok {
			continue // unchanged
		}
		label := r.Label
		req := models.UpdatePersonalityExpressionRequest{LabelSet: true}
		if label != "" {
			req.Label = &label
		}
		if _, err := store.UpsertPersonalityExpression(ctx, userID, plan.personalityID, r.Key, req); err != nil {
			audit(saved)
			if len(saved) == 0 {
				return "", fmt.Errorf("could not save the label of %q, so nothing was changed: %w", r.Key, err)
			}
			return "", fmt.Errorf("saved %s, but not the label of %q or any label after it: %w", strings.Join(saved, ", "), r.Key, err)
		}
		saved = append(saved, fieldExpressionLabelPrefix+r.Key)
	}
	audit(saved)
	res := map[string]any{
		"status":      "updated",
		"approved":    true,
		"fields":      fields,
		"instruction": "Saved. Your new prompt and name apply from your next reply; this reply still runs on the old ones.",
	}
	if approval.note != "" {
		res["note"] = approval.note
	}
	return marshalToolJSON(res)
}

// staleExpressionLabels lists the relabelled expressions whose label is no longer the one the person
// was shown, or that are gone: saving a label creates the expression when there is none.
func staleExpressionLabels(before map[string]string, existing []models.PersonalityExpression) []string {
	current := make(map[string]string, len(existing))
	for _, e := range existing {
		current[e.ExpressionKey] = deref(e.Label)
	}
	var stale []string
	for _, key := range sortedKeys(before) {
		if label, ok := current[key]; !ok || label != before[key] {
			stale = append(stale, fieldExpressionLabelPrefix+key)
		}
	}
	return stale
}

// stalePersonalityFields lists the fields being changed whose stored value is no longer the one
// the person was shown.
func stalePersonalityFields(plan *personalityUpdatePlan, fresh *models.Personality) []string {
	var stale []string
	before := plan.before
	for _, c := range plan.changes {
		switch c.Field {
		case fieldName:
			if fresh.Name != before.Name {
				stale = append(stale, c.Field)
			}
		case fieldSystemPrompt:
			if fresh.SystemPrompt != before.SystemPrompt {
				stale = append(stale, c.Field)
			}
		case fieldAccentColor:
			if deref(fresh.AccentColor) != deref(before.AccentColor) {
				stale = append(stale, c.Field)
			}
		case fieldExpressions:
			if fresh.ExpressionsEnabled != before.ExpressionsEnabled {
				stale = append(stale, c.Field)
			}
		}
	}
	return stale
}

func changeFields(changes []models.AgentPromptChange) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Field)
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func ptr(s string) *string { return &s }

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

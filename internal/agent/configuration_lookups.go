package agent

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
)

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
			// The scoped query returns full ritual rows with personality and connector edges.
			// Execution still re-reads mutable records; the datastore checks attachments again.
			return r, nil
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

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"go.uber.org/zap"
)

// Mode-specific byte ceilings bound tool input. Skill ceilings are derived from the
// canonical skills.Normalize limits (rune limits permit up to UTFMax bytes per rune).
const (
	maxConfigurationArgsBytes = 128 * 1024
	maxModeNameBytes          = 256
	maxModeDescriptionBytes   = 4096
	maxModePromptBytes        = 64 * 1024
	maxModeSkillIDs           = 100
	maxConfigurationIDBytes   = 64
)

type configurationArgs map[string]json.RawMessage

// Decode exact allowed keys (including case) rather than accepting the permissive
// case-insensitive aliases of encoding/json structs. No duplicate or null fields.
func parseConfigurationArgs(input []byte, spec tools.FunctionToolSpec) (configurationArgs, error) {
	if len(input) > maxConfigurationArgsBytes {
		return nil, errors.New("configuration arguments too large")
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	start, err := dec.Token()
	if err != nil {
		return nil, errors.New("malformed configuration JSON")
	}
	if start != json.Delim('{') {
		return nil, errors.New("expected a configuration object")
	}
	args := configurationArgs{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, errors.New("malformed configuration JSON")
		}
		name, ok := key.(string)
		if !ok {
			return nil, errors.New("invalid configuration field")
		}
		if _, ok := spec.Properties[name]; !ok {
			return nil, errors.New("unsupported configuration field")
		}
		if _, ok := args[name]; ok {
			return nil, errors.New("duplicate configuration field")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errors.New("malformed configuration JSON value")
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, errors.New("null configuration values are not allowed")
		}
		args[name] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.New("malformed configuration JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected trailing configuration arguments")
	}
	for _, key := range spec.Required {
		if _, ok := args[key]; !ok {
			return nil, fmt.Errorf("%s is required", key)
		}
	}
	return args, nil
}

func (args configurationArgs) stringField(key string, limit int, requireNonEmpty bool) (*string, error) {
	raw, ok := args[key]
	if !ok {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("%s must be a string", key)
	}
	value = strings.TrimSpace(value)
	if requireNonEmpty && value == "" {
		return nil, fmt.Errorf("%s must not be empty", key)
	}
	if len(value) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", key, limit)
	}
	return &value, nil
}

func (args configurationArgs) id(key string) (uuid.UUID, error) {
	value, err := args.stringField(key, maxConfigurationIDBytes, true)
	if err != nil || value == nil {
		return uuid.Nil, fmt.Errorf("valid %s is required", key)
	}
	id, err := uuid.Parse(*value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("valid %s is required", key)
	}
	return id, nil
}

func (args configurationArgs) fields() []string {
	out := make([]string, 0, len(args))
	for k := range args {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func configurationStringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Omission preserves a field; parseConfigurationArgs has already rejected null.
// Empty name is invalid, but empty description/prompt or skill list deliberately clears it.
func parseAgentModePatch(args configurationArgs) (patch models.AgentModePatch, err error) {
	if patch.Name, err = args.stringField("name", maxModeNameBytes, true); err != nil {
		return
	}
	if patch.Description, err = args.stringField("description", maxModeDescriptionBytes, false); err != nil {
		return
	}
	if patch.PromptSnippet, err = args.stringField("prompt_snippet", maxModePromptBytes, false); err != nil {
		return
	}
	if raw, ok := args["skill_ids"]; ok {
		var ids []uuid.UUID
		if err = json.Unmarshal(raw, &ids); err != nil || len(ids) > maxModeSkillIDs {
			return patch, fmt.Errorf("skill_ids must be an array of at most %d UUIDs", maxModeSkillIDs)
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range ids {
			if id == uuid.Nil || seen[id] {
				return patch, errors.New("invalid or duplicate skill ID")
			}
			seen[id] = true
		}
		patch.RitualIDs = &ids
	}
	return
}

// Null is disallowed by parseConfigurationArgs. Required skill text cannot be empty;
// an explicit empty license or compatibility clears only that optional field.
func parseAgentSkillPatch(args configurationArgs) (patch models.AgentSkillPatch, err error) {
	if patch.Name, err = args.stringField("name", skills.MaxNameLen*utf8.UTFMax, true); err != nil {
		return
	}
	if patch.Description, err = args.stringField("description", skills.MaxDescriptionLen*utf8.UTFMax, true); err != nil {
		return
	}
	if patch.Content, err = args.stringField("content", skills.MaxBodyBytes, true); err != nil {
		return
	}
	if patch.License, err = args.stringField("license", skills.MaxLicenseLen*utf8.UTFMax, false); err != nil {
		return
	}
	patch.Compatibility, err = args.stringField("compatibility", skills.MaxCompatibilityLen*utf8.UTFMax, false)
	return
}

func modeTurnDefaults(c *chatContext) (string, models.TurnSettingValues, error) {
	if c == nil || c.resolvedModelID == uuid.Nil {
		return "", models.TurnSettingValues{}, errors.New("current model has no saved identity; select a model before creating a mode")
	}
	loop := models.AgentLoopStandard
	if c.turnSettings.Advanced() {
		loop = models.AgentLoopAdvanced
	}
	values := models.TurnSettingValues{AgentLoop: &loop}
	if effort := c.turnSettings.ReasoningEffort; effort != "" {
		values.ReasoningEffort = &effort
	}
	return c.resolvedModelID.String(), values, nil
}

// authorConfiguration performs direct writes only on attended, non-sandboxed turns.
// Tool descriptions require a user request; no extra approval prompt is used. The
// field allowlists and datastore patches protect settings and never activate a mode.
func (a *Agent) authorConfiguration(ctx context.Context, c *chatContext, tool string, input []byte) (string, error) {
	if c == nil || c.chat == nil || c.chat.IsSandboxed() || !c.attended() || a.ds == nil {
		return "", errors.New("configuration can only be saved in an attended, non-sandboxed chat")
	}
	var spec tools.FunctionToolSpec
	switch tool {
	case tools.CreateModeToolSpec.Name:
		spec = tools.CreateModeToolSpec
	case tools.UpdateModeToolSpec.Name:
		spec = tools.UpdateModeToolSpec
	case tools.CreateSkillToolSpec.Name:
		spec = tools.CreateSkillToolSpec
	case tools.UpdateSkillToolSpec.Name:
		spec = tools.UpdateSkillToolSpec
	default:
		return "", errors.New("unknown configuration action")
	}
	args, err := parseConfigurationArgs(input, spec)
	if err != nil {
		return "", err
	}
	owner := c.chat.UserID
	var id uuid.UUID
	var result map[string]any
	kind := models.AgentConfigurationMode
	if tool == tools.CreateModeToolSpec.Name || tool == tools.UpdateModeToolSpec.Name {
		patch, err := parseAgentModePatch(args)
		if err != nil {
			return "", err
		}
		var saved *models.Mood
		if tool == tools.CreateModeToolSpec.Name {
			model, values, err := modeTurnDefaults(c)
			if err != nil {
				return "", err
			}
			if err := a.ds.CheckUserCanUseModel(ctx, owner, c.resolvedModelID); err != nil {
				return "", a.configurationLookupError(tool, err, "the current model is not available for a saved mode")
			}
			req := models.CreateMoodRequest{Name: configurationStringValue(patch.Name), Description: configurationStringValue(patch.Description), PromptSnippet: configurationStringValue(patch.PromptSnippet), TurnSettingValues: values}
			if patch.RitualIDs != nil {
				req.RitualIDs = *patch.RitualIDs
			}
			saved, err = a.ds.CreateAgentMood(ctx, owner, c.chat.PersonalityID, model, req)
			if err != nil {
				return "", a.configurationSaveError(tool, err)
			}
		} else {
			// Parsing already requires the target ID, so one key alone is not an edit.
			if len(args) == 1 {
				return "", errors.New("provide at least one field to edit")
			}
			id, err := args.id("mode_id")
			if err != nil {
				return "", err
			}
			saved, err = a.ds.UpdateAgentMood(ctx, owner, id, patch)
			if err != nil {
				return "", a.configurationSaveError(tool, err)
			}
		}
		id = saved.ID
		result = map[string]any{"mode_id": id, "name": saved.Name, "recommended_model": saved.RecommendedModel, "agent_loop": saved.AgentLoop, "reasoning_effort": saved.ReasoningEffort, "skill_ids": saved.RitualIDs, "activation_changed": false}
	} else {
		kind = models.AgentConfigurationSkill
		patch, err := parseAgentSkillPatch(args)
		if err != nil {
			return "", err
		}
		var saved *models.Ritual
		if tool == tools.CreateSkillToolSpec.Name {
			global := false
			if raw, ok := args["global"]; ok {
				if err := json.Unmarshal(raw, &global); err != nil {
					return "", errors.New("global must be a boolean")
				}
			}
			personalityID := c.chat.PersonalityID
			if global {
				personalityID = uuid.Nil
			} else if personalityID != uuid.Nil {
				if _, err := a.ds.GetPersonality(ctx, owner, personalityID); err != nil {
					return "", a.configurationLookupError(tool, err, "current personality is not available")
				}
			}
			req := models.Ritual{Name: configurationStringValue(patch.Name), Description: configurationStringValue(patch.Description), Content: configurationStringValue(patch.Content), License: patch.License, Compatibility: patch.Compatibility, PersonalityID: personalityID}
			if err := skills.Normalize(&req, true); err != nil {
				return "", err
			}
			saved, err = a.ds.CreateRitual(ctx, owner, req)
			if err != nil {
				return "", a.configurationSaveError(tool, err)
			}
		} else {
			// Parsing already requires the target ID, so one key alone is not an edit.
			if len(args) == 1 {
				return "", errors.New("provide at least one field to edit")
			}
			id, err := args.id("skill_id")
			if err != nil {
				return "", err
			}
			saved, err = a.ds.UpdateAgentSkill(ctx, owner, id, patch)
			if err != nil {
				return "", a.configurationSaveError(tool, err)
			}
		}
		id = saved.ID
		result = map[string]any{"skill_id": id, "name": saved.Name, "slug": saved.Slug, "personality_id": saved.PersonalityID}
	}
	// The save is committed; audit is best-effort and reports failures internally.
	a.ds.AuditAgentConfiguration(ctx, owner, c.chat.ID, id, c.turnID, tool, kind, args.fields())
	result["success"] = true
	out, err := json.Marshal(result)
	return string(out), err
}

// configurationLookupError preserves cancellation and logs only the operation and error type.
// Driver errors may contain configuration text or other sensitive values.
func (a *Agent) configurationLookupError(tool string, err error, message string) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if a.logger != nil {
		cause := errors.Unwrap(err)
		if cause == nil {
			cause = err
		}
		a.logger.Warn("configuration operation failed",
			zap.String("tool", tool),
			zap.String("error_type", fmt.Sprintf("%T", err)),
			zap.String("cause_type", fmt.Sprintf("%T", cause)))
	}
	return errors.New(message)
}

// Cancellation and deadline errors must remain recognizable to the turn loop.
func (a *Agent) configurationSaveError(tool string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, datastore.ErrMoodNotFound):
		return errors.New("mode not found or not accessible")
	case errors.Is(err, datastore.ErrRitualNotFound):
		return errors.New("skill not found or not accessible")
	case errors.Is(err, datastore.ErrPersonalityNotFound):
		return errors.New("personality not found or not accessible")
	case errors.Is(err, datastore.ErrRitualSlugTaken):
		return errors.New("another skill already uses that slug")
	case errors.Is(err, datastore.ErrAgentModeSkillNeedsManualAttachment):
		return errors.New("this skill has MCP connectors; attach it manually in mode settings")
	case errors.Is(err, datastore.ErrInvalidRequestBody):
		return errors.New("invalid configuration request")
	case errors.Is(err, skills.ErrInvalid):
		return errors.New("skill instructions or metadata failed validation")
	default:
		return a.configurationLookupError(tool, err, "could not save configuration")
	}
}

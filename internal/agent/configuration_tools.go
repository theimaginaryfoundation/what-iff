package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
)

// Mode-specific byte ceilings bound tool input. Skill ceilings are derived from the
// canonical skills.Normalize limits (rune limits permit up to UTFMax bytes per rune).
const (
	maxConfigurationArgsBytes = 128 * 1024
	maxModeNameBytes          = 256
	maxModeDescriptionBytes   = 4096
	maxModePromptBytes        = 64 * 1024
	maxConfigurationIDBytes   = 64
)

const configurationAuditTimeout = 2 * time.Second

type configurationArgs map[string]json.RawMessage

// This parser is specific to the four flat configuration tool schemas: string and
// boolean fields and arrays of UUID strings only. It is not a general schema validator.
// The patch parsers validate the values; this layer checks exact keys, required fields,
// duplicates and nulls. Nested objects need a separately reviewed schema and parser.
func parseConfigurationArgs(input []byte, spec tools.FunctionToolSpec) (configurationArgs, error) {
	if len(input) > maxConfigurationArgsBytes {
		return nil, configurationFailure("validation", "arguments_too_large", fmt.Sprintf("configuration arguments exceed %d bytes; shorten the request", maxConfigurationArgsBytes), nil)
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	start, err := dec.Token()
	if err != nil {
		return nil, configurationJSONError("malformed configuration JSON", dec, err)
	}
	if start != json.Delim('{') {
		return nil, configurationFailure("validation", "expected_object", "expected a configuration object", nil)
	}
	args := configurationArgs{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, configurationJSONError("malformed configuration JSON", dec, err)
		}
		name, ok := key.(string)
		if !ok {
			return nil, configurationFailure("validation", "invalid_field", "invalid configuration field", nil)
		}
		if _, ok := spec.Properties[name]; !ok {
			return nil, configurationFailure("validation", "unsupported_field", "unsupported configuration field; use only the fields offered by this tool", nil)
		}
		if _, ok := args[name]; ok {
			return nil, configurationFailure("validation", "duplicate_field", fmt.Sprintf("duplicate configuration field: %s; supply it only once", name), nil)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, configurationJSONError("malformed configuration JSON value", dec, err)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, configurationFailure("validation", "null_field", fmt.Sprintf("null configuration values are not allowed for %s; omit it to preserve its value", name), nil)
		}
		args[name] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, configurationJSONError("malformed configuration JSON object", dec, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, configurationJSONError("unexpected trailing configuration arguments", dec, err)
	}
	for _, key := range spec.Required {
		if _, ok := args[key]; !ok {
			return nil, configurationFailure("validation", "required_field", fmt.Sprintf("%s is required", key), nil)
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
		return nil, configurationFailure("validation", "invalid_type", fmt.Sprintf("%s must be a string", key), err)
	}
	value = strings.TrimSpace(value)
	if requireNonEmpty && value == "" {
		return nil, configurationFailure("validation", "empty_field", fmt.Sprintf("%s must not be empty", key), nil)
	}
	if len(value) > limit {
		return nil, configurationFailure("validation", "field_too_long", fmt.Sprintf("%s exceeds %d bytes", key, limit), nil)
	}
	return &value, nil
}

// IDs are normalized by trimming outer whitespace before UUID validation.
func (args configurationArgs) id(key string) (uuid.UUID, error) {
	value, err := args.stringField(key, maxConfigurationIDBytes, true)
	if err != nil || value == nil {
		return uuid.Nil, configurationFailure("validation", "invalid_id", fmt.Sprintf("valid %s is required; select an ID from the saved list", key), err)
	}
	id, err := uuid.Parse(*value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, configurationFailure("validation", "invalid_id", fmt.Sprintf("valid %s is required; select an ID from the saved list", key), err)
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
	// Absent means preserve the current attachments; present [] means clear all.
	if raw, ok := args["skill_ids"]; ok {
		var ids []uuid.UUID
		if err = json.Unmarshal(raw, &ids); err != nil {
			return patch, configurationFailure("validation", "invalid_skill_ids", "skill_ids must be an array of UUIDs", err)
		}
		// Early feedback uses the same shared limit as the datastore boundary.
		if len(ids) > models.MaxAgentModeSkillIDs {
			return patch, configurationFailure("validation", "skill_limit", fmt.Sprintf("a mode can contain at most %d agent-selected skills", models.MaxAgentModeSkillIDs), nil)
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range ids {
			if id == uuid.Nil || seen[id] {
				return patch, configurationFailure("validation", "invalid_skill_id", "invalid or duplicate skill ID; select distinct IDs from the saved skill list", nil)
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
	if patch.Compatibility, err = args.stringField("compatibility", skills.MaxCompatibilityLen*utf8.UTFMax, false); err != nil {
		return
	}
	for _, field := range []struct {
		name     string
		value    *string
		maxRunes int
		required bool
		noTags   bool
	}{
		{"name", patch.Name, skills.MaxNameLen, true, true},
		{"description", patch.Description, skills.MaxDescriptionLen, true, true},
		{"content", patch.Content, skills.MaxBodyBytes, true, false},
		{"license", patch.License, skills.MaxLicenseLen, false, false},
		{"compatibility", patch.Compatibility, skills.MaxCompatibilityLen, false, false},
	} {
		if field.value == nil {
			continue
		}
		value := strings.TrimSpace(skills.SanitizeText(*field.value))
		switch {
		case field.required && value == "":
			return patch, configurationFailure("validation", "empty_field", fmt.Sprintf("%s must not be empty after normalization", field.name), nil)
		case utf8.RuneCountInString(value) > field.maxRunes:
			return patch, configurationFailure("validation", "field_too_long", fmt.Sprintf("%s exceeds %d characters", field.name, field.maxRunes), nil)
		case field.noTags:
			if err := skills.RejectTags(field.name, value); err != nil {
				return patch, configurationFailure("validation", "invalid_tags", fmt.Sprintf("%s cannot contain XML or HTML tags", field.name), err)
			}
		}
	}
	return
}

// turnSettings is a value on chatContext; its zero value resolves to the standard loop.
func modeTurnDefaults(c *chatContext) (string, models.TurnSettingValues, error) {
	if c == nil || c.resolvedModelID == uuid.Nil {
		return "", models.TurnSettingValues{}, configurationFailure("lookup", "model_identity_missing", "current model has no saved identity; select a model before creating a mode", nil)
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
func (a *Agent) authorConfiguration(ctx context.Context, c *chatContext, tool string, input []byte) (output string, err error) {
	defer func() {
		if err != nil {
			err = a.reportConfigurationFailure(c, tool, err)
		}
	}()
	if c == nil || c.chat == nil || c.chat.IsSandboxed() || !c.attended() || a.ds == nil {
		return "", configurationFailure("policy", "unavailable", "configuration can only be saved in an attended, non-sandboxed chat", nil)
	}
	var spec tools.FunctionToolSpec
	var kind models.AgentConfigurationKind
	var handler func(context.Context, *chatContext, string, configurationArgs) (uuid.UUID, map[string]any, error)
	switch tool {
	case tools.CreateModeToolSpec.Name:
		spec, kind, handler = tools.CreateModeToolSpec, models.AgentConfigurationMode, a.handleModeConfiguration
	case tools.UpdateModeToolSpec.Name:
		spec, kind, handler = tools.UpdateModeToolSpec, models.AgentConfigurationMode, a.handleModeConfiguration
	case tools.CreateSkillToolSpec.Name:
		spec, kind, handler = tools.CreateSkillToolSpec, models.AgentConfigurationSkill, a.handleSkillConfiguration
	case tools.UpdateSkillToolSpec.Name:
		spec, kind, handler = tools.UpdateSkillToolSpec, models.AgentConfigurationSkill, a.handleSkillConfiguration
	default:
		return "", configurationFailure("policy", "unknown_action", "unknown configuration action", nil)
	}
	args, err := parseConfigurationArgs(input, spec)
	if err != nil {
		return "", err
	}
	id, result, err := handler(ctx, c, tool, args)
	if err != nil {
		return "", err
	}
	// The save is committed. Audit failure is logged internally, never returned as a
	// failed save. Preserve request values but bound the post-commit attempt independently
	// of turn cancellation so an audit outage cannot indefinitely delay confirmation.
	auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), configurationAuditTimeout)
	defer cancelAudit()
	a.ds.AuditAgentConfiguration(auditCtx, c.chat.UserID, c.chat.ID, id, c.turnID, tool, kind, args.fields())
	result["success"] = true
	out, err := json.Marshal(result)
	if err != nil {
		return "", configurationFailure("response", "response_failed", "configuration was saved, but its confirmation could not be displayed; check the saved list before retrying", err)
	}
	return string(out), nil
}

func (a *Agent) handleModeConfiguration(ctx context.Context, c *chatContext, tool string, args configurationArgs) (uuid.UUID, map[string]any, error) {
	patch, err := parseAgentModePatch(args)
	if err != nil {
		return uuid.Nil, nil, err
	}
	owner := c.chat.UserID
	var saved *models.Mood
	if tool == tools.CreateModeToolSpec.Name {
		model, values, err := modeTurnDefaults(c)
		if err != nil {
			return uuid.Nil, nil, err
		}
		if err := a.ds.CheckUserCanUseModel(ctx, owner, c.resolvedModelID); err != nil {
			return uuid.Nil, nil, a.configurationLookupError(tool, err, "the current model is not available for a saved mode; select an available model and try again")
		}
		req := models.CreateMoodRequest{
			Name:              configurationStringValue(patch.Name),
			Description:       configurationStringValue(patch.Description),
			PromptSnippet:     configurationStringValue(patch.PromptSnippet),
			TurnSettingValues: values,
		}
		if patch.RitualIDs != nil {
			req.RitualIDs = *patch.RitualIDs
		}
		saved, err = a.ds.CreateAgentMood(ctx, owner, c.chat.PersonalityID, model, req)
		if err != nil {
			return uuid.Nil, nil, a.configurationSaveError(tool, err)
		}
	} else {
		// The target ID alone is not an edit.
		if len(args) == 1 {
			return uuid.Nil, nil, configurationFailure("validation", "empty_patch", "provide at least one field to edit", nil)
		}
		id, err := args.id("mode_id")
		if err != nil {
			return uuid.Nil, nil, err
		}
		saved, err = a.ds.UpdateAgentMood(ctx, owner, id, patch)
		if err != nil {
			return uuid.Nil, nil, a.configurationSaveError(tool, err)
		}
	}
	return saved.ID, map[string]any{"mode_id": saved.ID, "name": saved.Name, "recommended_model": saved.RecommendedModel, "agent_loop": saved.AgentLoop, "reasoning_effort": saved.ReasoningEffort, "skill_ids": saved.RitualIDs, "activation_changed": false}, nil
}

func (a *Agent) handleSkillConfiguration(ctx context.Context, c *chatContext, tool string, args configurationArgs) (uuid.UUID, map[string]any, error) {
	patch, err := parseAgentSkillPatch(args)
	if err != nil {
		return uuid.Nil, nil, err
	}
	owner := c.chat.UserID
	var saved *models.Ritual
	if tool == tools.CreateSkillToolSpec.Name {
		global := false
		if raw, ok := args["global"]; ok {
			if err := json.Unmarshal(raw, &global); err != nil {
				return uuid.Nil, nil, configurationFailure("validation", "invalid_type", "global must be a boolean", err)
			}
		}
		personalityID := c.chat.PersonalityID
		if global {
			personalityID = uuid.Nil
		} else if personalityID != uuid.Nil {
			if _, err := a.ds.GetPersonality(ctx, owner, personalityID); err != nil {
				return uuid.Nil, nil, a.configurationLookupError(tool, err, "current personality is not available; select an available personality and try again")
			}
		}
		req := models.Ritual{
			Name:          configurationStringValue(patch.Name),
			Description:   configurationStringValue(patch.Description),
			Content:       configurationStringValue(patch.Content),
			License:       patch.License,
			Compatibility: patch.Compatibility,
			PersonalityID: personalityID,
		}
		// CreateRitual expects normalized input; this is the sole normalization call
		// on the create path, including derivation of the slug from the display name.
		if err := skills.Normalize(&req, true); err != nil {
			return uuid.Nil, nil, a.configurationSaveError(tool, err)
		}
		saved, err = a.ds.CreateRitual(ctx, owner, req)
		if err != nil {
			return uuid.Nil, nil, a.configurationSaveError(tool, err)
		}
	} else {
		if len(args) == 1 {
			return uuid.Nil, nil, configurationFailure("validation", "empty_patch", "provide at least one field to edit", nil)
		}
		id, err := args.id("skill_id")
		if err != nil {
			return uuid.Nil, nil, err
		}
		saved, err = a.ds.UpdateAgentSkill(ctx, owner, id, patch)
		if err != nil {
			return uuid.Nil, nil, a.configurationSaveError(tool, err)
		}
	}
	return saved.ID, map[string]any{"skill_id": saved.ID, "name": saved.Name, "slug": saved.Slug, "personality_id": saved.PersonalityID}, nil
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestConfigurationArgumentsRejectProtectedSettings(t *testing.T) {
	for name, raw := range map[string]string{
		"model":             "{\"name\":\"a\",\"prompt_snippet\":\"b\",\"model\":\"opus\"}",
		"recommended_model": "{\"name\":\"a\",\"prompt_snippet\":\"b\",\"recommended_model\":\"opus\"}",
		"case_alias":        "{\"name\":\"a\",\"prompt_snippet\":\"b\",\"Agent_Loop\":\"advanced\"}",
		"protected_null":    "{\"name\":\"a\",\"prompt_snippet\":\"b\",\"reasoning_effort\":null}",
		"duplicate":         "{\"name\":\"a\",\"name\":\"b\",\"prompt_snippet\":\"c\"}",
		"trailing":          "{\"name\":\"a\",\"prompt_snippet\":\"b\"} {}",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := parseConfigurationArgs([]byte(raw), tools.CreateModeToolSpec)
			require.Error(t, err)
		})
	}
	for _, field := range []string{"model", "recommended_model", "agent_loop", "reasoning_effort", "settings"} {
		_, err := parseConfigurationArgs([]byte("{\"mode_id\":\""+uuid.NewString()+"\",\""+field+"\":\"x\"}"), tools.UpdateModeToolSpec)
		require.Error(t, err)
	}
	for _, field := range []string{"mcp_server_ids", "allowed_tools", "personality_id", "disable_model_invocation"} {
		_, err := parseConfigurationArgs([]byte("{\"skill_id\":\""+uuid.NewString()+"\",\""+field+"\":\"x\"}"), tools.UpdateSkillToolSpec)
		require.Error(t, err)
	}
}

func TestModeAuthoringUsesResolvedModelAndLoop(t *testing.T) {
	id := uuid.New()
	c := &chatContext{resolvedModelID: id, chat: &models.Chat{ModelID: uuid.New()}}
	model, settings, err := modeTurnDefaults(c)
	require.NoError(t, err)
	require.Equal(t, id.String(), model)
	require.Equal(t, models.AgentLoopStandard, *settings.AgentLoop)
	c.turnSettings.AgentLoop = models.AgentLoopAdvanced
	model, settings, err = modeTurnDefaults(c)
	require.NoError(t, err)
	require.Equal(t, id.String(), model)
	require.Equal(t, models.AgentLoopAdvanced, *settings.AgentLoop)
	c.resolvedModelID = uuid.Nil
	_, _, err = modeTurnDefaults(c)
	require.Error(t, err)
}

func TestConfigurationToolsDoNotRequireApproval(t *testing.T) {
	disabled := map[string]bool{}
	disableLiveUserOnlyToolsWithoutHuman(nil, disabled)
	for _, spec := range []tools.FunctionToolSpec{tools.CreateModeToolSpec, tools.UpdateModeToolSpec, tools.CreateSkillToolSpec, tools.UpdateSkillToolSpec} {
		require.False(t, tools.ToolRequiresApproval(spec.Name))
		require.Contains(t, tools.LoadableFunctionToolNames(), spec.Name)
		require.True(t, disabled[spec.Name])
	}
}

func TestConfigurationSaveErrorsAreSafe(t *testing.T) {
	a := &Agent{}
	require.ErrorContains(t, a.configurationSaveError("update_mode", errors.New("SQL secret payload")), "could not confirm that configuration was saved")
	require.ErrorContains(t, a.configurationSaveError("update_mode", datastore.ErrMoodNotFound), "mode not found or not accessible")
	require.EqualError(t, a.configurationSaveError("update_mode", datastore.ErrAgentModeSkillNeedsManualAttachment), "this skill has MCP connectors; attach it manually in mode settings")
	require.ErrorContains(t, a.configurationSaveError("create_skill", skills.ErrInvalid), "skill instructions or metadata failed validation")
	require.ErrorIs(t, a.configurationSaveError("update_mode", context.Canceled), context.Canceled)
	require.ErrorIs(t, a.configurationSaveError("update_mode", context.DeadlineExceeded), context.DeadlineExceeded)
}

func TestModePatchOmittedVersusEmptySkills(t *testing.T) {
	id := uuid.NewString()
	args, err := parseConfigurationArgs([]byte("{\"mode_id\":\""+id+"\",\"description\":\"\"}"), tools.UpdateModeToolSpec)
	require.NoError(t, err)
	patch, err := parseAgentModePatch(args)
	require.NoError(t, err)
	require.Nil(t, patch.RitualIDs)
	require.NotNil(t, patch.Description)
	require.Empty(t, *patch.Description)

	args, err = parseConfigurationArgs([]byte("{\"mode_id\":\""+id+"\",\"skill_ids\":[]}"), tools.UpdateModeToolSpec)
	require.NoError(t, err)
	patch, err = parseAgentModePatch(args)
	require.NoError(t, err)
	require.NotNil(t, patch.RitualIDs)
	require.Empty(t, *patch.RitualIDs)

	args, err = parseConfigurationArgs([]byte("{\"mode_id\":\""+id+"\",\"name\":\"   \"}"), tools.UpdateModeToolSpec)
	require.NoError(t, err)
	_, err = parseAgentModePatch(args)
	require.EqualError(t, err, "name must not be empty")
}

func TestConfigurationArgumentErrorCategories(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		code string
		want string
	}{
		{"empty_input", "", "invalid_json", "malformed configuration JSON"},
		{"incomplete_object", "{", "invalid_json", "malformed configuration JSON"},
		{"incomplete_value", "{\"name\":", "invalid_json", "malformed configuration JSON"},
		{"invalid_value", "{\"name\":?}", "invalid_json", "malformed configuration JSON"},
		{"unsupported", "{\"model\":\"opus\"}", "unsupported_field", "unsupported configuration field"},
		{"duplicate", "{\"name\":\"a\",\"name\":\"b\"}", "duplicate_field", "duplicate configuration field"},
		{"null", "{\"name\":null}", "null_field", "null configuration values are not allowed"},
		{"trailing", "{} {}", "invalid_json", "unexpected trailing configuration arguments"},
		{"non_object", "[]", "expected_object", "expected a configuration object"},
		{"required", "{}", "required_field", "name is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseConfigurationArgs([]byte(tc.raw), tools.CreateModeToolSpec)
			require.ErrorContains(t, err, tc.want)
			var failure *configurationError
			require.ErrorAs(t, err, &failure)
			require.Equal(t, "validation", failure.phase)
			require.Equal(t, tc.code, failure.code)
		})
	}
}

// An exact allowlist makes any new tool property an intentional, reviewed change.
func TestConfigurationToolPropertyAllowlist(t *testing.T) {
	for _, tc := range []struct {
		spec tools.FunctionToolSpec
		want []string
	}{
		{tools.CreateModeToolSpec, []string{"name", "description", "prompt_snippet", "skill_ids"}},
		{tools.UpdateModeToolSpec, []string{"mode_id", "name", "description", "prompt_snippet", "skill_ids"}},
		{tools.CreateSkillToolSpec, []string{"name", "description", "content", "license", "compatibility", "global"}},
		{tools.UpdateSkillToolSpec, []string{"skill_id", "name", "description", "content", "license", "compatibility"}},
	} {
		t.Run(tc.spec.Name, func(t *testing.T) {
			keys := make([]string, 0, len(tc.spec.Properties))
			for key := range tc.spec.Properties {
				keys = append(keys, key)
			}
			require.ElementsMatch(t, tc.want, keys)
		})
	}
}

func TestConfigurationFailureReportsSafePhaseAndCode(t *testing.T) {
	a := &Agent{}
	const secret = "private SQL payload"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"save", a.configurationSaveError("create_mode", errors.New(secret)), "[save/save_unconfirmed]"},
		{"lookup", a.configurationLookupError("create_mode", errors.New(secret), "model unavailable"), "[lookup/lookup_failed]"},
		{"storage lookup", a.configurationSaveError("update_mode", &datastore.AgentConfigurationStorageError{Phase: "lookup", Cause: errors.New(secret)}), "[lookup/lookup_failed]"},
		{"storage begin", a.configurationSaveError("update_mode", &datastore.AgentConfigurationStorageError{Phase: "begin", Cause: errors.New(secret)}), "[save/transaction_start_failed]"},
		{"storage write", a.configurationSaveError("update_skill", &datastore.AgentConfigurationStorageError{Phase: "write", Cause: errors.New(secret)}), "[save/write_failed]"},
		{"storage readback", a.configurationSaveError("update_skill", &datastore.AgentConfigurationStorageError{Phase: "readback", Cause: errors.New(secret)}), "[save/readback_failed]"},
		{"storage commit", a.configurationSaveError("update_skill", &datastore.AgentConfigurationStorageError{Phase: "commit", Cause: errors.New(secret)}), "[save/commit_unconfirmed]"},
		{"wrapped sentinel", a.configurationSaveError("update_skill", fmt.Errorf("%s: %w", secret, datastore.ErrRitualNotFound)), "[lookup/skill_not_found]"},
		{"limit", a.configurationSaveError("update_mode", datastore.ErrAgentModeSkillLimit), "[validation/skill_limit]"},
		{"unclassified", errors.New(secret), "[operation/unexpected_failure]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := a.reportConfigurationFailure(nil, "update_mode", tc.err)
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), secret)
		})
	}
	_, err := parseConfigurationArgs([]byte("{\"name\":?}"), tools.CreateModeToolSpec)
	var failure *configurationError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, "invalid_json", failure.code)
	require.NotNil(t, failure.cause)
	require.ErrorContains(t, a.reportConfigurationFailure(nil, "create_mode", err), "[validation/invalid_json]")
	require.ErrorIs(t, a.reportConfigurationFailure(nil, "update_mode", context.Canceled), context.Canceled)
}

func TestSkillPatchReportsSpecificTextValidation(t *testing.T) {
	args, err := parseConfigurationArgs([]byte("{\"name\":\"<tag>\",\"description\":\"test\",\"content\":\"test\"}"), tools.CreateSkillToolSpec)
	require.NoError(t, err)
	_, err = parseAgentSkillPatch(args)
	require.ErrorContains(t, err, "name cannot contain XML or HTML tags")

	raw := fmt.Sprintf("{\"name\":%q,\"description\":\"test\",\"content\":\"test\"}", strings.Repeat("a", skills.MaxNameLen+1))
	args, err = parseConfigurationArgs([]byte(raw), tools.CreateSkillToolSpec)
	require.NoError(t, err)
	_, err = parseAgentSkillPatch(args)
	require.ErrorContains(t, err, "name exceeds")
}

func TestConfigurationDiagnosticLogDoesNotExposeCause(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	a := &Agent{logger: zap.New(core)}
	const private = "private raw SQL value"
	err := a.reportConfigurationFailure(nil, "create_skill", a.configurationSaveError("create_skill", fmt.Errorf("wrapped: %w", errors.New(private))))
	require.ErrorContains(t, err, "[save/save_unconfirmed]")
	entries := logs.All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	require.Equal(t, "save", fields["phase"])
	require.Equal(t, "save_unconfirmed", fields["code"])
	require.Equal(t, "create_skill", fields["tool"])
	require.Contains(t, fields, "cause_type")
	require.NotContains(t, fmt.Sprint(fields), private)
}

func TestConfigurationCauseTypesTracksNestedErrors(t *testing.T) {
	const secret = "private error message"
	nested := fmt.Errorf("outer: %w", &datastore.AgentConfigurationStorageError{
		Phase: "write",
		Cause: fmt.Errorf("inner: %w", errors.New(secret)),
	})
	types := configurationCauseTypes(nested)
	require.Len(t, types, 4)
	require.Contains(t, types, "*datastore.AgentConfigurationStorageError")
	require.NotContains(t, fmt.Sprint(types), secret)

	joined := errors.Join(nested, errors.New(secret))
	require.Len(t, configurationCauseTypes(joined), 6)
	var deep error = errors.New(secret)
	for i := 0; i < 30; i++ {
		deep = fmt.Errorf("wrap: %w", deep)
	}
	require.Len(t, configurationCauseTypes(deep), 16)
}

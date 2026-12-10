package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/skills"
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
	require.EqualError(t, a.configurationSaveError("update_mode", errors.New("SQL secret payload")), "could not save configuration")
	require.EqualError(t, a.configurationSaveError("update_mode", datastore.ErrMoodNotFound), "mode not found or not accessible")
	require.EqualError(t, a.configurationSaveError("update_mode", datastore.ErrAgentModeSkillNeedsManualAttachment), "this skill has MCP connectors; attach it manually in mode settings")
	require.EqualError(t, a.configurationSaveError("create_skill", skills.ErrInvalid), "skill instructions or metadata failed validation")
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
		want string
	}{
		{"malformed", "{", "malformed configuration JSON object"},
		{"unsupported", "{\"model\":\"opus\"}", "unsupported configuration field"},
		{"duplicate", "{\"name\":\"a\",\"name\":\"b\"}", "duplicate configuration field"},
		{"null", "{\"name\":null}", "null configuration values are not allowed"},
		{"trailing", "{} {}", "unexpected trailing configuration arguments"},
		{"non_object", "[]", "expected a configuration object"},
		{"required", "{}", "name is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseConfigurationArgs([]byte(tc.raw), tools.CreateModeToolSpec)
			require.EqualError(t, err, tc.want)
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

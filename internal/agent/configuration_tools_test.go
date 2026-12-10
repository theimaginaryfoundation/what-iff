package agent

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestConfigurationArgumentsRejectProtectedSettings(t *testing.T) {
	for _, raw := range []string{
		"{\"name\":\"a\",\"prompt_snippet\":\"b\",\"model\":\"opus\"}",
		"{\"name\":\"a\",\"prompt_snippet\":\"b\",\"recommended_model\":\"opus\"}",
		"{\"name\":\"a\",\"prompt_snippet\":\"b\",\"Agent_Loop\":\"advanced\"}",
		"{\"name\":\"a\",\"prompt_snippet\":\"b\",\"reasoning_effort\":null}",
		"{\"name\":\"a\",\"name\":\"b\",\"prompt_snippet\":\"c\"}",
		"{\"name\":\"a\",\"prompt_snippet\":\"b\"} {}",
	} {
		_, err := parseConfigurationArgs([]byte(raw), tools.CreateModeToolSpec)
		require.Error(t, err, raw)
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
	for _, spec := range []tools.FunctionToolSpec{tools.CreateModeToolSpec, tools.UpdateModeToolSpec, tools.CreateSkillToolSpec, tools.UpdateSkillToolSpec} {
		require.False(t, tools.ToolRequiresApproval(spec.Name))
		require.Contains(t, tools.LoadableFunctionToolNames(), spec.Name)
		disabled := map[string]bool{}
		disableLiveUserOnlyToolsWithoutHuman(nil, disabled)
		require.True(t, disabled[spec.Name])
	}
}

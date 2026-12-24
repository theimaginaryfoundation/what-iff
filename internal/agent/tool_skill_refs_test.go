package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// newSkillRefsFixture is an agent on a fake OpenAI endpoint with two skills in the turn's scope:
// one the model may start, and one only the user may.
func newSkillRefsFixture(t *testing.T) (a *Agent, chatCtx *chatContext, open, userOnly *models.Ritual, bodies func() []map[string]any) {
	t.Helper()
	a, ds, _, userID, chat := newSkillsAgentFixture(t)
	open = createTestSkill(t, ds, userID, models.Ritual{Name: "Release Notes", Content: "Write release notes."})
	userOnly = createTestSkill(t, ds, userID, models.Ritual{Name: "Mine Only", DisableModelInvocation: boolPtr(true)})
	srv, bodies := bodyRecorder(t, subagentToolCallProviders[1].doneBody)
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	a.meter = metering.NoopMeter{}
	chatCtx = &chatContext{userID: userID, chat: chat, model: "gpt-5.1"}
	a.prepareTurnSkills(context.Background(), userID, chatCtx, nil)
	return a, chatCtx, open, userOnly, bodies
}

func runSubagentCall(t *testing.T, a *Agent, chatCtx *chatContext, args map[string]any) runSubagentToolResult {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	out, err := a.runSubagentTool(context.Background(), chatCtx, raw)
	require.NoError(t, err)
	var res runSubagentToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res
}

// A sub-agent asked to follow a skill it cannot be given is refused before any model call, naming
// the skill: an answer made without the skill would look like one made with it.
func TestRunSubagentTool_RefusesSkillsItCannotUse(t *testing.T) {
	a, chatCtx, open, userOnly, bodies := newSkillRefsFixture(t)
	gone := uuid.NewString()

	res := runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi", "skill_ids": []string{open.ID.String(), "no-such-skill", gone}})
	require.False(t, res.Success)
	require.Contains(t, res.Error, `"no-such-skill"`)
	require.Contains(t, res.Error, gone)
	require.NotContains(t, res.Error, open.ID.String(), "only the unusable ones are named")

	res = runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi", "skill_ids": []string{userOnly.ID.String()}})
	require.False(t, res.Success)
	require.Contains(t, res.Error, "mine-only")
	require.Contains(t, res.Error, "only the user can start")

	require.Empty(t, bodies(), "no model was called")
}

func TestRunSubagentTool_SaysWhenTheSkillsCannotBeRead(t *testing.T) {
	a, chatCtx, open, _, bodies := newSkillRefsFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	raw, err := json.Marshal(map[string]any{"message": "hi", "skill_ids": []string{open.ID.String()}})
	require.NoError(t, err)
	out, err := a.runSubagentTool(ctx, chatCtx, raw)
	require.NoError(t, err)
	require.Contains(t, out, errSkillsUnreadable.Error())
	require.Empty(t, bodies())
}

// The skills index in the prompt names skills by slug, so a slug works as well as an id.
func TestRunSubagentTool_TakesASkillBySlug(t *testing.T) {
	a, chatCtx, open, _, bodies := newSkillRefsFixture(t)

	res := runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi", "skill_ids": []string{" ", "Release-Notes", open.ID.String()}})
	require.True(t, res.Success, res.Error)
	require.Len(t, bodies(), 1)
	sent, _ := json.Marshal(bodies()[0]["input"])
	require.Equal(t, 1, strings.Count(string(sent), "Write release notes."), "a skill named twice is added once")
}

// create_agent_job checks the skills before it creates the job, so a bad id leaves no job behind.
func TestCreateAgentJobTool_RefusesUnknownSkillsAndTakesSlugs(t *testing.T) {
	a, chatCtx, open, _, _ := newSkillRefsFixture(t)
	ctx := withTurnChatContext(withTestUtilityModels(context.Background()), chatCtx)
	// The schedule is read by the utility model.
	parsed, err := json.Marshal(`{"schedule_type":"cron","schedule":"0 0 9 ? * *","run_at":"","timezone":"UTC","human_summary":"Daily at 9","interval_minutes":0,"max_runs":0,"error_message":""}`)
	require.NoError(t, err)
	srv, _ := bodyRecorder(t, `{"id":"r","object":"response","status":"completed","output":[{"type":"message","id":"m","role":"assistant","status":"completed","content":[{"type":"output_text","text":`+string(parsed)+`,"annotations":[]}]}]}`)
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	create := func(skillIDs ...string) createAgentJobToolResult {
		raw, err := json.Marshal(map[string]any{"schedule_input": "every day at 9am", "prompt": "go", "skill_ids": skillIDs})
		require.NoError(t, err)
		out, err := a.createAgentJobTool(ctx, chatCtx.chat, raw)
		require.NoError(t, err)
		var res createAgentJobToolResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		return res
	}

	res := create(open.ID.String(), "no-such-skill")
	require.False(t, res.Success)
	require.Contains(t, res.Error, `"no-such-skill"`)

	res = create("release-notes")
	require.True(t, res.Success, res.Error)
	job, err := a.ds.GetAgentJob(ctx, chatCtx.userID, uuid.MustParse(res.AgentJobID))
	require.NoError(t, err)
	require.Len(t, job.Rituals, 1)
	require.Equal(t, open.ID, job.Rituals[0].ID)
}

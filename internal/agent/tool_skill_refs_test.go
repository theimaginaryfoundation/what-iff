package agent

import (
	"context"
	"encoding/json"
	"errors"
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

// A meter that could not decide is not a refusal on quota, and the model is not told it is.
func TestRunSubagentTool_TellsAMeterFailureFromNoQuota(t *testing.T) {
	a, chatCtx, _, _, bodies := newSkillRefsFixture(t)

	a.meter = &pendingMeter{err: errors.New("meter database away")}
	res := runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi"})
	require.False(t, res.Success)
	require.Contains(t, res.Error, "try again")
	require.NotContains(t, res.Error, "subscription")
	require.NotContains(t, res.Error, "database away")

	a.meter = &pendingMeter{allow: false}
	res = runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi"})
	require.Contains(t, res.Error, "active subscription or quota required")
	require.Empty(t, bodies())
}

// run_subagent passes on why a model name was not resolved, but not a database error's text.
func TestRunSubagentTool_SaysWhyAModelWasNotResolved(t *testing.T) {
	a, chatCtx, _, _, _ := newSkillRefsFixture(t)
	ctx := withTestUtilityModels(context.Background())
	for _, name := range []string{"gpt-9-large", "gpt-9-small"} {
		_, err := a.ds.AdminCreateModel(ctx, models.CreateModelRequest{Name: name, DisplayName: name, Provider: "openai"})
		require.NoError(t, err)
	}
	res := runSubagentCall(t, a, chatCtx, map[string]any{"message": "hi", "model": "gpt-9"})
	require.Contains(t, res.Error, "ambiguous (2 prefix matches)")

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, run := range map[string]func() (string, error){
		"run_subagent": func() (string, error) {
			return a.runSubagentTool(cancelled, chatCtx, []byte(`{"message":"hi","model":"gpt-9"}`))
		},
		"run_subagent, by id": func() (string, error) {
			return a.runSubagentTool(cancelled, chatCtx, []byte(`{"message":"hi","model":"`+uuid.NewString()+`"}`))
		},
	} {
		out, err := run()
		require.NoError(t, err, name)
		require.Contains(t, out, "try again", name)
		require.NotContains(t, out, "canceled", name)
	}
}

// change_mode says why its model was not taken, and leaves the mode alone.
func TestChangeMoodTool_SaysWhyAModelWasNotResolved(t *testing.T) {
	a, chatCtx, _, _, _ := newSkillRefsFixture(t)
	ctx := context.Background()
	for _, m := range []models.CreateModelRequest{
		{Name: "gpt-9-large", Provider: "openai"},
		{Name: "gpt-9-small", Provider: "openai"},
	} {
		m.DisplayName = m.Name
		_, err := a.ds.AdminCreateModel(ctx, m)
		require.NoError(t, err)
	}
	mood, err := a.ds.CreateMood(ctx, chatCtx.userID, models.CreateMoodRequest{Name: "Focus", PromptSnippet: "Be brief."})
	require.NoError(t, err)

	for ref, want := range map[string]string{
		"gpt-9": "ambiguous (2 prefix matches)",
		"nope":  `model "nope" not found`,
	} {
		raw, err := json.Marshal(changeMoodArgs{ModeID: mood.ID.String(), ModelOverride: ref})
		require.NoError(t, err)
		out, err := a.changeMoodTool(ctx, chatCtx, raw)
		require.NoError(t, err)
		var res changeMoodResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		require.False(t, res.Success, ref)
		require.Contains(t, res.Error, want)
		require.Nil(t, chatCtx.activeMood, "the mode did not change")
	}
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
	a, chatCtx, open, userOnly, _ := newSkillRefsFixture(t)
	ctx := withTurnChatContext(withTestUtilityModels(context.Background()), chatCtx)
	// The schedule is read by the utility model.
	parsed, err := json.Marshal(`{"schedule_type":"cron","schedule":"0 0 9 ? * *","run_at":"","timezone":"UTC","human_summary":"Daily at 9","interval_minutes":0,"max_runs":0,"error_message":""}`)
	require.NoError(t, err)
	srv, _ := bodyRecorder(t, `{"id":"r","object":"response","status":"completed","output":[{"type":"message","id":"m","role":"assistant","status":"completed","content":[{"type":"output_text","text":`+string(parsed)+`,"annotations":[]}]}]}`)
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	create := func(model string, skillIDs ...string) createAgentJobToolResult {
		raw, err := json.Marshal(map[string]any{"schedule_input": "every day at 9am", "prompt": "go", "model_override": model, "skill_ids": skillIDs})
		require.NoError(t, err)
		out, err := a.createAgentJobTool(ctx, chatCtx.chat, raw)
		require.NoError(t, err)
		var res createAgentJobToolResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		return res
	}

	res := create("", open.ID.String(), "no-such-skill")
	require.False(t, res.Success)
	require.Contains(t, res.Error, `"no-such-skill"`)

	res = create("", "release-notes")
	require.True(t, res.Success, res.Error)
	job, err := a.ds.GetAgentJob(ctx, chatCtx.userID, uuid.MustParse(res.AgentJobID))
	require.NoError(t, err)
	require.Len(t, job.Rituals, 1)
	require.Equal(t, open.ID, job.Rituals[0].ID)

	// update_agent_job names skills the same way, and a bad one leaves the job as it is.
	update := func(skillIDs ...string) updateAgentJobToolResult {
		raw, err := json.Marshal(map[string]any{"job_id": job.ID, "prompt": "changed", "skill_ids": skillIDs})
		require.NoError(t, err)
		out, err := a.updateAgentJobTool(ctx, chatCtx.chat, raw)
		require.NoError(t, err)
		var res updateAgentJobToolResult
		require.NoError(t, json.Unmarshal([]byte(out), &res))
		return res
	}
	for _, bad := range []string{"no-such-skill", uuid.NewString()} {
		updated := update("release-notes", bad)
		require.False(t, updated.Success)
		require.Contains(t, updated.Error, bad)
	}
	require.False(t, update(" ").Success, "a blank entry does not remove the job's skills")
	job, err = a.ds.GetAgentJob(ctx, chatCtx.userID, job.ID)
	require.NoError(t, err)
	require.Equal(t, "go", job.Prompt)
	require.Len(t, job.Rituals, 1)
	updated := update("mine-only", "Release-Notes", open.ID.String())
	require.True(t, updated.Success, updated.Error)
	require.ElementsMatch(t, []string{open.ID.String(), userOnly.ID.String()}, updated.SkillIDs)

	res = create("no-such-model")
	require.False(t, res.Success)
	require.Equal(t, `model_override: model "no-such-model" not found`, res.Error)
}

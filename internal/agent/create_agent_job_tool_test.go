package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/hook"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// jobCreateFixture runs create_agent_job over a real datastore, with a model that reads every
// schedule as 8am daily.
type jobCreateFixture struct {
	a      *Agent
	ds     *datastore.Datastore
	client *ent.Client
	chat   *models.Chat
}

func newJobCreateFixture(t *testing.T) *jobCreateFixture {
	t.Helper()
	a, ds, client, _, chat := newSkillsAgentFixture(t)
	srv := jsonResponsesServer(t, responseTextJSONBody("r", `{\"schedule_type\":\"cron\",\"schedule\":\"0 0 8 ? * *\",\"run_at\":\"\",\"interval_minutes\":0,\"max_runs\":0,\"timezone\":\"UTC\",\"human_summary\":\"Every day at 8:00 AM\",\"error_message\":\"\"}`))
	t.Cleanup(srv.Close)
	a.OpenAIProvider = newHTTPTestOpenAIProvider(srv.URL)
	return &jobCreateFixture{a: a, ds: ds, client: client, chat: chat}
}

func (f *jobCreateFixture) run(t *testing.T, args string) createAgentJobToolResult {
	t.Helper()
	out, err := f.a.createAgentJobTool(withTestUtilityModels(context.Background()), f.chat, []byte(args))
	require.NoError(t, err, "a bad argument is a result for the model, not a Go error")
	var res createAgentJobToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res
}

func (f *jobCreateFixture) jobs(t *testing.T) int {
	t.Helper()
	return f.client.AgentJob.Query().CountX(context.Background())
}

func TestCreateAgentJobAttachesItsSkills(t *testing.T) {
	f := newJobCreateFixture(t)
	skill := createTestSkill(t, f.ds, f.chat.UserID, models.Ritual{Name: "Journal"})

	res := f.run(t, fmt.Sprintf(`{"schedule_input":"every day at 8am","prompt":"check in","thread_id":"current","skill_ids":[%q,%q]}`, skill.ID, skill.ID))

	require.True(t, res.Success, res.Error)
	require.Equal(t, f.chat.ID.String(), res.ThreadID)
	require.Empty(t, res.SkillsNotAttached)
	require.Empty(t, res.Note)
	job, err := f.ds.GetAgentJob(context.Background(), f.chat.UserID, uuid.MustParse(res.AgentJobID))
	require.NoError(t, err)
	require.Len(t, job.Rituals, 1)
	require.Equal(t, skill.ID, job.Rituals[0].ID)
}

// A call that asks for something that is not there makes no job, and says what was wrong.
func TestCreateAgentJobRefusesBadArgumentsWithoutAJob(t *testing.T) {
	f := newJobCreateFixture(t)
	unknown := uuid.New()
	for name, tc := range map[string]struct{ args, want string }{
		"skill that is not an id": {`"skill_ids":["journal"]`, `names no skill of the user's: "journal"`},
		"unknown skill":           {fmt.Sprintf(`"skill_ids":[%q]`, unknown), unknown.String()},
		"two threads":             {`"use_current_thread":true,"thread_id":"new"`, "disagree"},
		"unknown thread":          {fmt.Sprintf(`"thread_id":%q`, unknown), "conversation"},
		"value without a name":    {`"parameter_values":[{"value":"Leeds"}]`, "needs a name"},
	} {
		t.Run(name, func(t *testing.T) {
			res := f.run(t, `{"schedule_input":"every day at 8am","prompt":"check in",`+tc.args+`}`)
			require.False(t, res.Success)
			require.Contains(t, res.Error, tc.want)
			require.Zero(t, f.jobs(t))
		})
	}
}

// Skills are checked before the job is made; one that still can't be attached is reported, since the
// job exists and will run without it.
func TestCreateAgentJobReportsASkillItCouldNotAttach(t *testing.T) {
	f := newJobCreateFixture(t)
	skill := createTestSkill(t, f.ds, f.chat.UserID, models.Ritual{Name: "Journal"})
	f.client.AgentJob.Use(hook.On(func(ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(context.Context, ent.Mutation) (ent.Value, error) {
			return nil, errors.New("datastore unavailable")
		})
	}, ent.OpUpdate|ent.OpUpdateOne))

	res := f.run(t, fmt.Sprintf(`{"schedule_input":"every day at 8am","prompt":"check in {{city}}","parameters":[{"name":"city","type":"text"}],"skill_ids":[%q]}`, skill.ID))

	require.True(t, res.Success, res.Error)
	require.Equal(t, []string{skill.ID.String()}, res.SkillsNotAttached)
	require.Contains(t, res.Note, "some skills could not be attached")
	require.Equal(t, []string{"city"}, res.MissingParameters)
	require.Contains(t, res.Note, "city", "the note about missing values is kept")
	require.Equal(t, models.AgentJobStatusNeedsValues, res.Status)
}

// A skill deleted while the job is being made can't be attached later either, so the model is not told
// to try again.
func TestCreateAgentJobDoesNotOfferToRetryADeletedSkill(t *testing.T) {
	f := newJobCreateFixture(t)
	skill := createTestSkill(t, f.ds, f.chat.UserID, models.Ritual{Name: "Journal"})
	f.client.AgentJob.Use(hook.On(func(next ent.Mutator) ent.Mutator {
		return hook.AgentJobFunc(func(ctx context.Context, m *ent.AgentJobMutation) (ent.Value, error) {
			if err := m.Client().Ritual.DeleteOneID(skill.ID).Exec(ctx); err != nil {
				return nil, err
			}
			return next.Mutate(ctx, m)
		})
	}, ent.OpCreate))

	res := f.run(t, fmt.Sprintf(`{"schedule_input":"every day at 8am","prompt":"check in","skill_ids":[%q]}`, skill.ID))

	require.True(t, res.Success, res.Error)
	require.Equal(t, []string{skill.ID.String()}, res.SkillsNotAttached)
	require.Contains(t, res.Note, "deleted in the meantime")
	require.NotContains(t, res.Note, "update_agent_job")
}

func TestCreateAgentJobToolArgs_ParsesOptionalFields(t *testing.T) {
	t.Parallel()

	raw := `{
		"schedule_input": "in an hour",
		"prompt": "remind me",
		"model_override": "gpt-4",
		"use_current_thread": true
	}`

	var args createAgentJobToolArgs
	require.NoError(t, json.Unmarshal([]byte(raw), &args))
	require.Equal(t, "in an hour", args.ScheduleInput)
	require.Equal(t, "remind me", args.Prompt)
	require.Equal(t, "gpt-4", args.ModelOverride)
	require.NotNil(t, args.UseCurrentThread)
	require.True(t, *args.UseCurrentThread)
}

func TestCreateAgentJobToolArgs_UseCurrentThreadOmittedDefaultsNil(t *testing.T) {
	t.Parallel()

	raw := `{"schedule_input":"in an hour","prompt":"remind me"}`
	var args createAgentJobToolArgs
	require.NoError(t, json.Unmarshal([]byte(raw), &args))
	require.Nil(t, args.UseCurrentThread)
	require.Empty(t, args.ModelOverride)
}

func TestCreateAgentJobToolArgs_ParsesThreadID(t *testing.T) {
	t.Parallel()

	raw := `{"schedule_input":"every day at 8am","prompt":"check in","thread_id":"current"}`
	var args createAgentJobToolArgs
	require.NoError(t, json.Unmarshal([]byte(raw), &args))
	require.Equal(t, "current", args.ThreadID)
	require.Nil(t, args.UseCurrentThread)
}

func TestCreateAgentJobToolArgs_FollowUserTimezoneIsOffUnlessPassed(t *testing.T) {
	t.Parallel()

	var args createAgentJobToolArgs
	require.NoError(t, json.Unmarshal([]byte(`{"schedule_input":"every day at 8am","prompt":"check in"}`), &args))
	require.False(t, args.FollowUserTimezone)

	require.NoError(t, json.Unmarshal([]byte(`{"schedule_input":"every day at 8am","prompt":"check in","follow_user_timezone":true}`), &args))
	require.True(t, args.FollowUserTimezone)
}

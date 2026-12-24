package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agentjobs/params"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"go.uber.org/zap"
)

// fakeJobStore is an in-memory agentJobUpdateStore holding one user's jobs and chats.
type fakeJobStore struct {
	user   uuid.UUID
	jobs   map[uuid.UUID]*models.AgentJob
	chats  map[uuid.UUID]*models.Chat
	skills map[uuid.UUID]bool // the user's skills
	writes []string
	failOn string // a write that fails, by name
	// scheduleErr, when set, is what UpdateAgentJobSchedule returns.
	scheduleErr error
}

func newFakeJobStore(user uuid.UUID) *fakeJobStore {
	return &fakeJobStore{user: user, jobs: map[uuid.UUID]*models.AgentJob{}, chats: map[uuid.UUID]*models.Chat{}, skills: map[uuid.UUID]bool{}}
}

func (f *fakeJobStore) job(userID, id uuid.UUID) (*models.AgentJob, error) {
	j, ok := f.jobs[id]
	if !ok || userID != f.user {
		return nil, datastore.ErrAgentJobNotFound
	}
	return j, nil
}

func (f *fakeJobStore) write(name string) error {
	f.writes = append(f.writes, name)
	if f.failOn == name {
		return errors.New("pq: connection refused at 10.0.0.5")
	}
	return nil
}

func (f *fakeJobStore) GetChat(_ context.Context, userID, id uuid.UUID) (*models.Chat, error) {
	c, ok := f.chats[id]
	if !ok || userID != f.user {
		return nil, datastore.ErrChatNotFound
	}
	return c, nil
}

func (f *fakeJobStore) GetRitualsByIDs(_ context.Context, userID uuid.UUID, ids []uuid.UUID) ([]*models.Ritual, error) {
	if f.failOn == "check skills" {
		return nil, errors.New("pq: connection refused at 10.0.0.5")
	}
	var found []*models.Ritual
	for _, id := range ids {
		if f.skills[id] && userID == f.user {
			found = append(found, &models.Ritual{ID: id})
		}
	}
	return found, nil
}

func (f *fakeJobStore) GetAgentJob(_ context.Context, userID, id uuid.UUID) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	cp := *j
	cp.Rituals = append([]*models.Ritual(nil), j.Rituals...)
	return &cp, nil
}

func (f *fakeJobStore) UpdateAgentJobTitle(_ context.Context, userID, id uuid.UUID, title *string) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("title"); err != nil {
		return nil, err
	}
	j.Title = title
	return j, nil
}

func (f *fakeJobStore) UpdateAgentJobParameters(_ context.Context, userID, id uuid.UUID, patch models.AgentJobParametersPatch) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("prompt"); err != nil {
		return nil, err
	}
	prompt, defs, values := j.Prompt, j.Parameters, j.ParameterValues
	if patch.Prompt != nil {
		prompt = *patch.Prompt
	}
	if patch.Parameters != nil {
		defs = *patch.Parameters
	}
	if patch.ParameterValues != nil {
		values = *patch.ParameterValues
	}
	defs, values, err = params.Prepare(prompt, defs, values)
	if err != nil {
		return nil, err
	}
	j.Prompt, j.Parameters, j.ParameterValues = prompt, defs, values
	j.MissingParameters = params.Missing(defs, values)
	j.Status = params.StatusAfterSave(j.Status, len(j.MissingParameters) > 0)
	return j, nil
}

func (f *fakeJobStore) SetAgentJobChat(_ context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("thread"); err != nil {
		return nil, err
	}
	j.ChatID = chatID
	return j, nil
}

func (f *fakeJobStore) SetAgentJobOverrides(_ context.Context, userID, id uuid.UUID, patch models.SetAgentJobOverridesPatch) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("model"); err != nil {
		return nil, err
	}
	if patch.UpdateModel {
		j.ModelID = patch.ModelID
	}
	return j, nil
}

func (f *fakeJobStore) SetAgentJobFollowUserTimezone(_ context.Context, userID, id uuid.UUID, follow bool) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("follow_user_timezone"); err != nil {
		return nil, err
	}
	j.FollowUserTimezone = follow
	return j, nil
}

func (f *fakeJobStore) SetAgentJobNextRunAt(_ context.Context, userID, id uuid.UUID, next *time.Time) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("next_run_at"); err != nil {
		return nil, err
	}
	j.NextRunAt = next
	return j, nil
}

func (f *fakeJobStore) UpdateAgentJobSchedule(_ context.Context, userID, id uuid.UUID, u models.AgentJobScheduleUpdate) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if err := f.write("schedule"); err != nil {
		return nil, err
	}
	if f.scheduleErr != nil {
		return nil, f.scheduleErr
	}
	next := u.NextRunAt
	j.ScheduleInput, j.ScheduleType, j.Schedule, j.RunAt, j.Timezone, j.NextRunAt = u.ScheduleInput, u.ScheduleType, u.Schedule, u.RunAt, u.Timezone, next
	j.RepeatIntervalMinutes, j.RepeatMaxRuns = u.RepeatIntervalMinutes, u.RepeatMaxRuns
	if j.Status == models.AgentJobStatusComplete && next != nil {
		j.Status = models.AgentJobStatusActive
	}
	return j, nil
}

func (f *fakeJobStore) UpdateAgentJobStatus(_ context.Context, userID, id uuid.UUID, status models.AgentJobStatus, _ string) (*models.AgentJob, error) {
	j, err := f.job(userID, id)
	if err != nil {
		return nil, err
	}
	if missing := params.Missing(j.Parameters, j.ParameterValues); status == models.AgentJobStatusActive && len(missing) > 0 {
		return nil, fmt.Errorf("%w: %w", datastore.ErrAgentJobNeedsValues, &params.MissingError{Names: missing})
	}
	if err := f.write("status"); err != nil {
		return nil, err
	}
	j.Status = status
	return j, nil
}

func (f *fakeJobStore) AddAgentJobRitual(_ context.Context, userID, jobID, ritualID uuid.UUID) error {
	j, err := f.job(userID, jobID)
	if err != nil {
		return err
	}
	if err := f.write("add skill"); err != nil {
		return err
	}
	j.Rituals = append(j.Rituals, &models.Ritual{ID: ritualID})
	return nil
}

func (f *fakeJobStore) RemoveAgentJobRitual(_ context.Context, userID, jobID, ritualID uuid.UUID) error {
	j, err := f.job(userID, jobID)
	if err != nil {
		return err
	}
	if err := f.write("remove skill"); err != nil {
		return err
	}
	kept := j.Rituals[:0]
	for _, r := range j.Rituals {
		if r.ID != ritualID {
			kept = append(kept, r)
		}
	}
	j.Rituals = kept
	return nil
}

type jobUpdateFixture struct {
	store   *fakeJobStore
	chat    *models.Chat
	job     *models.AgentJob
	parsed  []string // schedule inputs the parser was asked to read
	tzs     []string
	models  map[string]uuid.UUID
	updater *agentJobUpdater
}

func newJobUpdateFixture(t *testing.T) *jobUpdateFixture {
	t.Helper()
	user := uuid.New()
	f := &jobUpdateFixture{
		store:  newFakeJobStore(user),
		chat:   &models.Chat{ID: uuid.New(), UserID: user},
		models: map[string]uuid.UUID{"claude-opus-5-5": uuid.New()},
	}
	title := "Morning check-in"
	f.job = &models.AgentJob{
		ID: uuid.New(), UserID: user, Title: &title, Prompt: "Ask how Gori slept",
		ScheduleInput: "every day at 8am", ScheduleType: models.AgentJobScheduleTypeCron,
		Timezone: "America/New_York", Status: models.AgentJobStatusActive,
	}
	f.store.jobs[f.job.ID] = f.job
	f.store.chats[f.chat.ID] = f.chat
	f.updater = &agentJobUpdater{
		store: f.store,
		parseSchedule: func(_ context.Context, _ uuid.UUID, input, tz string, now time.Time) (*models.AgentJobSchedulePreview, error) {
			f.parsed, f.tzs = append(f.parsed, input), append(f.tzs, tz)
			if input == "nonsense" {
				return nil, errors.New("could not understand that schedule")
			}
			cron := "0 9 * * *"
			next := now.Add(time.Hour)
			return &models.AgentJobSchedulePreview{ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &cron,
				Timezone: tz, HumanSummary: "Every day at 9:00 AM", NextRuns: []time.Time{next}}, nil
		},
		resolveModel: func(_ context.Context, ref string) (uuid.UUID, error) {
			if id, ok := f.models[ref]; ok {
				return id, nil
			}
			if ref == "database-away" {
				return uuid.Nil, errors.New("failed to list models: pq: connection refused")
			}
			return uuid.Nil, modelReferenceError("model \"gpt\" is ambiguous (2 prefix matches)")
		},
		resolveSkills: func(ctx context.Context, refs []string) ([]uuid.UUID, error) {
			var ids []uuid.UUID
			for _, ref := range refs {
				id, err := uuid.Parse(ref)
				if err != nil {
					return nil, fmt.Errorf("skill_ids names no skill of the user's: %q", ref)
				}
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
			found, err := f.store.GetRitualsByIDs(ctx, user, ids)
			if err != nil {
				return nil, errSkillsUnreadable
			}
			if len(found) != len(ids) {
				return nil, fmt.Errorf("skill_ids names no skill of the user's: %v", refs)
			}
			return ids, nil
		},
		logger: zap.NewNop(),
	}
	return f
}

func (f *jobUpdateFixture) run(t *testing.T, args string) updateAgentJobToolResult {
	t.Helper()
	out, err := f.updater.update(context.Background(), f.chat, []byte(args))
	require.NoError(t, err, "a bad argument is a result for the model, not a Go error")
	var res updateAgentJobToolResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res
}

func TestUpdateAgentJobChangesOnlyTheFieldsPassed(t *testing.T) {
	f := newJobUpdateFixture(t)

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"  Ask how Gori slept, and about the dream journal  "}`, f.job.ID))

	require.True(t, res.Success, res.Error)
	assert.Equal(t, []string{"prompt"}, res.Updated)
	assert.Equal(t, []string{"prompt"}, f.store.writes, "nothing else is written")
	assert.Equal(t, "Ask how Gori slept, and about the dream journal", f.job.Prompt)
	assert.Equal(t, "Morning check-in", res.Title, "the result shows the whole job as it now stands")
	assert.Equal(t, "every day at 8am", res.Schedule)
	assert.Empty(t, f.parsed, "the schedule was not re-read")
}

func TestUpdateAgentJobReschedulesInTheJobsTimezone(t *testing.T) {
	f := newJobUpdateFixture(t)

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"schedule_input":"every day at 9am"}`, f.job.ID))

	require.True(t, res.Success, res.Error)
	assert.Equal(t, []string{"America/New_York"}, f.tzs, "no client timezone: the job keeps its own")
	assert.Equal(t, "every day at 9am", f.job.ScheduleInput)
	assert.Equal(t, "Every day at 9:00 AM", res.HumanSummary)
	assert.NotNil(t, res.NextRunAt)
}

func TestUpdateAgentJobMovesTheJobToAnotherThread(t *testing.T) {
	f := newJobUpdateFixture(t)
	other := &models.Chat{ID: uuid.New(), UserID: f.chat.UserID}
	f.store.chats[other.ID] = other

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"thread_id":%q}`, f.job.ID, other.ID))
	require.True(t, res.Success, res.Error)
	require.NotNil(t, f.job.ChatID)
	assert.Equal(t, other.ID, *f.job.ChatID)
	assert.Equal(t, other.ID.String(), res.ThreadID)

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"thread_id":"current"}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, f.chat.ID, *f.job.ChatID)

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"thread_id":"new"}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Nil(t, f.job.ChatID, "a dedicated thread is made on the next run")
	assert.Contains(t, res.Note, "thread of its own")
}

func TestUpdateAgentJobRefusesThreadsItMayNotUse(t *testing.T) {
	f := newJobUpdateFixture(t)
	sandboxed := &models.Chat{ID: uuid.New(), UserID: f.chat.UserID, ContextScope: models.ContextScopeSandbox}
	f.store.chats[sandboxed.ID] = sandboxed
	someoneElses := uuid.New() // not in the store for this user

	for name, thread := range map[string]string{
		"not an id":      "the morning thread",
		"unknown":        uuid.NewString(),
		"someone else's": someoneElses.String(),
		"sandboxed":      sandboxed.ID.String(),
	} {
		t.Run(name, func(t *testing.T) {
			res := f.run(t, fmt.Sprintf(`{"job_id":%q,"thread_id":%q,"prompt":"changed"}`, f.job.ID, thread))
			assert.False(t, res.Success)
			assert.NotEmpty(t, res.Error)
			assert.Empty(t, f.store.writes, "a bad thread changes nothing, not even the other fields")
		})
	}
}

func TestUpdateAgentJobPausesAndResumes(t *testing.T) {
	f := newJobUpdateFixture(t)

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"status":"Paused"}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, models.AgentJobStatusPaused, f.job.Status)

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"status":"active"}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, models.AgentJobStatusActive, f.job.Status)
}

func TestUpdateAgentJobFollowsTheUsersTimezoneOnlyWhenAsked(t *testing.T) {
	f := newJobUpdateFixture(t)

	cron := "0 0 8 ? * *"
	f.job.Schedule = &cron
	f.job.EffectiveTimezone = "America/Los_Angeles" // as the store derives it once following

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"follow_user_timezone":true}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, []string{"follow_user_timezone"}, res.Updated)
	assert.Equal(t, []string{"follow_user_timezone", "next_run_at"}, f.store.writes, "the next run moves with the job")
	require.NotNil(t, res.NextRunAt)
	la, _ := time.LoadLocation("America/Los_Angeles")
	assert.Equal(t, 8, res.NextRunAt.In(la).Hour(), "the result shows the next run in the zone the job now runs in")
	assert.True(t, f.job.FollowUserTimezone)
	assert.True(t, res.FollowsUserTimezone)
	assert.Equal(t, "America/New_York", f.job.Timezone, "the job keeps its own timezone to return to")

	f.store.writes = nil
	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"Ask how Gori slept on the trip"}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, []string{"prompt"}, f.store.writes, "an update that leaves the flag out does not touch it")
	assert.True(t, f.job.FollowUserTimezone)

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"follow_user_timezone":false}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.False(t, f.job.FollowUserTimezone)
	assert.False(t, res.FollowsUserTimezone)
}

func TestUpdateAgentJobPausingWithANewScheduleLeavesItPaused(t *testing.T) {
	f := newJobUpdateFixture(t)
	f.job.Status = models.AgentJobStatusComplete

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"schedule_input":"every day at 9am","status":"paused"}`, f.job.ID))

	require.True(t, res.Success, res.Error)
	assert.Equal(t, models.AgentJobStatusPaused, f.job.Status)
	assert.Equal(t, []string{"schedule", "status"}, f.store.writes)
}

func TestUpdateAgentJobReplacesSkillsAndModel(t *testing.T) {
	f := newJobUpdateFixture(t)
	keep, drop, add := uuid.New(), uuid.New(), uuid.New()
	f.store.skills = map[uuid.UUID]bool{keep: true, drop: true, add: true}
	f.job.Rituals = []*models.Ritual{{ID: keep}, {ID: drop}}

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"skill_ids":[%q,%q,%q],"model_override":"claude-opus-5-5"}`, f.job.ID, keep, add, add))

	require.True(t, res.Success, res.Error)
	assert.ElementsMatch(t, []string{keep.String(), add.String()}, res.SkillIDs)
	assert.Equal(t, f.models["claude-opus-5-5"].String(), res.ModelID)

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"skill_ids":[],"model_override":""}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Empty(t, res.SkillIDs, "[] removes every skill")
	assert.Empty(t, res.ModelID, "\"\" goes back to the default model")
}

func TestUpdateAgentJobRefusesBadArgumentsWithoutWriting(t *testing.T) {
	f := newJobUpdateFixture(t)
	id := f.job.ID
	for name, args := range map[string]string{
		"not json":       `nope`,
		"no job id":      `{"prompt":"x"}`,
		"bad job id":     `{"job_id":"morning","prompt":"x"}`,
		"unknown job":    fmt.Sprintf(`{"job_id":%q,"prompt":"x"}`, uuid.New()),
		"nothing to do":  fmt.Sprintf(`{"job_id":%q}`, id),
		"empty prompt":   fmt.Sprintf(`{"job_id":%q,"prompt":"  "}`, id),
		"empty schedule": fmt.Sprintf(`{"job_id":%q,"schedule_input":""}`, id),
		"bad schedule":   fmt.Sprintf(`{"job_id":%q,"schedule_input":"nonsense","prompt":"x"}`, id),
		"bad status":     fmt.Sprintf(`{"job_id":%q,"status":"deleted"}`, id),
		"unknown model":  fmt.Sprintf(`{"job_id":%q,"model_override":"gpt-0","prompt":"x"}`, id),
		"bad skill id":   fmt.Sprintf(`{"job_id":%q,"skill_ids":["journal"]}`, id),
		"unknown skill":  fmt.Sprintf(`{"job_id":%q,"skill_ids":[%q],"prompt":"x"}`, id, uuid.New()),
	} {
		t.Run(name, func(t *testing.T) {
			res := f.run(t, args)
			assert.False(t, res.Success)
			assert.NotEmpty(t, res.Error)
			assert.Empty(t, f.store.writes)
		})
	}
}

// A failed skill change never costs the job a skill it had.
func TestUpdateAgentJobKeepsItsSkillsWhenANewOneCannotBeAttached(t *testing.T) {
	f := newJobUpdateFixture(t)
	old, add := uuid.New(), uuid.New()
	f.store.skills = map[uuid.UUID]bool{old: true, add: true}
	f.job.Rituals = []*models.Ritual{{ID: old}}
	args := fmt.Sprintf(`{"job_id":%q,"skill_ids":[%q]}`, f.job.ID, add)

	f.store.failOn = "check skills"
	res := f.run(t, args)
	assert.Contains(t, res.Error, "try again")
	assert.NotContains(t, res.Error, "10.0.0.5")
	assert.Empty(t, f.store.writes)

	f.store.failOn = "add skill"
	res = f.run(t, args)
	assert.Contains(t, res.Error, "skill_ids")
	require.Len(t, f.job.Rituals, 1)
	assert.Equal(t, old, f.job.Rituals[0].ID)
}

// The model can act on "ambiguous" by naming the model better; a database failure is not a missing
// model, and its text is not for the model to see.
func TestUpdateAgentJobSaysWhyAModelWasNotResolved(t *testing.T) {
	f := newJobUpdateFixture(t)
	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"model_override":"gpt"}`, f.job.ID))
	assert.Contains(t, res.Error, "ambiguous (2 prefix matches)")
	assert.NotContains(t, res.Error, "not found")

	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"model_override":"database-away"}`, f.job.ID))
	assert.Contains(t, res.Error, "try again")
	assert.NotContains(t, res.Error, "not found")
	assert.NotContains(t, res.Error, "connection refused")
	assert.Empty(t, f.store.writes)
}

func TestUpdateAgentJobSaysWhatChangedWhenALaterWriteFails(t *testing.T) {
	f := newJobUpdateFixture(t)
	f.store.failOn = "thread"

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"new","thread_id":"current"}`, f.job.ID))

	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "updated prompt")
	assert.Contains(t, res.Error, "thread_id")
	assert.NotContains(t, res.Error, "10.0.0.5", "datastore errors are not shown to the model")
}

func TestUpdateAgentJobIsRefusedInASandbox(t *testing.T) {
	f := newJobUpdateFixture(t)
	f.chat.ContextScope = models.ContextScopeSandbox

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"x"}`, f.job.ID))

	assert.False(t, res.Success)
	assert.Equal(t, sandboxedAgentJobNote, res.Error)
	assert.Empty(t, f.store.writes)
}

func TestResolveJobThread(t *testing.T) {
	f := newJobUpdateFixture(t)
	ctx := context.Background()

	for _, raw := range []string{"", "  ", "new", "NEW"} {
		got, err := resolveJobThread(ctx, f.store, f.chat, raw)
		require.NoError(t, err, raw)
		assert.Nil(t, got, "%q is a dedicated thread", raw)
	}
	got, err := resolveJobThread(ctx, f.store, f.chat, "Current")
	require.NoError(t, err)
	assert.Equal(t, f.chat.ID, *got)

	got, err = resolveJobThread(ctx, f.store, f.chat, f.chat.ID.String())
	require.NoError(t, err)
	assert.Equal(t, f.chat.ID, *got)

	_, err = resolveJobThread(ctx, failingChats{}, f.chat, uuid.NewString())
	assert.ErrorIs(t, err, errJobThreadLookup, "a datastore failure is told apart from a bad id")
}

type failingChats struct{}

func (failingChats) GetChat(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) {
	return nil, errors.New("pq: connection refused")
}

func TestUpdateAgentJobParameters(t *testing.T) {
	f := newJobUpdateFixture(t)

	// Define a parameter in the same call as the prompt that uses it: the job waits for a value.
	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"News on {{topics}} in {{region}}",
		"parameters":[{"name":"topics","type":"list"},{"name":"region","type":"single_select","options":["US","EU"]}],
		"parameter_values":[{"name":"region","value":"EU"}]}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, []string{"prompt", "parameters", "parameter_values"}, res.Updated)
	assert.Equal(t, string(models.AgentJobStatusNeedsValues), res.Status)
	assert.Equal(t, []string{"topics"}, res.MissingParameters)
	assert.Contains(t, res.Note, "topics")

	// Resuming is refused while a value is missing.
	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"status":"active"}`, f.job.ID))
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "missing: topics")

	// Setting the last value merges with the others and makes the job active again.
	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"parameter_values":[{"name":"topics","items":["AI","climate"]}]}`, f.job.ID))
	require.True(t, res.Success, res.Error)
	assert.Equal(t, string(models.AgentJobStatusActive), res.Status)
	assert.Empty(t, res.MissingParameters)
	assert.Equal(t, "EU", res.ParameterValues["region"].Text)
	assert.Equal(t, []string{"AI", "climate"}, res.ParameterValues["topics"].Items)

	// An undefined placeholder is reported and changes nothing.
	res = f.run(t, fmt.Sprintf(`{"job_id":%q,"prompt":"Now {{other}}"}`, f.job.ID))
	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "other")
	assert.Equal(t, "News on {{topics}} in {{region}}", f.job.Prompt)
}

func TestMergeJobParamValues(t *testing.T) {
	base := modeltypes.JobParameterValues{"a": modeltypes.TextValue("x"), "b": modeltypes.ListValue("y")}
	out, err := mergeJobParamValues(base, []jobParamValueArg{{Name: "a", Value: ptrTo("")}, {Name: "c", Items: &[]string{"z"}}})
	require.NoError(t, err)
	_, hasA := out["a"]
	assert.False(t, hasA, "an empty value clears the parameter")
	assert.Equal(t, []string{"y"}, out["b"].Items, "values not passed are kept")
	assert.Equal(t, []string{"z"}, out["c"].Items)
	assert.Equal(t, "x", base["a"].Text, "base is not modified")

	_, err = mergeJobParamValues(nil, []jobParamValueArg{{Name: "a", Value: ptrTo("x"), Items: &[]string{"y"}}})
	assert.Error(t, err)
}

func ptrTo[T any](v T) *T { return &v }

// A repeated job's result shows its series, so the model can say "3 of 5 runs done".
func TestUpdateAgentJobReportsARepeatSeries(t *testing.T) {
	f := newJobUpdateFixture(t)
	interval, runs := 30, 5
	f.job.ScheduleType = models.AgentJobScheduleTypeRepeat
	f.job.RepeatIntervalMinutes, f.job.RepeatMaxRuns, f.job.RepeatRunCount = &interval, &runs, 3

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"title":"Deploy watch"}`, f.job.ID))

	require.True(t, res.Success, res.Error)
	assert.Equal(t, models.AgentJobScheduleTypeRepeat, res.ScheduleType)
	require.NotNil(t, res.RepeatRunsDone)
	assert.Equal(t, 3, *res.RepeatRunsDone)
	assert.Equal(t, 5, *res.RepeatMaxRuns)
	assert.Equal(t, 30, *res.RepeatIntervalMinutes)
}

// Asking a series under way for no more runs than it has made comes back as the reason, not as a
// failed write.
func TestUpdateAgentJobPassesOnTheRepeatRunsDoneRefusal(t *testing.T) {
	f := newJobUpdateFixture(t)
	f.store.scheduleErr = &datastore.RepeatRunsDoneError{Done: 4}

	res := f.run(t, fmt.Sprintf(`{"job_id":%q,"schedule_input":"every hour, 3 times"}`, f.job.ID))

	assert.False(t, res.Success)
	assert.Contains(t, res.Error, "already run 4 times")
}

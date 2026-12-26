package scheduler

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// threadRecordingStore records the thread a job is given when it has none.
type threadRecordingStore struct {
	fakeDatastoreProvider
	created []models.Chat
	linked  *uuid.UUID
}

func (s *threadRecordingStore) CreateChat(_ context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error) {
	s.created = append(s.created, chat)
	chat.ID, chat.UserID = uuid.New(), userID
	return &chat, nil
}

func (s *threadRecordingStore) SetAgentJobChat(_ context.Context, userID, id uuid.UUID, chatID *uuid.UUID) (*models.AgentJob, error) {
	s.linked = chatID
	return &models.AgentJob{ID: id, UserID: userID, ChatID: chatID}, nil
}

// A job set to run in a thread (by the app, or by an agent's thread_id) runs there; no thread is
// made for it.
func TestResolveAgentJobChatUsesTheJobsThread(t *testing.T) {
	store := &threadRecordingStore{}
	m := &Manager{ds: store, logger: zap.NewNop()}
	thread := uuid.New()
	job := &models.AgentJob{ID: uuid.New(), UserID: uuid.New(), ChatID: &thread}

	got, _, err := m.resolveAgentJobChat(context.Background(), job.UserID, job.ID, job)

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, thread, *got)
	assert.Empty(t, store.created)
	assert.Nil(t, store.linked)
}

// A job without one (created with thread_id "new", or whose thread was deleted) gets a dedicated
// thread on its run, which it keeps.
func TestResolveAgentJobChatMakesAThreadForAJobWithoutOne(t *testing.T) {
	store := &threadRecordingStore{}
	m := &Manager{ds: store, logger: zap.NewNop()}
	title := "Morning check-in"
	job := &models.AgentJob{ID: uuid.New(), UserID: uuid.New(), Title: &title, Rituals: []*models.Ritual{{ID: uuid.New()}}}

	got, updated, err := m.resolveAgentJobChat(context.Background(), job.UserID, job.ID, job)

	require.NoError(t, err)
	require.Len(t, store.created, 1)
	assert.Equal(t, "[JOB]: Morning check-in", store.created[0].Name)
	require.NotNil(t, store.linked)
	assert.Equal(t, *store.linked, *got)
	assert.Equal(t, *got, *updated.ChatID)
	assert.Equal(t, job.Rituals, updated.Rituals, "the run keeps the job's skills")
}

// The run that makes a job's thread sends the job's skills, like every later one.
func TestFirstRunInANewThreadSendsTheJobsSkills(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	ctx := context.Background()
	f.client.UserPreference.Create().SetUserID(f.userID).ExecX(ctx) // CreateChat reads them
	runAt := time.Now().Add(-time.Second)
	job, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "once", ScheduleInput: "now", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive,
	})
	require.NoError(t, err)
	skill, err := f.ds.CreateRitual(ctx, f.userID, models.Ritual{Name: "Journal", Description: "Use when journaling.", Content: "Write it down."})
	require.NoError(t, err)
	require.NoError(t, f.ds.AddAgentJobRitual(ctx, f.userID, job.ID, skill.ID))

	m.executeAgentJob(ctx, f.userID, job.ID)

	assert.Equal(t, [][]uuid.UUID{{skill.ID}}, f.agent.skills)
}

// A one-off job rescheduled from inside its own run (the agent can do that) runs again at its new time.
func TestOneOffJobRescheduledDuringItsRunStaysScheduled(t *testing.T) {
	f := newRunLimitFixture(t)
	m, _ := f.manager(zap.NewNop())
	ctx := context.Background()
	runAt, tomorrow := time.Now().Add(-time.Second), time.Now().Add(24*time.Hour)
	thread := f.client.Chat.Create().SetName("thread").SetOwnerID(f.userID).SaveX(ctx)
	job, err := f.ds.CreateAgentJob(ctx, f.userID, models.AgentJob{
		Prompt: "once", ScheduleInput: "now", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &runAt, NextRunAt: &runAt,
		Timezone: "UTC", Status: models.AgentJobStatusActive, ChatID: &thread.ID,
	})
	require.NoError(t, err)
	f.agent.run = func(int) error {
		_, err := f.ds.UpdateAgentJobSchedule(ctx, f.userID, job.ID, models.AgentJobScheduleUpdate{
			ScheduleInput: "tomorrow", ScheduleType: models.AgentJobScheduleTypeAt, RunAt: &tomorrow, NextRunAt: &tomorrow, Timezone: "UTC",
		})
		return err
	}

	m.executeAgentJob(ctx, f.userID, job.ID)

	got, err := f.ds.GetAgentJob(ctx, f.userID, job.ID)
	require.NoError(t, err)
	assert.Equal(t, models.AgentJobStatusActive, got.Status)
	require.NotNil(t, got.NextRunAt)
	assert.WithinDuration(t, tomorrow, *got.NextRunAt, time.Second)
	assert.Equal(t, 1, got.RunCount)
	assert.NotNil(t, got.LastRunAt)
}

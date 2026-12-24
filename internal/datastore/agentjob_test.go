package datastore

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// alterChatsTableForAgentJobTests adds columns that exist in the real ent chats schema
// (ent/migrate/schema.go's ChatsColumns) but not in createMemoryImportTestSchema's chats
// table fixture. agentjob.go's WithChat() eager-load selects every chat column, so a missing
// column ("source" and friends) surfaces as a sqlite "no such column" error at query time.
func alterChatsTableForAgentJobTests(t *testing.T, db *sql.DB) {
	t.Helper()
	statements := []string{
		`ALTER TABLE chats ADD COLUMN source text`,
		`ALTER TABLE chats ADD COLUMN import_hash text`,
		`ALTER TABLE chats ADD COLUMN rehydration_state text`,
	}
	for _, stmt := range statements {
		_, err := db.Exec(stmt)
		require.NoError(t, err)
	}
}

func newAgentJobTestDatastore(t *testing.T) (*Datastore, func()) {
	t.Helper()
	return newTestDatastore(t, createMemoryImportTestSchema, createAccountBackupTestSchema, alterChatsTableForAgentJobTests)
}

func createAgentJobTestUser(t *testing.T, ds *Datastore) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := ds.dbClient.User.Create().
		SetID(id).
		SetUsername("job-" + id.String()[:8]).
		SetEmail("job-" + id.String()[:8] + "@example.com").
		SetPasswordHash("hash").
		Save(context.Background())
	require.NoError(t, err)
	return id
}

func createAgentJobTestModel(t *testing.T, ds *Datastore) uuid.UUID {
	t.Helper()
	m, err := ds.dbClient.Model.Create().
		SetName("model-" + uuid.NewString()[:8]).
		SetDisplayName("Test Model").
		SetDescription("test model").
		Save(context.Background())
	require.NoError(t, err)
	return m.ID
}

func createAgentJobTestPersonality(t *testing.T, ds *Datastore, userID uuid.UUID) uuid.UUID {
	t.Helper()
	now := time.Now().UTC()
	p, err := ds.dbClient.Personality.Create().
		SetName("Vix").
		SetSystemPrompt("system prompt").
		SetUserID(userID).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(context.Background())
	require.NoError(t, err)
	return p.ID
}

func createAgentJobTestChat(t *testing.T, ds *Datastore, userID, modelID uuid.UUID) uuid.UUID {
	t.Helper()
	now := time.Now().UTC()
	c, err := ds.dbClient.Chat.Create().
		SetName("Chat").
		SetOwnerID(userID).
		SetModelID(modelID).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(context.Background())
	require.NoError(t, err)
	return c.ID
}

func createAgentJobTestRitual(t *testing.T, ds *Datastore, userID uuid.UUID) uuid.UUID {
	t.Helper()
	now := time.Now().UTC()
	r, err := ds.dbClient.Ritual.Create().
		SetOwnerID(userID).
		SetName("Morning").
		SetDescription("desc").
		SetContent("content").
		SetHotkeys("").
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(context.Background())
	require.NoError(t, err)
	return r.ID
}

func baseAgentJobModel() models.AgentJob {
	return models.AgentJob{
		Prompt:        "do the thing",
		ScheduleInput: "daily",
		ScheduleType:  models.AgentJobScheduleTypeCron,
		Timezone:      "UTC",
		Status:        models.AgentJobStatusActive,
	}
}

func TestNormalizeAgentJobDatastoreUnexpectedError(t *testing.T) {
	require.NoError(t, normalizeAgentJobDatastoreUnexpectedError(nil))

	err := normalizeAgentJobDatastoreUnexpectedError(errors.New("boom"))
	require.ErrorIs(t, err, ErrInternalDatastore)
}

func TestToAgentJobModel_Nil(t *testing.T) {
	require.Nil(t, toAgentJobModel(nil))
}

// shouldReactivateAgentJobAfterScheduleSave already has direct unit coverage in
// agentjob_schedule_reactivate_test.go; the full UpdateAgentJobSchedule tests below
// exercise its effect end-to-end (status flips back to active).

func TestCreateAgentJob_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	personalityID := createAgentJobTestPersonality(t, ds, userID)
	chatID := createAgentJobTestChat(t, ds, userID, modelID)

	title := "Weekly digest"
	jobModel := baseAgentJobModel()
	jobModel.Title = &title
	jobModel.ChatID = &chatID
	jobModel.PersonalityID = &personalityID
	jobModel.ModelID = &modelID

	got, err := ds.CreateAgentJob(ctx, userID, jobModel)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, userID, got.UserID)
	require.NotNil(t, got.ChatID)
	require.Equal(t, chatID, *got.ChatID)
	require.NotNil(t, got.PersonalityID)
	require.Equal(t, personalityID, *got.PersonalityID)
	require.NotNil(t, got.ModelID)
	require.Equal(t, modelID, *got.ModelID)
	require.Equal(t, title, *got.Title)
	require.Equal(t, "do the thing", got.Prompt)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
}

func TestCreateAgentJob_UserNotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	_, err := ds.CreateAgentJob(context.Background(), uuid.New(), baseAgentJobModel())
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestCreateAgentJob_ChatNotOwnedByUser(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	chatID := createAgentJobTestChat(t, ds, otherUserID, modelID)

	jobModel := baseAgentJobModel()
	jobModel.ChatID = &chatID

	_, err := ds.CreateAgentJob(context.Background(), userID, jobModel)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestCreateAgentJob_ChatDoesNotExist(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	missingChatID := uuid.New()

	jobModel := baseAgentJobModel()
	jobModel.ChatID = &missingChatID

	_, err := ds.CreateAgentJob(context.Background(), userID, jobModel)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestCreateAgentJob_InvalidPersonalityOverride(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	missingPersonalityID := uuid.New()

	jobModel := baseAgentJobModel()
	jobModel.PersonalityID = &missingPersonalityID

	_, err := ds.CreateAgentJob(context.Background(), userID, jobModel)
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestCreateAgentJob_PersonalityOwnedByAnotherUser(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	personalityID := createAgentJobTestPersonality(t, ds, otherUserID)

	jobModel := baseAgentJobModel()
	jobModel.PersonalityID = &personalityID

	_, err := ds.CreateAgentJob(context.Background(), userID, jobModel)
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestCreateAgentJob_InvalidModelOverride(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	missingModelID := uuid.New()

	jobModel := baseAgentJobModel()
	jobModel.ModelID = &missingModelID

	_, err := ds.CreateAgentJob(context.Background(), userID, jobModel)
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestGetAgentJob_Found(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	got, err := ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, created.ID, got.ID)
	require.Equal(t, "do the thing", got.Prompt)
}

func TestGetAgentJob_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.GetAgentJob(context.Background(), userID, uuid.New())
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestGetAgentJob_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.GetAgentJob(ctx, otherUserID, created.ID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestListAgentJobs_UserScoping(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)

	_, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	_, err = ds.CreateAgentJob(ctx, otherUserID, baseAgentJobModel())
	require.NoError(t, err)

	resp, err := ds.ListAgentJobs(ctx, userID, 1, 10, models.AgentJobFilters{})
	require.NoError(t, err)
	require.Equal(t, 1, resp.TotalCount)
	require.Len(t, resp.Results, 1)
}

func TestListAgentJobs_FiltersAndPagination(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)

	active := baseAgentJobModel()
	active.Title = strPtr("Morning report")
	_, err := ds.CreateAgentJob(ctx, userID, active)
	require.NoError(t, err)

	paused := baseAgentJobModel()
	paused.Status = models.AgentJobStatusPaused
	paused.ScheduleType = models.AgentJobScheduleTypeAt
	paused.Title = strPtr("Evening cleanup")
	_, err = ds.CreateAgentJob(ctx, userID, paused)
	require.NoError(t, err)

	tests := []struct {
		name    string
		filters models.AgentJobFilters
		want    int
	}{
		{
			name:    "no filters returns all",
			filters: models.AgentJobFilters{},
			want:    2,
		},
		{
			name:    "status filter",
			filters: models.AgentJobFilters{Statuses: []models.AgentJobStatus{models.AgentJobStatusPaused}},
			want:    1,
		},
		{
			name:    "several statuses",
			filters: models.AgentJobFilters{Statuses: []models.AgentJobStatus{models.AgentJobStatusPaused, models.AgentJobStatusActive}},
			want:    2,
		},
		{
			name:    "schedule type filter",
			filters: models.AgentJobFilters{ScheduleType: scheduleTypePtr(models.AgentJobScheduleTypeAt)},
			want:    1,
		},
		{
			name:    "query filter matches title case-insensitively",
			filters: models.AgentJobFilters{Query: strPtr("morning")},
			want:    1,
		},
		{
			name:    "query filter with no match",
			filters: models.AgentJobFilters{Query: strPtr("nonexistent")},
			want:    0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := ds.ListAgentJobs(ctx, userID, 1, 10, tc.filters)
			require.NoError(t, err)
			require.Equal(t, tc.want, resp.TotalCount)
			require.Len(t, resp.Results, tc.want)
		})
	}

	// Pagination: page size 1 should split the 2 unfiltered results across 2 pages.
	page1, err := ds.ListAgentJobs(ctx, userID, 1, 1, models.AgentJobFilters{})
	require.NoError(t, err)
	require.Equal(t, 2, page1.TotalCount)
	require.Len(t, page1.Results, 1)
	require.Equal(t, 1, page1.Page)

	page2, err := ds.ListAgentJobs(ctx, userID, 2, 1, models.AgentJobFilters{})
	require.NoError(t, err)
	require.Equal(t, 2, page2.TotalCount)
	require.Len(t, page2.Results, 1)
	require.Equal(t, 2, page2.Page)

	// Invalid pageNum/pageSize fall back to defaults (page 1, size 10).
	fallback, err := ds.ListAgentJobs(ctx, userID, 0, 0, models.AgentJobFilters{})
	require.NoError(t, err)
	require.Equal(t, 1, fallback.Page)
	require.Len(t, fallback.Results, 2)
}

func strPtr(s string) *string { return &s }

func statusPtr(s models.AgentJobStatus) *models.AgentJobStatus { return &s }

func scheduleTypePtr(s models.AgentJobScheduleType) *models.AgentJobScheduleType { return &s }

func TestUpdateAgentJobSchedule_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	schedule := "0 9 * * *"
	runAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	nextRunAt := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)

	got, err := ds.UpdateAgentJobSchedule(ctx, userID, created.ID, models.AgentJobScheduleUpdate{ScheduleInput: "daily at 9am", ScheduleType: models.AgentJobScheduleTypeCron, Schedule: &schedule, RunAt: &runAt, Timezone: "America/New_York", NextRunAt: &nextRunAt})
	require.NoError(t, err)
	require.Equal(t, "daily at 9am", got.ScheduleInput)
	require.Equal(t, schedule, *got.Schedule)
	require.WithinDuration(t, runAt, *got.RunAt, time.Second)
	require.WithinDuration(t, nextRunAt, *got.NextRunAt, time.Second)
	require.Equal(t, "America/New_York", got.Timezone)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
}

func TestUpdateAgentJobSchedule_ClearsScheduleRunAtNextRunAt(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	schedule := "0 9 * * *"
	runAt := time.Now().Add(time.Hour)
	nextRunAt := time.Now().Add(2 * time.Hour)
	jobModel := baseAgentJobModel()
	jobModel.Schedule = &schedule
	jobModel.RunAt = &runAt
	jobModel.NextRunAt = &nextRunAt
	created, err := ds.CreateAgentJob(ctx, userID, jobModel)
	require.NoError(t, err)

	got, err := ds.UpdateAgentJobSchedule(ctx, userID, created.ID, models.AgentJobScheduleUpdate{ScheduleInput: "once", ScheduleType: models.AgentJobScheduleTypeAt, Schedule: nil, RunAt: nil, Timezone: "UTC", NextRunAt: nil})
	require.NoError(t, err)
	require.Nil(t, got.Schedule)
	require.Nil(t, got.RunAt)
	require.Nil(t, got.NextRunAt)
}

func TestUpdateAgentJobSchedule_ReactivatesTerminalJobWithNextRun(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	jobModel := baseAgentJobModel()
	jobModel.Status = models.AgentJobStatusFailed
	jobModel.LastError = "boom"
	created, err := ds.CreateAgentJob(ctx, userID, jobModel)
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusFailed, created.Status)

	nextRunAt := time.Now().Add(time.Hour)
	got, err := ds.UpdateAgentJobSchedule(ctx, userID, created.ID, models.AgentJobScheduleUpdate{ScheduleInput: "daily", ScheduleType: models.AgentJobScheduleTypeCron, Schedule: nil, RunAt: nil, Timezone: "UTC", NextRunAt: &nextRunAt})
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
	require.Empty(t, got.LastError)
}

func TestUpdateAgentJobSchedule_TerminalJobWithoutNextRunStaysTerminal(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	jobModel := baseAgentJobModel()
	jobModel.Status = models.AgentJobStatusComplete
	created, err := ds.CreateAgentJob(ctx, userID, jobModel)
	require.NoError(t, err)

	got, err := ds.UpdateAgentJobSchedule(ctx, userID, created.ID, models.AgentJobScheduleUpdate{ScheduleInput: "once", ScheduleType: models.AgentJobScheduleTypeAt, Schedule: nil, RunAt: nil, Timezone: "UTC", NextRunAt: nil})
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusComplete, got.Status)
}

func TestUpdateAgentJobSchedule_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.UpdateAgentJobSchedule(context.Background(), userID, uuid.New(), models.AgentJobScheduleUpdate{ScheduleInput: "daily", ScheduleType: models.AgentJobScheduleTypeCron, Schedule: nil, RunAt: nil, Timezone: "UTC", NextRunAt: nil})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobSchedule_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.UpdateAgentJobSchedule(ctx, otherUserID, created.ID, models.AgentJobScheduleUpdate{ScheduleInput: "daily", ScheduleType: models.AgentJobScheduleTypeCron, Schedule: nil, RunAt: nil, Timezone: "UTC", NextRunAt: nil})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobStatus_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	got, err := ds.UpdateAgentJobStatus(ctx, userID, created.ID, models.AgentJobStatusFailed, "it broke")
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusFailed, got.Status)
	require.Equal(t, "it broke", got.LastError)

	// Clearing lastError with an empty string.
	got, err = ds.UpdateAgentJobStatus(ctx, userID, created.ID, models.AgentJobStatusActive, "")
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusActive, got.Status)
	require.Empty(t, got.LastError)
}

func TestUpdateAgentJobStatus_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.UpdateAgentJobStatus(context.Background(), userID, uuid.New(), models.AgentJobStatusPaused, "")
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobStatus_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.UpdateAgentJobStatus(ctx, otherUserID, created.ID, models.AgentJobStatusPaused, "")
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobTitle_SetAndClear(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	title := "  My Job  "
	got, err := ds.UpdateAgentJobTitle(ctx, userID, created.ID, &title)
	require.NoError(t, err)
	require.NotNil(t, got.Title)
	require.Equal(t, "My Job", *got.Title)

	got, err = ds.UpdateAgentJobTitle(ctx, userID, created.ID, nil)
	require.NoError(t, err)
	require.Nil(t, got.Title)

	// Whitespace-only title also clears.
	blank := "   "
	got, err = ds.UpdateAgentJobTitle(ctx, userID, created.ID, &blank)
	require.NoError(t, err)
	require.Nil(t, got.Title)
}

func TestUpdateAgentJobTitle_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.UpdateAgentJobTitle(context.Background(), userID, uuid.New(), strPtr("x"))
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobTitle_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.UpdateAgentJobTitle(ctx, otherUserID, created.ID, strPtr("x"))
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobParameters_PromptHappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	got, err := ds.UpdateAgentJobParameters(ctx, userID, created.ID, models.AgentJobParametersPatch{Prompt: ptr("new prompt")})
	require.NoError(t, err)
	require.Equal(t, "new prompt", got.Prompt)
}

func TestUpdateAgentJobParameters_PromptNotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.UpdateAgentJobParameters(context.Background(), userID, uuid.New(), models.AgentJobParametersPatch{Prompt: ptr("p")})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestUpdateAgentJobParameters_PromptWrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.UpdateAgentJobParameters(ctx, otherUserID, created.ID, models.AgentJobParametersPatch{Prompt: ptr("p")})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestSetAgentJobChat_SetAndClear(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	chatID := createAgentJobTestChat(t, ds, userID, modelID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	got, err := ds.SetAgentJobChat(ctx, userID, created.ID, &chatID)
	require.NoError(t, err)
	require.NotNil(t, got.ChatID)
	require.Equal(t, chatID, *got.ChatID)

	got, err = ds.SetAgentJobChat(ctx, userID, created.ID, nil)
	require.NoError(t, err)
	require.Nil(t, got.ChatID)
}

func TestSetAgentJobChat_ChatNotOwned(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	chatID := createAgentJobTestChat(t, ds, otherUserID, modelID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.SetAgentJobChat(ctx, userID, created.ID, &chatID)
	require.ErrorIs(t, err, ErrChatNotFound)
}

func TestSetAgentJobChat_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.SetAgentJobChat(context.Background(), userID, uuid.New(), nil)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestSetAgentJobChat_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.SetAgentJobChat(ctx, otherUserID, created.ID, nil)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestValidateAgentJobOverrideIDs(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	personalityID := createAgentJobTestPersonality(t, ds, userID)
	otherPersonalityID := createAgentJobTestPersonality(t, ds, otherUserID)
	modelID := createAgentJobTestModel(t, ds)
	missingID := uuid.New()

	tests := []struct {
		name    string
		patch   models.SetAgentJobOverridesPatch
		wantErr error
	}{
		{
			name:    "no-op patch is valid",
			patch:   models.SetAgentJobOverridesPatch{},
			wantErr: nil,
		},
		{
			name:    "valid personality owned by user",
			patch:   models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: &personalityID},
			wantErr: nil,
		},
		{
			name:    "clearing personality (nil id) is valid",
			patch:   models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: nil},
			wantErr: nil,
		},
		{
			name:    "personality not owned by user is invalid",
			patch:   models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: &otherPersonalityID},
			wantErr: ErrInvalidRequestBody,
		},
		{
			name:    "personality does not exist is invalid",
			patch:   models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: &missingID},
			wantErr: ErrInvalidRequestBody,
		},
		{
			name:    "valid model",
			patch:   models.SetAgentJobOverridesPatch{UpdateModel: true, ModelID: &modelID},
			wantErr: nil,
		},
		{
			name:    "clearing model (nil id) is valid",
			patch:   models.SetAgentJobOverridesPatch{UpdateModel: true, ModelID: nil},
			wantErr: nil,
		},
		{
			name:    "model does not exist is invalid",
			patch:   models.SetAgentJobOverridesPatch{UpdateModel: true, ModelID: &missingID},
			wantErr: ErrInvalidRequestBody,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := ds.dbClient.Tx(ctx)
			require.NoError(t, err)
			defer tx.Rollback()

			err = validateAgentJobOverrideIDs(ctx, tx, userID, tc.patch)
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantErr)
			}
		})
	}
}

// A model of another account's own connection exists, but is not one this user can pick.
func TestAgentJobRejectsAnotherAccountsConnectionModel(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID, otherUserID := createAgentJobTestUser(t, ds), createAgentJobTestUser(t, ds)
	conn := ds.dbClient.ProviderConnection.Create().SetUserID(otherUserID).SetPreset("ollama").SetName("theirs").SaveX(ctx)
	theirs := ds.dbClient.Model.Create().SetName("theirs").SetDisplayName("Theirs").SetDescription("").SetConnectionID(conn.ID).SaveX(ctx)

	job := baseAgentJobModel()
	created, err := ds.CreateAgentJob(ctx, userID, job)
	require.NoError(t, err)
	_, err = ds.SetAgentJobOverrides(ctx, userID, created.ID, models.SetAgentJobOverridesPatch{UpdateModel: true, ModelID: &theirs.ID})
	require.ErrorIs(t, err, ErrInvalidRequestBody)

	job.ModelID = &theirs.ID
	_, err = ds.CreateAgentJob(ctx, userID, job)
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

// The check before an update finds what the writes would refuse, and changes nothing itself.
func TestCheckAgentJobUpdate(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID, otherUserID := createAgentJobTestUser(t, ds), createAgentJobTestUser(t, ds)
	mine := ds.dbClient.Chat.Create().SetName("mine").SetOwnerID(userID).SaveX(ctx).ID
	theirs := ds.dbClient.Chat.Create().SetName("theirs").SetOwnerID(otherUserID).SaveX(ctx).ID
	myPersonality := createAgentJobTestPersonality(t, ds, userID)
	theirPersonality := createAgentJobTestPersonality(t, ds, otherUserID)
	model := createAgentJobTestModel(t, ds)
	missing := uuid.New()

	now := time.Now().UTC().Truncate(time.Second)
	repeat := func(runs int) *models.AgentJobScheduleUpdate {
		sched := repeatScheduleUpdate(30, runs, now)
		return &sched
	}
	job, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	job, err = ds.UpdateAgentJobSchedule(ctx, userID, job.ID, *repeat(5))
	require.NoError(t, err)
	for range 2 {
		job, err = ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *job, RunAt: now, NextRunAt: job.NextRunAt})
		require.NoError(t, err)
	}

	for _, tc := range []struct {
		name  string
		owner uuid.UUID
		check models.AgentJobUpdateCheck
		want  error
	}{
		{name: "nothing to check", owner: userID},
		{name: "all allowed", owner: userID, check: models.AgentJobUpdateCheck{
			ChatID:    &mine,
			Overrides: models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: &myPersonality, UpdateModel: true, ModelID: &model},
			Schedule:  repeat(3),
		}},
		{name: "another user's job", owner: otherUserID, want: ErrAgentJobNotFound},
		{name: "another user's thread", owner: userID, check: models.AgentJobUpdateCheck{ChatID: &theirs}, want: ErrChatNotFound},
		{name: "another user's personality", owner: userID,
			check: models.AgentJobUpdateCheck{Overrides: models.SetAgentJobOverridesPatch{UpdatePersonality: true, PersonalityID: &theirPersonality}}, want: ErrInvalidRequestBody},
		{name: "a missing model", owner: userID,
			check: models.AgentJobUpdateCheck{Overrides: models.SetAgentJobOverridesPatch{UpdateModel: true, ModelID: &missing}}, want: ErrInvalidRequestBody},
		{name: "a series that has had its runs", owner: userID, check: models.AgentJobUpdateCheck{Schedule: repeat(2)}, want: ErrAgentJobRepeatRunsDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ds.CheckAgentJobUpdate(ctx, tc.owner, job.ID, tc.check)
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
			after, err := ds.GetAgentJob(ctx, userID, job.ID)
			require.NoError(t, err)
			require.Equal(t, job, after)
		})
	}
}

func TestSetAgentJobOverrides_NoFieldsRequested(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.SetAgentJobOverrides(context.Background(), userID, uuid.New(), models.SetAgentJobOverridesPatch{})
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestSetAgentJobOverrides_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	personalityID := createAgentJobTestPersonality(t, ds, userID)
	modelID := createAgentJobTestModel(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	got, err := ds.SetAgentJobOverrides(ctx, userID, created.ID, models.SetAgentJobOverridesPatch{
		UpdatePersonality: true,
		PersonalityID:     &personalityID,
		UpdateModel:       true,
		ModelID:           &modelID,
	})
	require.NoError(t, err)
	require.NotNil(t, got.PersonalityID)
	require.Equal(t, personalityID, *got.PersonalityID)
	require.NotNil(t, got.ModelID)
	require.Equal(t, modelID, *got.ModelID)

	// Per the SetAgentJobOverridesPatch doc comment, the Update flag set with a nil ID clears
	// the override rather than leaving the existing value untouched.
	got, err = ds.SetAgentJobOverrides(ctx, userID, created.ID, models.SetAgentJobOverridesPatch{
		UpdatePersonality: true,
		UpdateModel:       true,
	})
	require.NoError(t, err)
	require.Nil(t, got.PersonalityID)
	require.Nil(t, got.ModelID)
}

func TestSetAgentJobOverrides_InvalidPersonality(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	otherPersonalityID := createAgentJobTestPersonality(t, ds, otherUserID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.SetAgentJobOverrides(ctx, userID, created.ID, models.SetAgentJobOverridesPatch{
		UpdatePersonality: true,
		PersonalityID:     &otherPersonalityID,
	})
	require.ErrorIs(t, err, ErrInvalidRequestBody)
}

func TestSetAgentJobOverrides_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	_, err := ds.SetAgentJobOverrides(context.Background(), userID, uuid.New(), models.SetAgentJobOverridesPatch{
		UpdateModel: true,
		ModelID:     &modelID,
	})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestSetAgentJobOverrides_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	modelID := createAgentJobTestModel(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.SetAgentJobOverrides(ctx, otherUserID, created.ID, models.SetAgentJobOverridesPatch{
		UpdateModel: true,
		ModelID:     &modelID,
	})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestDeleteAgentJob_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	require.NoError(t, ds.DeleteAgentJob(ctx, userID, created.ID))

	_, err = ds.GetAgentJob(ctx, userID, created.ID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestDeleteAgentJob_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	err := ds.DeleteAgentJob(context.Background(), userID, uuid.New())
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestDeleteAgentJob_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.DeleteAgentJob(ctx, otherUserID, created.ID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)

	// The job should still be there for its actual owner.
	_, err = ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
}

func TestListAgentJobsForScheduler_ReturnsAllUsersJobs(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)

	created1, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	created2, err := ds.CreateAgentJob(ctx, otherUserID, baseAgentJobModel())
	require.NoError(t, err)

	jobs, err := ds.ListAgentJobsForScheduler(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 2)

	ids := []uuid.UUID{jobs[0].ID, jobs[1].ID}
	require.Contains(t, ids, created1.ID)
	require.Contains(t, ids, created2.ID)
}

// Only active jobs have a trigger, and finished ones pile up, so the scheduler is not sent the rest.
func TestListAgentJobsForScheduler_OnlyActiveJobs(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createAgentJobTestUser(t, ds)

	var activeID uuid.UUID
	for _, status := range []models.AgentJobStatus{models.AgentJobStatusActive, models.AgentJobStatusPaused, models.AgentJobStatusComplete, models.AgentJobStatusFailed} {
		job, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
		require.NoError(t, err)
		_, err = ds.UpdateAgentJobStatus(ctx, userID, job.ID, status, "")
		require.NoError(t, err)
		if status == models.AgentJobStatusActive {
			activeID = job.ID
		}
	}

	jobs, err := ds.ListAgentJobsForScheduler(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.Equal(t, activeID, jobs[0].ID)
}

func TestListAgentJobsForScheduler_Empty(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	jobs, err := ds.ListAgentJobsForScheduler(context.Background())
	require.NoError(t, err)
	require.Empty(t, jobs)
}

func TestRecordAgentJobRun_SuccessUpdatesRunMetadata(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	require.Equal(t, 0, created.RunCount)

	lastRunAt := time.Now().UTC().Truncate(time.Second)
	nextRunAt := lastRunAt.Add(24 * time.Hour)

	got, err := ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *created, RunAt: lastRunAt, NextRunAt: &nextRunAt})
	require.NoError(t, err)
	require.Equal(t, 1, got.RunCount)
	require.NotNil(t, got.LastRunAt)
	require.WithinDuration(t, lastRunAt, *got.LastRunAt, time.Second)
	require.NotNil(t, got.NextRunAt)
	require.WithinDuration(t, nextRunAt, *got.NextRunAt, time.Second)
	require.Empty(t, got.LastError)
	require.Equal(t, models.AgentJobStatusActive, got.Status)

	// A second run increments the count again and can clear next_run_at.
	got, err = ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *created, RunAt: lastRunAt})
	require.NoError(t, err)
	require.Equal(t, 2, got.RunCount)
	require.Nil(t, got.NextRunAt)
}

func TestRecordAgentJobRun_ErrorAndStatusChange(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	newStatus := models.AgentJobStatusFailed
	got, err := ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *created, RunAt: time.Now(), Error: "provider timeout", Status: &newStatus})
	require.NoError(t, err)
	require.Equal(t, models.AgentJobStatusFailed, got.Status)
	require.Equal(t, "provider timeout", got.LastError)
}

func TestRecordAgentJobRun_NotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.RecordAgentJobRun(context.Background(), userID, models.AgentJobRunRecord{Job: models.AgentJob{ID: uuid.New()}, RunAt: time.Now()})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestRecordAgentJobRun_WrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	_, err = ds.RecordAgentJobRun(ctx, otherUserID, models.AgentJobRunRecord{Job: *created, RunAt: time.Now()})
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestAddAgentJobRitual_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	require.NoError(t, ds.AddAgentJobRitual(ctx, userID, created.ID, ritualID))

	got, err := ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Len(t, got.Rituals, 1)
	require.Equal(t, ritualID, got.Rituals[0].ID)
}

// Every write returns the job with its skills: the API answers an edit with this model, and the
// scheduler reads it.
func TestAgentJobWritesReturnTheJobsSkills(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddAgentJobRitual(ctx, userID, created.ID, ritualID))
	title, next := "Renamed", time.Now().UTC().Add(time.Hour)

	for name, write := range map[string]func() (*models.AgentJob, error){
		"chat":  func() (*models.AgentJob, error) { return ds.SetAgentJobChat(ctx, userID, created.ID, nil) },
		"title": func() (*models.AgentJob, error) { return ds.UpdateAgentJobTitle(ctx, userID, created.ID, &title) },
		"status": func() (*models.AgentJob, error) {
			return ds.UpdateAgentJobStatus(ctx, userID, created.ID, models.AgentJobStatusPaused, "")
		},
		"next run": func() (*models.AgentJob, error) { return ds.SetAgentJobNextRunAt(ctx, userID, created.ID, &next) },
		"overrides": func() (*models.AgentJob, error) {
			return ds.SetAgentJobOverrides(ctx, userID, created.ID, models.SetAgentJobOverridesPatch{UpdateModel: true})
		},
		"schedule": func() (*models.AgentJob, error) {
			return ds.UpdateAgentJobSchedule(ctx, userID, created.ID, repeatScheduleUpdate(30, 5, next))
		},
	} {
		got, err := write()
		require.NoError(t, err, name)
		require.Len(t, got.Rituals, 1, name)
		require.Equal(t, ritualID, got.Rituals[0].ID, name)
	}
}

// A skill attached to a second job stays on the first (ADR 0x035 §11; the edge used to be a
// FK column on rituals).
func TestAddAgentJobRitual_SharesRitualAcrossJobs(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)
	first, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	second, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	require.NoError(t, ds.AddAgentJobRitual(ctx, userID, first.ID, ritualID))
	require.NoError(t, ds.AddAgentJobRitual(ctx, userID, second.ID, ritualID))

	for _, id := range []uuid.UUID{first.ID, second.ID} {
		got, err := ds.GetAgentJob(ctx, userID, id)
		require.NoError(t, err)
		require.Len(t, got.Rituals, 1)
		require.Equal(t, ritualID, got.Rituals[0].ID)
	}

	require.NoError(t, ds.RemoveAgentJobRitual(ctx, userID, second.ID, ritualID))
	got, err := ds.GetAgentJob(ctx, userID, first.ID)
	require.NoError(t, err)
	require.Len(t, got.Rituals, 1)
}

func TestAddAgentJobRitual_JobNotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)

	err := ds.AddAgentJobRitual(context.Background(), userID, uuid.New(), ritualID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestAddAgentJobRitual_JobWrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, otherUserID)
	created, err := ds.CreateAgentJob(ctx, otherUserID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.AddAgentJobRitual(ctx, userID, created.ID, ritualID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestAddAgentJobRitual_RitualNotOwned(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, otherUserID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.AddAgentJobRitual(ctx, userID, created.ID, ritualID)
	require.ErrorIs(t, err, ErrRitualNotFound)
}

func TestAddAgentJobRitual_RitualDoesNotExist(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.AddAgentJobRitual(ctx, userID, created.ID, uuid.New())
	require.ErrorIs(t, err, ErrRitualNotFound)
}

func TestRemoveAgentJobRitual_HappyPath(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	require.NoError(t, ds.AddAgentJobRitual(ctx, userID, created.ID, ritualID))

	require.NoError(t, ds.RemoveAgentJobRitual(ctx, userID, created.ID, ritualID))

	got, err := ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Empty(t, got.Rituals)
}

func TestRemoveAgentJobRitual_JobNotFound(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()

	userID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, userID)

	err := ds.RemoveAgentJobRitual(context.Background(), userID, uuid.New(), ritualID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestRemoveAgentJobRitual_JobWrongOwner(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, otherUserID)
	created, err := ds.CreateAgentJob(ctx, otherUserID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.RemoveAgentJobRitual(ctx, userID, created.ID, ritualID)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestRemoveAgentJobRitual_RitualNotOwned(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	otherUserID := createAgentJobTestUser(t, ds)
	ritualID := createAgentJobTestRitual(t, ds, otherUserID)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.RemoveAgentJobRitual(ctx, userID, created.ID, ritualID)
	require.ErrorIs(t, err, ErrRitualNotFound)
}

func TestRemoveAgentJobRitual_RitualDoesNotExist(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	err = ds.RemoveAgentJobRitual(ctx, userID, created.ID, uuid.New())
	require.ErrorIs(t, err, ErrRitualNotFound)
}

func TestAgentJob_FollowUserTimezoneRunsInOwnersCurrentTimezone(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	job := baseAgentJobModel()
	job.Timezone = "America/New_York"
	created, err := ds.CreateAgentJob(ctx, userID, job)
	require.NoError(t, err)
	require.False(t, created.FollowUserTimezone)
	require.Equal(t, "America/New_York", created.EffectiveTimezone)

	report, err := ds.SetUserCurrentTimezone(ctx, userID, "America/Los_Angeles")
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	// Not following: the owner's current timezone does not move the job.
	got, err := ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, "America/New_York", got.EffectiveTimezone)

	got, err = ds.SetAgentJobFollowUserTimezone(ctx, userID, created.ID, true)
	require.NoError(t, err)
	require.True(t, got.FollowUserTimezone)
	require.Equal(t, "America/New_York", got.Timezone)
	require.Equal(t, "America/Los_Angeles", got.EffectiveTimezone)

	jobs, err := ds.ListAgentJobsForScheduler(ctx)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.Equal(t, "America/Los_Angeles", jobs[0].ScheduleTimezone())

	_, err = ds.SetAgentJobFollowUserTimezone(ctx, createAgentJobTestUser(t, ds), created.ID, false)
	require.ErrorIs(t, err, ErrAgentJobNotFound)
}

func TestAgentJob_FollowUserTimezoneWithoutAReportedTimezoneKeepsJobTimezone(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	job := baseAgentJobModel()
	job.Timezone = "America/New_York"
	job.FollowUserTimezone = true
	created, err := ds.CreateAgentJob(ctx, userID, job)
	require.NoError(t, err)
	require.True(t, created.FollowUserTimezone)
	require.Equal(t, "America/New_York", created.EffectiveTimezone)
}

func TestRecordAgentJobRun_StoresRunTimezone(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)
	require.Nil(t, created.LastRunTimezone)

	got, err := ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *created, RunAt: time.Now(), Timezone: "America/Los_Angeles"})
	require.NoError(t, err)
	require.NotNil(t, got.LastRunTimezone)
	require.Equal(t, "America/Los_Angeles", *got.LastRunTimezone)

	// "" leaves the stored timezone alone.
	got, err = ds.RecordAgentJobRun(ctx, userID, models.AgentJobRunRecord{Job: *created, RunAt: time.Now()})
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", *got.LastRunTimezone)
}

func TestSetAgentJobNextRunAt(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	created, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel())
	require.NoError(t, err)

	next := time.Now().UTC().Add(3 * time.Hour).Truncate(time.Second)
	got, err := ds.SetAgentJobNextRunAt(ctx, userID, created.ID, &next)
	require.NoError(t, err)
	require.NotNil(t, got.NextRunAt)
	require.WithinDuration(t, next, *got.NextRunAt, time.Second)

	got, err = ds.SetAgentJobNextRunAt(ctx, userID, created.ID, nil)
	require.NoError(t, err)
	require.Nil(t, got.NextRunAt)
}

func TestSetUserCurrentTimezone(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)

	report, err := ds.SetUserCurrentTimezone(ctx, userID, " America/Los_Angeles ")
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	report, err = ds.SetUserCurrentTimezone(ctx, userID, "America/Los_Angeles")
	require.NoError(t, err, "reporting the same timezone again is not a change")
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	u, err := ds.dbClient.User.Get(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", u.CurrentTimezone)
	require.Empty(t, u.CurrentTimezoneChanges, "a first report is not a change of zone")

	_, err = ds.SetUserCurrentTimezone(ctx, userID, "Mars/Olympus_Mons")
	require.ErrorIs(t, err, ErrInvalidTimezone)
	_, err = ds.SetUserCurrentTimezone(ctx, userID, "Local")
	require.ErrorIs(t, err, ErrInvalidTimezone, "Local is the server's zone, not an IANA name")
	_, err = ds.SetUserCurrentTimezone(ctx, userID, "")
	require.ErrorIs(t, err, ErrInvalidTimezone)
	_, err = ds.SetUserCurrentTimezone(ctx, uuid.New(), "America/Chicago")
	require.ErrorIs(t, err, ErrUserNotFound)
}

func TestSetUserCurrentTimezoneAt_AppliesReportsInTheOrderTheyWereMade(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createAgentJobTestUser(t, ds)

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	report, err := ds.SetUserCurrentTimezoneAt(ctx, userID, "America/New_York", base)
	require.NoError(t, err)
	require.Equal(t, "America/New_York", report.CurrentTimezone)

	report, err = ds.SetUserCurrentTimezoneAt(ctx, userID, "America/Los_Angeles", base.Add(10*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	// A report made between the two arrives last (a slow request): it must not undo the newer one,
	// and the answer names the zone the API kept so the browser reports again later.
	report, err = ds.SetUserCurrentTimezoneAt(ctx, userID, "Europe/London", base.Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	// A same-zone report still becomes the newest, so an older different zone can't replace it.
	_, err = ds.SetUserCurrentTimezoneAt(ctx, userID, "America/Los_Angeles", base.Add(20*time.Minute))
	require.NoError(t, err)
	report, err = ds.SetUserCurrentTimezoneAt(ctx, userID, "Asia/Tokyo", base.Add(15*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)

	// A clock ahead of the server's counts as now, so it can't lock out later reports.
	_, err = ds.SetUserCurrentTimezoneAt(ctx, userID, "America/Chicago", time.Now().Add(24*time.Hour))
	require.NoError(t, err)
	report, err = ds.SetUserCurrentTimezone(ctx, userID, "America/Denver")
	require.NoError(t, err)
	require.Equal(t, "America/Denver", report.CurrentTimezone)

	u, err := ds.dbClient.User.Get(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, "America/Denver", u.CurrentTimezone)
	require.NotNil(t, u.CurrentTimezoneReportedAt)
}

func TestSetUserCurrentTimezone_FlappingPausesFollowing(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	job := baseAgentJobModel()
	job.Timezone = "America/New_York"
	job.FollowUserTimezone = true
	created, err := ds.CreateAgentJob(ctx, userID, job)
	require.NoError(t, err)

	// A laptop at home and a phone on a trip take turns: NY, LA, NY, LA.
	for _, tz := range []string{"America/New_York", "America/Los_Angeles", "America/New_York"} {
		report, err := ds.SetUserCurrentTimezone(ctx, userID, tz)
		require.NoError(t, err)
		require.Nil(t, report.FollowingPausedAt, "not flapping yet at %s", tz)
	}
	report, err := ds.SetUserCurrentTimezone(ctx, userID, "America/Los_Angeles")
	require.NoError(t, err)
	require.True(t, report.PausedNow)
	require.NotNil(t, report.FollowingPausedAt)
	require.Empty(t, report.CurrentTimezone)

	// Paused: the job is back on its own timezone and further reports change nothing.
	got, err := ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, "America/New_York", got.EffectiveTimezone)
	report, err = ds.SetUserCurrentTimezone(ctx, userID, "Asia/Tokyo")
	require.NoError(t, err)
	require.False(t, report.PausedNow)
	require.NotNil(t, report.FollowingPausedAt)
	got, err = ds.GetAgentJob(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, "America/New_York", got.EffectiveTimezone)

	// Resuming clears the pause and the history; the next report applies again.
	require.NoError(t, ds.ResumeTimezoneFollowing(ctx, userID))
	report, err = ds.SetUserCurrentTimezone(ctx, userID, "America/Los_Angeles")
	require.NoError(t, err)
	require.Nil(t, report.FollowingPausedAt)
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)
	u, err := ds.dbClient.User.Get(ctx, userID)
	require.NoError(t, err)
	require.Empty(t, u.CurrentTimezoneChanges)

	require.ErrorIs(t, ds.ResumeTimezoneFollowing(ctx, uuid.New()), ErrUserNotFound)
}

func TestSetUserCurrentTimezone_FlappingWithoutFollowingJobsDoesNotPause(t *testing.T) {
	ds, cleanup := newAgentJobTestDatastore(t)
	defer cleanup()
	ctx := context.Background()

	userID := createAgentJobTestUser(t, ds)
	_, err := ds.CreateAgentJob(ctx, userID, baseAgentJobModel()) // pinned to its own timezone
	require.NoError(t, err)

	var report models.CurrentTimezoneReport
	for _, tz := range []string{"America/New_York", "America/Los_Angeles", "America/New_York", "America/Los_Angeles"} {
		report, err = ds.SetUserCurrentTimezone(ctx, userID, tz)
		require.NoError(t, err)
	}
	require.Nil(t, report.FollowingPausedAt, "nothing follows the user, so there is nothing to protect")
	require.Equal(t, "America/Los_Angeles", report.CurrentTimezone)
}

package accountexport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeFilesStore is an in-memory filesExportStore: jobs, audit entries and file rows.
type fakeFilesStore struct {
	fakeFileRows

	mu     sync.Mutex
	jobs   map[uuid.UUID]*models.Job
	audits []string
}

func newFakeFilesStore() *fakeFilesStore {
	return &fakeFilesStore{jobs: map[uuid.UUID]*models.Job{}}
}

func (s *fakeFilesStore) HasActiveJobOfType(_ context.Context, userID uuid.UUID, jobType string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.UserID == userID && j.JobType == jobType && (j.Status == models.JobStatusPending || j.Status == models.JobStatusProcessing) {
			return true, nil
		}
	}
	return false, nil
}

func (s *fakeFilesStore) HasRecentJobOfType(_ context.Context, userID uuid.UUID, jobType string, since time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.UserID == userID && j.JobType == jobType && !j.CreatedAt.Before(since) && j.Status != models.JobStatusFailed {
			return true, nil
		}
	}
	return false, nil
}

func (s *fakeFilesStore) CreateJob(_ context.Context, userID uuid.UUID, job models.Job) (*models.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.ID = uuid.New()
	job.UserID = userID
	job.CreatedAt = time.Now()
	s.jobs[job.ID] = &job
	out := job
	return &out, nil
}

func (s *fakeFilesStore) GetJob(_ context.Context, userID, id uuid.UUID) (*models.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	if !ok || j.UserID != userID {
		return nil, datastore.ErrJobNotFound
	}
	out := *j
	return &out, nil
}

func (s *fakeFilesStore) UpdateJobStatus(_ context.Context, _, id uuid.UUID, status models.JobStatus, msg string) (*models.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	j.Status = status
	if msg != "" {
		j.Error = msg
	}
	out := *j
	return &out, nil
}

func (s *fakeFilesStore) UpdateJobProgress(_ context.Context, _, id uuid.UUID, progress string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobs[id].Progress = progress
	return nil
}

func (s *fakeFilesStore) ExportAccountIdentity(context.Context, uuid.UUID) (string, string, error) {
	return "iffy@example.test", "iffy", nil
}

func (s *fakeFilesStore) AuditAccountExport(_ context.Context, _ uuid.UUID, action, _ string, _ map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, action)
}

func (s *fakeFilesStore) job(id uuid.UUID) models.Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.jobs[id]
}

func (s *fakeFilesStore) auditActions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.audits...)
}

// captureSender records the export emails. NoopSender covers the rest of email.Sender.
type captureSender struct {
	email.NoopSender
	mu   sync.Mutex
	sent []email.ExportReadyData
	err  error
}

func (c *captureSender) SendExportReady(_ context.Context, _ string, d email.ExportReadyData) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, d)
	return c.err
}

func newFilesHandler(t *testing.T, store *filesTestStore, ds *fakeFilesStore, sender email.Sender, background context.Context) *Handler {
	t.Helper()
	h := &Handler{logger: zap.NewNop(), fileStore: store, sender: sender, backgroundCtx: background}
	h.files = newFilesExports(ds)
	h.files.tempDir = t.TempDir()
	h.files.timeout = time.Minute
	return h
}

func postFilesExport(t *testing.T, h *Handler, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/account/files-export", nil)
	req = req.WithContext(middleware.ContextWithUser(req.Context(), userID, ""))
	rec := httptest.NewRecorder()
	h.EnqueueFilesExport(rec, req)
	return rec
}

func decodeJob(t *testing.T, rec *httptest.ResponseRecorder) models.Job {
	t.Helper()
	var job models.Job
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &job))
	return job
}

func jobProgress(t *testing.T, job models.Job) models.AccountExportProgress {
	t.Helper()
	var p models.AccountExportProgress
	require.NoError(t, json.Unmarshal([]byte(job.Progress), &p))
	return p
}

func TestFilesExport_BuildsEmailsEveryPartAndAudits(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	ds.rows, _ = fixtureRows(t, store, userID)
	sender := &captureSender{}
	h := newFilesHandler(t, store, ds, sender, nil)
	h.files.limits = filesArchiveLimits{partMaxBytes: 3000, maxParts: 10}

	rec := postFilesExport(t, h, userID)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	job := decodeJob(t, rec)
	assert.Equal(t, models.JobTypeAccountFilesExport, job.JobType)
	h.files.wg.Wait()

	done := ds.job(job.ID)
	require.Equal(t, models.JobStatusComplete, done.Status)
	p := jobProgress(t, done)
	assert.Equal(t, models.AccountExportPhaseComplete, p.Phase)
	assert.Equal(t, 6, p.Counts["files"])
	assert.Equal(t, 1, p.Counts["missing"])
	assert.Greater(t, p.Parts, 1, "the 3000-byte part limit splits the fixture")
	assert.NotContains(t, done.Progress, "download.test", "links are emailed, never put on the job")

	require.Len(t, sender.sent, 1)
	mail := sender.sent[0]
	assert.Equal(t, email.ExportKindFiles, mail.Kind)
	require.Len(t, mail.Parts, p.Parts)
	assert.Equal(t, mail.Parts[0].URL, mail.BundleURL)
	assert.Equal(t, p.Bytes, mail.TotalBytes, "the email and the card report the same size: the files' own bytes")
	assert.Equal(t, 1, mail.MissingCount)
	assert.Equal(t, msgFilesExportReady, p.Message, "the job states the fact; delivery wording is the frontend's")
	for i, part := range mail.Parts {
		assert.Equal(t, i+1, part.Number)
		assert.Contains(t, part.URL, "/files-export-")
	}
	assert.Len(t, store.uploadedKeys(), p.Parts)
	assert.Equal(t, []string{"files_requested", "files_completed"}, ds.auditActions())
}

func TestFilesExport_OnePerUserAndCooldown(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	h := newFilesHandler(t, store, ds, &captureSender{}, nil)

	// Hold the instance's only slot so the first export stays queued.
	h.files.slots <- struct{}{}
	first := postFilesExport(t, h, userID)
	require.Equal(t, http.StatusAccepted, first.Code)

	again := postFilesExport(t, h, userID)
	assert.Equal(t, http.StatusConflict, again.Code, "one files export per user at a time")

	// Another user is queued behind the slot too, not refused.
	other := postFilesExport(t, h, uuid.New())
	assert.Equal(t, http.StatusAccepted, other.Code)

	<-h.files.slots
	h.files.wg.Wait()
	assert.Equal(t, models.JobStatusComplete, ds.job(decodeJob(t, first).ID).Status)

	later := postFilesExport(t, h, userID)
	assert.Equal(t, http.StatusTooManyRequests, later.Code, "the cooldown spaces out files exports")
}

func TestFilesExport_WaitsForTheInstanceSlot(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	h := newFilesHandler(t, store, ds, &captureSender{}, nil)
	h.files.slots <- struct{}{}

	job := decodeJob(t, postFilesExport(t, h, userID))
	require.Eventually(t, func() bool {
		return jobProgress(t, ds.job(job.ID)).Message != ""
	}, 5*time.Second, 5*time.Millisecond)
	waiting := ds.job(job.ID)
	assert.Equal(t, models.JobStatusPending, waiting.Status)
	assert.Equal(t, models.AccountExportPhaseQueued, jobProgress(t, waiting).Phase)

	<-h.files.slots
	h.files.wg.Wait()
	assert.Equal(t, models.JobStatusComplete, ds.job(job.ID).Status)
}

func TestFilesExport_ShutdownMarksTheJobFailed(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	background, shutdown := context.WithCancel(context.Background())
	h := newFilesHandler(t, store, ds, &captureSender{}, background)
	h.files.slots <- struct{}{}

	job := decodeJob(t, postFilesExport(t, h, userID))
	shutdown()
	h.files.wg.Wait()

	failed := ds.job(job.ID)
	assert.Equal(t, models.JobStatusFailed, failed.Status)
	assert.Equal(t, models.AccountExportPhaseFailed, jobProgress(t, failed).Phase)
	assert.Contains(t, ds.auditActions(), "files_failed")

	// Nothing is left running for the user.
	active, err := ds.HasActiveJobOfType(context.Background(), userID, models.JobTypeAccountFilesExport)
	require.NoError(t, err)
	assert.False(t, active)
}

func TestFilesExport_FailuresMarkFailedAndLeaveNothing(t *testing.T) {
	cases := map[string]func(store *filesTestStore, sender *captureSender){
		"upload": func(store *filesTestStore, _ *captureSender) { store.failUploadOf = "part-01" },
		"email":  func(_ *filesTestStore, sender *captureSender) { sender.err = errors.New("smtp down") },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			userID := uuid.New()
			store := newFilesTestStore(t)
			ds := newFakeFilesStore()
			ds.rows, _ = fixtureRows(t, store, userID)
			sender := &captureSender{}
			setup(store, sender)
			h := newFilesHandler(t, store, ds, sender, nil)

			job := decodeJob(t, postFilesExport(t, h, userID))
			h.files.wg.Wait()

			failed := ds.job(job.ID)
			assert.Equal(t, models.JobStatusFailed, failed.Status)
			assert.Equal(t, models.AccountExportPhaseFailed, jobProgress(t, failed).Phase)
			assert.Empty(t, store.uploadedKeys(), "no part is left behind")
			assert.Equal(t, []string{"files_requested", "files_failed"}, ds.auditActions())
		})
	}
}

func TestFilesExport_PanicMarksFailed(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	ds.rows = []models.FileAttachment{{ID: uuid.New(), Name: "x", FileType: "text/plain", S3Key: "k", CreatedAt: time.Now()}}
	h := newFilesHandler(t, store, ds, &captureSender{}, nil)
	h.fileStore = panicStore{store}

	job := decodeJob(t, postFilesExport(t, h, userID))
	h.files.wg.Wait()
	assert.Equal(t, models.JobStatusFailed, ds.job(job.ID).Status)
	assert.Empty(t, store.uploadedKeys())
}

// panicStore panics when an object is opened.
type panicStore struct{ *filesTestStore }

func (panicStore) OpenObject(context.Context, string) (io.ReadCloser, int64, error) {
	panic("store exploded")
}

func TestFilesExport_NoStoredFilesSendsNothing(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	ds.rows = []models.FileAttachment{{ID: uuid.New(), Name: "gone.png", FileType: "image/png", S3Key: "users/x/images/gone.png", CreatedAt: time.Now()}}
	sender := &captureSender{}
	h := newFilesHandler(t, store, ds, sender, nil)

	job := decodeJob(t, postFilesExport(t, h, userID))
	h.files.wg.Wait()

	done := ds.job(job.ID)
	assert.Equal(t, models.JobStatusComplete, done.Status)
	p := jobProgress(t, done)
	assert.Equal(t, msgFilesExportNothing, p.Message)
	assert.Equal(t, 0, p.Counts["files"])
	assert.Equal(t, 1, p.Counts["missing"])
	assert.Empty(t, sender.sent, "no email for an export with nothing to download")
	assert.Empty(t, store.uploadedKeys(), "and no archive left behind")
	assert.Equal(t, []string{"files_requested", "files_completed"}, ds.auditActions())
}

func TestFilesExport_OverTheLimitStatesTheFact(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	ds.rows, _ = fixtureRows(t, store, userID)
	h := newFilesHandler(t, store, ds, &captureSender{}, nil)
	h.files.limits = filesArchiveLimits{partMaxBytes: 1000, maxParts: 1}

	job := decodeJob(t, postFilesExport(t, h, userID))
	h.files.wg.Wait()

	failed := ds.job(job.ID)
	assert.Equal(t, models.JobStatusFailed, failed.Status)
	assert.Equal(t, "Your files are larger than the export limit of 1 parts of 1000 B each.", jobProgress(t, failed).Message)
	assert.NotContains(t, failed.Error, "support")
}

func TestGetFilesExport_OnlyFilesExportJobs(t *testing.T) {
	userID := uuid.New()
	ds := newFakeFilesStore()
	h := newFilesHandler(t, newFilesTestStore(t), ds, &captureSender{}, nil)
	files, _ := ds.CreateJob(context.Background(), userID, models.Job{JobType: models.JobTypeAccountFilesExport, Status: models.JobStatusPending, Progress: "{}"})
	account, _ := ds.CreateJob(context.Background(), userID, models.Job{JobType: models.JobTypeAccountExport, Status: models.JobStatusPending, Progress: "{}"})

	get := func(id uuid.UUID) int {
		req := httptest.NewRequest(http.MethodGet, "/account/files-export/"+id.String(), nil)
		req = mux.SetURLVars(req.WithContext(middleware.ContextWithUser(req.Context(), userID, "")), map[string]string{"id": id.String()})
		rec := httptest.NewRecorder()
		h.GetFilesExport(rec, req)
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, get(files.ID))
	assert.Equal(t, http.StatusNotFound, get(account.ID))
	assert.Equal(t, http.StatusNotFound, get(uuid.New()), "an unknown id is a 404, not a 500")
}

func TestFilesExport_FailedExportCanBeRetried(t *testing.T) {
	userID := uuid.New()
	store := newFilesTestStore(t)
	ds := newFakeFilesStore()
	ds.rows, _ = fixtureRows(t, store, userID)
	sender := &captureSender{err: errors.New("smtp down")}
	h := newFilesHandler(t, store, ds, sender, nil)

	first := decodeJob(t, postFilesExport(t, h, userID))
	h.files.wg.Wait()
	require.Equal(t, models.JobStatusFailed, ds.job(first.ID).Status)

	sender.mu.Lock()
	sender.err = nil
	sender.mu.Unlock()
	retry := postFilesExport(t, h, userID)
	require.Equal(t, http.StatusAccepted, retry.Code, "a failed export doesn't hold the cooldown")
	h.files.wg.Wait()
	assert.Equal(t, models.JobStatusComplete, ds.job(decodeJob(t, retry).ID).Status)

	later := postFilesExport(t, h, userID)
	assert.Equal(t, http.StatusTooManyRequests, later.Code, "a completed export still does")
}

func TestStartFilesHeartbeat_BeatsUntilStopped(t *testing.T) {
	h := &Handler{logger: zap.NewNop(), files: newFilesExports(newFakeFilesStore())}
	h.files.tick = time.Millisecond

	var mu sync.Mutex
	beats := 0
	stop := h.startFilesHeartbeat(context.Background(), func() {
		mu.Lock()
		defer mu.Unlock()
		beats++
	})
	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return beats >= 3
	}, 5*time.Second, time.Millisecond, "the heartbeat keeps beating while the build runs")
	stop()

	mu.Lock()
	stopped := beats
	mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, stopped, beats, "no beat after stop returns")
}

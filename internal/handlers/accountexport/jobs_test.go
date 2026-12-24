package accountexport

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/schema"
	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// jobServer is the production handler over a SQLite database with the real schema and one user, so
// the account export and import jobs run as they do behind the API.
type jobServer struct {
	t      *testing.T
	h      *Handler
	db     *sql.DB
	store  *bundleStore
	userID uuid.UUID
}

func newJobServer(t *testing.T, sender email.Sender, background context.Context) *jobServer {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "jobs.db")+"?_fk=1&_busy_timeout=10000&_txlock=immediate")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	drv := entsql.OpenDB(dialect.SQLite, db)
	m, err := schema.NewMigrate(drv)
	require.NoError(t, err)
	var tables []*schema.Table
	for _, table := range migrate.Tables {
		if table.Name != "embeddings" && table.Name != "file_chunks" { // vector columns
			tables = append(tables, table)
		}
	}
	require.NoError(t, m.Create(context.Background(), tables...))
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })
	ds, err := datastore.NewDatastore(client, db, zap.NewNop(), "12345678901234567890123456789012", nil)
	require.NoError(t, err)

	store := &bundleStore{streamingStore: newStreamingStore(t)}
	user := client.User.Create().SetUsername("ada").SetEmail("ada@example.com").SetPasswordHash("hash").SaveX(context.Background())
	return &jobServer{t: t, db: db, store: store, userID: user.ID,
		h: NewHandler(ds, zap.NewNop(), store, sender, false, nil, background)}
}

func (s *jobServer) post(serve http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	s.t.Helper()
	rec := httptest.NewRecorder()
	serve(rec, req.WithContext(middleware.ContextWithUser(req.Context(), s.userID, "")))
	return rec
}

func (s *jobServer) requestExport() *httptest.ResponseRecorder {
	return s.post(s.h.EnqueueExport, httptest.NewRequest(http.MethodPost, "/account/export", nil))
}

func (s *jobServer) job(id uuid.UUID) *models.Job {
	s.t.Helper()
	job, err := s.h.ds.GetJob(context.Background(), s.userID, id)
	require.NoError(s.t, err)
	return job
}

// finished waits for the response's job to end, and for its goroutine to be gone, and returns it.
func (s *jobServer) finished(rec *httptest.ResponseRecorder) *models.Job {
	s.t.Helper()
	require.Equal(s.t, http.StatusAccepted, rec.Code, rec.Body.String())
	id := decodeJob(s.t, rec).ID
	require.Eventually(s.t, func() bool {
		status := s.job(id).Status
		return status == models.JobStatusComplete || status == models.JobStatusFailed
	}, 10*time.Second, 5*time.Millisecond)
	s.wait()
	return s.job(id)
}

func (s *jobServer) wait() {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(s.t, s.h.Wait(ctx))
}

// bundleStore keeps uploaded archives until they are deleted, and presigns them unless told to
// fail. Like a real store it refuses to work on a context that has ended.
type bundleStore struct {
	*streamingStore
	presignErr error
}

func (s *bundleStore) DeleteFile(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	return nil
}

func (s *bundleStore) PresignGetObject(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://storage.example/" + key, s.presignErr
}

func (s *bundleStore) archives() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objects)
}

// hangingSender is a mail server that does not answer.
type hangingSender struct {
	email.NoopSender
	called chan struct{}
}

func (s *hangingSender) SendExportReady(ctx context.Context, _ string, _ email.ExportReadyData) error {
	close(s.called)
	<-ctx.Done()
	return ctx.Err()
}

func TestAccountExport_ShutdownFailsTheJobAndRemovesTheArchive(t *testing.T) {
	background, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	sender := &hangingSender{called: make(chan struct{})}
	s := newJobServer(t, sender, background)

	rec := s.requestExport()
	select {
	case <-sender.called:
	case <-time.After(10 * time.Second):
		t.Fatal("the export never reached its email")
	}
	require.Equal(t, 1, s.store.archives())
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, s.h.Wait(expired), context.Canceled, "the wait gives up while the export runs")
	shutdown()

	// The process may exit as soon as Wait returns, so the job has ended by then.
	s.wait()
	require.Equal(t, models.JobStatusFailed, s.job(decodeJob(t, rec).ID).Status)
	require.Zero(t, s.store.archives(), "nobody can reach an archive whose link was not sent")
}

func TestAccountExport_RemovesTheArchiveWhenItsLinkFails(t *testing.T) {
	s := newJobServer(t, &captureSender{}, nil)
	s.store.presignErr = errors.New("signing failed")

	require.Equal(t, models.JobStatusFailed, s.finished(s.requestExport()).Status)
	require.Zero(t, s.store.archives())
}

func TestAccountExport_WaitsForASlot(t *testing.T) {
	s := newJobServer(t, &captureSender{}, nil)
	for range cap(s.h.exports) {
		s.h.exports <- struct{}{}
	}

	rec := s.requestExport()
	id := decodeJob(t, rec).ID
	require.Eventually(t, func() bool { return jobProgress(t, *s.job(id)).Message != "" }, 10*time.Second, 5*time.Millisecond)
	waiting := s.job(id)
	require.Equal(t, models.JobStatusPending, waiting.Status)
	require.Equal(t, models.AccountExportPhaseQueued, jobProgress(t, *waiting).Phase)

	<-s.h.exports
	require.Equal(t, models.JobStatusComplete, s.finished(rec).Status)
	require.Equal(t, 1, s.store.archives())
}

func TestAccountExport_ShutdownEndsTheWaitForASlot(t *testing.T) {
	background, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	s := newJobServer(t, &captureSender{}, background)
	for range cap(s.h.exports) {
		s.h.exports <- struct{}{}
	}

	rec := s.requestExport()
	shutdown()
	require.Equal(t, models.JobStatusFailed, s.finished(rec).Status)
	require.Len(t, s.h.exports, cap(s.h.exports), "the busy slots are untouched")
}

// An export can still be waiting or running when its cooldown has passed. Asking again must not
// queue a second one, which could fill the slots other users are waiting for.
func TestAccountExport_OneAtATimePerUser(t *testing.T) {
	s := newJobServer(t, &captureSender{}, nil)
	for range cap(s.h.exports) {
		s.h.exports <- struct{}{}
	}
	first := s.requestExport()
	cooldownPassed := func() {
		s.h.limiter.forget(s.userID)
		_, err := s.db.Exec("UPDATE jobs SET created_at = ?", time.Now().Add(-2*exportCooldown))
		require.NoError(t, err)
	}
	cooldownPassed()
	require.Equal(t, http.StatusConflict, s.requestExport().Code)

	<-s.h.exports
	require.Equal(t, models.JobStatusComplete, s.finished(first).Status)
	cooldownPassed()
	require.Equal(t, models.JobStatusComplete, s.finished(s.requestExport()).Status)
}

// importRequest is an upload of archive as the multipart form the import route takes.
func importRequest(t *testing.T, archive []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "export.zip")
	require.NoError(t, err)
	_, err = file.Write(archive)
	require.NoError(t, err)
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/account/import", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

// exportArchive is the smallest archive the import accepts.
func exportArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	require.NoError(t, exporter.WriteManifest(exporter.NewZipTree(zw), exporter.Manifest{}))
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// The import cooldown spaces out the work of restoring an account. A request that never got that
// far, because the upload was unusable, does not hold it.
func TestImportAccount_CooldownStartsWithTheImport(t *testing.T) {
	s := newJobServer(t, &captureSender{}, nil)

	notAForm := httptest.NewRequest(http.MethodPost, "/account/import", strings.NewReader("nonsense"))
	require.Equal(t, http.StatusBadRequest, s.post(s.h.ImportAccount, notAForm).Code)
	require.Equal(t, http.StatusBadRequest, s.post(s.h.ImportAccount, importRequest(t, nil)).Code, "an empty file")
	wrongFile := s.finished(s.post(s.h.ImportAccount, importRequest(t, []byte("not a zip"))))
	require.Equal(t, models.JobStatusFailed, wrongFile.Status)

	require.Equal(t, models.JobStatusComplete, s.finished(s.post(s.h.ImportAccount, importRequest(t, exportArchive(t)))).Status)
	require.Equal(t, http.StatusTooManyRequests, s.post(s.h.ImportAccount, importRequest(t, exportArchive(t))).Code)
}

// An import that failed after it began has done its expensive work, so it keeps the cooldown, on
// this API task and on others, which only see the job.
func TestImportAccount_FailureAfterItBeganKeepsTheCooldown(t *testing.T) {
	ctx := context.Background()
	s := newJobServer(t, &captureSender{}, nil)
	require.True(t, s.h.importLimiter.allow(s.userID))
	job, err := s.h.ds.CreateJob(ctx, s.userID, models.Job{
		JobType: models.JobTypeAccountImport, Reference: s.userID.String(), Status: models.JobStatusProcessing,
	})
	require.NoError(t, err)
	s.h.failAccountImport(ctx, s.userID, job.ID, "Import was interrupted", &models.AccountImportResult{})

	require.Equal(t, http.StatusTooManyRequests, s.post(s.h.ImportAccount, importRequest(t, exportArchive(t))).Code)
	s.h.importLimiter = newCooldownLimiter(importCooldown) // another task's limiter
	require.Equal(t, http.StatusTooManyRequests, s.post(s.h.ImportAccount, importRequest(t, exportArchive(t))).Code)
}

func TestAccountExport_FailedExportCanBeRetried(t *testing.T) {
	sender := &captureSender{err: errors.New("mail server down")}
	s := newJobServer(t, sender, nil)
	require.Equal(t, models.JobStatusFailed, s.finished(s.requestExport()).Status)

	sender.mu.Lock()
	sender.err = nil
	sender.mu.Unlock()
	require.Equal(t, models.JobStatusComplete, s.finished(s.requestExport()).Status)
	require.Equal(t, http.StatusTooManyRequests, s.requestExport().Code, "a completed export holds the cooldown")
}

// A request whose job could not be created started nothing, so the next one is let through.
func TestExports_JobThatWasNotCreatedCanBeRetried(t *testing.T) {
	s := newJobServer(t, &captureSender{}, nil)
	s.userID = uuid.New() // no such account, so its job cannot be created
	require.Equal(t, http.StatusInternalServerError, s.requestExport().Code)
	require.True(t, s.h.limiter.allow(s.userID))
	require.Equal(t, http.StatusInternalServerError, s.post(s.h.EnqueueFilesExport, httptest.NewRequest(http.MethodPost, "/account/files-export", nil)).Code)
	require.True(t, s.h.files.limiter.allow(s.userID))
}

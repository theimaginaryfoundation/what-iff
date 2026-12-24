package accountexport

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// jobServer is the production handler over a SQLite database with the real schema and one user, so
// the account export and import jobs run as they do behind the API.
type jobServer struct {
	t      *testing.T
	h      *Handler
	store  *bundleStore
	userID uuid.UUID
}

func newJobServer(t *testing.T, sender email.Sender, lifecycle context.Context) *jobServer {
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
	return &jobServer{t: t, store: store, userID: user.ID,
		h: NewHandler(ds, zap.NewNop(), store, sender, false, nil, lifecycle)}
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

// finished waits for the response's job to end and returns it.
func (s *jobServer) finished(rec *httptest.ResponseRecorder) *models.Job {
	s.t.Helper()
	require.Equal(s.t, http.StatusAccepted, rec.Code, rec.Body.String())
	id := decodeJob(s.t, rec).ID
	require.Eventually(s.t, func() bool {
		status := s.job(id).Status
		return status == models.JobStatusComplete || status == models.JobStatusFailed
	}, 10*time.Second, 5*time.Millisecond)
	return s.job(id)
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
	lifecycle, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	sender := &hangingSender{called: make(chan struct{})}
	s := newJobServer(t, sender, lifecycle)

	rec := s.requestExport()
	select {
	case <-sender.called:
	case <-time.After(10 * time.Second):
		t.Fatal("the export never reached its email")
	}
	require.Equal(t, 1, s.store.archives())
	shutdown()

	require.Equal(t, models.JobStatusFailed, s.finished(rec).Status)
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
	lifecycle, shutdown := context.WithCancel(context.Background())
	defer shutdown()
	s := newJobServer(t, &captureSender{}, lifecycle)
	for range cap(s.h.exports) {
		s.h.exports <- struct{}{}
	}

	rec := s.requestExport()
	shutdown()
	require.Equal(t, models.JobStatusFailed, s.finished(rec).Status)
	require.Len(t, s.h.exports, cap(s.h.exports), "the busy slots are untouched")
}

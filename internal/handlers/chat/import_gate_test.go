package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// statusImportStore reports every last status it is given, for tests that run several imports.
type statusImportStore struct {
	*importStore
	ended chan models.JobStatus
}

func (s *statusImportStore) UpdateJobStatus(_ context.Context, _, id uuid.UUID, status models.JobStatus, _ string) (*models.Job, error) {
	if status == models.JobStatusComplete || status == models.JobStatusFailed {
		s.ended <- status
	}
	return &models.Job{ID: id, Status: status}, nil
}

func postImport(t *testing.T, router http.Handler, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	router.ServeHTTP(w, importRequest(t, userID, []byte(oneAnthropicConversation)))
	return w
}

func TestImportChats_OneAtATimePerAccount(t *testing.T) {
	proceed := make(chan struct{})
	store := &statusImportStore{ended: make(chan models.JobStatus), importStore: newImportStore(
		func(_ context.Context, _ uuid.UUID, convs []models.ImportConversation) (*models.ImportResult, error) {
			<-proceed
			return &models.ImportResult{Imported: len(convs)}, nil
		})}
	router := setupImportRouter(store)
	userID := uuid.New()

	require.Equal(t, http.StatusAccepted, postImport(t, router, userID).Code)
	busy := postImport(t, router, userID)
	require.Equal(t, http.StatusConflict, busy.Code)
	require.Contains(t, busy.Body.String(), "already running")
	require.Equal(t, http.StatusAccepted, postImport(t, router, uuid.New()).Code, "another account is not affected")

	close(proceed)
	<-store.ended
	<-store.ended
	// A client sends the next part once it has read the last status, so the account is free by the
	// time that status is written.
	require.Equal(t, http.StatusAccepted, postImport(t, router, userID).Code)
	require.Equal(t, models.JobStatusComplete, <-store.ended)
}

// A request that never becomes an import leaves the account free.
func TestImportChats_ARefusedUploadFreesTheAccount(t *testing.T) {
	store := newImportStore(noopImport)
	router := setupImportRouter(store)
	userID := uuid.New()

	w := httptest.NewRecorder()
	router.ServeHTTP(w, importRequest(t, userID, []byte(`"not an export"`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Equal(t, http.StatusAccepted, postImport(t, router, userID).Code)
	store.waitDone(t)
}

func TestImportChats_RunsAFixedNumberAtOnce(t *testing.T) {
	var running, most atomic.Int32
	proceed := make(chan struct{})
	store := &statusImportStore{ended: make(chan models.JobStatus), importStore: newImportStore(
		func(_ context.Context, _ uuid.UUID, convs []models.ImportConversation) (*models.ImportResult, error) {
			most.Store(max(most.Load(), running.Add(1)))
			<-proceed
			running.Add(-1)
			return &models.ImportResult{Imported: len(convs)}, nil
		})}
	router := setupImportRouter(store)

	const total = maxConcurrentChatImports + 2
	for range total {
		require.Equal(t, http.StatusAccepted, postImport(t, router, uuid.New()).Code, "an import over the limit waits; it is not refused")
	}
	require.Eventually(t, func() bool { return running.Load() == maxConcurrentChatImports }, 5*time.Second, 5*time.Millisecond)
	close(proceed)
	for range total {
		require.Equal(t, models.JobStatusComplete, <-store.ended)
	}
	require.LessOrEqual(t, most.Load(), int32(maxConcurrentChatImports))
}

func TestImportGate_AcquireGivesUpWithItsContext(t *testing.T) {
	g := newImportGate(1)
	free, err := g.acquire(context.Background())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = g.acquire(ctx)
	require.ErrorIs(t, err, context.Canceled)
	free()
	_, err = g.acquire(context.Background())
	require.NoError(t, err)
}

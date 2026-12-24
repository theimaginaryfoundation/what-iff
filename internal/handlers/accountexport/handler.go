// Package accountexport implements the user-facing account export/import MVP, run in-process in the
// main app (no separate worker). Export is asynchronous and its download link is delivered ONLY by
// email — a deliberate security control: access to the app account alone cannot exfiltrate the full
// account; the exfiltrator would also need mailbox access. Imports are staged and restored by bounded
// background workers.
package accountexport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/embedding"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/exportlink"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

const (
	// exportCooldown is the minimum spacing between a user's export requests. Exports are heavy and
	// infrequent; one in-flight/recent export per user is plenty.
	exportCooldown = 10 * time.Minute
	// importCooldown spaces out a user's account imports. Each stages up to
	// maxImportBytes to a temp file and runs expensive expansion/embedding work,
	// so back-to-back imports (or many concurrent slow uploads) are refused.
	importCooldown = 10 * time.Minute
	// bundlePrefix is the S3 key prefix for generated export archives (never served by other flows).
	// Bundles land at exports/{userID}/…; account deletion purges that prefix
	// (storage.PurgeUserObjects), so the layout is owned by the storage package.
	bundlePrefix = storage.ExportBundleRoot
	// presignTTL is how long the emailed download link stays valid, for the account export and
	// the files export alike. Three days, so a link is still good after a weekend or when a big
	// export finishes overnight. With download links on (PUBLIC_API_URL) it is the token's expiry;
	// without, the presigned URL's (S3 allows up to 7 days, though the signing credentials may end
	// it sooner). Keep the bucket's expiry rule for exports/ comfortably longer than this.
	presignTTL = 72 * time.Hour
	// exportJobTimeout bounds a single in-process export build.
	exportJobTimeout = 30 * time.Minute
	// jobWriteTimeout bounds the last writes of an export whose own context may have ended.
	jobWriteTimeout = 10 * time.Second
	// importJobTimeout bounds a single in-process account import.
	importJobTimeout = 30 * time.Minute
	// maxConcurrentAccountExports bounds how many account exports one API task builds at once. Each
	// one reads the whole account and holds an upload part and compressor state in memory.
	maxConcurrentAccountExports = 2
	// maxConcurrentAccountImports bounds expensive archive expansion and embedding work per API task.
	maxConcurrentAccountImports = 2
	// maxImportBytes caps the uploaded import ZIP.
	maxImportBytes = 100 << 20 // 100 MiB
	// maxImportEntries and maxImportExpandedBytes bound ZIP-bomb expansion during import.
	maxImportEntries       = 10_000
	maxImportExpandedBytes = 250 << 20 // 250 MiB
	// importMultipartMemory keeps only form metadata in memory; the file part spools to a temp file.
	importMultipartMemory = 1 << 20 // 1 MiB
	// maxSelectionBytes bounds the JSON `selection` field so a caller cannot force large allocations
	// and UUID parsing before the archive is even validated.
	maxSelectionBytes = 1 << 20 // 1 MiB
	// maxSelectionIDs bounds each id array in a selection. An export cannot contain more selectable
	// items than the archive entry cap, so anything larger is malformed.
	maxSelectionIDs = maxImportEntries
)

// Handler serves the account export/import endpoints.
type Handler struct {
	ds            *datastore.Datastore
	logger        *zap.Logger
	fileStore     storage.FileStore
	sender        email.Sender
	oaiClient     *openai.Client // for regenerating memory embeddings on import; nil disables memory import
	limiter       *cooldownLimiter
	importLimiter *cooldownLimiter
	// exports and imports are the build slots of this API task.
	exports chan struct{}
	imports chan struct{}
	// exporting holds the users with an account export on this API task, waiting or running.
	exporting activeUsers
	// jobs tracks the running account exports and imports for Wait; files.wg has the files exports.
	jobs sync.WaitGroup
	// importTimeout bounds one account import, including its wait for a slot (importJobTimeout;
	// tests shorten it).
	importTimeout time.Duration
	// backgroundCtx ends as soon as the server begins to shut down; exports and imports derive
	// from it so that a shutdown interrupts them and they are marked failed, instead of the process
	// ending with their jobs still "processing". Nil means context.Background.
	backgroundCtx context.Context
	// links mints the emailed download links (UseDownloadLinks); nil emails presigned URLs.
	links *exportlink.Signer
	// auditor records export activity read by the activity log; ds in production, nil-safe.
	auditor exportAuditor
	// files is the files export (POST /account/files-export); nil without a datastore.
	files *filesExports
}

// exportAuditor is the audit write the download route makes (*datastore.Datastore).
type exportAuditor interface {
	AuditAccountExport(ctx context.Context, userID uuid.UUID, action, message string, metadata map[string]any)
}

// NewHandler builds the handler. openAIConfigured enables memory-embedding regeneration on import;
// when false, memory import is skipped (export is unaffected). httpClient is the server's shared
// provider HTTP client (instrumented, and the deny-network transport under a non-vendor
// LLM_BACKEND), which supplies the key per request, so the client is built without one; nil keeps
// the SDK default. backgroundCtx is the server's background context, which ends as soon as a
// shutdown begins (nil for none): exports and imports run under it, not under the request that
// started them, which ends with the response.
func NewHandler(ds *datastore.Datastore, logger *zap.Logger, fileStore storage.FileStore, sender email.Sender, openAIConfigured bool, httpClient *http.Client, backgroundCtx context.Context) *Handler {
	h := &Handler{
		backgroundCtx: backgroundCtx,
		ds:            ds,
		logger:        logger,
		fileStore:     fileStore,
		sender:        sender,
		limiter:       newCooldownLimiter(exportCooldown),
		importLimiter: newCooldownLimiter(importCooldown),
		exports:       make(chan struct{}, maxConcurrentAccountExports),
		imports:       make(chan struct{}, maxConcurrentAccountImports),
		importTimeout: importJobTimeout,
	}
	if ds != nil {
		h.auditor = ds
		h.files = newFilesExports(ds)
	}
	if openAIConfigured {
		opts := []option.RequestOption{option.WithMiddleware(provider.StopFutileRetries)}
		if httpClient != nil {
			opts = append(opts, option.WithHTTPClient(httpClient))
		}
		client := openai.NewClient(opts...)
		h.oaiClient = &client
	} else {
		logger.Warn("account export: OpenAI key not configured — memory import will be skipped")
	}
	return h
}

// RegisterRoutes wires the account export/import routes onto an authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	r := router.PathPrefix("/account").Subrouter()
	r.HandleFunc("/export", h.EnqueueExport).Methods("POST")
	r.HandleFunc("/export/{id}", h.GetExport).Methods("GET")
	r.HandleFunc("/files-export", h.EnqueueFilesExport).Methods("POST")
	r.HandleFunc("/files-export/{id}", h.GetFilesExport).Methods("GET")
	r.HandleFunc("/import", h.ImportAccount).Methods("POST")
	r.HandleFunc("/import/{id}", h.GetImport).Methods("GET")
	r.HandleFunc("/activity", h.GetActivity).Methods("GET")
}

// GetActivity returns the user's recent import/export activity, newest first, for the activity log
// on the Import & Export screen.
func (h *Handler) GetActivity(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	entries, err := h.ds.ListAccountActivity(r.Context(), userID, 25)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load activity", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, entries)
}

// GetImport returns an account-import Job, including its JSON-encoded AccountImportProgress.
func (h *Handler) GetImport(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	id, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid import id", err)
		return
	}
	job, err := h.ds.GetJob(r.Context(), userID, id)
	if err != nil {
		if isJobNotFound(err) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Import not found", err)
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to retrieve import", err)
		return
	}
	if job.JobType != models.JobTypeAccountImport {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Import not found", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, job)
}

// EnqueueExport creates a pending export Job and builds it in a background goroutine. Returns 202
// with the Job; 409 while the user's previous export is waiting or running on this task; 429 within
// the cooldown. The user is emailed the download link on completion; the link is never returned here.
func (h *Handler) EnqueueExport(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	// An export can outlast the cooldown, and a second one would take another of this task's few
	// slots from other users. The slots are per task, so the check is too: a job left behind by a
	// task that died doesn't refuse the user's next export.
	if !h.exporting.claim(userID) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "An export is already in progress.", nil)
		return
	}
	started := false
	defer func() {
		if !started {
			h.exporting.release(userID)
		}
	}()
	recent, err := h.ds.HasRecentJobOfType(r.Context(), userID, models.JobTypeAccountExport, time.Now().Add(-exportCooldown))
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to check recent export requests", err)
		return
	}
	if recent {
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet, "An export was requested recently; please wait before requesting another.", nil)
		return
	}
	if !h.limiter.allow(userID) {
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet, "An export was requested recently; please wait before requesting another.", nil)
		return
	}

	progress, _ := json.Marshal(models.AccountExportProgress{Phase: models.AccountExportPhaseQueued})
	job, err := h.ds.CreateJob(r.Context(), userID, models.Job{
		JobType:   models.JobTypeAccountExport,
		Reference: userID.String(),
		Status:    models.JobStatusPending,
		Progress:  string(progress),
	})
	if err != nil {
		h.limiter.forget(userID) // nothing was started
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to start export", err)
		return
	}
	h.ds.AuditAccountExport(r.Context(), userID, "requested", "user requested account export", map[string]any{
		"job_id": job.ID.String(),
	})

	// Detached from the request (the build outlives the response) but not from the server: a
	// shutdown cancels it, and it is marked failed.
	started = true
	h.jobs.Go(func() {
		defer h.exporting.release(userID)
		h.runQueuedExport(h.backgroundContext(), userID, job.ID)
	})

	h.logger.Info("account export enqueued", zap.String("user_id", userID.String()), zap.String("job_id", job.ID.String()))
	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, job)
}

// GetExport returns the export Job status. Its progress carries the phase and counts — never the
// download link, which is delivered only by email.
func (h *Handler) GetExport(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	id, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid export id", err)
		return
	}
	job, err := h.ds.GetJob(r.Context(), userID, id)
	if err != nil {
		if isJobNotFound(err) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Export not found", err)
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to retrieve export", err)
		return
	}
	if job.JobType != models.JobTypeAccountExport {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Export not found", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, job)
}

// createEmbedding regenerates a memory embedding on import. Returns an error when no OpenAI client is
// configured so the caller can skip/annotate the memory section rather than crash.
func (h *Handler) createEmbedding(ctx context.Context, input string) ([]float32, error) {
	if h.oaiClient == nil {
		return nil, errMemoryImportUnavailable
	}
	return embedding.CreateEmbedding(ctx, h.oaiClient, input)
}

// createEmbeddings regenerates a bounded batch of memory embeddings during account import.
func (h *Handler) createEmbeddings(ctx context.Context, inputs []string) ([][]float32, error) {
	if h.oaiClient == nil {
		return nil, errMemoryImportUnavailable
	}
	return embedding.CreateEmbeddings(ctx, h.oaiClient, inputs)
}

// isJobNotFound reports whether GetJob found no job of the user's with that id. The datastore
// returns ErrJobNotFound; an ent not-found is accepted too.
func isJobNotFound(err error) bool {
	return errors.Is(err, datastore.ErrJobNotFound) || ent.IsNotFound(err)
}

// cooldownLimiter enforces a per-user minimum interval between export or import requests.
type cooldownLimiter struct {
	mu     sync.Mutex
	last   map[uuid.UUID]time.Time
	window time.Duration
}

func newCooldownLimiter(window time.Duration) *cooldownLimiter {
	return &cooldownLimiter{last: make(map[uuid.UUID]time.Time), window: window}
}

func (l *cooldownLimiter) allow(userID uuid.UUID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	// Opportunistically drop entries past the window so the map does not grow unbounded over uptime.
	for id, t := range l.last {
		if now.Sub(t) >= l.window {
			delete(l.last, id)
		}
	}
	if prev, ok := l.last[userID]; ok && now.Sub(prev) < l.window {
		return false
	}
	l.last[userID] = now
	return true
}

// forget drops the user's entry, so their next request is allowed (a failed export is retryable).
func (l *cooldownLimiter) forget(userID uuid.UUID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.last, userID)
}

// activeUsers holds the users with a job of one kind on this API task. The zero value is ready.
type activeUsers struct {
	mu     sync.Mutex
	active map[uuid.UUID]bool
}

// claim marks userID's job as running on this task; false when one already is.
func (a *activeUsers) claim(userID uuid.UUID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[userID] {
		return false
	}
	if a.active == nil {
		a.active = map[uuid.UUID]bool{}
	}
	a.active[userID] = true
	return true
}

func (a *activeUsers) release(userID uuid.UUID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.active, userID)
}

// Wait returns once the exports and imports running in the background have ended, or with ctx's
// error when ctx ends first. At shutdown, call it after cancelling the background context: each job
// then stops and records that it failed, which takes a moment the process must stay alive for.
func (h *Handler) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.jobs.Wait()
		if h.files != nil {
			h.files.wg.Wait()
		}
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// backgroundContext is the parent for work that outlives the request: the server's background
// context, which ends as soon as a shutdown begins.
func (h *Handler) backgroundContext() context.Context {
	if h.backgroundCtx != nil {
		return h.backgroundCtx
	}
	return context.Background()
}

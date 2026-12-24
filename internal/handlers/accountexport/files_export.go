package accountexport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/exporter"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

const (
	// filesExportCooldown spaces out a user's files exports. Each one reads every stored file, so
	// it is far heavier than the account export.
	filesExportCooldown = time.Hour
	// filesExportJobTimeout bounds one files export, including its wait for a slot. At the part
	// limit (filesExportMaxParts) a run is dominated by object-store throughput.
	filesExportJobTimeout = 3 * time.Hour
	// maxConcurrentFilesExports is how many files exports one API task builds at once. One: the
	// tasks are small, and big file loads have taken them down before. Others wait their turn.
	maxConcurrentFilesExports = 1
	// filesExportHeartbeat is how often a waiting or running export refreshes its job row. The
	// startup reaper (FailInterruptedJobs) fails jobs not updated for an hour, so a live export on
	// another instance must stay fresher than that.
	filesExportHeartbeat = 5 * time.Minute
	// filesExportTick is how often a running build checks whether its heartbeat is due.
	filesExportTick = time.Minute
	// filesExportProgressInterval throttles progress writes while files are being archived.
	filesExportProgressInterval = 15 * time.Second
	// filesExportPrefix names the parts: exports/{userID}/files-export-{stamp}-part-{n}.zip. They
	// sit under the export prefix, so account deletion and the bucket lifecycle rule cover them.
	filesExportPartName = "files-export-%s-part-%02d.zip"
)

// filesExportStore is what the files export needs from the datastore. *datastore.Datastore
// satisfies it; tests substitute a fake.
type filesExportStore interface {
	filesExportSource
	HasActiveJobOfType(ctx context.Context, userID uuid.UUID, jobType string) (bool, error)
	HasRecentJobOfType(ctx context.Context, userID uuid.UUID, jobType string, since time.Time) (bool, error)
	CreateJob(ctx context.Context, userID uuid.UUID, job models.Job) (*models.Job, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
	UpdateJobStatus(ctx context.Context, userID, id uuid.UUID, status models.JobStatus, errorMsg string) (*models.Job, error)
	UpdateJobProgress(ctx context.Context, userID, id uuid.UUID, progress string) error
	ExportAccountIdentity(ctx context.Context, userID uuid.UUID) (email, username string, err error)
	AuditAccountExport(ctx context.Context, userID uuid.UUID, action, message string, metadata map[string]any)
}

// filesExports is the files export's per-handler state.
type filesExports struct {
	store   filesExportStore
	limiter *cooldownLimiter
	// slots bounds concurrent builds on this API task.
	slots chan struct{}
	// active guards one export per user on this task between the DB check and the job insert.
	mu     sync.Mutex
	active map[uuid.UUID]bool
	limits filesArchiveLimits
	// timeout bounds one export (filesExportJobTimeout; tests shorten it).
	timeout time.Duration
	// heartbeat and tick are filesExportHeartbeat and filesExportTick (tests shorten them).
	heartbeat, tick time.Duration
	// tempDir holds manifest spools ("" for the OS default).
	tempDir string
	// wg tracks running exports so tests can wait for them.
	wg sync.WaitGroup
}

func newFilesExports(store filesExportStore) *filesExports {
	return &filesExports{
		store:     store,
		limiter:   newCooldownLimiter(filesExportCooldown),
		slots:     make(chan struct{}, maxConcurrentFilesExports),
		active:    map[uuid.UUID]bool{},
		limits:    defaultFilesArchiveLimits,
		timeout:   filesExportJobTimeout,
		heartbeat: filesExportHeartbeat,
		tick:      filesExportTick,
	}
}

// claim marks userID's export as running on this task; false when one already is.
func (f *filesExports) claim(userID uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.active[userID] {
		return false
	}
	f.active[userID] = true
	return true
}

func (f *filesExports) release(userID uuid.UUID) {
	f.mu.Lock()
	delete(f.active, userID)
	f.mu.Unlock()
}

// User-facing job and error messages. They state facts only: how the links reach the user
// (email, or the API log on a self-hosted install) is the frontend's delivery copy.
const (
	msgFilesExportRunning = "A files export is already in progress."
	msgFilesExportRecent  = "A files export was requested recently; please wait before requesting another."
	msgFilesExportReady   = "Files export ready."
	msgFilesExportNothing = "You have no stored files to export."
)

// EnqueueFilesExport creates a pending files-export Job and builds it in the background. Returns
// 202 with the Job; 409 while the user's previous files export is still running; 429 within the
// cooldown. The download links are emailed, never returned.
func (h *Handler) EnqueueFilesExport(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	fe := h.files
	if fe == nil || fe.store == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "Files export is unavailable", nil)
		return
	}
	if !fe.claim(userID) {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, msgFilesExportRunning, nil)
		return
	}
	started := false
	defer func() {
		if !started {
			fe.release(userID)
		}
	}()

	// The in-process claim above covers this task; this covers other tasks. A request racing
	// one on another task between this check and CreateJob can still slip through: rare, and
	// harmless beyond one extra export, so there is no unique constraint behind it.
	active, err := fe.store.HasActiveJobOfType(r.Context(), userID, models.JobTypeAccountFilesExport)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to check running exports", err)
		return
	}
	if active {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, msgFilesExportRunning, nil)
		return
	}
	recent, err := fe.store.HasRecentJobOfType(r.Context(), userID, models.JobTypeAccountFilesExport, time.Now().Add(-filesExportCooldown))
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to check recent export requests", err)
		return
	}
	if recent || !fe.limiter.allow(userID) {
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet, msgFilesExportRecent, nil)
		return
	}

	progress, _ := json.Marshal(models.AccountExportProgress{Phase: models.AccountExportPhaseQueued})
	job, err := fe.store.CreateJob(r.Context(), userID, models.Job{
		JobType:   models.JobTypeAccountFilesExport,
		Reference: userID.String(),
		Status:    models.JobStatusPending,
		Progress:  string(progress),
	})
	if err != nil {
		fe.limiter.forget(userID) // nothing was started
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to start files export", err)
		return
	}
	fe.store.AuditAccountExport(r.Context(), userID, "files_requested", "user requested files export", map[string]any{
		"job_id": job.ID.String(),
	})

	// Detached from the request (the build outlives the response) but not from the server: a
	// shutdown cancels it, and it is marked failed.
	started = true
	fe.wg.Add(1)
	go func(userID, jobID uuid.UUID) {
		defer fe.wg.Done()
		defer fe.release(userID)
		ctx, cancel := context.WithTimeout(h.backgroundContext(), fe.timeout)
		defer cancel()
		h.runFilesExport(ctx, userID, jobID)
	}(userID, job.ID)

	h.logger.Info("files export enqueued", zap.String("user_id", userID.String()), zap.String("job_id", job.ID.String()))
	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, job)
}

// GetFilesExport returns a files-export Job. Its progress carries the phase, counts, parts and
// bytes — never a download link.
func (h *Handler) GetFilesExport(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	if h.files == nil || h.files.store == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "Files export is unavailable", nil)
		return
	}
	id, err := uuid.Parse(mux.Vars(r)["id"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid export id", err)
		return
	}
	job, err := h.files.store.GetJob(r.Context(), userID, id)
	if err != nil {
		if isJobNotFound(err) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Export not found", err)
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to retrieve export", err)
		return
	}
	if job == nil || job.JobType != models.JobTypeAccountFilesExport {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Export not found", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, job)
}

// runFilesExport waits for a build slot, streams the files into ZIP parts, presigns each part and
// emails the links. Every failure, including a panic, cancellation or timeout, marks the job
// failed and removes the parts already uploaded.
func (h *Handler) runFilesExport(ctx context.Context, userID, jobID uuid.UUID) {
	fe := h.files
	metrics := telemetry.Global()
	finishJob := metrics.TrackJob(ctx, models.JobTypeAccountFilesExport)
	outcome := telemetry.JobOutcomeFailed
	defer func() { finishJob(outcome) }()
	fail := func(err error, msg string) {
		outcome = telemetry.JobOutcomeFromError(err)
		h.failFilesExport(ctx, userID, jobID, msg)
	}
	defer func() {
		if v := recover(); v != nil {
			outcome = telemetry.JobOutcomePanic
			h.logger.Error("files export: panic in build",
				zap.String("job_id", jobID.String()), zap.Any("panic", v), zap.ByteString("stack", debug.Stack()))
			h.failFilesExport(ctx, userID, jobID, "Files export failed unexpectedly")
		}
	}()

	// One build per API task at a time; the rest wait, refreshing their job so it never looks
	// abandoned.
	if err := h.waitFilesSlot(ctx, userID, jobID); err != nil {
		h.logger.Warn("files export: gave up waiting for a slot", zap.String("job_id", jobID.String()), zap.Error(err))
		fail(err, "Files export could not start in time; please try again later")
		return
	}
	defer func() { <-fe.slots }()

	if _, err := fe.store.UpdateJobStatus(ctx, userID, jobID, models.JobStatusProcessing, ""); err != nil {
		h.logger.Warn("files export: mark processing failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	h.setFilesProgress(ctx, userID, jobID, models.AccountExportProgress{Phase: models.AccountExportPhaseBuilding})

	userEmail, username, err := fe.store.ExportAccountIdentity(ctx, userID)
	if err != nil {
		h.logger.Error("files export: identity load failed", zap.String("job_id", jobID.String()), zap.Error(err))
		fail(err, "Failed to build files export")
		return
	}

	stamp := time.Now().UTC()
	// Progress is written from onProgress (after each file, throttled) and by the heartbeat below,
	// which rewrites the latest progress when nothing else has for filesExportHeartbeat. A single
	// large or slow object can take longer than that to copy, and the startup reaper fails jobs
	// not updated for an hour. progressMu covers both writers, so an older snapshot never lands
	// after a newer one.
	var (
		progressMu sync.Mutex
		lastWrite  = time.Now()
		latest     = models.AccountExportProgress{Phase: models.AccountExportPhaseBuilding}
	)
	stopHeartbeat := h.startFilesHeartbeat(ctx, func() {
		progressMu.Lock()
		defer progressMu.Unlock()
		if time.Since(lastWrite) < fe.heartbeat {
			return
		}
		lastWrite = time.Now()
		h.setFilesProgress(ctx, userID, jobID, latest)
	})
	archiver := &filesArchiver{
		store:      h.fileStore,
		src:        fe.store,
		logger:     h.logger,
		limits:     fe.limits,
		userID:     userID,
		account:    exporter.ManifestAccount{UserID: userID.String(), Email: userEmail, Username: username},
		exportedAt: stamp,
		tempDir:    fe.tempDir,
		keyFor: func(n int) string {
			return path.Join(bundlePrefix, userID.String(), fmt.Sprintf(filesExportPartName, stamp.Format("20060102-150405"), n))
		},
		onProgress: func(p filesArchiveProgress) {
			progressMu.Lock()
			defer progressMu.Unlock()
			latest = models.AccountExportProgress{
				Phase:  models.AccountExportPhaseBuilding,
				Counts: map[string]int{"files": p.Files, "missing": p.Missing},
				Parts:  p.Parts,
				Bytes:  p.Bytes,
			}
			if time.Since(lastWrite) < filesExportProgressInterval {
				return
			}
			lastWrite = time.Now()
			h.setFilesProgress(ctx, userID, jobID, latest)
		},
	}

	doneBuild := metrics.TimeFileStage(ctx, telemetry.FileOpAccountFilesExport, telemetry.FileStageBuildZip)
	parts, summary, buildErr, uploadErr := archiver.run(ctx)
	stopHeartbeat()
	doneBuild(errors.Join(buildErr, uploadErr))
	switch {
	case errors.Is(buildErr, errFilesExportTooLarge):
		h.logger.Warn("files export: over the part limit", zap.String("job_id", jobID.String()))
		fail(buildErr, fmt.Sprintf("Your files are larger than the export limit of %d parts of %s each.", fe.limits.maxParts, humanBytes(fe.limits.partMaxBytes)))
		return
	case buildErr != nil:
		h.logger.Error("files export: build failed", zap.String("job_id", jobID.String()), zap.Error(buildErr))
		fail(buildErr, "Failed to build files export")
		return
	case uploadErr != nil:
		h.logger.Error("files export: upload failed", zap.String("job_id", jobID.String()), zap.Error(uploadErr))
		fail(uploadErr, "Failed to store files export")
		return
	}
	for _, p := range parts {
		metrics.RecordFileSize(ctx, telemetry.FileOpAccountFilesExport, telemetry.FileKind("application/zip"), p.Size)
	}
	metrics.RecordFileItems(ctx, telemetry.FileOpAccountFilesExport, telemetry.FileItemFile, telemetry.FileItemExported, summary.Files)
	counts := map[string]int{"files": summary.Files, "missing": summary.Missing, "parts": len(parts)}

	removeParts := func() {
		for _, p := range parts {
			if err := h.fileStore.DeleteFile(context.WithoutCancel(ctx), p.Key); err != nil {
				h.logger.Warn("files export: failed to remove part", zap.String("key", p.Key), zap.Error(err))
			}
		}
	}

	// Nothing to download: no archive and no email, just the answer on the job.
	if summary.Files == 0 {
		removeParts()
		counts["parts"] = 0
		outcome = telemetry.JobOutcomeSuccess
		h.completeFilesExport(ctx, userID, jobID, models.AccountExportProgress{
			Phase: models.AccountExportPhaseComplete, Counts: counts, Message: msgFilesExportNothing,
		}, "files export found no stored files", map[string]any{"job_id": jobID.String(), "files": 0, "missing": summary.Missing})
		return
	}

	h.setFilesProgress(ctx, userID, jobID, models.AccountExportProgress{
		Phase: models.AccountExportPhaseUploading, Counts: counts, Parts: len(parts), Bytes: summary.Bytes,
	})

	links := make([]email.ExportPart, 0, len(parts))
	var expiresAt time.Time
	for _, p := range parts {
		url, exp, err := h.presignBundle(ctx, p.Key)
		if err != nil {
			h.logger.Error("files export: presign failed", zap.String("job_id", jobID.String()), zap.Error(err))
			removeParts()
			fail(err, "Failed to prepare download links")
			return
		}
		expiresAt = exp
		links = append(links, email.ExportPart{Number: p.Number, URL: url, SizeBytes: p.Size})
	}

	doneEmail := metrics.TimeFileStage(ctx, telemetry.FileOpAccountFilesExport, telemetry.FileStageEmail)
	err = h.sender.SendExportReady(ctx, userEmail, email.ExportReadyData{
		Username:     username,
		BundleURL:    links[0].URL,
		ExpiresAt:    expiresAt,
		FilesCount:   summary.Files,
		Kind:         email.ExportKindFiles,
		Parts:        links,
		TotalBytes:   summary.Bytes,
		MissingCount: summary.Missing,
	})
	doneEmail(err)
	if err != nil {
		h.logger.Error("files export: email send failed", zap.String("job_id", jobID.String()), zap.Error(err))
		// The links are undeliverable, so the parts are unreachable: remove them.
		removeParts()
		fail(err, "Files export built but the notification email could not be sent")
		return
	}

	outcome = telemetry.JobOutcomeSuccess
	// The message states the fact only; how the links reach the user is the frontend's delivery
	// copy (emailed on hosted builds, logged on a self-hosted one).
	h.completeFilesExport(ctx, userID, jobID, models.AccountExportProgress{
		Phase:   models.AccountExportPhaseComplete,
		Counts:  counts,
		Parts:   len(parts),
		Bytes:   summary.Bytes,
		Message: msgFilesExportReady,
	}, "files export delivered", map[string]any{
		"job_id":  jobID.String(),
		"files":   summary.Files,
		"missing": summary.Missing,
		"parts":   len(parts),
		"size":    humanBytes(summary.Bytes),
	})
	h.logger.Info("files export complete", zap.String("job_id", jobID.String()),
		zap.Int("files", summary.Files), zap.Int("parts", len(parts)), zap.Int64("bytes", summary.Bytes))
}

// completeFilesExport records a finished export: its final progress, the job's status and the
// files_completed audit entry.
func (h *Handler) completeFilesExport(ctx context.Context, userID, jobID uuid.UUID, p models.AccountExportProgress, auditMsg string, auditMeta map[string]any) {
	h.setFilesProgress(ctx, userID, jobID, p)
	if _, err := h.files.store.UpdateJobStatus(ctx, userID, jobID, models.JobStatusComplete, ""); err != nil {
		h.logger.Warn("files export: mark complete failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	h.files.store.AuditAccountExport(ctx, userID, "files_completed", auditMsg, auditMeta)
}

// waitFilesSlot takes a build slot, refreshing the queued job while it waits.
func (h *Handler) waitFilesSlot(ctx context.Context, userID, jobID uuid.UUID) error {
	return waitExportSlot(ctx, h.files.slots, func(p models.AccountExportProgress) { h.setFilesProgress(ctx, userID, jobID, p) })
}

// waitExportSlot takes one of slots, or gives up with ctx's error when ctx ends first. While it
// waits it reports the job as queued every filesExportHeartbeat, so the job never looks abandoned.
// The reports are best effort: one that fails is logged and the wait goes on.
func waitExportSlot(ctx context.Context, slots chan struct{}, report func(models.AccountExportProgress)) error {
	select {
	case slots <- struct{}{}:
		return nil
	default:
	}
	tick := time.NewTicker(filesExportHeartbeat)
	defer tick.Stop()
	waiting := models.AccountExportProgress{
		Phase: models.AccountExportPhaseQueued, Message: "Waiting for another export to finish…",
	}
	report(waiting)
	for {
		select {
		case slots <- struct{}{}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			report(waiting)
		}
	}
}

// startFilesHeartbeat calls beat every fe.tick until the returned stop is called (stop
// waits for a beat in flight) or ctx ends.
func (h *Handler) startFilesHeartbeat(ctx context.Context, beat func()) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(h.files.tick)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-tick.C:
				beat()
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func (h *Handler) setFilesProgress(ctx context.Context, userID, jobID uuid.UUID, p models.AccountExportProgress) {
	b, err := json.Marshal(p)
	if err != nil {
		return
	}
	if err := h.files.store.UpdateJobProgress(ctx, userID, jobID, string(b)); err != nil {
		h.logger.Warn("files export: progress update failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
}

// failFilesExport marks the job failed and audits it, on a fresh context when ctx is already done
// (a timeout or shutdown must still be recorded).
func (h *Handler) failFilesExport(ctx context.Context, userID, jobID uuid.UUID, msg string) {
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
	}
	h.setFilesProgress(ctx, userID, jobID, models.AccountExportProgress{Phase: models.AccountExportPhaseFailed, Message: msg})
	if _, err := h.files.store.UpdateJobStatus(ctx, userID, jobID, models.JobStatusFailed, msg); err != nil {
		h.logger.Warn("files export: mark failed failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	h.files.store.AuditAccountExport(ctx, userID, "files_failed", "files export failed", map[string]any{
		"job_id": jobID.String(),
		"reason": msg,
	})
	// A failed export doesn't hold the cooldown (HasRecentJobOfType skips failed jobs too), so the
	// user can retry right away. The one-per-user and active-job checks still bound the load.
	h.files.limiter.forget(userID)
}

// humanBytes formats n for people: "512 B", "3.4 MB", "2.0 GB".
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

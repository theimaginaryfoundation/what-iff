package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime/debug"
	"time"

	"github.com/google/uuid"
	migration "github.com/theimaginaryfoundation/what-iff/internal/chatimport"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.uber.org/zap"
)

const (
	// JobTypeChatImport is the Job.job_type for asynchronous conversation imports.
	JobTypeChatImport = "chat_import"
	// maxChatImportBytes is the hard cap on the conversations.json file size (63 MiB).
	// Per-request limit is ~60 MB; the extra headroom covers multipart overhead. Larger exports are
	// split client-side at conversation boundaries before upload.
	maxChatImportBytes = 63 << 20
	// maxImportErrors is the cap on per-conversation errors logged in one batch; excess are summarized.
	maxImportErrors = 100
	// multipartMemory is the in-memory buffer for ParseMultipartForm. Only form field metadata
	// is kept in memory; the file part is spooled to a temp file, so this can be small.
	multipartMemory = 32 << 10 // 32 KiB
	// importProgressInterval throttles progress DB writes during a large import.
	importProgressInterval = 750 * time.Millisecond
	// chatImportJobTimeout bounds one background chat import, like account import's timeout.
	chatImportJobTimeout = 30 * time.Minute
	// importTerminalWriteTimeout bounds recording a failed import's status once its own context
	// has ended (it timed out), so the job still reaches a terminal state.
	importTerminalWriteTimeout = 15 * time.Second
	// maxConcurrentChatImports bounds the imports parsed at once per API process: a parsed archive is
	// held in memory whole.
	maxConcurrentChatImports = 2
)

// ImportChats handles POST /chat/import — accepts an OpenAI (ChatGPT) or Anthropic (Claude)
// conversations.json export and imports it as archived threads for the current user.
//
// An account has one import at a time in this process (409 while another is uploading, waiting or
// running): each keeps its upload on disk until it ends. The client sends the parts of a large
// export in turn.
//
// The request body is spooled to a temp file (capped via MaxBytesReader + LimitedReader), the export
// format is sniffed, and the actual parse + persistence run in a detached background job. The handler
// responds 202 with the Job so the client can poll progress (imported/skipped/total) and status.
func (h *Handler) ImportChats(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}

	release, ok := h.imports.claim(userID)
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusConflict, handlerutils.CodeNotSet, "An import is already running. Wait for it to finish, then try again.", nil)
		return
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()

	handlerutils.AllowSlowUpload(w, h.logger, maxChatImportBytes)
	r.Body = http.MaxBytesReader(w, r.Body, maxChatImportBytes)
	if err := r.ParseMultipartForm(multipartMemory); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			handlerutils.RespondWithError(w, h.logger, http.StatusRequestEntityTooLarge, handlerutils.CodeNotSet, "Import file too large (max 60MB)", nil)
			return
		}
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid multipart form (expected multipart/form-data with a 'file' field)", err)
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Missing import file", err)
		return
	}
	defer file.Close()

	// Spool to a temp file so the (potentially large) upload outlives the request and can be parsed
	// in the background. LimitedReader caps the file part separately as defense-in-depth (N = limit+1
	// so written > maxChatImportBytes detects overflow even if the body cap is stripped upstream).
	tmp, err := os.CreateTemp("", "chat-import-*.json")
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to stage import", err)
		return
	}
	tmpPath := tmp.Name()
	defer func() {
		if !handedOff {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	lr := &io.LimitedReader{R: file, N: int64(maxChatImportBytes) + 1}
	written, err := io.Copy(tmp, lr)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to read import file", err)
		return
	}
	if written > maxChatImportBytes {
		handlerutils.RespondWithError(w, h.logger, http.StatusRequestEntityTooLarge, handlerutils.CodeNotSet, "Import file too large (max 60MB)", nil)
		return
	}
	if written == 0 {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Import file is empty", nil)
		return
	}
	if err := tmp.Close(); err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to stage import", err)
		return
	}
	telemetry.Global().RecordFileSize(r.Context(), telemetry.FileOpChatImport, telemetry.FileKind("application/json"), written)

	// Sniff the format from the staged file so we can route to the right parser in the background.
	detectFile, err := os.Open(tmpPath)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to read staged import", err)
		return
	}
	format, derr := detectImportFormat(detectFile)
	_ = detectFile.Close()
	if derr != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Unrecognized export. Upload the conversations.json from an OpenAI or Claude export.", derr)
		return
	}

	initialProgress := marshalImportProgress(models.ImportProgress{Phase: "parsing", Source: format})
	job, err := h.ds.CreateJob(r.Context(), userID, models.Job{
		JobType:   JobTypeChatImport,
		Reference: userID.String(),
		Status:    models.JobStatusPending,
		Progress:  initialProgress,
	})
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to start import", err)
		return
	}

	// Detach from request cancellation: the background job must outlive the HTTP response.
	bgCtx, ok := middleware.CopyUserToIDContext(r.Context(), context.Background())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to start import", nil)
		return
	}

	h.logger.Info("chat import upload staged",
		zap.String("user_id", userID.String()),
		zap.String("job_id", job.ID.String()),
		zap.String("format", format),
		zap.Int64("payload_bytes", written))

	handedOff = true
	go h.runChatImport(bgCtx, userID, job.ID, tmpPath, format, release)

	handlerutils.RespondWithJSON(w, h.logger, http.StatusAccepted, job)
}

// runChatImport parses the staged export and persists it, updating the job's progress and status.
// It always removes the temp file and never leaves the job in a non-terminal state on panic.
// The run is tracked as a chat_import job, with parse/insert stage timings and per-run
// conversation counts on the file metrics; its wait for a slot is recorded on JobQueueWait.
// release ends the account's claim on the import gate. It runs before the job's last status is
// written, because a client may send its next part as soon as it reads that status.
func (h *Handler) runChatImport(ctx context.Context, userID, jobID uuid.UUID, tmpPath, format string, release func()) {
	defer release()
	fail := func(ctx context.Context, msg string) {
		release()
		h.failImportJob(ctx, userID, jobID, msg)
	}
	defer func() {
		if err := os.Remove(tmpPath); err != nil && !os.IsNotExist(err) {
			h.logger.Warn("chat import: failed to remove temp file", zap.String("path", tmpPath), zap.Error(err))
		}
	}()
	timeout := h.importTimeout
	if timeout <= 0 {
		timeout = chatImportJobTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	metrics := telemetry.Global()
	waitStart := time.Now()
	freeSlot, slotErr := h.imports.acquire(ctx)
	metrics.RecordDuration(ctx, telemetry.JobQueueWait, time.Since(waitStart), telemetry.AttrJobType.String(JobTypeChatImport))
	// Also tracked when the wait timed out, so the give-up is counted.
	finishJob := metrics.TrackJob(ctx, JobTypeChatImport)
	// Every early return below is a failure. finishJob is deferred before the recover below so it
	// runs after it and sees a panic outcome.
	outcome := telemetry.JobOutcomeFailed
	defer func() { finishJob(outcome) }()
	defer func() {
		if v := recover(); v != nil {
			outcome = telemetry.JobOutcomePanic
			h.logger.Error("chat import: panic in background job",
				zap.String("job_id", jobID.String()),
				zap.Any("panic", v),
				zap.ByteString("stack", debug.Stack()))
			fail(ctx, "Import failed unexpectedly")
		}
	}()
	if slotErr != nil {
		outcome = telemetry.JobOutcomeFromError(slotErr)
		h.logger.Warn("chat import: gave up waiting for an import slot", zap.String("job_id", jobID.String()), zap.Error(slotErr))
		fail(ctx, "Import timed out waiting for other imports to finish; please try again")
		return
	}
	defer freeSlot()

	if _, err := h.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusProcessing, ""); err != nil {
		h.logger.Error("chat import: failed to mark job processing", zap.String("job_id", jobID.String()), zap.Error(err))
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		fail(ctx, "Failed to read staged import")
		return
	}
	defer f.Close()

	now := time.Now().UTC()
	var (
		convs       []models.ImportConversation
		parseErrors []string
		// failed counts conversations that were lost, first in parsing and then in saving.
		// parseErrors is longer: it also has warnings about conversations with nothing to import.
		failed int
	)
	doneParse := metrics.TimeFileStage(ctx, telemetry.FileOpChatImport, telemetry.FileStageParse)
	switch format {
	case importFormatAnthropic:
		convs, parseErrors, failed, err = parseAnthropicArchive(ctx, f, now)
	default:
		var (
			raw       []migration.SimplifiedConversation
			malformed []string
		)
		raw, malformed, err = migration.SplitConversationArchiveFromReader(ctx, f, migration.ReaderSplitOptions{})
		if err == nil {
			convs, parseErrors, failed = prepareConversations(raw, now)
			parseErrors = append(malformed, parseErrors...)
			failed += len(malformed)
		}
	}
	doneParse(err)
	if err != nil {
		outcome = telemetry.JobOutcomeFromError(err)
		h.logger.Error("chat import: parse failed",
			zap.String("job_id", jobID.String()), zap.String("format", format), zap.Error(err))
		fail(ctx, importFailureMessage(err, "Failed to parse conversations.json"))
		return
	}

	total := len(convs)
	h.writeImportProgress(ctx, userID, jobID, models.ImportProgress{Phase: "importing", Source: format, Total: total})

	lastUpdate := time.Now()
	onProgress := func(imported, skipped int) {
		if imported+skipped >= total || time.Since(lastUpdate) >= importProgressInterval {
			lastUpdate = time.Now()
			h.writeImportProgress(ctx, userID, jobID, models.ImportProgress{
				Phase: "importing", Source: format, Total: total, Imported: imported, Skipped: skipped,
			})
		}
	}

	doneInsert := metrics.TimeFileStage(ctx, telemetry.FileOpChatImport, telemetry.FileStageInsert)
	result, err := h.ds.ImportChats(ctx, userID, convs, onProgress)
	doneInsert(err)
	if result != nil {
		failed += len(result.Errors)
		recordChatImportItems(ctx, metrics, result, failed)
	}
	if err != nil {
		outcome = telemetry.JobOutcomeFromError(err)
		// result may be partial (e.g. context cancellation); record what we have, then fail.
		h.logger.Error("chat import: datastore error",
			zap.String("job_id", jobID.String()), zap.Error(err))
		fail(ctx, importFailureMessage(err, "Failed to import some conversations"))
		return
	}

	totalErrors := len(parseErrors) + len(result.Errors)
	if totalErrors > 0 {
		allErrors := append(parseErrors, result.Errors...)
		if len(allErrors) > maxImportErrors {
			allErrors = allErrors[:maxImportErrors]
		}
		h.logger.Warn("chat import: completed with per-conversation errors",
			zap.String("job_id", jobID.String()),
			zap.Int("imported", result.Imported),
			zap.Int("skipped", result.Skipped),
			zap.Int("failed", failed),
			zap.Int("total_errors", totalErrors),
			zap.Strings("errors", allErrors))
	}

	// ImportChats only returns an error for a failure that aborts the whole run; a conversation
	// that cannot be read or saved is counted in failed and the run carries on. When nothing was
	// imported and nothing was deduplicated either, reporting the job complete would leave the
	// client showing "Imported 0 threads" with no indication that anything had gone wrong. An
	// export with nothing in it to import has no failures, and completes.
	if failed > 0 && result.Imported == 0 && result.Skipped == 0 {
		h.logger.Error("chat import: every conversation failed",
			zap.String("user_id", userID.String()),
			zap.String("job_id", jobID.String()),
			zap.Int("total", total),
			zap.Int("failed", failed),
			zap.Int("total_errors", totalErrors))
		fail(ctx, "Failed to import any conversations")
		return
	}

	outcome = telemetry.JobOutcomeSuccess
	h.writeImportProgress(ctx, userID, jobID, models.ImportProgress{
		Phase: "complete", Source: format, Total: total,
		Imported: result.Imported, Skipped: result.Skipped, Failed: failed, ImportedIDs: result.ImportedIDs,
	})
	release()
	if _, err := h.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusComplete, ""); err != nil {
		h.logger.Error("chat import: failed to mark job complete", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	h.ds.AuditChatImport(ctx, userID, "imported "+format+" conversation history", map[string]any{
		"source":   format,
		"imported": result.Imported,
		"skipped":  result.Skipped,
		"failed":   failed,
		"total":    total,
		"errors":   totalErrors,
	})

	if total > 0 && result.Imported == 0 && result.Skipped == total {
		h.logger.Info("chat import completed: all conversations already imported (dedup)",
			zap.String("user_id", userID.String()),
			zap.String("job_id", jobID.String()),
			zap.Int("skipped", result.Skipped),
			zap.Int("total_errors", totalErrors))
		return
	}

	h.logger.Info("chat import completed",
		zap.String("user_id", userID.String()),
		zap.String("job_id", jobID.String()),
		zap.Int("imported", result.Imported),
		zap.Int("skipped", result.Skipped),
		zap.Int("total_errors", totalErrors))
}

// recordChatImportItems records how many conversations one import run imported, skipped as
// duplicates, and failed to read or save.
func recordChatImportItems(ctx context.Context, metrics *telemetry.Metrics, result *models.ImportResult, failed int) {
	metrics.RecordFileItems(ctx, telemetry.FileOpChatImport, telemetry.FileItemConversation, telemetry.FileItemImported, result.Imported)
	metrics.RecordFileItems(ctx, telemetry.FileOpChatImport, telemetry.FileItemConversation, telemetry.FileItemSkipped, result.Skipped)
	metrics.RecordFileItems(ctx, telemetry.FileOpChatImport, telemetry.FileItemConversation, telemetry.FileItemFailed, failed)
}

// importFailureMessage is the user-safe job error for err: a timeout says so (anything already
// imported stays imported), anything else gets fallback.
func importFailureMessage(err error, fallback string) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "Import timed out before completing; some conversations may have been imported"
	}
	return fallback
}

// failImportJob marks the import job failed with a user-safe message, preserving last-known progress.
// When the run's context has already ended (it timed out), the status is written on a fresh
// short-lived one so the job doesn't stay "processing".
func (h *Handler) failImportJob(ctx context.Context, userID, jobID uuid.UUID, msg string) {
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), importTerminalWriteTimeout)
		defer cancel()
	}
	if _, err := h.ds.UpdateJobStatus(ctx, userID, jobID, models.JobStatusFailed, msg); err != nil {
		h.logger.Error("chat import: failed to mark job failed", zap.String("job_id", jobID.String()), zap.Error(err))
	}
	h.ds.AuditChatImport(ctx, userID, "conversation import failed: "+msg, map[string]any{"success": false})
}

// writeImportProgress persists a progress snapshot, logging (but not failing) on error.
func (h *Handler) writeImportProgress(ctx context.Context, userID, jobID uuid.UUID, p models.ImportProgress) {
	if err := h.ds.UpdateJobProgress(ctx, userID, jobID, marshalImportProgress(p)); err != nil {
		h.logger.Warn("chat import: failed to update progress", zap.String("job_id", jobID.String()), zap.Error(err))
	}
}

// marshalImportProgress encodes progress to JSON; on the (practically impossible) marshal error it
// returns an empty string so the caller still makes forward progress.
func marshalImportProgress(p models.ImportProgress) string {
	b, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// openaiImportOrigin maps a ChatGPT export author.role to a persistable MessageOrigin.
// ok=false means the message is not imported:
//   - knownSkip=true  for expected non-chat roles (system/tool) — silent drop
//   - knownSkip=false for truly unknown roles — counted and surfaced as a parse warning
func openaiImportOrigin(role string) (origin models.MessageOrigin, ok bool, knownSkip bool) {
	switch role {
	case "user":
		return models.MessageOriginUser, true, false
	case "assistant":
		return models.MessageOriginAssistant, true, false
	case "system", "tool":
		// Common in ChatGPT exports (hidden prompts, browsing/file tool payloads). We only
		// persist the user/assistant transcript; these are expected and must not look like failures.
		return "", false, true
	default:
		return "", false, false
	}
}

// prepareConversations filters and maps raw parsed conversations, returning per-conversation parse
// errors separately, and how many conversations those errors lost (one with no messages to import
// is not a loss). now must be in UTC and is used as the fallback when create_time is absent;
// callers should inject a fixed value in tests for deterministic output.
func prepareConversations(raw []migration.SimplifiedConversation, now time.Time) (convs []models.ImportConversation, errs []string, failed int) {
	now = now.UTC() // normalize defensively in case caller passes a non-UTC value
	convs = make([]models.ImportConversation, 0, len(raw))

	for _, r := range raw {
		ts := now
		if r.CreateTime != nil {
			ts = floatToTime(*r.CreateTime)
		}
		title := models.NormalizeImportedTitle(r.Title, "Imported chat "+ts.Format("2006-01-02 15:04"))

		var (
			msgs         []models.ChatMessage
			unknownRoles int
		)
		for _, m := range r.Messages {
			origin, ok, knownSkip := openaiImportOrigin(m.Role)
			if !ok {
				if !knownSkip {
					unknownRoles++
				}
				continue
			}

			if m.Text == "" {
				continue
			}

			sentAt := now
			if m.CreateTime != nil {
				sentAt = floatToTime(*m.CreateTime)
			}

			msgs = append(msgs, models.ChatMessage{
				Message:    m.Text,
				Origin:     origin,
				ReadStatus: models.MessageReadStatusRead,
				SentAt:     sentAt,
			})
		}

		if unknownRoles > 0 {
			errs = append(errs, fmt.Sprintf("conversation %q: dropped %d message(s) with unknown/unsupported roles", models.TruncateImportTitle(title), unknownRoles))
		}

		if len(msgs) == 0 {
			errs = append(errs, fmt.Sprintf("conversation %q: no user/assistant messages after filtering; skipped", models.TruncateImportTitle(title)))
			continue
		}

		if r.ConversationID == "" {
			errs = append(errs, fmt.Sprintf("conversation %q: missing conversation ID; skipped", models.TruncateImportTitle(title)))
			failed++
			continue
		}

		createdAt := now
		if r.CreateTime != nil {
			createdAt = floatToTime(*r.CreateTime)
		}

		convs = append(convs, models.ImportConversation{
			Title:      title,
			CreatedAt:  createdAt,
			Source:     models.ChatSourceOpenAI,
			ImportHash: models.ConversationImportHash(r.ConversationID),
			Messages:   msgs,
		})
	}

	return convs, errs, failed
}

// floatToTime converts a Unix float64 timestamp (as used in ChatGPT exports) to a UTC time,
// preserving sub-second precision. math.Modf avoids float subtraction rounding that can produce
// negative nanoseconds. nsec is clamped to [0, 1e9); values at the boundary are biased inward
// by at most one nanosecond — an acceptable trade-off for correctness.
func floatToTime(ts float64) time.Time {
	sec, frac := math.Modf(ts)
	nsec := int64(frac * 1e9)
	if nsec < 0 {
		nsec = 0
	} else if nsec >= 1e9 {
		nsec = 1e9 - 1
	}
	return time.Unix(int64(sec), nsec).UTC()
}

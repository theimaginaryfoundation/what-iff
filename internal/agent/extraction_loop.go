package agent

// The agentic memory extraction loop (ADR 0x058). At a checkpoint, step 2 (extract memories) runs
// as a bounded tool loop instead of one structured call: the model can check what is already
// stored (find_context) before it writes, correct or archive a loaded memory it can see is wrong,
// and keep a self-notes log of what it did and skipped. New memories it creates are staged and go
// through the same merge step (compactMemoriesFromCheckpoint) the one-shot extraction feeds, so
// dedup, provenance and the compaction audit work as before.
//
// The loop never writes the scratchpad (its input, not its target) and has no user-facing,
// spending or social tool: the toolset is extractionToolNames, and a test pins it.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	// extractionLoopEnv forces the loop on ("on"/"true"/"1"/"yes") or off ("off"/"false"/"0"/"no")
	// for every account. Unset (or anything else), each account's own opt-in decides
	// (UserPreferences.ExperimentalMemoryExtractionLoop, off by default).
	extractionLoopEnv = "MEMORY_EXTRACTION_LOOP"
	// extractionLoopMaxRoundsEnv lowers the round cap (1..maxExtractionRounds).
	extractionLoopMaxRoundsEnv = "MEMORY_EXTRACTION_LOOP_MAX_ROUNDS"
	// maxExtractionRounds is the loop's ceiling. Most checkpoints should need 2-3 rounds; the cap
	// is headroom for a busy one, not a target.
	maxExtractionRounds = 10
	// maxExtractionOutcomeRunes caps the model's closing note kept in the log.
	maxExtractionOutcomeRunes = 600
)

// extractionLoopSwitch is who decides whether the loop runs.
type extractionLoopSwitch int

const (
	// extractionLoopPerUser leaves it to each account's opt-in.
	extractionLoopPerUser extractionLoopSwitch = iota
	// extractionLoopForcedOn runs it for every account.
	extractionLoopForcedOn
	// extractionLoopForcedOff runs it for none, opted in or not.
	extractionLoopForcedOff
)

// extractionLoopConfig is who decides whether the loop runs, and its round cap.
type extractionLoopConfig struct {
	mode      extractionLoopSwitch
	maxRounds int
}

// extractionLoopSettings reads the loop's configuration. Tests replace it.
var extractionLoopSettings = func() extractionLoopConfig {
	return extractionLoopConfigFrom(os.Getenv)
}

// extractionLoopConfigFrom reads the loop's configuration through getenv. A round cap that is not a
// number, or is out of range, falls back to (or is clamped to) the ceiling: the cap bounds cost.
func extractionLoopConfigFrom(getenv func(string) string) extractionLoopConfig {
	cfg := extractionLoopConfig{maxRounds: maxExtractionRounds}
	switch strings.ToLower(strings.TrimSpace(getenv(extractionLoopEnv))) {
	case "on", "true", "1", "yes":
		cfg.mode = extractionLoopForcedOn
	case "off", "false", "0", "no":
		cfg.mode = extractionLoopForcedOff
	}
	if raw := strings.TrimSpace(getenv(extractionLoopMaxRoundsEnv)); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			cfg.maxRounds = min(v, maxExtractionRounds)
		}
	}
	return cfg
}

// extractionRoundsResult is how a run of the loop ended.
type extractionRoundsResult struct {
	// rounds is how many model calls were made.
	rounds int
	// final is the model's closing text, when it ended the loop itself.
	final  string
	status models.ExtractionStatus
}

// extractionLoopOn reports whether the loop runs for userID: forced by the deployment, else the
// account's opt-in. A preference that cannot be read keeps the one-shot extraction.
func (a *Agent) extractionLoopOn(ctx context.Context, userID uuid.UUID, cfg extractionLoopConfig) bool {
	switch cfg.mode {
	case extractionLoopForcedOn:
		return true
	case extractionLoopForcedOff:
		return false
	}
	if a.ds == nil {
		return false
	}
	prefs, err := a.ds.GetUserPreferences(ctx, userID)
	if err != nil || prefs == nil {
		a.logger.Warn("could not read the extraction loop preference; using the one-shot extraction",
			zap.String("user_id", userID.String()), zap.Error(err))
		return false
	}
	return prefs.ExperimentalMemoryExtractionLoop != nil && *prefs.ExperimentalMemoryExtractionLoop
}

// errExtractionLoopNoStart is a loop whose first model call failed, so it did nothing and the
// caller can fall back to the one-shot extraction.
var errExtractionLoopNoStart = errors.New("extraction loop: first call failed")

// runExtractionRounds drives the loop: call the model, run the tools it asks for, feed the results
// back, until it answers without asking for a tool (done) or maxRounds calls have been made
// (capped). At the cap it stops: unlike a chat turn there is no reply to force, and the tools'
// effects are already recorded. afterRound runs after each round's tools, for the caller to save
// its log. A failed first call is errExtractionLoopNoStart; a later failure is returned with the
// rounds already made, whose effects stand.
func runExtractionRounds(
	ctx context.Context,
	adapter provider.AgentAdapter,
	maxRounds int,
	execute func(ctx context.Context, round int, use provider.ToolUse) provider.ToolResult,
	afterRound func(round int),
) (extractionRoundsResult, error) {
	if maxRounds <= 0 {
		maxRounds = maxExtractionRounds
	}
	res := extractionRoundsResult{status: models.ExtractionStatusRunning}
	for round := 1; round <= maxRounds; round++ {
		if err := ctx.Err(); err != nil {
			res.status = models.ExtractionStatusFailed
			return res, err
		}
		final, uses, err := adapter.Call(ctx)
		if err != nil {
			res.status = models.ExtractionStatusFailed
			if round == 1 {
				return res, fmt.Errorf("%w: %w", errExtractionLoopNoStart, err)
			}
			return res, err
		}
		res.rounds = round
		if len(uses) == 0 {
			// The early exit: the model asked for nothing more.
			if final != nil {
				res.final = strings.TrimSpace(final.Text)
			}
			res.status = models.ExtractionStatusDone
			return res, nil
		}
		results := make([]provider.ToolResult, len(uses))
		for i, use := range uses {
			results[i] = execute(ctx, round, use)
			results[i].ID = use.ID
		}
		adapter.AppendToolResults(results)
		if afterRound != nil {
			afterRound(round)
		}
	}
	res.status = models.ExtractionStatusCapped
	return res, nil
}

// extractMemoriesAgentic runs the extraction loop for a checkpoint when it is switched on. req is
// the extraction call the one-shot path would make (its conversation: Context or
// PreviousResponseID, and Instructions), without a schema. handled is false when the loop is off or
// could not start: the caller then runs the one-shot extraction, and the log (if any) records the
// fallback. When handled, staged memories have gone through the merge step already.
func (a *Agent) extractMemoriesAgentic(
	ctx context.Context,
	userID, chatID uuid.UUID,
	req provider.UtilityRequest,
	inferenceModelContext *provider.ModelContext,
	chatCtx *chatContext,
	compactionEventID *uuid.UUID,
) (handled bool, err error) {
	cfg := extractionLoopSettings()
	if chatCtx == nil || chatCtx.chat == nil || !a.extractionLoopOn(ctx, userID, cfg) {
		return false, nil
	}
	t, err := a.utilityTargetFor(ctx, provider.UtilityRoleMemory)
	if err != nil {
		// The one-shot call resolves the same role and reports the same error its own way.
		return false, nil
	}
	ctx = telemetry.WithCallPath(ctx, telemetry.CallPathMemory)

	box := a.newExtractionToolbox(chatCtx)
	log := &models.ExtractionLog{
		Mode:      models.ExtractionModeLoop,
		Status:    models.ExtractionStatusRunning,
		Model:     t.name,
		MaxRounds: cfg.maxRounds,
		StartedAt: time.Now().UTC(),
	}
	box.log = log

	req = buildExtractionLoopRequest(userID, req, a.extractionLoopPrompt(ctx, chatCtx.chat), chatCtx, time.Now())
	adapter, err := a.utilityToolAdapter(ctx, t, req, box.specs())
	if err != nil {
		a.logger.Warn("extraction loop: no tool adapter for the memory model; using one-shot extraction",
			zap.String("model", t.name), zap.Error(err))
		a.saveExtractionFallback(ctx, userID, compactionEventID, log, err)
		return false, nil
	}

	// Intent first: the header is on the record before the first call, so a loop that dies shows
	// where it stopped.
	a.saveExtractionLog(ctx, userID, compactionEventID, log)
	res, loopErr := runExtractionRounds(ctx, adapter, cfg.maxRounds, box.execute, func(int) {
		a.saveExtractionLog(ctx, userID, compactionEventID, log)
	})
	if errors.Is(loopErr, errExtractionLoopNoStart) {
		a.logger.Warn("extraction loop: first call failed; using one-shot extraction",
			zap.String("model", t.name), zap.Error(loopErr))
		a.saveExtractionFallback(ctx, userID, compactionEventID, log, loopErr)
		return false, nil
	}

	log.Rounds = res.rounds
	log.Status = res.status
	log.Outcome = truncateRunes(res.final, maxExtractionOutcomeRunes)
	if loopErr != nil {
		log.Error = loopErr.Error()
		a.logger.Error("extraction loop failed part way; keeping what it did", zap.Int("rounds", res.rounds), zap.Error(loopErr))
	}
	a.metrics().Record(ctx, telemetry.MemoryExtractionRounds, float64(res.rounds),
		telemetry.AttrOutcome.String(string(res.status)))

	// Staged memories go through the merge step, after the loaded set is brought up to date with
	// what the loop archived or corrected.
	// Like the one-shot path, the merge step runs even with nothing staged: it is also the
	// roll-forward that compacts loaded duplicates.
	box.applyToLoadedMemories()
	// A memory the merge step could not store does not end the run; it is reported with the loop's own
	// error below.
	pages, storeErr := a.compactMemoriesFromCheckpoint(ctx, userID, chatID, chatCtx.chat.PersonalityID, inferenceModelContext, chatCtx, box.staged, compactionEventID)
	log.Entries = append(log.Entries, pages...)
	finished := time.Now().UTC()
	log.FinishedAt = &finished
	a.saveExtractionLog(ctx, userID, compactionEventID, log)
	a.logger.Info("extraction loop finished",
		zap.String("chat_id", chatID.String()), zap.Int("rounds", res.rounds),
		zap.String("status", string(res.status)), zap.Int("staged", len(box.staged)))
	return true, errors.Join(loopErr, storeErr)
}

// buildExtractionLoopRequest is the loop's first call over conversation (extractMemoriesAgentic's
// req). prompt is extractionLoopPrompt's, and now dates the loaded memories' ages.
func buildExtractionLoopRequest(userID uuid.UUID, conversation provider.UtilityRequest, prompt string, chatCtx *chatContext, now time.Time) provider.UtilityRequest {
	req := conversation
	req.Schema = nil
	req.History = append(append([]provider.UtilityMessage(nil), req.History...),
		provider.UtilityMessage{Role: provider.UtilityMessageDeveloper, Text: extractionLoopDeveloperNote(chatCtx, now)})
	req.Input = prompt
	req.MaxOutputTokens = provider.DefaultMaxContentLength
	req.SafetyUserID = userID.String()
	return req
}

// saveExtractionLog writes the log onto the checkpoint's audit record. It is best-effort: the
// receipt never blocks extraction.
func (a *Agent) saveExtractionLog(ctx context.Context, userID uuid.UUID, compactionEventID *uuid.UUID, log *models.ExtractionLog) {
	if compactionEventID == nil || log == nil || a.ds == nil {
		return
	}
	if err := a.ds.SetCompactionEventExtractionLog(ctx, userID, *compactionEventID, log); err != nil {
		a.logger.Warn("failed to save the extraction log", zap.String("compaction_event_id", compactionEventID.String()), zap.Error(err))
	}
}

// saveExtractionFallback records that the loop could not run and the one-shot extraction ran in
// its place.
func (a *Agent) saveExtractionFallback(ctx context.Context, userID uuid.UUID, compactionEventID *uuid.UUID, log *models.ExtractionLog, cause error) {
	log.Mode = models.ExtractionModeSingle
	log.Status = models.ExtractionStatusDone
	log.Error = "the extraction loop could not start, so the one-shot extraction ran instead: " + cause.Error()
	finished := time.Now().UTC()
	log.FinishedAt = &finished
	a.saveExtractionLog(ctx, userID, compactionEventID, log)
}

// truncateRunes cuts s to at most n runes, marking the cut.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

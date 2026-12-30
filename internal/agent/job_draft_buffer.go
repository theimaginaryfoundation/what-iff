package agent

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type jobDraftDeltaBuffer struct {
	persistParent context.Context
	ds            *datastore.Datastore
	logger        *zap.Logger
	userID        uuid.UUID
	jobID         uuid.UUID
	minChunkChars int
	maxWait       time.Duration
	// appendChunks persists a flushed chunk; defaults to AppendJobDraftDeltas (reply
	// text). The reasoning buffer targets AppendJobDraftReasoning instead.
	appendChunks func(ctx context.Context, userID, jobID uuid.UUID, chunks []string) error
	field        string

	mu        sync.Mutex
	pending   string
	allText   string
	lastFlush time.Time
	// breakBeforeNext is set at a tool-round boundary so the next round's text starts a new
	// paragraph instead of running on from the previous round's ("…anything.Tool report").
	breakBeforeNext bool
	// finalRoundStart is where the latest round's text starts in allText, in bytes: the end of
	// the text so far at each boundary, past the paragraph break once the next round writes.
	// The reply's final round is read aloud from here (ADR 0x052 §6).
	finalRoundStart int
	// rounds counts the tool-round boundaries so far, so a reader can tell a round that
	// turned out not to be the last.
	rounds int
}

func newJobDraftDeltaBuffer(
	persistParent context.Context,
	ds *datastore.Datastore,
	logger *zap.Logger,
	job *models.Job,
	minChunkChars int,
	maxWait time.Duration,
) *jobDraftDeltaBuffer {
	if job == nil || ds == nil || job.ID == uuid.Nil || job.UserID == uuid.Nil {
		return &jobDraftDeltaBuffer{}
	}
	if persistParent == nil {
		persistParent = context.Background()
	}
	if minChunkChars <= 0 {
		minChunkChars = 1
	}
	if maxWait <= 0 {
		maxWait = 250 * time.Millisecond
	}
	return &jobDraftDeltaBuffer{
		persistParent: persistParent,
		ds:            ds,
		logger:        logger,
		userID:        job.UserID,
		jobID:         job.ID,
		minChunkChars: minChunkChars,
		maxWait:       maxWait,
		appendChunks:  ds.AppendJobDraftDeltas,
		field:         "draft_deltas",
		lastFlush:     time.Now(),
	}
}

// newJobDraftReasoningBuffer is newJobDraftDeltaBuffer targeting the job's
// draft_reasoning, so live model reasoning reaches the polling client the same way
// reply text does.
func newJobDraftReasoningBuffer(
	persistParent context.Context,
	ds *datastore.Datastore,
	logger *zap.Logger,
	job *models.Job,
	minChunkChars int,
	maxWait time.Duration,
) *jobDraftDeltaBuffer {
	b := newJobDraftDeltaBuffer(persistParent, ds, logger, job, minChunkChars, maxWait)
	if b.ds != nil {
		b.appendChunks = ds.AppendJobDraftReasoning
		b.field = "draft_reasoning"
	}
	return b
}

// ResetReasoning discards everything buffered and persisted so far and empties the
// job's draft_reasoning. Only meaningful on a reasoning buffer: it is the
// ReasoningStream.OnReset hook, fired when a streamed attempt is discarded.
func (b *jobDraftDeltaBuffer) ResetReasoning() {
	if b == nil || b.ds == nil {
		return
	}
	b.mu.Lock()
	b.pending = ""
	b.allText = ""
	b.lastFlush = time.Now()
	b.mu.Unlock()
	writeCtx, cancel := context.WithTimeout(b.persistParent, jobDraftDeltaPersistTimeout)
	defer cancel()
	if err := b.ds.ResetJobDraftReasoning(writeCtx, b.userID, b.jobID); err != nil && b.logger != nil {
		b.logger.Warn("failed to reset job draft reasoning",
			zap.String("job_id", b.jobID.String()),
			zap.Error(err))
	}
}

func (b *jobDraftDeltaBuffer) HandleDelta(delta string) {
	if b == nil || b.ds == nil || delta == "" {
		return
	}
	var flushChunk string
	now := time.Now()
	b.mu.Lock()
	if b.breakBeforeNext {
		b.breakBeforeNext = false
		brk := paragraphBreakBefore(b.allText, delta)
		b.finalRoundStart = len(b.allText) + len(brk)
		delta = brk + delta
	}
	b.pending += delta
	b.allText += delta
	shouldFlush := len(b.pending) >= b.minChunkChars || now.Sub(b.lastFlush) >= b.maxWait
	if shouldFlush {
		flushChunk = b.pending
		b.pending = ""
		b.lastFlush = now
	}
	b.mu.Unlock()

	if flushChunk != "" {
		b.persist(flushChunk)
	}
}

func (b *jobDraftDeltaBuffer) Flush() {
	if b == nil || b.ds == nil {
		return
	}
	b.mu.Lock()
	flushChunk := b.pending
	b.pending = ""
	b.lastFlush = time.Now()
	b.mu.Unlock()
	if flushChunk != "" {
		b.persist(flushChunk)
	}
}

// MarkRoundBoundary records that a tool round ran; the next text delta is prefixed with a
// paragraph break when earlier text exists. The break goes through HandleDelta like any other
// text, so persisted deltas and the final message still match exactly.
func (b *jobDraftDeltaBuffer) MarkRoundBoundary() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.breakBeforeNext = b.allText != ""
	b.finalRoundStart = len(b.allText)
	b.rounds++
	b.mu.Unlock()
}

// liveText is the text streamed so far, where the latest round starts in it, and how
// many round boundaries there have been: what a reply read aloud as it streams follows.
func (b *jobDraftDeltaBuffer) liveText() (text string, roundStart, rounds int) {
	if b == nil {
		return "", 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.allText, b.finalRoundStart, b.rounds
}

// streamed is the reply's text as streamed, trimmed as it is saved, and where its final
// round starts in that text; "" when nothing streamed.
func (b *jobDraftDeltaBuffer) streamed() (string, int) {
	if b == nil {
		return "", 0
	}
	b.mu.Lock()
	all, start := b.allText, b.finalRoundStart
	b.mu.Unlock()
	return trimWithOffset(all, start)
}

// trimWithOffset trims text as strings.TrimSpace does and moves offset with it, kept
// within the trimmed text.
func trimWithOffset(text string, offset int) (string, int) {
	lead := len(text) - len(strings.TrimLeftFunc(text, unicode.IsSpace))
	trimmed := strings.TrimSpace(text)
	offset -= lead
	if offset < 0 {
		offset = 0
	}
	if offset > len(trimmed) {
		offset = len(trimmed)
	}
	return trimmed, offset
}

// paragraphBreakBefore is the separator needed between prior text and next so they read as
// separate paragraphs, reusing any newlines either side already has.
func paragraphBreakBefore(prior, next string) string {
	trailing := len(prior) - len(strings.TrimRight(prior, "\n"))
	leading := len(next) - len(strings.TrimLeft(next, "\n"))
	if missing := 2 - trailing - leading; missing > 0 {
		return strings.Repeat("\n", missing)
	}
	return ""
}

func (b *jobDraftDeltaBuffer) persist(chunk string) {
	if chunk == "" || b.ds == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(b.persistParent, jobDraftDeltaPersistTimeout)
	defer cancel()
	if err := b.appendChunks(writeCtx, b.userID, b.jobID, []string{chunk}); err != nil && b.logger != nil {
		b.logger.Warn("failed to append job draft chunk",
			zap.String("field", b.field),
			zap.String("job_id", b.jobID.String()),
			zap.Int("chunk_chars", len(chunk)),
			zap.Error(err))
	}
}

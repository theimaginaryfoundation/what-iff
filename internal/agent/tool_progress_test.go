package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

type fakeProgressWriter struct {
	mu       sync.Mutex
	payloads []string
	err      error
	// gate, when set, blocks each write until it can receive (simulates a slow datastore).
	gate chan struct{}
}

func (f *fakeProgressWriter) UpdateJobProgress(_ context.Context, _, _ uuid.UUID, progress string) error {
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payloads = append(f.payloads, progress)
	return f.err
}

func (f *fakeProgressWriter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.payloads)
}

// latest decodes the most recent write.
func (f *fakeProgressWriter) latest(t *testing.T) models.ChatTurnProgress {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.payloads, "no progress written")
	var out models.ChatTurnProgress
	require.NoError(t, json.Unmarshal([]byte(f.payloads[len(f.payloads)-1]), &out))
	return out
}

func testChatJob() *models.Job {
	return &models.Job{ID: uuid.New(), UserID: uuid.New(), JobType: "chat_message"}
}

func TestJobToolProgress_StartedThenFinished(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	require.NotNil(t, p)
	clock := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { clock = clock.Add(time.Second); return clock }

	p.Started(1, provider.ToolUse{ID: "call-1", Name: "list_memories", Input: []byte(`{"q":"fox"}`)})
	require.Eventually(t, func() bool { return w.count() >= 1 }, time.Second, 5*time.Millisecond)
	running := w.latest(t).ToolCalls
	require.Len(t, running, 1)
	assert.Equal(t, "call-1", running[0].ID)
	assert.Equal(t, "list_memories", running[0].Name)
	assert.Equal(t, `{"q":"fox"}`, running[0].Input)
	assert.Equal(t, models.ChatTurnToolRunning, running[0].Status)
	assert.Equal(t, 1, running[0].Round)
	assert.Nil(t, running[0].FinishedAt)

	p.Finished(provider.ToolResult{ID: "call-1", Output: `{"items":[]}`})
	p.Close()
	done := w.latest(t).ToolCalls
	require.Len(t, done, 1)
	assert.Equal(t, models.ChatTurnToolComplete, done[0].Status)
	assert.Equal(t, `{"items":[]}`, done[0].Output)
	require.NotNil(t, done[0].FinishedAt)
	assert.True(t, done[0].FinishedAt.After(done[0].StartedAt))
}

// Most built-in tools answer a bad argument with {"error": ...} and no error flag. The saved call
// counts as failed, so the live one does too (what-iff#763).
func TestJobToolProgress_AnOutputThatReportsAnErrorIsAFailure(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)

	p.Started(0, provider.ToolUse{ID: "a", Name: "move_files"})
	p.Finished(provider.ToolResult{ID: "a", Output: `{"error":"not a file id"}`})
	p.Close()

	calls := w.latest(t).ToolCalls
	require.Len(t, calls, 1)
	assert.Equal(t, models.ChatTurnToolError, calls[0].Status)
	assert.Equal(t, `{"error":"not a file id"}`, calls[0].Output)
}

func TestJobToolProgress_ErrorResultAndOrdering(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)

	p.Started(0, provider.ToolUse{ID: "a", Name: "first"})
	p.Finished(provider.ToolResult{ID: "a", Output: "ok"})
	p.Started(0, provider.ToolUse{ID: "b", Name: "second"})
	p.Finished(provider.ToolResult{ID: "b", Output: "boom", IsErr: true})
	p.Close()

	final := w.latest(t).ToolCalls
	require.Len(t, final, 2)
	assert.Equal(t, []string{"first", "second"}, []string{final[0].Name, final[1].Name})
	assert.Equal(t, models.ChatTurnToolComplete, final[0].Status)
	assert.Equal(t, models.ChatTurnToolError, final[1].Status)
	assert.Equal(t, "boom", final[1].Output)
}

func TestJobToolProgress_FinishedForUnknownCallIsIgnored(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	p.Finished(provider.ToolResult{ID: "never-started", Output: "x"})
	p.Close()
	assert.Zero(t, w.count())
}

func TestJobToolProgress_TruncatesPreviewsRuneSafely(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	long := strings.Repeat("🦊", toolProgressPreviewRunes+50)

	p.Started(0, provider.ToolUse{ID: "a", Name: "big", Input: []byte(long)})
	p.Finished(provider.ToolResult{ID: "a", Output: long})
	p.Close()

	final := w.latest(t).ToolCalls[0]
	for _, s := range []string{final.Input, final.Output} {
		assert.True(t, utf8.ValidString(s))
		assert.LessOrEqual(t, utf8.RuneCountInString(s), toolProgressPreviewRunes+1) // + ellipsis
		assert.True(t, strings.HasSuffix(s, "…"))
	}
}

// A card tool's output (generate_expressions' candidates) reaches the live timeline whole, so the
// chat can show the card while the turn still runs.
func TestJobToolProgress_CardToolOutputIsNotCutAtThePreviewCap(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	out := `{"status":"ready","candidates":[` + strings.Repeat(`{"candidate_id":"00000000-0000-0000-0000-000000000000","expression":"happy","requested":true},`, 9) + `],"instruction":"` + strings.Repeat("ask the user which to keep. ", 20) + `"}`
	require.Greater(t, utf8.RuneCountInString(out), toolProgressPreviewRunes)

	p.Started(0, provider.ToolUse{ID: "a", Name: "generate_expressions", Input: []byte(`{}`)})
	p.Finished(provider.ToolResult{ID: "a", Output: out})
	p.Close()

	assert.Equal(t, out, w.latest(t).ToolCalls[0].Output)
}

func TestJobToolProgress_FlushesBufferedTextBeforeRecordingStart(t *testing.T) {
	w := &fakeProgressWriter{}
	var p *jobToolProgress
	entriesAtFlush := -1
	p = newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), func() {
		p.mu.Lock()
		entriesAtFlush = len(p.entries)
		p.mu.Unlock()
	})
	p.Started(0, provider.ToolUse{ID: "a", Name: "t"})
	p.Close()
	assert.Equal(t, 0, entriesAtFlush, "buffered text is flushed before the tool row exists")
	assert.Len(t, w.latest(t).ToolCalls, 1)
}

func TestJobToolProgress_SlowDatastoreDoesNotBlockTheLoop(t *testing.T) {
	w := &fakeProgressWriter{gate: make(chan struct{})}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)

	start := time.Now()
	p.Started(0, provider.ToolUse{ID: "a", Name: "first"})
	p.Finished(provider.ToolResult{ID: "a", Output: "ok"})
	p.Started(0, provider.ToolUse{ID: "b", Name: "second"})
	p.Finished(provider.ToolResult{ID: "b", Output: "ok"})
	assert.Less(t, time.Since(start), 100*time.Millisecond, "recording must not wait on the datastore")

	close(w.gate) // datastore recovers
	p.Close()
	final := w.latest(t).ToolCalls
	require.Len(t, final, 2, "the newest snapshot is written, nothing is lost")
	assert.Equal(t, models.ChatTurnToolComplete, final[1].Status)
	assert.LessOrEqual(t, w.count(), 2, "updates made while a write was stuck coalesce into one")
}

type panickingProgressWriter struct{}

func (panickingProgressWriter) UpdateJobProgress(context.Context, uuid.UUID, uuid.UUID, string) error {
	panic("datastore exploded")
}

func TestJobToolProgress_WriterPanicDoesNotCrashOrHang(t *testing.T) {
	p := newJobToolProgress(context.Background(), panickingProgressWriter{}, zap.NewNop(), testChatJob(), nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Started(0, provider.ToolUse{ID: "a", Name: "t"})
		p.Finished(provider.ToolResult{ID: "a", Output: "ok"})
		p.Close()
	}()
	select {
	case <-done:
	case <-time.After(toolProgressPersistTimeout + 2*time.Second):
		t.Fatal("recording or Close hung after the writer panicked")
	}
}

func TestJobToolProgress_WriteFailureIsBestEffort(t *testing.T) {
	w := &fakeProgressWriter{err: errors.New("db down")}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	assert.NotPanics(t, func() {
		p.Started(0, provider.ToolUse{ID: "a", Name: "t"})
		p.Finished(provider.ToolResult{ID: "a", Output: "ok"})
		p.Close()
	})
	assert.GreaterOrEqual(t, w.count(), 1)
}

func TestJobToolProgress_NilSafetyAndIdempotentClose(t *testing.T) {
	var nilP *jobToolProgress
	assert.NotPanics(t, func() {
		nilP.Started(0, provider.ToolUse{ID: "a"})
		nilP.Finished(provider.ToolResult{ID: "a"})
		nilP.Close()
	})
	assert.Nil(t, newJobToolProgress(context.Background(), &fakeProgressWriter{}, nil, nil, nil))
	assert.Nil(t, newJobToolProgress(context.Background(), nil, nil, testChatJob(), nil))
	assert.Nil(t, (&Agent{logger: zap.NewNop()}).newChatToolProgress(testChatJob(), nil), "nil datastore must not become a non-nil interface")

	p := newJobToolProgress(context.Background(), &fakeProgressWriter{}, nil, testChatJob(), nil)
	assert.NotPanics(t, func() { p.Close(); p.Close() })
}

func TestExecuteToolUses_RecordsLiveToolProgress(t *testing.T) {
	prevExtra := extraToolHandlersForChat
	t.Cleanup(func() { extraToolHandlersForChat = prevExtra })
	extraToolHandlersForChat = func(_ *Agent, _ *models.Chat) map[string]ExtraToolHandler {
		return map[string]ExtraToolHandler{
			"ok_tool": func(context.Context, []byte) (string, []*models.FileAttachment, error) {
				return `{"ok":true}`, nil, nil
			},
			"bad_tool": func(context.Context, []byte) (string, []*models.FileAttachment, error) {
				return "", nil, errors.New("nope")
			},
		}
	}

	w := &fakeProgressWriter{}
	a := &Agent{logger: zap.NewNop()}
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
	chatCtx := offering(&chatContext{chat: chat, toolProgress: newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)}, "ok_tool", "bad_tool")

	a.executeToolUses(context.Background(), chatCtx, 2, []provider.ToolUse{
		{ID: "u1", Name: "ok_tool", Input: []byte(`{}`)},
		{ID: "u2", Name: "bad_tool", Input: []byte(`{"x":1}`)},
	})

	chatCtx.toolProgress.Close()
	final := w.latest(t).ToolCalls
	require.Len(t, final, 2)
	assert.Equal(t, models.ChatTurnToolComplete, final[0].Status)
	assert.Equal(t, `{"ok":true}`, final[0].Output)
	assert.Equal(t, models.ChatTurnToolError, final[1].Status)
	assert.Contains(t, final[1].Output, "nope")
	assert.Equal(t, 2, final[1].Round)
}

// An Advanced run's progress carries its step and plan, tags calls with the step, and keeps only
// the newest calls live.
func TestJobToolProgress_AdvancedStepPlanAndCap(t *testing.T) {
	w := &fakeProgressWriter{}
	p := newJobToolProgress(context.Background(), w, zap.NewNop(), testChatJob(), nil)
	require.NotNil(t, p)
	p.SetStep(2)
	p.SetPlan([]models.PlanItem{{Content: "a", Status: models.PlanItemPending}})
	for i := 0; i < advancedProgressMaxEntries+5; i++ {
		p.Started(0, provider.ToolUse{ID: fmt.Sprintf("c%d", i), Name: "t"})
	}
	p.Close()
	got := w.latest(t)
	assert.Equal(t, 2, got.Step)
	assert.Equal(t, []models.PlanItem{{Content: "a", Status: models.PlanItemPending}}, got.Plan)
	require.Len(t, got.ToolCalls, advancedProgressMaxEntries)
	assert.Equal(t, "c5", got.ToolCalls[0].ID, "the oldest calls are dropped")
	assert.Equal(t, 2, got.ToolCalls[0].Step)

	var nilProgress *jobToolProgress
	nilProgress.SetStep(1) // nil-safe
	nilProgress.SetPlan(nil)
}

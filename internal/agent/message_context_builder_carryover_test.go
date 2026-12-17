package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// carryOverStore is an in-memory chat: its messages, read the way the datastore reads them
// (newest first, MinDate and MaxDate inclusive, one page).
type carryOverStore struct {
	msgs []*models.ChatMessage // oldest first
}

// newCarryOverStore is a chat of turns user/assistant pairs, a minute apart; the assistant's reply
// is replyLen characters.
func newCarryOverStore(turns, replyLen int) *carryOverStore {
	base := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	s := &carryOverStore{}
	for i := 1; i <= turns; i++ {
		at := base.Add(time.Duration(i) * time.Minute)
		s.msgs = append(s.msgs,
			&models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, SentAt: at, Message: fmt.Sprintf("question %02d", i)},
			&models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant, SentAt: at.Add(10 * time.Second), Message: fmt.Sprintf("answer %02d ", i) + strings.Repeat("word ", replyLen/5)},
		)
	}
	return s
}

// checkpointAfter is the chat's LastCheckpointAt for a checkpoint that summarized the first n turns.
func (s *carryOverStore) checkpointAfter(n int) *time.Time {
	at := s.msgs[2*n-1].SentAt.Add(time.Microsecond)
	return &at
}

func (s *carryOverStore) list(_ context.Context, _, _ uuid.UUID, pageSize int, f models.ChatMessageFilters) []*models.ChatMessage {
	var out []*models.ChatMessage
	for i := len(s.msgs) - 1; i >= 0; i-- {
		m := s.msgs[i]
		if f.MinDate != nil && m.SentAt.Before(*f.MinDate) {
			continue
		}
		if f.MaxDate != nil && m.SentAt.After(*f.MaxDate) {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SentAt.After(out[j].SentAt) })
	if len(out) > pageSize {
		out = out[:pageSize]
	}
	return out
}

func (s *carryOverStore) builder(t *testing.T) *messageContextBuilder {
	t.Helper()
	b, err := newMessageContextBuilder(nil, &telemetry.Telemetry{Logger: zap.NewNop()}, nil, nil, nil)
	require.NoError(t, err)
	b.recentMessagesOverride = s.list
	return b
}

// replayedTurns is the history-turn segments of a built context, in prompt order, with the turn
// number each carries ("question 07" / "answer 07 …" -> 7); the segments before the first turn
// are returned as kinds.
func replayedTurns(t *testing.T, mc *provider.ModelContext) (turns []int, kinds []provider.ModelContextSegmentKind) {
	t.Helper()
	for _, seg := range mc.Segments {
		if seg.Kind != provider.SegmentKindHistoryTurn {
			if len(turns) == 0 {
				kinds = append(kinds, seg.Kind)
			}
			continue
		}
		assert.True(t, seg.Cacheable, "replayed turns sit in the cacheable prefix")
		var n int
		body := seg.Content
		if i := strings.Index(body, "question "); i >= 0 {
			_, err := fmt.Sscanf(body[i:], "question %d", &n)
			require.NoError(t, err)
		} else {
			_, err := fmt.Sscanf(body, "answer %d", &n)
			require.NoError(t, err)
		}
		turns = append(turns, n)
	}
	return turns, kinds
}

func carryOverChat(depth models.ContextDepth, checkpointAt *time.Time) *models.Chat {
	return &models.Chat{
		ID:                uuid.New(),
		ContextDepth:      &depth,
		CheckpointSummary: "the story so far",
		LastCheckpointAt:  checkpointAt,
	}
}

func buildCarryOverTurn(t *testing.T, b *messageContextBuilder, chat *models.Chat) *provider.ModelContext {
	t.Helper()
	mc, err := b.build(context.Background(), messageContextBuildRequest{
		UserID:         uuid.New(),
		Chat:           chat,
		UserPrompt:     "and now?",
		CurrentMessage: &models.ChatMessage{ID: uuid.New()},
	})
	require.NoError(t, err)
	return mc
}

func TestBuildHistoryContext_CarryOverIsTheTailOfTheClosedWindow(t *testing.T) {
	prev := contextBudgetForChat
	t.Cleanup(func() { contextBudgetForChat = prev })
	contextBudgetForChat = nil

	store := newCarryOverStore(40, 100)
	b := store.builder(t)

	// A first checkpoint after turn 20, a second after turn 34; the turns after each are its live window.
	for _, tc := range []struct {
		name       string
		depth      models.ContextDepth
		checkpoint int
		wantFirst  int // oldest carried turn
		wantLast   int // newest carried turn
		wantWindow int // first turn of the live window
		wantTurns  int
	}{
		{"extended, first window", models.ContextDepthExtended, 20, 5, 20, 21, 16},
		{"extended, second window", models.ContextDepthExtended, 34, 19, 34, 35, 16},
		{"standard keeps its short bridge", models.ContextDepthStandard, 34, 32, 34, 35, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mc := buildCarryOverTurn(t, b, carryOverChat(tc.depth, store.checkpointAfter(tc.checkpoint)))
			turns, kinds := replayedTurns(t, mc)

			// System material, then the summary, before any turn.
			require.GreaterOrEqual(t, len(kinds), 2)
			assert.Equal(t, provider.SegmentKindSystemPrompt, kinds[0])
			assert.Equal(t, provider.SegmentKindCheckpointSummary, kinds[1])

			// Carried turns (user then assistant, oldest first), then the live window, oldest first.
			carried := turns[:2*tc.wantTurns]
			for i := 0; i < tc.wantTurns; i++ {
				assert.Equal(t, tc.wantFirst+i, carried[2*i], "user of carried turn %d", i)
				assert.Equal(t, tc.wantFirst+i, carried[2*i+1], "assistant of carried turn %d", i)
			}
			assert.Equal(t, tc.wantLast, carried[len(carried)-1])
			live := turns[2*tc.wantTurns:]
			require.NotEmpty(t, live)
			assert.Equal(t, tc.wantWindow, live[0])
			assert.Equal(t, 40, live[len(live)-1])
			assert.True(t, sort.IntsAreSorted(live))
		})
	}
}

func TestBuildHistoryContext_ExtendedCarryOverIsBudgetedNotJustCounted(t *testing.T) {
	prev := contextBudgetForChat
	t.Cleanup(func() { contextBudgetForChat = prev })
	contextBudgetForChat = nil

	// Long replies (about 750 tokens each): the 5,000-token bridge, not the 12-turn cap, binds.
	store := newCarryOverStore(30, 3000)
	b := store.builder(t)
	chat := carryOverChat(models.ContextDepthExtended, store.checkpointAfter(25))
	mc := buildCarryOverTurn(t, b, chat)

	var carriedTokens int
	var carried int
	for _, seg := range mc.Segments {
		if seg.Kind != provider.SegmentKindHistoryTurn {
			continue
		}
		var n int
		if strings.HasPrefix(seg.Content, "answer ") {
			_, _ = fmt.Sscanf(seg.Content, "answer %d", &n)
		} else {
			_, _ = fmt.Sscanf(seg.Content[strings.Index(seg.Content, "question "):], "question %d", &n)
		}
		if n > 25 {
			break
		}
		carried++
		tok, err := b.tokenCounter.CountTokens(seg.Content)
		require.NoError(t, err)
		carriedTokens += tok
	}
	t.Logf("carried %d turns, %d tokens", carried/2, carriedTokens)
	assert.Less(t, carried/2, 16, "the token budget stops it before the turn cap")
	assert.GreaterOrEqual(t, carried/2, 4, "but it still carries several turns, not one")
	// A trimmed turn may run a little over (timestamps are not counted by the selector).
	assert.LessOrEqual(t, carriedTokens, 5_000+carried*40)
}

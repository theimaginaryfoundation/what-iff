package provider

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeCodec struct{}

func (fakeCodec) GetName() string { return "fake" }
func (fakeCodec) Count(s string) (int, error) {
	// Deterministic for tests: 1 char == 1 token.
	return len(s), nil
}
func (fakeCodec) Encode(string) ([]uint, []string, error) { return nil, nil, nil }
func (fakeCodec) Decode([]uint) (string, error)           { return "", nil }

func TestTokenCounter_CountTokens_FallbackDoesNotPanic(t *testing.T) {
	t.Parallel()

	// Explicitly force the fallback path.
	c := &TokenCounter{enc: nil}
	n, err := c.CountTokens("hello world")
	require.NoError(t, err)
	require.Greater(t, n, 0)
}

func TestTokenCounter_CountTokens_Empty(t *testing.T) {
	t.Parallel()

	c := &TokenCounter{enc: nil}
	n, err := c.CountTokens("")
	require.NoError(t, err)
	require.Equal(t, 0, n)
}
func TestSelectCarryOverTurns_FindsMostRecentCompleteTurn(t *testing.T) {
	user1 := &models.ChatMessage{Message: "u1", Origin: models.MessageOriginUser}
	assistant1 := &models.ChatMessage{Message: "a1", Origin: models.MessageOriginAssistant}
	user2 := &models.ChatMessage{Message: "u2", Origin: models.MessageOriginUser}
	assistant2 := &models.ChatMessage{Message: "a2", Origin: models.MessageOriginAssistant}

	// Ordered by descending SentAt (newest first): assistant2, user2, assistant1, user1.
	recent := []*models.ChatMessage{assistant2, user2, assistant1, user1}
	c := &TokenCounter{enc: fakeCodec{}}
	turns := c.SelectCarryOverTurns(recent, 3, 100)
	assert.Len(t, turns, 2)
	assert.Equal(t, user1, turns[0][0])
	assert.Equal(t, assistant1, turns[0][1])
	assert.Equal(t, user2, turns[1][0])
	assert.Equal(t, assistant2, turns[1][1])
}

func TestSelectCarryOverTurns_RespectsMaxTurns(t *testing.T) {
	user1 := &models.ChatMessage{Message: "u1", Origin: models.MessageOriginUser}
	assistant1 := &models.ChatMessage{Message: "a1", Origin: models.MessageOriginAssistant}
	user2 := &models.ChatMessage{Message: "u2", Origin: models.MessageOriginUser}
	assistant2 := &models.ChatMessage{Message: "a2", Origin: models.MessageOriginAssistant}
	user3 := &models.ChatMessage{Message: "u3", Origin: models.MessageOriginUser}
	assistant3 := &models.ChatMessage{Message: "a3", Origin: models.MessageOriginAssistant}

	recent := []*models.ChatMessage{assistant3, user3, assistant2, user2, assistant1, user1}
	c := &TokenCounter{enc: fakeCodec{}}
	turns := c.SelectCarryOverTurns(recent, 2, 100)
	assert.Len(t, turns, 2)
	assert.Equal(t, user2, turns[0][0])
	assert.Equal(t, assistant2, turns[0][1])
	assert.Equal(t, user3, turns[1][0])
	assert.Equal(t, assistant3, turns[1][1])
}

func TestSelectCarryOverTurns_RespectsTokenBudget(t *testing.T) {
	// Each message is 10 tokens, each turn is 20 tokens.
	user1 := &models.ChatMessage{Message: "uuuuuuuuuu", Origin: models.MessageOriginUser}
	assistant1 := &models.ChatMessage{Message: "aaaaaaaaaa", Origin: models.MessageOriginAssistant}
	user2 := &models.ChatMessage{Message: "UUUUUUUUUU", Origin: models.MessageOriginUser}
	assistant2 := &models.ChatMessage{Message: "AAAAAAAAAA", Origin: models.MessageOriginAssistant}
	user3 := &models.ChatMessage{Message: "xxxxxxxxxx", Origin: models.MessageOriginUser}
	assistant3 := &models.ChatMessage{Message: "yyyyyyyyyy", Origin: models.MessageOriginAssistant}

	recent := []*models.ChatMessage{assistant3, user3, assistant2, user2, assistant1, user1}
	c := &TokenCounter{enc: fakeCodec{}}
	turns := c.SelectCarryOverTurns(recent, 3, 40)
	assert.Len(t, turns, 2, "Should include only 2 turns within token budget")
	assert.Equal(t, user2, turns[0][0])
	assert.Equal(t, assistant2, turns[0][1])
	assert.Equal(t, user3, turns[1][0])
	assert.Equal(t, assistant3, turns[1][1])
}

func TestSelectCarryOverTurns_TruncatesOversizedSingleTurn(t *testing.T) {
	// Newest turn: user(400) + assistant(400) = 800, budget is 100 -> should truncate and include only 1 turn.
	user := &models.ChatMessage{Message: makeString("u", 400), Origin: models.MessageOriginUser}
	assistant := &models.ChatMessage{Message: makeString("a", 400), Origin: models.MessageOriginAssistant}
	recent := []*models.ChatMessage{assistant, user}
	c := &TokenCounter{enc: fakeCodec{}}
	turns := c.SelectCarryOverTurns(recent, 3, 100)
	assert.Len(t, turns, 1)
	assert.LessOrEqual(t, len(turns[0][0].Message)+len(turns[0][1].Message), 120, "Truncated turn should be small-ish")
	assert.Contains(t, turns[0][0].Message, "…")
	assert.Contains(t, turns[0][1].Message, "…")
}

func makeString(ch string, n int) string {
	if n <= 0 {
		return ""
	}
	out := make([]byte, n)
	for i := range out {
		out[i] = ch[0]
	}
	return string(out)
}

// carryOverRecent builds a newest-first message slice of len(sizes) turns; sizes[0] is the newest
// turn's {user, assistant} lengths (1 char is 1 token under fakeCodec). Each message has an id and
// a distinct time so a test can tell which stored message a selected one came from.
func carryOverRecent(sizes ...[2]int) []*models.ChatMessage {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var out []*models.ChatMessage
	for i, sz := range sizes {
		age := time.Duration(len(sizes)-i) * time.Minute
		out = append(out,
			&models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginAssistant, SentAt: base.Add(age + time.Second), Message: "A" + makeString("a", sz[1]-2) + "Z"},
			&models.ChatMessage{ID: uuid.New(), Origin: models.MessageOriginUser, SentAt: base.Add(age), Message: "U" + makeString("u", sz[0]-2) + "Z"},
		)
	}
	return out
}

func turnTokens(turns [][2]*models.ChatMessage) int {
	n := 0
	for _, t := range turns {
		n += len(t[0].Message) + len(t[1].Message)
	}
	return n
}

func TestSelectCarryOverTurnsCapped(t *testing.T) {
	c := &TokenCounter{enc: fakeCodec{}}

	t.Run("zero cap is the standard selector", func(t *testing.T) {
		recent := carryOverRecent([2]int{40, 900}, [2]int{30, 50}, [2]int{30, 50}, [2]int{30, 50})
		legacy := c.SelectCarryOverTurns(recent, 4, 300)
		capped := c.SelectCarryOverTurnsCapped(recent, 4, 300, 0)
		require.Equal(t, len(legacy), len(capped))
		for i := range legacy {
			assert.Equal(t, legacy[i][0].Message, capped[i][0].Message)
			assert.Equal(t, legacy[i][1].Message, capped[i][1].Message)
		}
	})

	t.Run("a long newest turn is trimmed so older turns still fit", func(t *testing.T) {
		// Newest turn 40+3000; five older turns of 80 each. Budget 1000, cap 300.
		recent := carryOverRecent([2]int{40, 3000}, [2]int{30, 50}, [2]int{30, 50}, [2]int{30, 50}, [2]int{30, 50}, [2]int{30, 50})
		turns := c.SelectCarryOverTurnsCapped(recent, 12, 1000, 300)
		require.Len(t, turns, 6, "every older turn is carried whole")
		newest := turns[len(turns)-1]
		assert.LessOrEqual(t, len(newest[0].Message)+len(newest[1].Message), 300)
		assert.Contains(t, newest[1].Message, carryOverTrimMarker)
		assert.True(t, strings.HasPrefix(newest[1].Message, "A"), "keeps the start")
		assert.True(t, strings.HasSuffix(newest[1].Message, "Z"), "keeps the end")
		assert.Equal(t, recent[1].Message, newest[0].Message, "a user message under its share stays whole")
		assert.LessOrEqual(t, turnTokens(turns), 1000)
		for _, older := range turns[:5] {
			assert.NotContains(t, older[1].Message, carryOverTrimMarker)
		}
	})

	t.Run("the oldest turn that no longer fits is trimmed, then selection stops", func(t *testing.T) {
		// Budget 500: newest 200 fits, next 200 fits, the third (400) has 100 left -> below the stub floor.
		recent := carryOverRecent([2]int{50, 150}, [2]int{50, 150}, [2]int{100, 300}, [2]int{50, 150})
		turns := c.SelectCarryOverTurnsCapped(recent, 12, 500, 400)
		require.Len(t, turns, 2, "no stub of a turn under the floor, and no skipping ahead to an older one")
		assert.LessOrEqual(t, turnTokens(turns), 500)

		// With 250 left the third turn is carried trimmed.
		turns = c.SelectCarryOverTurnsCapped(carryOverRecent([2]int{50, 150}, [2]int{100, 300}, [2]int{50, 150}), 12, 450, 400)
		require.Len(t, turns, 2)
		assert.Contains(t, turns[0][1].Message, carryOverTrimMarker)
		assert.LessOrEqual(t, turnTokens(turns), 450)
	})

	t.Run("respects max turns and keeps pairs in order", func(t *testing.T) {
		recent := carryOverRecent([2]int{10, 10}, [2]int{10, 10}, [2]int{10, 10}, [2]int{10, 10}, [2]int{10, 10})
		turns := c.SelectCarryOverTurnsCapped(recent, 3, 5000, 1600)
		require.Len(t, turns, 3)
		for i, tr := range turns {
			assert.Equal(t, models.MessageOriginUser, tr[0].Origin)
			assert.Equal(t, models.MessageOriginAssistant, tr[1].Origin)
			assert.True(t, tr[0].SentAt.Before(tr[1].SentAt))
			if i > 0 {
				assert.True(t, turns[i-1][1].SentAt.Before(tr[0].SentAt), "oldest to newest")
			}
		}
		// The newest three of five.
		assert.Equal(t, recent[0].ID, turns[2][1].ID)
		assert.Equal(t, recent[4].ID, turns[0][1].ID)
	})

	t.Run("a trimmed message keeps its stored id, time and flags", func(t *testing.T) {
		recent := carryOverRecent([2]int{500, 2000})
		recent[1].ExcludeFromMemory = true
		for _, cap := range []int{0, 400} {
			turns := c.SelectCarryOverTurnsCapped(recent, 3, 400, cap)
			require.Len(t, turns, 1)
			u, a := turns[0][0], turns[0][1]
			assert.Equal(t, recent[1].ID, u.ID, "cap %d", cap)
			assert.Equal(t, recent[1].SentAt, u.SentAt, "cap %d", cap)
			assert.True(t, u.ExcludeFromMemory, "cap %d", cap)
			assert.Equal(t, recent[0].ID, a.ID, "cap %d", cap)
			assert.Less(t, len(a.Message), 2000, "cap %d", cap)
		}
		assert.Len(t, recent[0].Message, 2000, "the stored message is not modified")
	})

	t.Run("a turn that fits is the stored message itself", func(t *testing.T) {
		recent := carryOverRecent([2]int{20, 30})
		turns := c.SelectCarryOverTurnsCapped(recent, 3, 1000, 1000)
		require.Len(t, turns, 1)
		assert.Same(t, recent[1], turns[0][0])
		assert.Same(t, recent[0], turns[0][1])
	})

	t.Run("nothing to select", func(t *testing.T) {
		assert.Nil(t, c.SelectCarryOverTurnsCapped(carryOverRecent([2]int{10, 10}), 0, 100, 10))
		assert.Nil(t, c.SelectCarryOverTurnsCapped(carryOverRecent([2]int{10, 10}), 3, 0, 10))
		assert.Empty(t, c.SelectCarryOverTurnsCapped(nil, 3, 100, 10))
	})
}

func TestTrimMiddleToTokenBudget(t *testing.T) {
	c := &TokenCounter{enc: fakeCodec{}}
	text := "HEAD" + makeString("m", 1000) + "TAIL"

	got := c.trimMiddleToTokenBudget(text, 100)
	assert.LessOrEqual(t, len(got), 100)
	assert.Greater(t, len(got), 80, "the budget is used")
	assert.True(t, strings.HasPrefix(got, "HEAD"))
	assert.True(t, strings.HasSuffix(got, "TAIL"))
	assert.Contains(t, got, carryOverTrimMarker)

	assert.Equal(t, "short", c.trimMiddleToTokenBudget(" short ", 100), "text that fits is untouched")
	assert.Equal(t, "", c.trimMiddleToTokenBudget(text, 0))
	// A budget the marker alone cannot fit falls back to a plain cut rather than nothing.
	assert.NotEmpty(t, c.trimMiddleToTokenBudget(text, 5))
}

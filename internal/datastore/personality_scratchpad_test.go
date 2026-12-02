package datastore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestJoinScratchpadNote(t *testing.T) {
	require.Equal(t, "note", JoinScratchpadNote("", "note"))
	require.Equal(t, "note", JoinScratchpadNote(" \n", "note"))
	require.Equal(t, "old\n\nnote", JoinScratchpadNote("old\n\n\n", "note"))
}

func TestRewrittenKeepingLateNotes(t *testing.T) {
	tests := []struct {
		name, stored, base, rewritten, want string
	}{
		{name: "unchanged since read", stored: "base", base: "base", rewritten: "new", want: "new"},
		{name: "late note kept", stored: "base\n\nlate", base: "base", rewritten: "new", want: "new\n\nlate"},
		{name: "late note on empty base", stored: "late", base: "", rewritten: "new", want: "new\n\nlate"},
		{name: "replaced meanwhile is overwritten", stored: "user edit", base: "base", rewritten: "new", want: "new"},
		// An append trims base's trailing whitespace before joining (JoinScratchpadNote).
		{name: "late note after base with trailing newlines", stored: JoinScratchpadNote("base\n\n\n", "late"), base: "base\n\n\n", rewritten: "new", want: "new\n\nlate"},
		{name: "late note after base with trailing spaces", stored: JoinScratchpadNote("base  ", "late"), base: "base  ", rewritten: "new", want: "new\n\nlate"},
		{name: "late note after CRLF base", stored: JoinScratchpadNote("base\r\n", "late"), base: "base\r\n", rewritten: "new", want: "new\n\nlate"},
		{name: "base unchanged but for trailing whitespace", stored: "base\n", base: "base\n\n", rewritten: "new", want: "new"},
		{name: "base extended on the same line is a replacement", stored: "baseline facts", base: "base", rewritten: "new", want: "new"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, rewrittenKeepingLateNotes(tt.stored, tt.base, tt.rewritten))
		})
	}
}

func newScratchpadTestPersonality(t *testing.T) (*Datastore, uuid.UUID, uuid.UUID) {
	t.Helper()
	ds, cleanup := newTestDatastore(t, createMemoryImportTestSchema)
	t.Cleanup(cleanup)
	userID, personalityID := uuid.New(), uuid.New()
	createTestUser(t, ds, userID)
	createTestPersonality(t, ds, personalityID, userID)
	return ds, userID, personalityID
}

func TestAppendPersonalityScratchpad_AppendsWithoutTouchingHistory(t *testing.T) {
	ctx := context.Background()
	ds, userID, personalityID := newScratchpadTestPersonality(t)

	p, err := ds.AppendPersonalityScratchpad(ctx, userID, personalityID, "first", 0)
	require.NoError(t, err)
	require.Equal(t, "first", p.Scratchpad)

	p, err = ds.AppendPersonalityScratchpad(ctx, userID, personalityID, "second", 0)
	require.NoError(t, err)
	require.Equal(t, "first\n\nsecond", p.Scratchpad)
	require.Empty(t, p.ScratchpadHistory, "an append loses nothing, so it records no history entry")
}

func TestAppendPersonalityScratchpad_RefusesPastCeiling(t *testing.T) {
	ctx := context.Background()
	ds, userID, personalityID := newScratchpadTestPersonality(t)

	_, err := ds.AppendPersonalityScratchpad(ctx, userID, personalityID, strings.Repeat("a", 10), 12)
	require.NoError(t, err)

	// "aaaaaaaaaa\n\nb" is 13 characters.
	_, err = ds.AppendPersonalityScratchpad(ctx, userID, personalityID, "b", 12)
	require.True(t, errors.Is(err, ErrScratchpadFull), "got %v", err)

	p, err := ds.dbClient.Personality.Get(ctx, personalityID)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("a", 10), p.Scratchpad, "a refused append saves nothing")
}

func TestAppendPersonalityScratchpad_OtherUsersPersonalityNotFound(t *testing.T) {
	ds, _, personalityID := newScratchpadTestPersonality(t)
	_, err := ds.AppendPersonalityScratchpad(context.Background(), uuid.New(), personalityID, "note", 0)
	require.ErrorIs(t, err, ErrPersonalityNotFound)
}

func TestRewritePersonalityScratchpad_KeepsNotesAppendedDuringRewrite(t *testing.T) {
	ctx := context.Background()
	ds, userID, personalityID := newScratchpadTestPersonality(t)

	_, err := ds.AppendPersonalityScratchpad(ctx, userID, personalityID, "base", 0)
	require.NoError(t, err)
	// The checkpoint reads "base", and while its rewrite is generated a note lands.
	_, err = ds.AppendPersonalityScratchpad(ctx, userID, personalityID, "late note", 0)
	require.NoError(t, err)

	p, err := ds.RewritePersonalityScratchpad(ctx, userID, personalityID, "base", "condensed")
	require.NoError(t, err)
	require.Equal(t, "condensed\n\nlate note", p.Scratchpad)
	require.Equal(t, []string{"base\n\nlate note"}, p.ScratchpadHistory, "the rewrite records the version it replaced")
}

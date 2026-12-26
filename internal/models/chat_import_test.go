package models

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestImportProgress_MarshalsImportedIDs(t *testing.T) {
	t.Parallel()
	id := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	b, err := json.Marshal(ImportProgress{
		Phase:       "complete",
		Imported:    1,
		ImportedIDs: []uuid.UUID{id},
	})
	require.NoError(t, err)
	require.Contains(t, string(b), `"imported_ids"`)
	require.Contains(t, string(b), id.String())
}

// TestNormalizeImportedTitle covers the two ways an imported conversation used to disappear:
// a title over the Chat.name limit failed Ent validation outright, and a blank-but-not-empty
// title slipped past the "" fallback check and landed as a thread with no visible name.
func TestNormalizeImportedTitle(t *testing.T) {
	t.Parallel()

	const fallback = "Imported chat 2024-01-15 10:30"

	tests := []struct {
		name  string
		title string
		want  string
	}{
		{"keeps an ordinary title", "Weekend plans", "Weekend plans"},
		{"trims surrounding whitespace", "  Weekend plans\t\n", "Weekend plans"},
		{"empty falls back", "", fallback},
		{"spaces and tabs fall back", " \t\n ", fallback},
		{"non-breaking space falls back", "  ", fallback},
		{"zero-width space falls back", "​", fallback},
		{"keeps a title exactly at the limit", strings.Repeat("a", MaxChatNameRunes), strings.Repeat("a", MaxChatNameRunes)},
		{"counts characters, not bytes", strings.Repeat("漢", MaxChatNameRunes), strings.Repeat("漢", MaxChatNameRunes)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, NormalizeImportedTitle(tc.title, fallback))
		})
	}
}

func TestNormalizeImportedTitle_FitsTheColumnAndKeepsValidUTF8(t *testing.T) {
	t.Parallel()

	const fallback = "Imported chat 2024-01-15 10:30"

	tests := []struct {
		name  string
		title string
	}{
		{"long ASCII", strings.Repeat("a", MaxChatNameRunes+50)},
		{"long CJK", strings.Repeat("漢", 250)},            // 3 bytes per rune
		{"long emoji", strings.Repeat("\U0001f600", 250)}, // 4 bytes per rune
		{"mixed widths", strings.Repeat("a漢\U0001f600", 80)},
		{"trailing space before the cut", strings.Repeat("a", MaxChatNameRunes-5) + strings.Repeat(" b", 20)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NormalizeImportedTitle(tc.title, fallback)

			require.LessOrEqual(t, utf8.RuneCountInString(got), MaxChatNameRunes,
				"must fit the Chat.name validator")
			require.True(t, utf8.ValidString(got), "must not cut in the middle of a rune")
			require.NotEmpty(t, got, "must not violate the NotEmpty validator")
			require.True(t, strings.HasSuffix(got, "…"), "a shortened title should say so")
		})
	}
}

func TestConversationImportHash(t *testing.T) {
	t.Parallel()
	require.Equal(t, ConversationImportHash("conv-abc"), ConversationImportHash("conv-abc"))
	require.NotEqual(t, ConversationImportHash("conv-a"), ConversationImportHash("conv-b"))
	// The documented key: hex sha256 of the id exactly as given.
	require.Equal(t, "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881", ConversationImportHash("x"))
}

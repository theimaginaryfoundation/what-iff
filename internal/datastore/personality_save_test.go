package datastore

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestCreatePersonality_WritesEverySetting(t *testing.T) {
	ctx := context.Background()
	ds, userID, _ := newScratchpadTestPersonality(t)

	created, err := ds.CreatePersonality(ctx, userID, models.Personality{
		Name: "Ada", SystemPrompt: "You are Ada.", Scratchpad: "notes",
		ScratchpadUpdatePrompt: "Keep it short.", AutoPinMemories: true, ExpressionsEnabled: true, ImageStyle: "anime",
	})
	require.NoError(t, err)
	row, err := ds.dbClient.Personality.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, "notes", row.Scratchpad)
	require.Equal(t, "Keep it short.", row.ScratchpadUpdatePrompt)
	require.True(t, row.AutoPinMemories, "a restored personality must keep pinning its memories")
	require.True(t, row.ExpressionsEnabled)
	require.Equal(t, "anime", row.ImageStyle)

	created, err = ds.CreatePersonality(ctx, userID, models.Personality{Name: "Bo", SystemPrompt: "You are Bo."})
	require.NoError(t, err)
	row, err = ds.dbClient.Personality.Get(ctx, created.ID)
	require.NoError(t, err)
	require.False(t, row.AutoPinMemories)
	require.False(t, row.ExpressionsEnabled, "an explicit false is stored")
	require.Equal(t, "auto", row.ImageStyle, "no style means the schema default")
}

func TestBuildScratchpadHistory(t *testing.T) {
	full := make([]string, maxScratchpadHistoryEntries)
	for i := range full {
		full[i] = fmt.Sprintf("v%d", i)
	}
	require.Equal(t, []string{"old", "older"}, buildScratchpadHistory("old", "new", []string{"older"}))
	require.Equal(t, []string{"old"}, buildScratchpadHistory("old", "", nil), "clearing keeps the cleared text")
	require.Equal(t, full, buildScratchpadHistory("same", "same", full), "an unchanged save pushes nothing out")
	require.Equal(t, []string{}, buildScratchpadHistory("", "new", nil), "an empty version isn't history")
	pushed := buildScratchpadHistory("old", "new", full)
	require.Len(t, pushed, maxScratchpadHistoryEntries)
	require.Equal(t, "old", pushed[0])
}

// Both update paths: a save that keeps the prompt and scratchpad leaves whatever is stored now, one
// that sends them replaces them, and history only grows when the scratchpad really changed.
func TestUpdatePersonality_PromptAndScratchpad(t *testing.T) {
	type updateFn func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error)
	paths := map[string]func(*Datastore) updateFn{
		"UpdatePersonality":                  func(ds *Datastore) updateFn { return ds.UpdatePersonality },
		"UpdatePersonalityWithPromptHistory": func(ds *Datastore) updateFn { return ds.UpdatePersonalityWithPromptHistory },
	}
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			ds := newPersonalityPutTestDatastore(t)
			update := path(ds)
			userID, id := uuid.New(), uuid.New()
			createTestUser(t, ds, userID)
			createTestPersonality(t, ds, id, userID)
			stored := func() *ent.Personality {
				row, err := ds.dbClient.Personality.Get(ctx, id)
				require.NoError(t, err)
				return row
			}
			_, err := ds.AppendPersonalityScratchpad(ctx, userID, id, "agent note", 0)
			require.NoError(t, err)

			// A switch: neither text was sent.
			out, err := update(ctx, userID, models.Personality{ID: id, Name: "Vix", KeepSystemPrompt: true, KeepScratchpad: true})
			require.NoError(t, err)
			require.Equal(t, "agent note", out.Scratchpad)
			require.Equal(t, "prompt", out.SystemPrompt)
			require.Equal(t, "Vix", stored().Name, "the rest is saved")
			require.Empty(t, stored().ScratchpadHistory)
			changes, err := ds.ListPersonalityPromptChanges(ctx, userID, id)
			require.NoError(t, err)
			require.Empty(t, changes, "a kept prompt is not a prompt change")

			// An older client sends everything back unchanged.
			full := models.Personality{ID: id, Name: "Vix", SystemPrompt: "prompt", Scratchpad: "agent note"}
			_, err = update(ctx, userID, full)
			require.NoError(t, err)
			require.Empty(t, stored().ScratchpadHistory)

			full.SystemPrompt, full.Scratchpad = "new prompt", ""
			_, err = update(ctx, userID, full)
			require.NoError(t, err)
			require.Equal(t, "new prompt", stored().SystemPrompt)
			require.Empty(t, stored().Scratchpad, "an empty scratchpad still clears it")
			require.Equal(t, []string{"agent note"}, stored().ScratchpadHistory)
		})
	}
}

func TestUpdatePersonalityScratchpad_UnchangedLeavesHistoryAlone(t *testing.T) {
	ctx := context.Background()
	ds, userID, id := newScratchpadTestPersonality(t)
	for _, text := range []string{"one", "two", "two"} {
		_, err := ds.UpdatePersonalityScratchpad(ctx, userID, models.Personality{ID: id, Scratchpad: text})
		require.NoError(t, err)
	}
	p, err := ds.RewritePersonalityScratchpad(ctx, userID, id, "two", "two")
	require.NoError(t, err)
	require.Equal(t, "two", p.Scratchpad)
	require.Equal(t, []string{"one"}, p.ScratchpadHistory)
}

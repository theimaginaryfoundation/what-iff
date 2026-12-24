package datastore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	entmemory "github.com/theimaginaryfoundation/what-iff/ent/memory"
	"github.com/theimaginaryfoundation/what-iff/ent/memorymergeevent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Rows saved together share a timestamp, and skills can share a name. The id settles the order, so
// reading a list page by page returns every row exactly once.
func TestPagedLists_PageThroughTies(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := createMoodTestUser(t, ds)
	at := time.Now().UTC()
	client := ds.dbClient

	memorySort := func(sort models.MemorySort) func(int) (*models.PaginatedResponse, error) {
		return func(page int) (*models.PaginatedResponse, error) {
			return ds.ListMemories(ctx, userID, page, 2, models.MemoryFilters{Sort: &sort})
		}
	}
	ritualSort := func(sort models.RitualSort) func(int) (*models.PaginatedResponse, error) {
		return func(page int) (*models.PaginatedResponse, error) {
			return ds.ListRituals(ctx, userID, page, 2, models.RitualFilters{Sort: &sort})
		}
	}
	for i := range 5 {
		require.NoError(t, client.Memory.Create().SetContent("tied").SetScope(entmemory.ScopeUser).SetOwnerID(userID).
			SetCreatedAt(at).SetUpdatedAt(at).Exec(ctx))
		require.NoError(t, client.FileAttachment.Create().SetName("tied.png").SetFileType("image/png").SetOwnerID(userID).
			SetCreatedAt(at).Exec(ctx))
		require.NoError(t, client.Ritual.Create().SetName("Tied").SetSlug("tied-"+string(rune('a'+i))).SetDescription("d").
			SetContent("c").SetHotkeys("").SetOwnerID(userID).SetCreatedAt(at).SetUpdatedAt(at).Exec(ctx))
		require.NoError(t, client.Personality.Create().SetName("Tied").SetSystemPrompt("p").SetUserID(userID).
			SetCreatedAt(at).Exec(ctx))
		require.NoError(t, client.MemoryMergeEvent.Create().SetUserID(userID).SetMergeType(memorymergeevent.MergeTypeLink).
			SetContent("tied").SetSurvivorMemoryID(uuid.New()).SetCreatedAt(at).Exec(ctx))
	}

	for name, list := range map[string]func(page int) (*models.PaginatedResponse, error){
		"memories, newest":  memorySort(models.MemorySortCreatedDesc),
		"memories, oldest":  memorySort(models.MemorySortCreatedAsc),
		"memories, updated": memorySort(models.MemorySortUpdatedDesc),
		"skills, newest":    ritualSort(models.RitualSortCreatedDesc),
		"skills, by name":   ritualSort(models.RitualSortNameAsc),
		"skills, updated":   ritualSort(models.RitualSortUpdatedDesc),
		"files": func(page int) (*models.PaginatedResponse, error) {
			return ds.ListFileAttachments(ctx, userID, page, 2, models.FileAttachmentFilters{})
		},
		"personalities": func(page int) (*models.PaginatedResponse, error) {
			return ds.ListPersonalities(ctx, userID, page, 2, models.PersonalityFilters{})
		},
		"merge events": func(page int) (*models.PaginatedResponse, error) {
			return ds.ListMemoryMergeEvents(ctx, userID, page, 2, models.MemoryMergeEventFilters{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			var order []string
			for page := 1; page <= 3; page++ {
				got, err := list(page)
				require.NoError(t, err)
				for _, row := range got.Results {
					order = append(order, listedID(t, row).String())
				}
			}
			require.Len(t, order, 5)
			if name == "memories, oldest" || name == "skills, by name" {
				require.IsIncreasing(t, order)
			} else {
				require.IsDecreasing(t, order)
			}
		})
	}
}

func listedID(t *testing.T, row any) uuid.UUID {
	t.Helper()
	switch r := row.(type) {
	case *models.Memory:
		return r.ID
	case *models.FileAttachment:
		return r.ID
	case *models.Ritual:
		return r.ID
	case *models.Personality:
		return r.ID
	case *models.MemoryMergeEvent:
		return r.ID
	}
	t.Fatalf("unexpected row type %T", row)
	return uuid.Nil
}

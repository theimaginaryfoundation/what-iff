package datastore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// One bad conversation is left out whole and named in the errors, without what the database said, and
// the ones after it are still imported.
func TestImportChats_LeavesOutABadConversationAndGoesOn(t *testing.T) {
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	ctx := context.Background()
	userID := uuid.New()
	createTestUser(t, ds, userID)
	ds.dbClient.Chat.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if name, _ := m.Field("name"); name == "panics" {
				panic("boom")
			}
			return next.Mutate(ctx, m)
		})
	})

	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	conversation := func(title string, origin models.MessageOrigin) models.ImportConversation {
		return models.ImportConversation{
			Title: title, CreatedAt: now, Source: models.ChatSourceOpenAI, ImportHash: models.ConversationImportHash(title),
			Messages: []models.ChatMessage{{Message: "hello", Origin: origin, SentAt: now}},
		}
	}
	noHash := conversation("no hash", models.MessageOriginUser)
	noHash.ImportHash = ""

	var progress [][2]int
	result, err := ds.ImportChats(ctx, userID, []models.ImportConversation{
		noHash,
		conversation("panics", models.MessageOriginUser),
		conversation("bad message", "nobody"),
		conversation("", models.MessageOriginUser),
		conversation("good", models.MessageOriginUser),
		conversation("good", models.MessageOriginUser),
	}, func(imported, skipped int) { progress = append(progress, [2]int{imported, skipped}) })

	require.NoError(t, err)
	require.Equal(t, []string{
		`conversation "no hash": empty import hash; skipping`,
		`conversation "panics": unexpected error; skipped`,
		`conversation "bad message": database error creating messages`,
		`conversation "": database error creating chat`,
	}, result.Errors)
	require.Equal(t, 1, result.Imported)
	require.Equal(t, 1, result.Skipped, "the same conversation again")
	require.Equal(t, [][2]int{{0, 0}, {0, 0}, {0, 0}, {0, 0}, {1, 0}, {1, 1}}, progress)
	chat, err := ds.dbClient.Chat.Query().Only(ctx)
	require.NoError(t, err, "nothing is left of the bad ones")
	require.Equal(t, result.ImportedIDs, []uuid.UUID{chat.ID})
}

// An import cancelled part-way through a conversation stops there, leaves nothing of it behind and
// blames no conversation, also when it was the last one.
func TestImportChats_StopsWhenCancelled(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	conversation := func(title string) models.ImportConversation {
		return models.ImportConversation{
			Title: title, CreatedAt: now, ImportHash: title,
			Messages: []models.ChatMessage{{Message: "hello", Origin: models.MessageOriginUser, SentAt: now}},
		}
	}
	for _, step := range []string{"checking for a copy", "creating the chat", "creating the messages"} {
		for _, rest := range [][]models.ImportConversation{nil, {conversation("next")}} {
			t.Run(fmt.Sprintf("%s, %d after it", step, len(rest)), func(t *testing.T) {
				ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
				defer cleanup()
				// A cancelled query closes its connection, and an in-memory database goes with the last one.
				keep, err := ds.sqlDB.Conn(context.Background())
				require.NoError(t, err)
				defer func() { _ = keep.Close() }()
				userID := uuid.New()
				createTestUser(t, ds, userID)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				saved := 0
				cancelAt := func(at string) {
					// The first conversation is saved whole; the second is cut off.
					if at == step && saved == 1 {
						cancel()
					}
				}
				ds.dbClient.Chat.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
					return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
						cancelAt("checking for a copy")
						return next.Query(ctx, q)
					})
				}))
				cancelOnWrite := func(at string) ent.Hook {
					return func(next ent.Mutator) ent.Mutator {
						return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
							cancelAt(at)
							return next.Mutate(ctx, m)
						})
					}
				}
				ds.dbClient.Chat.Use(cancelOnWrite("creating the chat"))
				ds.dbClient.ChatMessage.Use(cancelOnWrite("creating the messages"))

				convs := append([]models.ImportConversation{conversation("saved"), conversation("cut off")}, rest...)
				result, err := ds.ImportChats(ctx, userID, convs, func(imported, _ int) { saved = imported })

				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, result.Errors)
				require.Equal(t, 1, result.Imported)
				chats, err := ds.dbClient.Chat.Query().IDs(context.Background())
				require.NoError(t, err)
				require.Equal(t, result.ImportedIDs, chats)
			})
		}
	}
}

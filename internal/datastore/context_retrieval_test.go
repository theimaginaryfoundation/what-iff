package datastore

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	entpersonality "github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func insertTestEntityRow(t *testing.T, db *sql.DB, userID uuid.UUID, pinned *uuid.UUID, key, body string) {
	t.Helper()
	now := time.Now()
	_, err := db.Exec(`INSERT INTO agent_entities (id, created_at, updated_at, key, title, body, pinned_personality_id, user_agent_entities) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.New(), now, now, key, models.EntityTitle(key), body, pinned, userID)
	require.NoError(t, err)
}

func TestGetVisibleAgentEntitiesByKeys(t *testing.T) {
	ds, db, cleanup := newAgentEntityTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := insertEntityTestUser(t, db)
	mine := insertEntityTestPersonality(t, db, userID, "Mine", true)
	other := insertEntityTestPersonality(t, db, userID, "Other", true)

	insertTestEntityRow(t, db, userID, nil, "alex", "global alex")
	insertTestEntityRow(t, db, userID, &mine, "alex", "my alex")
	insertTestEntityRow(t, db, userID, &other, "dana", "someone else's dana")
	insertTestEntityRow(t, db, userID, nil, "sam", "global sam")

	got, err := ds.GetVisibleAgentEntitiesByKeys(ctx, userID, mine, []string{"Sam", "  ALEX ", "dana", "missing", "alex", ""})
	require.NoError(t, err)
	require.Len(t, got, 2, "dana is pinned to another personality; missing and empty are skipped; alex once")
	require.Equal(t, "sam", got[0].Key, "follows the order asked")
	require.Equal(t, "global sam", got[0].Body)
	require.Equal(t, "alex", got[1].Key)
	require.Equal(t, "my alex", got[1].Body, "the pinned page shadows the shared one, as entity_get reads it")

	none, err := ds.GetVisibleAgentEntitiesByKeys(ctx, userID, mine, nil)
	require.NoError(t, err)
	require.Empty(t, none)
}

func TestContextDepth_PersonalityDefaultAndChatOverride(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newMemoryTestDatastore(t)
	defer cleanup()
	userID := uuid.New()
	createTestUser(t, ds, userID)
	personalityID := uuid.New()
	createTestPersonality(t, ds, personalityID, userID)
	chatID := uuid.New()
	createTestChat(t, ds, chatID, userID)
	require.NoError(t, ds.dbClient.Chat.UpdateOneID(chatID).SetPersonalityID(personalityID).Exec(ctx))

	chat, err := ds.GetChat(ctx, userID, chatID)
	require.NoError(t, err)
	require.Nil(t, chat.ContextDepth)
	require.Equal(t, models.ContextDepthStandard, chat.EffectiveContextDepth(), "nothing set is standard")

	require.NoError(t, ds.dbClient.Personality.UpdateOneID(personalityID).SetContextDepth(entpersonality.ContextDepthExtended).Exec(ctx))
	row, err := ds.dbClient.Personality.Get(ctx, personalityID)
	require.NoError(t, err)
	require.Equal(t, models.ContextDepthExtended, *toPersonalityModel(row).ContextDepth)
	chat, err = ds.GetChat(ctx, userID, chatID)
	require.NoError(t, err)
	require.Equal(t, models.ContextDepthExtended, chat.EffectiveContextDepth(), "the thread follows its personality")

	// The thread's own setting overrides it; an update that does not send it keeps it.
	std := models.ContextDepthStandard
	updated, err := ds.UpdateChat(ctx, userID, models.Chat{ID: chatID, Name: "n", PersonalityID: personalityID, ContextDepth: &std, SetContextDepth: true})
	require.NoError(t, err)
	require.Equal(t, models.ContextDepthStandard, *updated.ContextDepth)
	updated, err = ds.UpdateChat(ctx, userID, models.Chat{ID: chatID, Name: "n2", PersonalityID: personalityID})
	require.NoError(t, err)
	require.NotNil(t, updated.ContextDepth)
	require.Equal(t, models.ContextDepthStandard, updated.EffectiveContextDepth())

	// Clearing it follows the personality again.
	updated, err = ds.UpdateChat(ctx, userID, models.Chat{ID: chatID, Name: "n3", PersonalityID: personalityID, SetContextDepth: true})
	require.NoError(t, err)
	require.Nil(t, updated.ContextDepth)
	chat, err = ds.GetChat(ctx, userID, chatID)
	require.NoError(t, err)
	require.Equal(t, models.ContextDepthExtended, chat.EffectiveContextDepth())
}

// The refs pre-turn retrieval leaves out are those the turn's history replays: on live messages
// since the checkpoint, within the history page.
func TestListChatRetrievedRefs_WindowSinceCheckpoint(t *testing.T) {
	ds, cleanup := newSupersedeTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	f := newSupersedeFixture(t, ds)
	withItems := func(text string, refs ...string) uuid.UUID {
		id := f.add(t, models.MessageOriginUser, text)
		for _, ref := range refs {
			c := ds.dbClient.ChatMessageContextItem.Create().SetChatMessageID(id).SetType(string(models.AdditionalContextTypeEntity)).SetContent("c")
			if ref != "" {
				c = c.SetRef(ref)
			}
			require.NoError(t, c.Exec(ctx))
		}
		return id
	}

	withItems("before checkpoint", "entity:old")
	checkpoint := f.base.Add(2 * time.Second)
	withItems("u2", "entity:alex", "") // a memory item carries no ref
	gone := withItems("u3", "entity:taken-back")
	require.NoError(t, ds.dbClient.ChatMessage.UpdateOneID(gone).SetSupersededAt(time.Now()).Exec(ctx))
	u4 := withItems("u4", "summary:abc", "entity:alex")

	refs, err := ds.ListChatRetrievedRefs(ctx, f.userID, f.chatID, &checkpoint, 50, uuid.Nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"entity:alex", "summary:abc"}, refs, "since the checkpoint, live messages only, each ref once")

	refs, err = ds.ListChatRetrievedRefs(ctx, f.userID, f.chatID, nil, 1, uuid.Nil)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"summary:abc", "entity:alex"}, refs, "only the newest page")

	refs, err = ds.ListChatRetrievedRefs(ctx, f.userID, f.chatID, &checkpoint, 50, u4)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"entity:alex"}, refs, "the turn's own message is left out (a retry re-fetches its items)")

	refs, err = ds.ListChatRetrievedRefs(ctx, uuid.New(), f.chatID, nil, 50, uuid.Nil)
	require.NoError(t, err)
	require.Empty(t, refs, "another user's chat lists nothing")
}

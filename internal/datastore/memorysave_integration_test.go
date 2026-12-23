package datastore_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/memorysave"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// memorysave against the real entity writes (ADR 0x059): a save creates and then appends to an
// agent page, pins it the way memories are pinned, and leaves a page alone once the user has
// edited it in the Memories panel (which clears the "last written by" provenance).
func TestMemorySave_AgainstDatastore(t *testing.T) {
	ds, db := datastore.NewMemorySaveTestDatastore(t)
	ctx := context.Background()
	userID := datastore.InsertMemorySaveTestUser(t, db)
	personalityID := datastore.InsertMemorySaveTestPersonality(t, db, userID, true)
	chatID := datastore.InsertMemorySaveTestChat(t, db, userID, personalityID)

	svc := memorysave.New(ds, func(context.Context, string) ([]float32, error) { return []float32{0.1, 0.2}, nil }, nil)
	save := func(content string, about ...string) memorysave.Result {
		t.Helper()
		res, err := svc.Save(ctx, memorysave.Request{
			UserID: userID, ChatID: chatID, PersonalityID: personalityID,
			Content: content, Scope: memorysave.ScopeUser, About: about, Source: memorysave.SourceAgentTool,
		})
		require.NoError(t, err)
		require.NotEqual(t, uuid.Nil, res.MemoryID)
		return res
	}

	res := save("Dana Lee prefers tea", "Dana Lee")
	require.Equal(t, []memorysave.Outcome{{Name: "Dana Lee", Action: memorysave.ActionCreate, Written: "- Dana Lee prefers tea"}}, res.Entities)
	page, err := ds.GetAgentEntity(ctx, userID, personalityID, "dana lee")
	require.NoError(t, err)
	require.Equal(t, "- Dana Lee prefers tea", page.Body)
	require.Equal(t, models.EntityScopePersonality, page.Scope(), "the page is pinned like the personality's memories")
	require.NotNil(t, page.LastChatID)

	res = save("[[Dana Lee]] moved to Lisbon")
	require.Equal(t, memorysave.ActionAppend, res.Entities[0].Action)

	// A line about another subject links the pages that exist (read through the real name list).
	save("Alex Rivera is Dana Lee's brother", "Alex Rivera")
	alex, err := ds.GetAgentEntity(ctx, userID, personalityID, "alex rivera")
	require.NoError(t, err)
	require.Equal(t, "- Alex Rivera is [[Dana Lee]]'s brother", alex.Body)

	// The user edits the page in the Memories panel: no personality, no chat.
	_, err = ds.SetAgentEntityBody(ctx, userID, page.ID, "My sister. Lives in Lisbon.")
	require.NoError(t, err)

	res = save("Dana Lee started a new job", "Dana Lee")
	require.Equal(t, memorysave.ActionSkip, res.Entities[0].Action)
	require.Equal(t, memorysave.ReasonUserCurated, res.Entities[0].Reason)
	page, err = ds.GetAgentEntity(ctx, userID, personalityID, "Dana Lee")
	require.NoError(t, err)
	require.Equal(t, "My sister. Lives in Lisbon.", page.Body)
}

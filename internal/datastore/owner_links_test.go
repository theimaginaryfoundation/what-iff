package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// A row can be linked only to files, skills, connectors and personalities of its own owner,
// however the id got there.
func TestLinks_MustBeTheUsers(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	userID, otherUserID := createMoodTestUser(t, ds), createMoodTestUser(t, ds)
	mine, theirs := createAgentJobTestPersonality(t, ds, userID), createAgentJobTestPersonality(t, ds, otherUserID)
	refused := map[string]uuid.UUID{"another user's": theirs, "unknown": uuid.New()}

	t.Run("updating a thread", func(t *testing.T) {
		chat := ds.dbClient.Chat.Create().SetName("before").SetOwnerID(userID).SetPersonalityID(mine).SaveX(ctx)
		for name, id := range refused {
			_, err := ds.UpdateChat(ctx, userID, models.Chat{ID: chat.ID, Name: "after", PersonalityID: id})
			require.ErrorIs(t, err, ErrPersonalityNotFound, name)
		}
		row := ds.dbClient.Chat.Query().Where(entchat.ID(chat.ID)).WithPersonality().OnlyX(ctx)
		require.Equal(t, "before", row.Name, "nothing else in the request is saved")
		require.Equal(t, mine, row.Edges.Personality.ID)

		_, err := ds.UpdateChat(ctx, userID, models.Chat{ID: chat.ID, Name: "after", PersonalityID: mine})
		require.NoError(t, err)
	})

	t.Run("creating and updating a skill", func(t *testing.T) {
		skill, err := ds.CreateRitual(ctx, userID, models.Ritual{Name: "Mine", Description: "d", Content: "c", PersonalityID: mine})
		require.NoError(t, err)
		for name, id := range refused {
			_, err = ds.CreateRitual(ctx, userID, models.Ritual{Name: "Other " + name, Description: "d", Content: "c", PersonalityID: id})
			require.ErrorIs(t, err, ErrPersonalityNotFound, name)
			_, err = ds.UpdateRitual(ctx, userID, models.Ritual{ID: skill.ID, Name: "Changed", Description: "d", Content: "c", PersonalityID: id})
			require.ErrorIs(t, err, ErrPersonalityNotFound, name)
		}
	})

	t.Run("creating a skill with a connector", func(t *testing.T) {
		theirServer := ds.dbClient.MCPServer.Create().SetName("theirs").SetDescription("d").SetServerURL("https://example.test/mcp").SetOwnerID(otherUserID).SaveX(ctx)
		_, err := ds.CreateRitual(ctx, userID, models.Ritual{Name: "Connected", Description: "d", Content: "c", MCPServerIDs: &[]uuid.UUID{theirServer.ID}})
		require.ErrorIs(t, err, ErrInvalidRequestBody)
	})

	t.Run("sending a message", func(t *testing.T) {
		chat := ds.dbClient.Chat.Create().SetName("thread").SetOwnerID(userID).SaveX(ctx)
		file := func(owner uuid.UUID) uuid.UUID {
			return ds.dbClient.FileAttachment.Create().SetName("notes.txt").SetFileType("text/plain").SetOwnerID(owner).SaveX(ctx).ID
		}
		myFile, theirFile := file(userID), file(otherUserID)
		send := func(ids ...uuid.UUID) error {
			msg := models.ChatMessage{ChatID: chat.ID, Message: "hi", Origin: models.MessageOriginUser}
			for _, id := range ids {
				msg.Attachments = append(msg.Attachments, &models.FileAttachment{ID: id})
			}
			_, err := ds.CreateChatMessage(ctx, userID, msg)
			return err
		}
		require.ErrorIs(t, send(theirFile), ErrFileAttachmentNotFound)
		require.ErrorIs(t, send(myFile, theirFile), ErrFileAttachmentNotFound)
		require.ErrorIs(t, send(uuid.New()), ErrFileAttachmentNotFound)
		require.Zero(t, ds.dbClient.ChatMessage.Query().CountX(ctx), "a refused message is not saved")
		require.NoError(t, send(myFile, myFile))

		theirSkill, err := ds.CreateRitual(ctx, otherUserID, models.Ritual{Name: "Theirs", Description: "d", Content: "c"})
		require.NoError(t, err)
		_, err = ds.CreateChatMessage(ctx, userID, models.ChatMessage{ChatID: chat.ID, Message: "hi", Origin: models.MessageOriginUser, Rituals: []*models.Ritual{theirSkill}})
		require.ErrorIs(t, err, ErrInvalidRequestBody)
	})

	t.Run("adding a document to a personality", func(t *testing.T) {
		for name, id := range refused {
			_, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "a.txt", FileType: "text/plain", PersonalityID: &id})
			require.ErrorIs(t, err, ErrPersonalityNotFound, name)
		}
		_, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: "a.txt", FileType: "text/plain", PersonalityID: &mine})
		require.NoError(t, err)
	})

	t.Run("a stored default is not copied onto a thread", func(t *testing.T) {
		ds.dbClient.UserPreference.Create().SetUserID(userID).SetPersonalityID(theirs).SaveX(ctx)
		created, err := ds.CreateChat(ctx, userID, models.Chat{Name: "new"})
		require.NoError(t, err)
		require.Equal(t, uuid.Nil, created.PersonalityID)
		read, err := ds.GetChat(ctx, userID, created.ID)
		require.NoError(t, err)
		require.Equal(t, uuid.Nil, read.PersonalityID)
	})
}

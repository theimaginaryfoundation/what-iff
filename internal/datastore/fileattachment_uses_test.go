package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestImagesInUse_FindsEveryKindOfUse(t *testing.T) {
	ds := newGeneratedSchemaDatastore(t)
	ctx := context.Background()
	userID := createJobTestUser(t, ds)

	images := map[string]uuid.UUID{}
	for _, name := range []string{"expression", "cover", "mode", "draft", "shared", "copied", "unused"} {
		att, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: name + ".png", FileType: "image/png", S3Key: "k/" + name})
		require.NoError(t, err)
		images[name] = att.ID
	}
	cover := images["cover"]
	p, err := ds.CreatePersonality(ctx, userID, models.Personality{Name: "Vix", SystemPrompt: "You are Vix.", CoverImageID: &cover})
	require.NoError(t, err)
	expression := images["expression"]
	_, err = ds.UpsertPersonalityExpression(ctx, userID, p.ID, "happy", models.UpdatePersonalityExpressionRequest{ImageSet: true, ImageID: &expression})
	require.NoError(t, err)
	ds.dbClient.Mood.Create().SetName("Calm").SetOwnerID(userID).AddImageIDs(images["mode"]).SaveX(ctx)
	flow, err := ds.GetOrCreateActiveFlow(ctx, userID)
	require.NoError(t, err)
	draft := images["draft"]
	_, err = ds.UpdateFlow(ctx, userID, flow.ID, models.UpdateFlowRequest{ReferenceImageID: &draft})
	require.NoError(t, err)
	ds.dbClient.ShareLink.Create().SetKey("key").SetFileAttachmentID(images["shared"]).SaveX(ctx)
	_, err = ds.CreateFileAttachmentReference(ctx, userID, images["copied"])
	require.NoError(t, err)

	ids := make([]uuid.UUID, 0, len(images))
	want := map[uuid.UUID]bool{}
	for name, id := range images {
		ids = append(ids, id)
		if name != "unused" {
			want[id] = true
		}
	}
	got, err := ds.ImagesInUse(ctx, ids)
	require.NoError(t, err)
	require.Equal(t, want, got)

	got, err = ds.ImagesInUse(ctx, nil)
	require.NoError(t, err)
	require.Empty(t, got)
}

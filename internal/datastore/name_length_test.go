package datastore

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/agententity"
	"github.com/theimaginaryfoundation/what-iff/ent/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/ent/personalityexpression"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Names are limited in characters, as the Postgres columns and the code that shortens them are. A
// limit in bytes would refuse a name in a non-Latin script at a third of its stated length.
func TestNames_AreLimitedInCharacters(t *testing.T) {
	t.Parallel()
	ds, cleanup := newChatForkTestDatastore(t)
	defer cleanup()
	f := seedForkThread(t, ds, 1)
	ctx := context.Background()

	// "What if: " and 66 three-byte characters are 207 bytes.
	name := strings.Repeat("漢", 66)
	require.NoError(t, ds.dbClient.Chat.UpdateOneID(f.chatID).SetName(name).Exec(ctx))
	res, err := ds.ForkChat(ctx, f.userID, models.ForkChatParams{ParentChatID: f.chatID, MessageID: f.messageIDs[1], IncludeMessage: true})
	require.NoError(t, err)
	require.Equal(t, "What if: "+name, forkRow(t, ds, res.Chat.ID).Name)

	for field, tc := range map[string]struct {
		validate func(string) error
		limit    int
	}{
		"entity key":       {agententity.KeyValidator, models.MaxEntityKeyRunes},
		"entity title":     {agententity.TitleValidator, models.MaxEntityKeyRunes},
		"folder":           {fileattachment.FolderValidator, models.MaxFolderPathRunes},
		"expression label": {personalityexpression.LabelValidator, 80},
	} {
		require.NoError(t, tc.validate(strings.Repeat("漢", tc.limit)), field)
		require.Error(t, tc.validate(strings.Repeat("漢", tc.limit+1)), field)
	}
}

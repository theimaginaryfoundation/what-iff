package discordplugin

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// renamingStore records the renames listChannels makes.
type renamingStore struct {
	stubStore
	renamed []string
}

func (s *renamingStore) RenameDiscordChannel(_ context.Context, botID uuid.UUID, channelID, name string) error {
	s.renamed = append(s.renamed, botID.String()+"/"+channelID+"="+name)
	return nil
}

// channelsDiscord lists one server's channels as Discord has them now.
type channelsDiscord struct {
	stubDiscord
	channels []discordrelay.Channel
}

func (d *channelsDiscord) Channels(context.Context, string, string) ([]discordrelay.Channel, error) {
	return d.channels, nil
}

// what-iff#353: listing a server's channels in the app (Discord's current view) renames any of
// the bot's bound channels renamed there since, so the bindings shown next and the channels
// post_to_discord offers use the new name.
func TestListChannelsRefreshesARenamedBindingsName(t *testing.T) {
	botID, owner := uuid.New(), uuid.New()
	store := &renamingStore{stubStore: stubStore{
		bots:     map[uuid.UUID]*models.DiscordBotCredentials{botID: {ID: botID, OwnerID: owner, Token: "tok"}},
		existing: &models.DiscordBinding{ID: uuid.New(), BotID: botID, ChannelID: "c1", ChannelName: "agent-lounge"},
	}}
	d := &channelsDiscord{channels: []discordrelay.Channel{{ID: "c1", Name: "agent-speakeasy"}, {ID: "c2", Name: "general"}}}
	h := &Handler{Store: store, Discord: d, Logger: zap.NewNop()}

	rec := serve(t, h, http.MethodGet, "/bots/"+botID.String()+"/guilds/g1/channels", nil)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var got []discordrelay.Channel
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Len(t, got, 2, "the listing itself is unchanged")
	assert.Equal(t, []string{botID.String() + "/c1=agent-speakeasy"}, store.renamed)

	store.existing.ChannelName = "agent-speakeasy"
	store.renamed = nil
	rec = serve(t, h, http.MethodGet, "/bots/"+botID.String()+"/guilds/g1/channels", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, store.renamed, "an unchanged name writes nothing")
}

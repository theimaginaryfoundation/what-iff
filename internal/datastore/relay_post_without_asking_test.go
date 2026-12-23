package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// "Agents may post here without asking" is off until the owner turns it on, on every relay, and the
// post_to_* tools read it from the persona's channel list.
func TestRelayBindingPostWithoutAskingDefaultsOffAndRoundTrips(t *testing.T) {
	ctx := context.Background()
	yes, name := true, "renamed"

	t.Run("discord", func(t *testing.T) {
		f := newDiscordFixture(t)
		bot := f.bot(t)
		b := f.binding(t, bot.ID, "chan-1")
		assert.False(t, b.PostWithoutAsking)
		_, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{PostWithoutAsking: &yes})
		require.NoError(t, err)
		got, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, models.DiscordBindingPatch{ChannelName: &name})
		require.NoError(t, err)
		assert.True(t, got.PostWithoutAsking, "a patch that omits it keeps it")
		created, err := f.ds.CreateDiscordBinding(ctx, f.owner, bot.ID, models.DiscordBindingCreate{ChatID: f.chat, GuildID: "g", ChannelID: "chan-2", PostWithoutAsking: true})
		require.NoError(t, err)
		assert.True(t, created.PostWithoutAsking)
	})
	t.Run("slack", func(t *testing.T) {
		f := newSlackFixture(t)
		app := f.app(t, "A1", "T1")
		b := f.binding(t, app.ID, "C1")
		assert.False(t, b.PostWithoutAsking)
		_, err := f.ds.UpdateSlackBinding(ctx, f.owner, b.ID, models.SlackBindingPatch{PostWithoutAsking: &yes})
		require.NoError(t, err)
		_, err = f.ds.UpdateSlackBinding(ctx, f.owner, b.ID, models.SlackBindingPatch{ChannelName: &name})
		require.NoError(t, err)
		listed, err := f.ds.ListSlackBindingsForPersonality(ctx, f.owner, f.persona)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.True(t, listed[0].PostWithoutAsking)
		created, err := f.ds.CreateSlackBinding(ctx, f.owner, app.ID, models.SlackBindingCreate{ChatID: f.chat, ChannelID: "C2", PostWithoutAsking: true})
		require.NoError(t, err)
		assert.True(t, created.PostWithoutAsking)
	})
	t.Run("buzz", func(t *testing.T) {
		f := newBuzzFixture(t)
		c := f.community(t, f.agent(t).ID)
		b := f.binding(t, c.ID, "chan-1")
		assert.False(t, b.PostWithoutAsking)
		_, err := f.ds.UpdateBuzzBinding(ctx, f.owner, b.ID, models.BuzzBindingPatch{PostWithoutAsking: &yes})
		require.NoError(t, err)
		_, err = f.ds.UpdateBuzzBinding(ctx, f.owner, b.ID, models.BuzzBindingPatch{ChannelName: &name})
		require.NoError(t, err)
		listed, err := f.ds.ListBuzzBindingsForPersonality(ctx, f.owner, f.persona)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.True(t, listed[0].PostWithoutAsking)
		created, err := f.ds.CreateBuzzBinding(ctx, f.owner, c.ID, models.BuzzBindingCreate{ChatID: f.chat, ChannelID: "chan-2", PostWithoutAsking: true})
		require.NoError(t, err)
		assert.True(t, created.PostWithoutAsking)
	})
}

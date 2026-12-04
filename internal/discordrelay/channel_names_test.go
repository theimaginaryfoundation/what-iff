package discordrelay

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// what-iff#353: a channel renamed while no gateway was connected, and not tagged since, is
// picked up from the server's channel list the gateway gets when it connects (GUILD_CREATE).
func TestChannelsSeenRecordsARenameMissedWhileDisconnected(t *testing.T) {
	h := newHarness(t)
	other := &models.DiscordBindingTarget{
		Binding: models.DiscordBinding{ID: uuid.New(), ChannelID: "c2", ChannelName: "art", Status: models.DiscordBindingActive},
		Bot:     h.target.Bot,
	}
	h.store.targets[other.Binding.ID] = other

	h.svc.ChannelsSeen(h.ctx, h.target.Bot.OwnerID, h.target.Bot.ID, map[string]string{
		"c":       "agent-speakeasy", // renamed (was "general")
		"c2":      "art",             // unchanged
		"unbound": "random",
	})

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	assert.Equal(t, []string{h.target.Bot.ID.String() + "/c=agent-speakeasy"}, h.store.renames, "only the renamed bound channel is written")
	assert.Equal(t, "agent-speakeasy", h.target.Binding.ChannelName)
	assert.Equal(t, "art", other.Binding.ChannelName)
}

func TestChannelsSeenLeavesOtherBotsBindingsAlone(t *testing.T) {
	h := newHarness(t)
	otherBot := uuid.New()

	h.svc.ChannelsSeen(h.ctx, h.target.Bot.OwnerID, otherBot, map[string]string{"c": "elsewhere"})

	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	assert.Empty(t, h.store.renames, "the same channel ID seen by another bot is that bot's binding, not this one")
	assert.Equal(t, "general", h.target.Binding.ChannelName)
}

// renameStore is a ChannelNameStore whose renames can fail.
type renameStore struct {
	bindings  []models.DiscordBinding
	listErr   error
	renameErr map[string]error
	renamed   []string
}

func (s *renameStore) ListDiscordBindings(context.Context, uuid.UUID) ([]models.DiscordBinding, error) {
	return s.bindings, s.listErr
}

func (s *renameStore) RenameDiscordChannel(_ context.Context, _ uuid.UUID, channelID, name string) error {
	if err := s.renameErr[channelID]; err != nil {
		return err
	}
	s.renamed = append(s.renamed, channelID+"="+name)
	return nil
}

func TestSyncChannelNames(t *testing.T) {
	owner, bot := uuid.New(), uuid.New()
	t.Run("one write per channel, failures do not stop the rest", func(t *testing.T) {
		s := &renameStore{
			bindings: []models.DiscordBinding{
				{BotID: bot, ChannelID: "a", ChannelName: "old-a"},
				{BotID: bot, ChannelID: "a", ChannelName: "old-a"}, // a second binding of the same channel
				{BotID: bot, ChannelID: "b", ChannelName: "old-b"},
				{BotID: bot, ChannelID: "c", ChannelName: "old-c"},
			},
			renameErr: map[string]error{"b": errors.New("db down")},
		}
		n := SyncChannelNames(context.Background(), s, zap.NewNop(), owner, bot, map[string]string{"a": "#new-a", "b": "new-b", "c": "new-c"})
		assert.Equal(t, 2, n)
		assert.Equal(t, []string{"a=new-a", "c=new-c"}, s.renamed)
	})
	t.Run("an empty name never blanks a binding", func(t *testing.T) {
		s := &renameStore{bindings: []models.DiscordBinding{{BotID: bot, ChannelID: "a", ChannelName: "keep"}}}
		require.Zero(t, SyncChannelNames(context.Background(), s, nil, owner, bot, map[string]string{"a": "  "}))
		assert.Empty(t, s.renamed)
	})
	t.Run("a failed listing writes nothing", func(t *testing.T) {
		s := &renameStore{listErr: errors.New("db down")}
		require.Zero(t, SyncChannelNames(context.Background(), s, nil, owner, bot, map[string]string{"a": "x"}))
	})
	t.Run("no owner or nothing seen reads nothing", func(t *testing.T) {
		s := &renameStore{listErr: errors.New("must not be called")}
		require.Zero(t, SyncChannelNames(context.Background(), s, nil, uuid.Nil, bot, map[string]string{"a": "x"}))
		require.Zero(t, SyncChannelNames(context.Background(), s, nil, owner, bot, nil))
	})
}

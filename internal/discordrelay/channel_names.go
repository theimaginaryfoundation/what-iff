package discordrelay

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Channel names (what-iff#353). A binding is keyed by the Discord channel's ID, so a rename never
// breaks the relay itself, but the name stored with it is what the app shows and what
// post_to_discord offers the model. It is kept current three ways:
//   - as it happens: the gateway's CHANNEL_UPDATE (ChannelRenamed);
//   - on a tag: the message carries the channel's current name (refreshChannelName);
//   - on a full view of a server's channels: the gateway's GUILD_CREATE on every (re)connect
//     (ChannelsSeen), and the app's channel picker listing them from Discord (SyncChannelNames),
//     which catch renames made while no gateway was connected and the channel has not been
//     tagged since.

// ChannelNameStore is the storage SyncChannelNames needs (the datastore satisfies it).
type ChannelNameStore interface {
	ListDiscordBindings(ctx context.Context, userID uuid.UUID) ([]models.DiscordBinding, error)
	RenameDiscordChannel(ctx context.Context, botID uuid.UUID, channelID, name string) error
}

// SyncChannelNames records the current names of the owner's bot's bound channels among seen
// (channel ID to name, as Discord reports them now), writing only the bindings whose stored name
// differs. It returns how many channels it renamed; a failure to rename one is logged and the
// rest still run.
func SyncChannelNames(ctx context.Context, store ChannelNameStore, logger *zap.Logger, ownerID, botID uuid.UUID, seen map[string]string) int {
	if store == nil || len(seen) == 0 || ownerID == uuid.Nil {
		return 0
	}
	if logger == nil {
		logger = zap.NewNop()
	}
	bindings, err := store.ListDiscordBindings(ctx, ownerID)
	if err != nil {
		logger.Warn("discord relay: list bindings to refresh channel names", zap.String("bot_id", botID.String()), zap.Error(err))
		return 0
	}
	renamed := 0
	done := map[string]bool{} // one write per channel: RenameDiscordChannel covers all its bindings
	for _, b := range bindings {
		if b.BotID != botID || done[b.ChannelID] {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(seen[b.ChannelID]), "#")
		if name == "" || name == b.ChannelName {
			continue
		}
		done[b.ChannelID] = true
		if err := store.RenameDiscordChannel(ctx, botID, b.ChannelID, name); err != nil {
			logger.Warn("discord relay: record channel rename", zap.String("discord_channel_id", b.ChannelID), zap.Error(err))
			continue
		}
		renamed++
	}
	return renamed
}

// ChannelsSeen records the current names of the bot's bound channels from a full view of a
// server's channels. The gateway calls it on GUILD_CREATE, which Discord sends for every server
// when a connection opens, so a rename made while no gateway was connected is picked up then.
func (s *Service) ChannelsSeen(ctx context.Context, ownerID, botID uuid.UUID, channels map[string]string) {
	s.defaults()
	SyncChannelNames(ctx, s.Store, s.Logger, ownerID, botID, channels)
}

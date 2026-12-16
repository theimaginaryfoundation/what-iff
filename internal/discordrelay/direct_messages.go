package discordrelay

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// The owner's DMs with the bot. The owner starts a link in the app, which shows a one-time
// code (datastore.StartDiscordDMLink), and sends that code to the bot in a Discord DM. The
// DM channel is then bound (a "dm" binding) to a new sandboxed relay thread for the bot's
// persona, and its allow list holds only the Discord user who sent the code, so the
// ordinary binding checks turn everyone else away. From then on every message in that DM
// is a tag (Triggered).

// Notices posted in the DM when a link is made, or when a valid code could not be used.
const (
	NoticeDMLinked     = "Linked. Messages here now reach me."
	NoticeDMLinkFailed = "Sorry, I couldn't link this conversation just now. Start the link again in the app."
)

// DMThreadName names the relay thread made for the owner's DMs.
const DMThreadName = "Discord · DMs"

// linkDirectMessage handles a DM in a channel that is not linked yet. When the message is the
// bot's pending link code, the DM channel is bound to a new sandboxed relay thread, open only
// to the sender. Anything else is ignored without a reply, so a stranger learns nothing.
func (s *Service) linkDirectMessage(ctx context.Context, botID uuid.UUID, msg InboundMessage) {
	if msg.AuthorIsBot {
		return
	}
	log := s.Logger.With(zap.String("bot_id", botID.String()))
	bot, err := s.Store.RedeemDiscordDMLink(ctx, botID, msg.Content)
	if err != nil {
		// A wrong or expired code, or any other DM, is the common case: nothing to do. Anything
		// else (the database unreachable, say) is logged for the operator; the DM still gets no
		// reply, so a stranger learns nothing either way.
		if !errors.Is(err, datastore.ErrDiscordDMLinkInvalid) {
			log.Warn("discord relay: check a DM against the link code", zap.Error(err))
		}
		return
	}
	// Sandboxed like a channel's relay thread (discordplugin createBinding): it reads only itself.
	chat, err := s.Store.CreateChat(ctx, bot.OwnerID, models.Chat{
		Name:          DMThreadName,
		PersonalityID: bot.PersonalityID,
		ContextScope:  models.ContextScopeSandbox,
	})
	if err != nil {
		log.Warn("discord relay: create the DM relay thread", zap.Error(err))
		s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinkFailed)
		return
	}
	binding, err := s.Store.CreateDiscordBinding(ctx, bot.OwnerID, botID, models.DiscordBindingCreate{
		ChatID:         chat.ID,
		Kind:           models.DiscordBindingDM,
		ChannelID:      msg.ChannelID,
		InboundEnabled: true,
		AllowUserIDs:   []string{msg.AuthorID},
	})
	if err != nil {
		log.Warn("discord relay: bind the DM", zap.Error(err))
		// Do not leave the thread made for this link behind.
		if derr := s.Store.DeleteChat(ctx, bot.OwnerID, chat.ID); derr != nil {
			log.Warn("discord relay: remove the unused DM relay thread", zap.Error(derr))
		}
		s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinkFailed)
		return
	}
	// The code message is handled: recorded like any answered message, so a redelivery of it
	// (a reconnect, a leader handover) is not taken for a new message in the now-bound DM. The
	// link already exists, so a failure here is only logged.
	if _, _, err := s.Store.RecordInboundDiscordMessage(ctx, models.DiscordInbound{
		BindingID:        binding.ID,
		DiscordMessageID: msg.ID,
		DiscordChannelID: msg.ChannelID,
		AuthorID:         msg.AuthorID,
		AuthorName:       msg.AuthorName,
	}); err != nil {
		log.Warn("discord relay: record the DM link message", zap.Error(err))
	}
	log.Info("discord relay: linked the owner's DMs", zap.String("discord_channel_id", msg.ChannelID))
	s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinked)
}

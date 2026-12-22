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
// DM channel is then bound (a "dm" binding) to a new relay thread for the bot's
// persona. Unlike a channel's, that thread is not sandboxed: only the owner can write in it, so
// it reads the account as any chat of theirs does. Its allow list holds only the Discord user who sent the code, so the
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
// bot's pending link code, the DM channel is bound to a new relay thread, open only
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
	// An ordinary thread, not a sandbox like a channel's (discordplugin createBinding): nobody but
	// the owner can write here (threadOpen).
	chat, err := s.Store.CreateChat(ctx, bot.OwnerID, models.Chat{
		Name:          DMThreadName,
		PersonalityID: bot.PersonalityID,
		ContextScope:  models.ContextScopeAccount,
	})
	if err != nil {
		log.Warn("discord relay: create the DM relay thread", zap.Error(err))
		s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinkFailed)
		return
	}
	// The binding and the record of the code message are saved together (LinkDiscordDM), so a
	// redelivery of the code (a reconnect, a leader handover) is never taken for a new message
	// in the now-bound DM.
	if _, err := s.Store.LinkDiscordDM(ctx, bot.OwnerID, botID, chat.ID, models.DiscordInbound{
		DiscordMessageID: msg.ID,
		DiscordChannelID: msg.ChannelID,
		AuthorID:         msg.AuthorID,
		AuthorName:       msg.AuthorName,
	}); err != nil {
		log.Warn("discord relay: bind the DM", zap.Error(err))
		// Do not leave the thread made for this link behind.
		if derr := s.Store.DeleteChat(ctx, bot.OwnerID, chat.ID); derr != nil {
			log.Warn("discord relay: remove the unused DM relay thread", zap.Error(derr))
		}
		s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinkFailed)
		return
	}
	// The new thread never saw the code message, so deleting or editing it later gives no note.
	s.edits.unseal(botID, chat.ID, []string{msg.ID})
	log.Info("discord relay: linked the owner's DMs", zap.String("discord_channel_id", msg.ChannelID))
	s.notice(ctx, bot.Token, msg.ChannelID, msg.ID, NoticeDMLinked)
}

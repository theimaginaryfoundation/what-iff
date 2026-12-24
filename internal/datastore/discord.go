package datastore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	entsql "entgo.io/ent/dialect/sql"
	"entgo.io/ent/dialect/sql/sqljson"
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/buzzbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/discordbot"
	"github.com/theimaginaryfoundation/what-iff/ent/discordmessagelink"
	"github.com/theimaginaryfoundation/what-iff/ent/discordpendingpost"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/slackbinding"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Discord relay storage (docs/adr/0x025-discord-relay.md). Methods taking a userID are owner-scoped:
// a bot, binding or chat of another account is not found. Methods without one
// are for the relay itself (the gateway and the reply hook), which act on behalf
// of the owner recorded on the bot.

var (
	ErrDiscordBotNotFound     = errors.New("discord bot not found")
	ErrDiscordBindingNotFound = errors.New("discord binding not found")
	// ErrDiscordBotExists: the persona already has a bot, or the bot is already
	// connected (by this or another account).
	ErrDiscordBotExists = errors.New("discord bot already connected")
	// ErrDiscordBindingExists: the bot already has a binding for the channel, or already
	// has its DM binding.
	ErrDiscordBindingExists = errors.New("discord channel already bound for this bot")
	// ErrDiscordDMLinkInvalid: the code is not the bot's pending DM link code, or it expired.
	ErrDiscordDMLinkInvalid = errors.New("discord dm link code is wrong or expired")
	// ErrDiscordDMAlreadyLinked: the bot's DMs are linked already; unlink them before a new link.
	ErrDiscordDMAlreadyLinked = errors.New("discord dms already linked for this bot")
	// ErrDiscordBindingNeedsGuild: a channel binding was asked for without its server.
	ErrDiscordBindingNeedsGuild = errors.New("a discord channel binding needs a guild id")
	// ErrDiscordDMThreadExclusive: a DM thread belongs to its DM binding alone (it holds the owner's
	// private conversation and owner-only instructions), so no channel may be bound to it, and a
	// DM binding needs a thread nothing else is bound to.
	ErrDiscordDMThreadExclusive = errors.New("a discord DM thread cannot share its thread with another binding")
	// ErrDiscordBindingPaused: the binding is broken, or its bot is paused, so nothing can be armed
	// for it.
	ErrDiscordBindingPaused = errors.New("discord binding is paused or broken")
)

// DiscordDMLinkTTL is how long a DM link code works after the owner starts the link.
const DiscordDMLinkTTL = 10 * time.Minute

// CreateDiscordBot stores a bot for one of the user's personas, encrypting its token.
func (d *Datastore) CreateDiscordBot(ctx context.Context, userID uuid.UUID, in models.DiscordBotCreate) (*models.DiscordBot, error) {
	if err := d.requireOwnedPersonality(ctx, userID, in.PersonalityID); err != nil {
		return nil, err
	}
	enc, err := d.encryptTokenForWrite(in.Token)
	if err != nil {
		return nil, err
	}
	row, err := d.dbClient.DiscordBot.Create().
		SetOwnerID(userID).
		SetPersonalityID(in.PersonalityID).
		SetApplicationID(in.ApplicationID).
		SetBotUserID(in.BotUserID).
		SetBotUsername(in.BotUsername).
		SetToken(enc).
		SetMessageContent(in.MessageContent).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrDiscordBotExists
		}
		return nil, fmt.Errorf("create discord bot: %w", err)
	}
	return discordBotModel(row), nil
}

// ListDiscordBots returns the user's bots, oldest first.
func (d *Datastore) ListDiscordBots(ctx context.Context, userID uuid.UUID) ([]models.DiscordBot, error) {
	rows, err := d.dbClient.DiscordBot.Query().
		Where(discordbot.HasOwnerWith(user.ID(userID))).
		Order(ent.Asc(discordbot.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord bots: %w", err)
	}
	out := make([]models.DiscordBot, 0, len(rows))
	for _, r := range rows {
		out = append(out, *discordBotModel(r))
	}
	return out, nil
}

// GetDiscordBot returns one of the user's bots.
func (d *Datastore) GetDiscordBot(ctx context.Context, userID, id uuid.UUID) (*models.DiscordBot, error) {
	row, err := d.ownedDiscordBot(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	return discordBotModel(row), nil
}

// GetDiscordBotCredentials returns one of the user's bots with its token.
func (d *Datastore) GetDiscordBotCredentials(ctx context.Context, userID, id uuid.UUID) (*models.DiscordBotCredentials, error) {
	row, err := d.ownedDiscordBot(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	return d.discordCredentials(row, userID)
}

// UpdateDiscordBot changes one of the user's bots.
func (d *Datastore) UpdateDiscordBot(ctx context.Context, userID, id uuid.UUID, p models.DiscordBotPatch) (*models.DiscordBot, error) {
	if _, err := d.ownedDiscordBot(ctx, userID, id); err != nil {
		return nil, err
	}
	return d.patchDiscordBot(ctx, id, p)
}

// SetDiscordBotStatus records a bot's health (the relay's view: a rejected token,
// say). An empty lastError clears it. A bot the owner paused is left paused: a connection or
// post refused just after the pause cannot undo it.
func (d *Datastore) SetDiscordBotStatus(ctx context.Context, id uuid.UUID, status models.DiscordBotStatus, lastError string) error {
	upd := d.dbClient.DiscordBot.Update().
		Where(discordbot.ID(id), discordbot.StatusNEQ(discordbot.StatusDisabled)).
		SetStatus(discordbot.Status(status))
	if lastError == "" {
		upd.ClearLastError()
	} else {
		upd.SetLastError(lastError)
	}
	if _, err := upd.Save(ctx); err != nil {
		return fmt.Errorf("set discord bot status: %w", err)
	}
	return nil
}

func (d *Datastore) patchDiscordBot(ctx context.Context, id uuid.UUID, p models.DiscordBotPatch) (*models.DiscordBot, error) {
	upd := d.dbClient.DiscordBot.UpdateOneID(id)
	if p.Token != nil {
		enc, err := d.encryptTokenForWrite(*p.Token)
		if err != nil {
			return nil, err
		}
		upd.SetToken(enc)
	}
	if p.BotUsername != nil {
		upd.SetBotUsername(*p.BotUsername)
	}
	if p.MessageContent != nil {
		upd.SetMessageContent(*p.MessageContent)
	}
	if p.Status != nil {
		upd.SetStatus(discordbot.Status(*p.Status))
	}
	if p.LastError != nil {
		if *p.LastError == "" {
			upd.ClearLastError()
		} else {
			upd.SetLastError(*p.LastError)
		}
	}
	row, err := upd.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBotNotFound
		}
		return nil, fmt.Errorf("update discord bot: %w", err)
	}
	return discordBotModel(row), nil
}

// DeleteDiscordBot removes one of the user's bots and, by cascade, its bindings.
func (d *Datastore) DeleteDiscordBot(ctx context.Context, userID, id uuid.UUID) error {
	n, err := d.dbClient.DiscordBot.Delete().
		Where(discordbot.ID(id), discordbot.HasOwnerWith(user.ID(userID))).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("delete discord bot: %w", err)
	}
	if n == 0 {
		return ErrDiscordBotNotFound
	}
	return nil
}

// ListActiveDiscordBotCredentials returns every active bot of every user with its
// token: the set the gateway should hold connections for. A bot whose token cannot
// be decrypted is skipped (and logged) rather than failing the whole list.
func (d *Datastore) ListActiveDiscordBotCredentials(ctx context.Context) ([]models.DiscordBotCredentials, error) {
	rows, err := d.dbClient.DiscordBot.Query().
		Where(discordbot.StatusEQ(discordbot.StatusActive)).
		WithOwner().
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list active discord bots: %w", err)
	}
	out := make([]models.DiscordBotCredentials, 0, len(rows))
	for _, r := range rows {
		if r.Edges.Owner == nil {
			continue
		}
		creds, err := d.discordCredentials(r, r.Edges.Owner.ID)
		if err != nil {
			d.logger.Warn("discord bot token unreadable; skipping")
			continue
		}
		out = append(out, *creds)
	}
	return out, nil
}

// CreateDiscordBinding binds a channel seen by one of the user's bots to one of
// the user's chats.
func (d *Datastore) CreateDiscordBinding(ctx context.Context, userID, botID uuid.UUID, in models.DiscordBindingCreate) (*models.DiscordBinding, error) {
	if _, err := d.ownedDiscordBot(ctx, userID, botID); err != nil {
		return nil, err
	}
	if err := d.requireOwnedChat(ctx, userID, in.ChatID); err != nil {
		return nil, err
	}
	kind := in.Kind
	if kind == "" {
		kind = models.DiscordBindingChannel
	}
	if kind == models.DiscordBindingChannel && in.GuildID == "" {
		return nil, ErrDiscordBindingNeedsGuild
	}
	if err := requireThreadFreeFor(ctx, d.dbClient, in.ChatID, kind == models.DiscordBindingDM, uuid.Nil); err != nil {
		return nil, err
	}
	// A second DM binding for the bot breaks the schema's partial unique index, and is reported
	// as ErrDiscordBindingExists below.
	row, err := d.dbClient.DiscordBinding.Create().
		SetBotID(botID).
		SetChatID(in.ChatID).
		SetKind(discordbinding.Kind(kind)).
		SetGuildID(in.GuildID).
		SetChannelID(in.ChannelID).
		SetGuildName(in.GuildName).
		SetChannelName(in.ChannelName).
		SetInboundEnabled(in.InboundEnabled).
		SetAllowUserIds(nonNilStrings(in.AllowUserIDs)).
		SetDenyUserIds(nonNilStrings(in.DenyUserIDs)).
		SetAnswerAgents(in.AnswerAgents).
		SetAnswerName(in.AnswerName).
		SetListen(in.Listen).
		SetListenDailyChecks(listenDailyChecks(in.ListenDailyChecks)).
		SetAllowUnrestricted(in.AllowUnrestricted).
		SetPostWithoutAsking(in.PostWithoutAsking).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrDiscordBindingExists
		}
		return nil, fmt.Errorf("create discord binding: %w", err)
	}
	return discordBindingModel(row, botID), nil
}

// LinkDiscordDM binds the owner's DM channel with a bot to chatID (a "dm" binding, open only to
// the sender of the link code) and records the code message as handled, in one transaction: a
// redelivery of that message then finds it already recorded and starts no turn. The relay calls it
// once the code is redeemed (discordrelay's direct_messages.go). in carries the code message: its
// channel becomes the binding's, its author the only allowed user. ErrDiscordBindingExists when the
// bot's DMs are linked already; ErrDiscordDMThreadExclusive when chatID has another binding.
func (d *Datastore) LinkDiscordDM(ctx context.Context, userID, botID, chatID uuid.UUID, in models.DiscordInbound) (*models.DiscordBinding, error) {
	if _, err := d.ownedDiscordBot(ctx, userID, botID); err != nil {
		return nil, err
	}
	if err := d.requireOwnedChat(ctx, userID, chatID); err != nil {
		return nil, err
	}
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, fmt.Errorf("start discord dm link: %w", err)
	}
	binding, err := linkDiscordDM(ctx, tx.Client(), botID, chatID, in)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			d.logger.Warn("discord dm link: rollback failed", zap.Error(rerr))
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit discord dm link: %w", err)
	}
	return binding, nil
}

// linkDiscordDM is LinkDiscordDM's work inside its transaction.
func linkDiscordDM(ctx context.Context, client *ent.Client, botID, chatID uuid.UUID, in models.DiscordInbound) (*models.DiscordBinding, error) {
	if err := requireThreadFreeFor(ctx, client, chatID, true, uuid.Nil); err != nil {
		return nil, err
	}
	row, err := client.DiscordBinding.Create().
		SetBotID(botID).
		SetChatID(chatID).
		SetKind(discordbinding.KindDm).
		SetChannelID(in.DiscordChannelID).
		SetInboundEnabled(true).
		SetAllowUserIds([]string{in.AuthorID}).
		SetDenyUserIds([]string{}).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, ErrDiscordBindingExists
		}
		return nil, fmt.Errorf("create discord dm binding: %w", err)
	}
	if err := client.DiscordMessageLink.Create().
		SetBindingID(row.ID).
		SetDirection(discordmessagelink.DirectionInbound).
		SetDiscordMessageID(in.DiscordMessageID).
		SetDiscordChannelID(in.DiscordChannelID).
		SetAuthorID(in.AuthorID).
		SetAuthorName(in.AuthorName).
		// Dealt with: the code starts no turn, so nothing is owed an answer (UnansweredDiscordLinks).
		SetStatus(discordmessagelink.StatusSent).
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("record the discord dm link message: %w", err)
	}
	return discordBindingModel(row, botID), nil
}

// StartDiscordDMLink starts linking the owner's DMs with one of their bots. It returns a
// one-time code, good for DiscordDMLinkTTL, that the owner sends the bot in a Discord DM
// (the relay redeems it). Only the code's hash is stored; starting again replaces the
// previous code. ErrDiscordDMAlreadyLinked while the bot has its DM binding: a code then could
// only be wasted.
func (d *Datastore) StartDiscordDMLink(ctx context.Context, userID, botID uuid.UUID) (code string, expiresAt time.Time, err error) {
	if _, err := d.ownedDiscordBot(ctx, userID, botID); err != nil {
		return "", time.Time{}, err
	}
	linked, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.KindEQ(discordbinding.KindDm), discordbinding.HasBotWith(discordbot.ID(botID))).
		Exist(ctx)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("check discord dm binding: %w", err)
	}
	if linked {
		return "", time.Time{}, ErrDiscordDMAlreadyLinked
	}
	code, err = NewSharePasscode()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("make discord dm link code: %w", err)
	}
	expiresAt = time.Now().Add(DiscordDMLinkTTL)
	if err := d.dbClient.DiscordBot.UpdateOneID(botID).
		SetDmLinkCodeHash(hashWebhookToken(code)).
		SetDmLinkExpiresAt(expiresAt).
		Exec(ctx); err != nil {
		return "", time.Time{}, fmt.Errorf("start discord dm link: %w", err)
	}
	return code, expiresAt, nil
}

// RedeemDiscordDMLink uses up the bot's pending DM link code when code is that code and has
// not expired, and returns the bot's credentials (with its owner). A code works once: the
// statement that matches it also clears it. ErrDiscordDMLinkInvalid otherwise.
func (d *Datastore) RedeemDiscordDMLink(ctx context.Context, botID uuid.UUID, code string) (*models.DiscordBotCredentials, error) {
	// Anything that cannot be a code is refused before it costs a database write: every DM in an
	// unlinked channel, from anyone, comes here.
	code = strings.TrimSpace(code)
	if len(code) != SharePasscodeLength {
		return nil, ErrDiscordDMLinkInvalid
	}
	n, err := d.dbClient.DiscordBot.Update().
		Where(discordbot.ID(botID), discordbot.DmLinkCodeHash(hashWebhookToken(code)), discordbot.DmLinkExpiresAtGT(time.Now())).
		ClearDmLinkCodeHash().
		ClearDmLinkExpiresAt().
		Save(ctx)
	if err != nil {
		return nil, fmt.Errorf("redeem discord dm link: %w", err)
	}
	if n == 0 {
		return nil, ErrDiscordDMLinkInvalid
	}
	row, err := d.dbClient.DiscordBot.Query().Where(discordbot.ID(botID)).WithOwner().Only(ctx)
	if err != nil {
		return nil, fmt.Errorf("load discord bot: %w", err)
	}
	if row.Edges.Owner == nil {
		return nil, ErrDiscordBotNotFound
	}
	return d.discordCredentials(row, row.Edges.Owner.ID)
}

// ListDiscordBindings returns all of the user's bindings, oldest first.
func (d *Datastore) ListDiscordBindings(ctx context.Context, userID uuid.UUID) ([]models.DiscordBinding, error) {
	rows, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID)))).
		WithBot().
		Order(ent.Asc(discordbinding.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord bindings: %w", err)
	}
	return bindingModels(rows), nil
}

// ListDiscordBindingsForChat returns the user's bindings whose relay thread is chatID.
func (d *Datastore) ListDiscordBindingsForChat(ctx context.Context, userID, chatID uuid.UUID) ([]models.DiscordBinding, error) {
	rows, err := d.dbClient.DiscordBinding.Query().
		Where(
			discordbinding.ChatID(chatID),
			discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))),
		).
		WithBot().
		Order(ent.Asc(discordbinding.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord bindings for chat: %w", err)
	}
	return bindingModels(rows), nil
}

// ListDiscordBindingsForPersonality returns the user's bindings whose bot speaks as
// personalityID: where that persona can post.
func (d *Datastore) ListDiscordBindingsForPersonality(ctx context.Context, userID, personalityID uuid.UUID) ([]models.DiscordBinding, error) {
	rows, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.HasBotWith(
			discordbot.PersonalityID(personalityID),
			discordbot.StatusEQ(discordbot.StatusActive),
			discordbot.HasOwnerWith(user.ID(userID)),
		)).
		WithBot().
		Order(ent.Asc(discordbinding.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord bindings for personality: %w", err)
	}
	return bindingModels(rows), nil
}

// GetDiscordBinding returns one of the user's bindings.
func (d *Datastore) GetDiscordBinding(ctx context.Context, userID, id uuid.UUID) (*models.DiscordBinding, error) {
	row, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.ID(id), discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID)))).
		WithBot().
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBindingNotFound
		}
		return nil, fmt.Errorf("get discord binding: %w", err)
	}
	return discordBindingModel(row, row.Edges.Bot.ID), nil
}

// UpdateDiscordBinding changes one of the user's bindings. Moving it to another
// chat checks that chat is the user's.
func (d *Datastore) UpdateDiscordBinding(ctx context.Context, userID, id uuid.UUID, p models.DiscordBindingPatch) (*models.DiscordBinding, error) {
	current, err := d.GetDiscordBinding(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if p.ChatID != nil {
		if err := d.requireOwnedChat(ctx, userID, *p.ChatID); err != nil {
			return nil, err
		}
		if err := requireThreadFreeFor(ctx, d.dbClient, *p.ChatID, current.Kind == models.DiscordBindingDM, id); err != nil {
			return nil, err
		}
	}
	var updated *models.DiscordBinding
	err = d.inTx(ctx, func(tx *ent.Tx) error {
		if withdrawsToolPosts(current.ChatID, p.ChatID, current.PostWithoutAsking, p.PostWithoutAsking) {
			if err := dropToolDiscordPendingPosts(ctx, tx.Client(), id, *p.ChatID); err != nil {
				return err
			}
		}
		var err error
		updated, err = patchDiscordBinding(ctx, tx.Client(), id, p)
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// requireThreadFreeFor keeps a Discord DM thread to itself, across every relay (Discord, Buzz,
// Slack), since it holds the owner's private conversation and owner-only instructions. For a DM
// binding (dm true) the thread must have no other binding of any relay; for any other binding it
// must not be a Discord DM thread. except is the Discord binding being moved, which does not count
// against itself. client is the datastore's, or a transaction's.
func requireThreadFreeFor(ctx context.Context, client *ent.Client, chatID uuid.UUID, dm bool, except uuid.UUID) error {
	discord := client.DiscordBinding.Query().Where(discordbinding.ChatID(chatID), discordbinding.IDNEQ(except))
	if !dm {
		shared, err := discord.Where(discordbinding.KindEQ(discordbinding.KindDm)).Exist(ctx)
		if err != nil {
			return fmt.Errorf("check for a discord dm thread: %w", err)
		}
		if shared {
			return ErrDiscordDMThreadExclusive
		}
		return nil
	}
	for _, exists := range []func() (bool, error){
		func() (bool, error) { return discord.Exist(ctx) },
		func() (bool, error) { return client.BuzzBinding.Query().Where(buzzbinding.ChatID(chatID)).Exist(ctx) },
		func() (bool, error) { return client.SlackBinding.Query().Where(slackbinding.ChatID(chatID)).Exist(ctx) },
	} {
		shared, err := exists()
		if err != nil {
			return fmt.Errorf("check the thread's other relay bindings: %w", err)
		}
		if shared {
			return ErrDiscordDMThreadExclusive
		}
	}
	return nil
}

// WithdrawDiscordBindingAcknowledgement clears a binding's "not sandboxed is fine" acknowledgement.
// The relay calls it when it sees the bound thread sandboxed again, so switching the sandbox off
// later cannot silently re-open the binding.
func (d *Datastore) WithdrawDiscordBindingAcknowledgement(ctx context.Context, id uuid.UUID) error {
	off := false
	_, err := patchDiscordBinding(ctx, d.dbClient, id, models.DiscordBindingPatch{AllowUnrestricted: &off})
	return err
}

// SetDiscordBindingStatus records a binding's health from the relay (a channel it
// can no longer post to, say). An empty lastError clears it.
func (d *Datastore) SetDiscordBindingStatus(ctx context.Context, id uuid.UUID, status models.DiscordBindingStatus, lastError string) error {
	_, err := patchDiscordBinding(ctx, d.dbClient, id, models.DiscordBindingPatch{Status: &status, LastError: &lastError})
	return err
}

// RenameDiscordChannel records a Discord channel's new name on the bot's bindings of it,
// when it changed (the gateway saw a rename, or a tag carried the current name).
func (d *Datastore) RenameDiscordChannel(ctx context.Context, botID uuid.UUID, channelID, name string) error {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	if name == "" {
		return nil
	}
	_, err := d.dbClient.DiscordBinding.Update().
		Where(
			discordbinding.ChannelID(channelID),
			discordbinding.ChannelNameNEQ(name),
			discordbinding.HasBotWith(discordbot.ID(botID)),
		).
		SetChannelName(name).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("rename discord channel: %w", err)
	}
	return nil
}

// TouchDiscordBinding records activity on a binding.
func (d *Datastore) TouchDiscordBinding(ctx context.Context, id uuid.UUID) error {
	return d.dbClient.DiscordBinding.UpdateOneID(id).SetLastActivityAt(time.Now()).Exec(ctx)
}

func patchDiscordBinding(ctx context.Context, client *ent.Client, id uuid.UUID, p models.DiscordBindingPatch) (*models.DiscordBinding, error) {
	upd := client.DiscordBinding.UpdateOneID(id)
	if p.ChatID != nil {
		upd.SetChatID(*p.ChatID)
	}
	if p.ChannelName != nil {
		upd.SetChannelName(*p.ChannelName)
	}
	if p.GuildName != nil {
		upd.SetGuildName(*p.GuildName)
	}
	if p.InboundEnabled != nil {
		upd.SetInboundEnabled(*p.InboundEnabled)
	}
	if p.AllowUserIDs != nil {
		upd.SetAllowUserIds(nonNilStrings(*p.AllowUserIDs))
	}
	if p.DenyUserIDs != nil {
		upd.SetDenyUserIds(nonNilStrings(*p.DenyUserIDs))
	}
	if p.AnswerAgents != nil {
		upd.SetAnswerAgents(*p.AnswerAgents)
	}
	if p.AnswerName != nil {
		upd.SetAnswerName(*p.AnswerName)
	}
	if p.Listen != nil {
		upd.SetListen(*p.Listen)
	}
	if p.ListenDailyChecks != nil {
		upd.SetListenDailyChecks(*p.ListenDailyChecks)
	}
	if p.AllowUnrestricted != nil {
		upd.SetAllowUnrestricted(*p.AllowUnrestricted)
	}
	if p.PostWithoutAsking != nil {
		upd.SetPostWithoutAsking(*p.PostWithoutAsking)
	}
	if p.Status != nil {
		upd.SetStatus(discordbinding.Status(*p.Status))
	}
	if p.LastError != nil {
		if *p.LastError == "" {
			upd.ClearLastError()
		} else {
			upd.SetLastError(*p.LastError)
		}
	}
	row, err := upd.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBindingNotFound
		}
		return nil, fmt.Errorf("update discord binding: %w", err)
	}
	botID, err := row.QueryBot().OnlyID(ctx)
	if err != nil {
		return nil, fmt.Errorf("discord binding bot: %w", err)
	}
	return discordBindingModel(row, botID), nil
}

// DeleteDiscordBinding removes one of the user's bindings.
func (d *Datastore) DeleteDiscordBinding(ctx context.Context, userID, id uuid.UUID) error {
	n, err := d.dbClient.DiscordBinding.Delete().
		Where(discordbinding.ID(id), discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID)))).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("delete discord binding: %w", err)
	}
	if n == 0 {
		return ErrDiscordBindingNotFound
	}
	return nil
}

// FindDiscordBindingTarget resolves the binding a bot has for a channel, with the
// bot's credentials and owner. ErrDiscordBindingNotFound when the channel is not
// bound for that bot.
func (d *Datastore) FindDiscordBindingTarget(ctx context.Context, botID uuid.UUID, channelID string) (*models.DiscordBindingTarget, error) {
	row, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.ChannelID(channelID), discordbinding.HasBotWith(discordbot.ID(botID))).
		WithBot(func(q *ent.DiscordBotQuery) { q.WithOwner() }).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBindingNotFound
		}
		return nil, fmt.Errorf("find discord binding: %w", err)
	}
	return d.bindingTarget(row)
}

// DiscordBotNames are the stored names a bot answers to for the relay's name trigger: its
// persona's name and its Discord username as last synced. The gateway adds
// the names it knows from Discord itself (InboundMessage.BotNames).
func (d *Datastore) DiscordBotNames(ctx context.Context, botID uuid.UUID) ([]string, error) {
	row, err := d.dbClient.DiscordBot.Get(ctx, botID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBotNotFound
		}
		return nil, fmt.Errorf("get discord bot: %w", err)
	}
	persona, err := d.dbClient.Personality.Get(ctx, row.PersonalityID)
	if err != nil {
		return nil, fmt.Errorf("get the discord bot's persona: %w", err)
	}
	return []string{persona.Name, row.BotUsername}, nil
}

// DiscordListeningChannels are the channels where a bot listens: its active bindings with
// listening and inbound messages on. The relay caches them, so untagged messages elsewhere cost
// no read.
func (d *Datastore) DiscordListeningChannels(ctx context.Context, botID uuid.UUID) ([]string, error) {
	channels, err := d.dbClient.DiscordBinding.Query().
		Where(
			discordbinding.HasBotWith(discordbot.ID(botID)),
			discordbinding.Listen(true),
			discordbinding.InboundEnabled(true),
			discordbinding.StatusEQ(discordbinding.StatusActive),
		).
		Select(discordbinding.FieldChannelID).
		Strings(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the discord bot's listening channels: %w", err)
	}
	return channels, nil
}

// listenDailyChecks is a new binding's daily cap on listening decisions: the default when
// none is given.
func listenDailyChecks(n int) int {
	if n == 0 {
		return models.DefaultDiscordListenDailyChecks
	}
	return n
}

// UseDiscordListenCheck takes one of a binding's listening decisions for day (UTC,
// YYYY-MM-DD): false when the day's checks are used up. The count starts again on a new day.
// Each case is a single conditional update, so concurrent checks cannot exceed the cap.
func (d *Datastore) UseDiscordListenCheck(ctx context.Context, bindingID uuid.UUID, day string) (bool, error) {
	// The first check of a new day.
	n, err := d.dbClient.DiscordBinding.Update().
		Where(discordbinding.ID(bindingID), discordbinding.ListenChecksDayNEQ(day)).
		SetListenChecksDay(day).
		SetListenChecks(1).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("start the day's discord listening checks: %w", err)
	}
	if n == 1 {
		return true, nil
	}
	// A later check the same day, while under the cap.
	n, err = d.dbClient.DiscordBinding.Update().
		Where(
			discordbinding.ID(bindingID),
			discordbinding.ListenChecksDay(day),
			predicate.DiscordBinding(entsql.FieldsLT(discordbinding.FieldListenChecks, discordbinding.FieldListenDailyChecks)),
		).
		AddListenChecks(1).
		Save(ctx)
	if err != nil {
		return false, fmt.Errorf("use a discord listening check: %w", err)
	}
	return n == 1, nil
}

// GetDiscordBindingTarget resolves a binding by id for the relay.
func (d *Datastore) GetDiscordBindingTarget(ctx context.Context, bindingID uuid.UUID) (*models.DiscordBindingTarget, error) {
	row, err := d.dbClient.DiscordBinding.Query().
		Where(discordbinding.ID(bindingID)).
		WithBot(func(q *ent.DiscordBotQuery) { q.WithOwner() }).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBindingNotFound
		}
		return nil, fmt.Errorf("get discord binding target: %w", err)
	}
	return d.bindingTarget(row)
}

func (d *Datastore) bindingTarget(row *ent.DiscordBinding) (*models.DiscordBindingTarget, error) {
	bot := row.Edges.Bot
	if bot == nil || bot.Edges.Owner == nil {
		return nil, ErrDiscordBindingNotFound
	}
	creds, err := d.discordCredentials(bot, bot.Edges.Owner.ID)
	if err != nil {
		return nil, err
	}
	return &models.DiscordBindingTarget{Binding: *discordBindingModel(row, bot.ID), Bot: *creds}, nil
}

// RecordInboundDiscordMessage records a Discord message that is about to start a
// turn. created is false when the message was already recorded (a redelivered
// event), in which case the caller must not start another turn.
func (d *Datastore) RecordInboundDiscordMessage(ctx context.Context, in models.DiscordInbound) (link *models.DiscordMessageLink, created bool, err error) {
	row, err := d.dbClient.DiscordMessageLink.Create().
		SetBindingID(in.BindingID).
		SetDirection(discordmessagelink.DirectionInbound).
		SetDiscordMessageID(in.DiscordMessageID).
		SetDiscordChannelID(in.DiscordChannelID).
		SetAuthorID(in.AuthorID).
		SetAuthorName(in.AuthorName).
		SetAgentDepth(in.AgentDepth).
		SetStatus(discordmessagelink.StatusReceived).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("record inbound discord message: %w", err)
	}
	return discordLinkModel(row, in.BindingID), true, nil
}

// AttachDiscordLinkMessage records the What Iff message an inbound link became.
func (d *Datastore) AttachDiscordLinkMessage(ctx context.Context, linkID, chatMessageID uuid.UUID) error {
	return d.dbClient.DiscordMessageLink.UpdateOneID(linkID).SetChatMessageID(chatMessageID).Exec(ctx)
}

// DeleteDiscordLink removes a link (an inbound one whose turn could not start, so
// a redelivery may try again).
func (d *Datastore) DeleteDiscordLink(ctx context.Context, linkID uuid.UUID) error {
	return d.dbClient.DiscordMessageLink.DeleteOneID(linkID).Exec(ctx)
}

// FindInboundDiscordLink returns the inbound link for a saved user message, if
// that message came from Discord. A batched turn's message has a link per Discord
// message; the newest is returned, since the reply answers it.
func (d *Datastore) FindInboundDiscordLink(ctx context.Context, chatMessageID uuid.UUID) (*models.DiscordMessageLink, error) {
	row, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.ChatMessageID(chatMessageID),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
		).
		WithBinding().
		Order(ent.Desc(discordmessagelink.FieldCreatedAt)).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("find inbound discord link: %w", err)
	}
	return discordLinkModel(row, row.Edges.Binding.ID), nil
}

// FindInboundDiscordLinkByMessage returns the binding's inbound link for a Discord message, or
// nil when the relay never took that message: what an edit or a delete in Discord refers to.
func (d *Datastore) FindInboundDiscordLinkByMessage(ctx context.Context, bindingID uuid.UUID, discordMessageID string) (*models.DiscordMessageLink, error) {
	row, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.DiscordMessageID(discordMessageID),
			discordmessagelink.HasBindingWith(discordbinding.ID(bindingID)),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
		).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("find inbound discord link by message: %w", err)
	}
	return discordLinkModel(row, bindingID), nil
}

// FindOutboundDiscordLinkByPosted returns the binding's outbound link whose reply was posted as
// (or partly as) a Discord message, or nil: what a deleted bot message belonged to.
func (d *Datastore) FindOutboundDiscordLinkByPosted(ctx context.Context, bindingID uuid.UUID, discordMessageID string) (*models.DiscordMessageLink, error) {
	row, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.HasBindingWith(discordbinding.ID(bindingID)),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionOutbound),
			func(s *entsql.Selector) {
				s.Where(sqljson.ValueContains(discordmessagelink.FieldPostedMessageIds, discordMessageID))
			},
		).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("find outbound discord link by posted message: %w", err)
	}
	return discordLinkModel(row, bindingID), nil
}

// ChatMessageInChat reports whether a saved message is in the chat: whether a Discord link's
// message is in the relay chat a binding points at now. A message deleted since is not.
func (d *Datastore) ChatMessageInChat(ctx context.Context, chatMessageID, chatID uuid.UUID) (bool, error) {
	in, err := d.dbClient.ChatMessage.Query().Where(chatmessage.ID(chatMessageID), chatmessage.HasChatWith(chat.ID(chatID))).Exist(ctx)
	if err != nil {
		return false, fmt.Errorf("chat message in chat: %w", err)
	}
	return in, nil
}

// LastInboundDiscordLink returns the binding's newest inbound link created after since, or
// nil: the loop guard's previous message (relaykit.LastInbound).
func (d *Datastore) LastInboundDiscordLink(ctx context.Context, bindingID uuid.UUID, since time.Time) (*models.DiscordMessageLink, error) {
	row, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.CreatedAtGT(since),
			discordmessagelink.HasBindingWith(discordbinding.ID(bindingID)),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
		).
		Order(ent.Desc(discordmessagelink.FieldCreatedAt)).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("last inbound discord link: %w", err)
	}
	return discordLinkModel(row, bindingID), nil
}

// maxDiscordSpeakerLinks bounds how many inbound links RecentDiscordSpeakers reads.
const maxDiscordSpeakerLinks = 500

// RecentDiscordSpeakers lists the authors of the binding's inbound messages since a time, the
// latest first, each once under the name they last used. One whose messages count as agent turns
// (agent_depth) is a bot.
func (d *Datastore) RecentDiscordSpeakers(ctx context.Context, bindingID uuid.UUID, since time.Time) ([]models.DiscordMentionable, error) {
	rows, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.CreatedAtGT(since),
			discordmessagelink.HasBindingWith(discordbinding.ID(bindingID)),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
			discordmessagelink.AuthorIDNEQ(""),
		).
		Order(ent.Desc(discordmessagelink.FieldCreatedAt)).
		Limit(maxDiscordSpeakerLinks).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("recent discord speakers: %w", err)
	}
	var out []models.DiscordMentionable
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r.AuthorID] {
			continue
		}
		seen[r.AuthorID] = true
		out = append(out, models.DiscordMentionable{UserID: r.AuthorID, Name: r.AuthorName, Bot: r.AgentDepth > 0})
	}
	return out, nil
}

// DiscordPeerBots lists the other personas' bots, of any account, that would answer the
// binding's bot if it tagged them in the binding's channel: active, answering tags and other
// bots there, and not excluding it by their allow and deny lists. Only what everyone in the
// channel sees of them (user id and username) is returned, by name.
func (d *Datastore) DiscordPeerBots(ctx context.Context, bindingID uuid.UUID) ([]models.DiscordMentionable, error) {
	own, err := d.dbClient.DiscordBinding.Query().Where(discordbinding.ID(bindingID)).WithBot().Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBindingNotFound
		}
		return nil, fmt.Errorf("discord peer bots: %w", err)
	}
	if own.Edges.Bot == nil {
		return nil, ErrDiscordBindingNotFound
	}
	self := own.Edges.Bot.BotUserID
	rows, err := d.dbClient.DiscordBinding.Query().
		Where(
			discordbinding.IDNEQ(bindingID),
			discordbinding.ChannelID(own.ChannelID),
			discordbinding.StatusEQ(discordbinding.StatusActive),
			discordbinding.InboundEnabled(true),
			discordbinding.AnswerAgents(true),
			discordbinding.HasBotWith(discordbot.StatusEQ(discordbot.StatusActive)),
		).
		WithBot().
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("discord peer bots: %w", err)
	}
	var out []models.DiscordMentionable
	for _, r := range rows {
		if r.Edges.Bot == nil || r.Edges.Bot.BotUsername == "" || slices.Contains(r.DenyUserIds, self) ||
			(len(r.AllowUserIds) > 0 && !slices.Contains(r.AllowUserIds, self)) {
			continue
		}
		out = append(out, models.DiscordMentionable{UserID: r.Edges.Bot.BotUserID, Name: r.Edges.Bot.BotUsername, Bot: true})
	}
	slices.SortFunc(out, func(a, b models.DiscordMentionable) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.UserID, b.UserID))
	})
	return out, nil
}

// StartOutboundDiscordLink claims the posting of a reply to a binding: only the caller told true
// posts it. The link's id is derived from the two (outboundLinkID), so of two callers at the same
// moment, in one process or two, the database lets one in. A claimed reply is returned with false,
// unless its post failed: then one caller may claim it again, and carries on after the parts the
// link says went out.
func (d *Datastore) StartOutboundDiscordLink(ctx context.Context, bindingID, chatMessageID uuid.UUID, channelID string, replyTo *uuid.UUID) (*models.DiscordMessageLink, bool, error) {
	existing, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.ChatMessageID(chatMessageID),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionOutbound),
			discordmessagelink.HasBindingWith(discordbinding.ID(bindingID)),
		).
		First(ctx)
	if err == nil {
		if existing.Status != discordmessagelink.StatusFailed {
			return discordLinkModel(existing, bindingID), false, nil
		}
		// The update matches the link only as it was read, so of two callers one changes it.
		n, err := d.dbClient.DiscordMessageLink.Update().
			Where(discordmessagelink.ID(existing.ID), discordmessagelink.StatusEQ(discordmessagelink.StatusFailed), discordmessagelink.Attempts(existing.Attempts)).
			SetStatus(discordmessagelink.StatusPending).
			ClearError().
			Save(ctx)
		if err != nil {
			return nil, false, fmt.Errorf("claim failed outbound discord link: %w", err)
		}
		existing.Status, existing.Error = discordmessagelink.StatusPending, nil
		return discordLinkModel(existing, bindingID), n == 1, nil
	}
	if !ent.IsNotFound(err) {
		return nil, false, fmt.Errorf("find outbound discord link: %w", err)
	}
	create := d.dbClient.DiscordMessageLink.Create().
		SetID(outboundLinkID(bindingID, chatMessageID)).
		SetBindingID(bindingID).
		SetDirection(discordmessagelink.DirectionOutbound).
		SetChatMessageID(chatMessageID).
		SetDiscordChannelID(channelID).
		SetStatus(discordmessagelink.StatusPending)
	if replyTo != nil {
		create.SetReplyToLinkID(*replyTo)
	}
	row, err := create.Save(ctx)
	if ent.IsConstraintError(err) {
		// Claimed since the lookup above (or the binding is gone, and there is no link).
		if claimed, gerr := d.dbClient.DiscordMessageLink.Get(ctx, outboundLinkID(bindingID, chatMessageID)); gerr == nil {
			return discordLinkModel(claimed, bindingID), false, nil
		}
	}
	if err != nil {
		return nil, false, fmt.Errorf("start outbound discord link: %w", err)
	}
	return discordLinkModel(row, bindingID), true, nil
}

// FinishOutboundDiscordLink records the outcome of posting a reply.
func (d *Datastore) FinishOutboundDiscordLink(ctx context.Context, linkID uuid.UUID, postedIDs []string, postErr error) error {
	upd := d.dbClient.DiscordMessageLink.UpdateOneID(linkID).
		AddAttempts(1).
		SetPostedMessageIds(nonNilStrings(postedIDs))
	switch {
	case postErr == nil:
		upd.SetStatus(discordmessagelink.StatusSent).ClearError()
	case errors.Is(postErr, models.ErrPostUnconfirmed):
		upd.SetError(postErr.Error()) // still pending: nobody may claim it again
	default:
		upd.SetStatus(discordmessagelink.StatusFailed).SetError(postErr.Error())
	}
	return upd.Exec(ctx)
}

// UnansweredDiscordLinks returns the inbound links created after since whose message got neither a
// reply (posted, or being posted) nor a notice that there is none, oldest first: what a server that
// ended left behind (relaykit.Recovery). With them come the other links of the same turn, whose
// status says that their author was told (unanswered).
func (d *Datastore) UnansweredDiscordLinks(ctx context.Context, since time.Time) ([]models.DiscordMessageLink, error) {
	rows, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.CreatedAtGT(since),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
		).
		WithBinding().
		Order(ent.Asc(discordmessagelink.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list recent inbound discord links: %w", err)
	}
	replies, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.CreatedAtGT(since),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionOutbound),
			discordmessagelink.ReplyToLinkIDNotNil(),
			discordmessagelink.StatusNEQ(discordmessagelink.StatusFailed),
		).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list recent discord replies: %w", err)
	}
	answered := map[uuid.UUID]bool{}
	for _, r := range replies {
		answered[*r.ReplyToLinkID] = true
	}
	var out []models.DiscordMessageLink
	for _, r := range unanswered(rows, func(r *ent.DiscordMessageLink) inboundState {
		return inboundState{turn: r.ChatMessageID, answered: answered[r.ID], told: r.Status != discordmessagelink.StatusReceived}
	}) {
		out = append(out, *discordLinkModel(r, r.Edges.Binding.ID))
	}
	return out, nil
}

// ClaimDiscordNotice takes an inbound link whose message will get no reply, for telling its author:
// only the caller told true does. The link is failed from then on.
func (d *Datastore) ClaimDiscordNotice(ctx context.Context, linkID uuid.UUID) (bool, error) {
	n, err := d.dbClient.DiscordMessageLink.Update().
		Where(discordmessagelink.ID(linkID), discordmessagelink.StatusEQ(discordmessagelink.StatusReceived)).
		SetStatus(discordmessagelink.StatusFailed).
		Save(ctx)
	return n == 1, err
}

// ReleaseDiscordNotice gives back a claim whose notice could not be posted.
func (d *Datastore) ReleaseDiscordNotice(ctx context.Context, linkID uuid.UUID) error {
	return d.dbClient.DiscordMessageLink.UpdateOneID(linkID).SetStatus(discordmessagelink.StatusReceived).Exec(ctx)
}

// SettleDiscordTurn marks the inbound links of a turn (its saved user message) as dealt with, though its
// reply was not posted: nothing is owed them any more (UnansweredDiscordLinks).
func (d *Datastore) SettleDiscordTurn(ctx context.Context, turn uuid.UUID) error {
	return d.dbClient.DiscordMessageLink.Update().
		Where(
			discordmessagelink.ChatMessageID(turn),
			discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound),
			discordmessagelink.StatusEQ(discordmessagelink.StatusReceived),
		).
		SetStatus(discordmessagelink.StatusSent).
		Exec(ctx)
}

// ListDiscordLinksForChat returns the most recent links of one of the user's chats,
// for showing "via Discord" and "Posted to #channel" in the UI.
func (d *Datastore) ListDiscordLinksForChat(ctx context.Context, userID, chatID uuid.UUID, limit int) ([]models.DiscordMessageLink, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := d.dbClient.DiscordMessageLink.Query().
		Where(discordmessagelink.HasBindingWith(
			discordbinding.ChatID(chatID),
			discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))),
		)).
		WithBinding().
		Order(ent.Desc(discordmessagelink.FieldCreatedAt)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord links for chat: %w", err)
	}
	out := make([]models.DiscordMessageLink, 0, len(rows))
	for _, r := range rows {
		out = append(out, *discordLinkModel(r, r.Edges.Binding.ID))
	}
	return out, nil
}

// SetDiscordPendingPost asks for the next reply in chatID to be posted to the
// user's binding (replacing an earlier request for the same pair).
func (d *Datastore) SetDiscordPendingPost(ctx context.Context, userID, bindingID, chatID uuid.UUID, source models.DiscordPendingPostSource) error {
	if _, err := d.GetDiscordBinding(ctx, userID, bindingID); err != nil {
		return err
	}
	live, err := d.dbClient.DiscordBinding.Query().
		Where(
			discordbinding.ID(bindingID),
			discordbinding.StatusEQ(discordbinding.StatusActive),
			discordbinding.HasBotWith(discordbot.StatusNEQ(discordbot.StatusDisabled)),
		).
		Exist(ctx)
	if err != nil {
		return fmt.Errorf("check discord binding: %w", err)
	}
	if !live {
		return ErrDiscordBindingPaused
	}
	if err := d.ClearDiscordPendingPost(ctx, userID, bindingID, chatID); err != nil {
		return err
	}
	return d.dbClient.DiscordPendingPost.Create().
		SetBindingID(bindingID).
		SetChatID(chatID).
		SetSource(discordpendingpost.Source(source)).
		Exec(ctx)
}

// ClearDiscordPendingPost withdraws a request to post the next reply.
func (d *Datastore) ClearDiscordPendingPost(ctx context.Context, userID, bindingID, chatID uuid.UUID) error {
	_, err := d.dbClient.DiscordPendingPost.Delete().
		Where(
			discordpendingpost.ChatID(chatID),
			discordpendingpost.HasBindingWith(
				discordbinding.ID(bindingID),
				discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))),
			),
		).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("clear discord pending post: %w", err)
	}
	return nil
}

// dropToolDiscordPendingPosts withdraws the posts post_to_discord marked for a binding that is moving to
// the thread newChatID. Whether such a post needs the owner's approval depends on the thread the
// channel belongs to, so what was allowed for the old thread does not carry over. A post from
// newChatID itself needs none and stays, as do the owner's own composer requests.
func dropToolDiscordPendingPosts(ctx context.Context, client *ent.Client, bindingID, newChatID uuid.UUID) error {
	_, err := client.DiscordPendingPost.Delete().
		Where(
			discordpendingpost.SourceEQ(discordpendingpost.SourceTool),
			discordpendingpost.ChatIDNEQ(newChatID),
			discordpendingpost.HasBindingWith(discordbinding.ID(bindingID)),
		).
		Exec(ctx)
	if err != nil {
		return fmt.Errorf("drop discord pending posts: %w", err)
	}
	return nil
}

// ConsumeDiscordPendingPosts removes and returns the bindings that asked for the
// next reply in chatID to be posted. Expired requests are dropped, not returned.
func (d *Datastore) ConsumeDiscordPendingPosts(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error) {
	owned := discordpendingpost.HasBindingWith(discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))))
	rows, err := d.dbClient.DiscordPendingPost.Query().
		Where(discordpendingpost.ChatID(chatID), owned).
		WithBinding().
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord pending posts: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	now := time.Now()
	seen := map[uuid.UUID]bool{}
	var ids []uuid.UUID
	for _, r := range rows {
		// Each request is claimed by deleting it: only the caller whose delete removed the row
		// posts, so when two replies finish together in a thread, one of them answers it.
		n, err := d.dbClient.DiscordPendingPost.Delete().Where(discordpendingpost.ID(r.ID)).Exec(ctx)
		if err != nil {
			return nil, fmt.Errorf("consume discord pending posts: %w", err)
		}
		if n == 0 || r.ExpiresAt.Before(now) || r.Edges.Binding == nil || seen[r.Edges.Binding.ID] {
			continue
		}
		seen[r.Edges.Binding.ID] = true
		ids = append(ids, r.Edges.Binding.ID)
	}
	return ids, nil
}

// ListDiscordPendingPosts returns which of the user's bindings are set to post the
// next reply in chatID (for showing the composer toggle's state).
func (d *Datastore) ListDiscordPendingPosts(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := d.dbClient.DiscordPendingPost.Query().
		Where(
			discordpendingpost.ChatID(chatID),
			discordpendingpost.ExpiresAtGT(time.Now()),
			discordpendingpost.HasBindingWith(discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID)))),
		).
		WithBinding().
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("list discord pending posts: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		if r.Edges.Binding != nil {
			ids = append(ids, r.Edges.Binding.ID)
		}
	}
	return ids, nil
}

// IsExternalRelayChat reports whether chatID is one of the user's relay threads: bound to a
// Discord channel by one of the user's bots, to a Buzz channel by one of their personas'
// Buzz identities, or to a Slack channel by one of their personas' Slack apps, sandboxed or not. People outside the account speak there, so memories written from it are stored with external provenance
// (models.MemoryProvenanceExternal). The sandbox decides what such a thread may read, not who is
// talking in it, so an owner who unsandboxed a relay thread still gets its memories marked.
func (d *Datastore) IsExternalRelayChat(ctx context.Context, userID, chatID uuid.UUID) (bool, error) {
	return externalRelayChat(ctx, d.dbClient, userID, chatID)
}

// externalRelayChat is IsExternalRelayChat on any client (a transaction's included).
func externalRelayChat(ctx context.Context, client *ent.Client, userID, chatID uuid.UUID) (bool, error) {
	if chatID == uuid.Nil {
		return false, nil
	}
	for _, bound := range []func(context.Context, *ent.Client, uuid.UUID, uuid.UUID) (bool, error){
		externalDiscordChat, externalBuzzChat, externalSlackChat,
	} {
		if ok, err := bound(ctx, client, userID, chatID); err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// externalDiscordChat reports whether chatID is bound to a Discord channel by one of the user's
// bots, on any client (a transaction's included).
func externalDiscordChat(ctx context.Context, client *ent.Client, userID, chatID uuid.UUID) (bool, error) {
	return client.DiscordBinding.Query().
		Where(
			discordbinding.ChatID(chatID),
			discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))),
		).
		Exist(ctx)
}

// externalDiscordDMChat reports whether chatID is the relay thread of one of the user's bots'
// DMs with its owner (a dm binding).
func externalDiscordDMChat(ctx context.Context, client *ent.Client, userID, chatID uuid.UUID) (bool, error) {
	return client.DiscordBinding.Query().
		Where(
			discordbinding.ChatID(chatID),
			discordbinding.KindEQ(discordbinding.KindDm),
			discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))),
		).
		Exist(ctx)
}

// ExternalSpeakerForMessage returns the display name recorded for one of the user's saved
// messages, when that message arrived through a relay (Discord, Buzz or Slack); "" otherwise.
func (d *Datastore) ExternalSpeakerForMessage(ctx context.Context, userID, chatMessageID uuid.UUID) (string, error) {
	return d.ExternalSpeakerForTurn(ctx, userID, uuid.Nil, chatMessageID)
}

// ExternalSpeakerForTurn is ExternalSpeakerForMessage for a turn that may still be starting: the
// relay attaches the inbound link to the saved message only after the turn has started, so a
// tool call early in the turn finds no link by message id. It then falls back to the chat's
// inbound link that has no message yet (one relay turn runs per thread at a time, so that is
// the running one). chatID uuid.Nil skips the fallback.
func (d *Datastore) ExternalSpeakerForTurn(ctx context.Context, userID, chatID, chatMessageID uuid.UUID) (string, error) {
	name, err := d.discordSpeakerForTurn(ctx, userID, chatID, chatMessageID)
	if err != nil || name != "" {
		return name, err
	}
	name, err = d.buzzSpeakerForTurn(ctx, userID, chatID, chatMessageID)
	if err != nil || name != "" {
		return name, err
	}
	return d.slackSpeakerForTurn(ctx, userID, chatID, chatMessageID)
}

// maxBatchSpeakers bounds the links read for a turn's speakers (a batched turn answers a
// relay's whole batch; relaykit.DefaultBatchMax is 8).
const maxBatchSpeakers = 16

// pendingSpeakerWindow is how long an inbound link without its saved message still counts as
// the turn being started (ExternalSpeakerForTurn's fallback): longer than a relay turn takes to
// start, shorter than anyone would mind an old, never-attached link being forgotten.
const pendingSpeakerWindow = 15 * time.Minute

// joinSpeakers lists a turn's speakers once each, in order: "alice", or "alice, bob" for a
// batched turn.
func joinSpeakers(names []string) string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return strings.Join(out, ", ")
}

// discordSpeakerForTurn is ExternalSpeakerForTurn for Discord relay threads.
func (d *Datastore) discordSpeakerForTurn(ctx context.Context, userID, chatID, chatMessageID uuid.UUID) (string, error) {
	owned := discordmessagelink.HasBindingWith(discordbinding.HasBotWith(discordbot.HasOwnerWith(user.ID(userID))))
	inbound := discordmessagelink.DirectionEQ(discordmessagelink.DirectionInbound)
	names := func(rows []*ent.DiscordMessageLink) string {
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.AuthorName)
		}
		return joinSpeakers(out)
	}
	if chatMessageID != uuid.Nil {
		rows, err := d.dbClient.DiscordMessageLink.Query().
			Where(discordmessagelink.ChatMessageID(chatMessageID), inbound, owned).
			Order(ent.Asc(discordmessagelink.FieldCreatedAt)).
			Limit(maxBatchSpeakers).
			All(ctx)
		if err != nil {
			return "", fmt.Errorf("find discord speaker: %w", err)
		}
		if len(rows) > 0 {
			return names(rows), nil
		}
	}
	if chatID == uuid.Nil {
		return "", nil
	}
	rows, err := d.dbClient.DiscordMessageLink.Query().
		Where(
			discordmessagelink.ChatMessageIDIsNil(),
			// Only links of a turn that may still be starting: one that never got its message
			// (a failed attach, a shutdown before the cleanup) must not be credited forever, nor
			// one whose author was told that no turn will answer it.
			discordmessagelink.StatusEQ(discordmessagelink.StatusReceived),
			discordmessagelink.CreatedAtGT(time.Now().Add(-pendingSpeakerWindow)),
			inbound,
			discordmessagelink.HasBindingWith(discordbinding.ChatID(chatID)),
			owned,
		).
		Order(ent.Desc(discordmessagelink.FieldCreatedAt)).
		Limit(maxBatchSpeakers).
		All(ctx)
	if err != nil {
		return "", fmt.Errorf("find discord speaker: %w", err)
	}
	slices.Reverse(rows)
	return names(rows), nil
}

// requireOwnedPersonality is ErrPersonalityNotFound unless the persona is the user's.
func (d *Datastore) requireOwnedPersonality(ctx context.Context, userID, id uuid.UUID) error {
	ok, err := d.dbClient.Personality.Query().Where(personality.ID(id), personality.HasUserWith(user.ID(userID))).Exist(ctx)
	if err != nil {
		return fmt.Errorf("check personality: %w", err)
	}
	if !ok {
		return ErrPersonalityNotFound
	}
	return nil
}

// requireOwnedChat is ErrChatNotFound unless the chat is the user's.
func (d *Datastore) requireOwnedChat(ctx context.Context, userID, id uuid.UUID) error {
	ok, err := d.dbClient.Chat.Query().Where(chat.ID(id), chat.HasOwnerWith(user.ID(userID))).Exist(ctx)
	if err != nil {
		return fmt.Errorf("check chat: %w", err)
	}
	if !ok {
		return ErrChatNotFound
	}
	return nil
}

func (d *Datastore) ownedDiscordBot(ctx context.Context, userID, id uuid.UUID) (*ent.DiscordBot, error) {
	row, err := d.dbClient.DiscordBot.Query().
		Where(discordbot.ID(id), discordbot.HasOwnerWith(user.ID(userID))).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrDiscordBotNotFound
		}
		return nil, fmt.Errorf("get discord bot: %w", err)
	}
	return row, nil
}

func (d *Datastore) discordCredentials(row *ent.DiscordBot, ownerID uuid.UUID) (*models.DiscordBotCredentials, error) {
	token, err := d.decryptTokenForRead(row.Token)
	if err != nil {
		return nil, fmt.Errorf("decrypt discord bot token: %w", err)
	}
	return &models.DiscordBotCredentials{
		ID:             row.ID,
		OwnerID:        ownerID,
		PersonalityID:  row.PersonalityID,
		BotUserID:      row.BotUserID,
		Token:          token,
		MessageContent: row.MessageContent,
		Status:         models.DiscordBotStatus(row.Status),
	}, nil
}

func discordBotModel(r *ent.DiscordBot) *models.DiscordBot {
	bot := &models.DiscordBot{
		ID:             r.ID,
		PersonalityID:  r.PersonalityID,
		ApplicationID:  r.ApplicationID,
		BotUserID:      r.BotUserID,
		BotUsername:    r.BotUsername,
		MessageContent: r.MessageContent,
		Status:         models.DiscordBotStatus(r.Status),
		LastError:      r.LastError,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}
	// An expired code is no longer pending.
	if r.DmLinkExpiresAt != nil && r.DmLinkExpiresAt.After(time.Now()) {
		bot.DMLinkExpiresAt = r.DmLinkExpiresAt
	}
	return bot
}

func bindingModels(rows []*ent.DiscordBinding) []models.DiscordBinding {
	out := make([]models.DiscordBinding, 0, len(rows))
	for _, r := range rows {
		var botID uuid.UUID
		if r.Edges.Bot != nil {
			botID = r.Edges.Bot.ID
		}
		out = append(out, *discordBindingModel(r, botID))
	}
	return out
}

func discordBindingModel(r *ent.DiscordBinding, botID uuid.UUID) *models.DiscordBinding {
	return &models.DiscordBinding{
		ID:                r.ID,
		BotID:             botID,
		ChatID:            r.ChatID,
		Kind:              models.DiscordBindingKind(r.Kind),
		GuildID:           r.GuildID,
		ChannelID:         r.ChannelID,
		GuildName:         r.GuildName,
		ChannelName:       r.ChannelName,
		InboundEnabled:    r.InboundEnabled,
		AllowUserIDs:      nonNilStrings(r.AllowUserIds),
		DenyUserIDs:       nonNilStrings(r.DenyUserIds),
		AnswerAgents:      r.AnswerAgents,
		AnswerName:        r.AnswerName,
		Listen:            r.Listen,
		ListenDailyChecks: r.ListenDailyChecks,
		AllowUnrestricted: r.AllowUnrestricted,
		PostWithoutAsking: r.PostWithoutAsking,
		Status:            models.DiscordBindingStatus(r.Status),
		LastError:         r.LastError,
		LastActivityAt:    r.LastActivityAt,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
}

func discordLinkModel(r *ent.DiscordMessageLink, bindingID uuid.UUID) *models.DiscordMessageLink {
	return &models.DiscordMessageLink{
		ID:               r.ID,
		BindingID:        bindingID,
		Direction:        string(r.Direction),
		ChatMessageID:    r.ChatMessageID,
		DiscordMessageID: r.DiscordMessageID,
		DiscordChannelID: r.DiscordChannelID,
		PostedMessageIDs: nonNilStrings(r.PostedMessageIds),
		AuthorID:         r.AuthorID,
		AuthorName:       r.AuthorName,
		ReplyToLinkID:    r.ReplyToLinkID,
		Status:           models.DiscordLinkStatus(r.Status),
		Error:            r.Error,
		Attempts:         r.Attempts,
		AgentDepth:       r.AgentDepth,
		CreatedAt:        r.CreatedAt,
	}
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

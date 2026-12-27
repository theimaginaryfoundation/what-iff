package models

import (
	"time"

	"github.com/google/uuid"
)

// Discord relay models. See docs/adr/0x025-discord-relay.md.

// DiscordBotStatus is the health of a connected bot.
type DiscordBotStatus string

const (
	DiscordBotActive       DiscordBotStatus = "active"
	DiscordBotInvalidToken DiscordBotStatus = "invalid_token"
	// DiscordBotIntentDisabled is a bot whose Gateway connection asks for the Message
	// Content intent after the owner switched it off in the Developer Portal.
	DiscordBotIntentDisabled DiscordBotStatus = "intent_disabled"
	DiscordBotDisabled       DiscordBotStatus = "disabled"
)

// DiscordBot is a user's own Discord bot, attached to one of their personas. The
// token is never part of it; see DiscordBotCredentials.
type DiscordBot struct {
	ID             uuid.UUID        `json:"id"`
	PersonalityID  uuid.UUID        `json:"personality_id"`
	ApplicationID  string           `json:"application_id"`
	BotUserID      string           `json:"bot_user_id"`
	BotUsername    string           `json:"bot_username"`
	MessageContent bool             `json:"message_content"`
	Status         DiscordBotStatus `json:"status"`
	LastError      *string          `json:"last_error,omitempty"`
	// DMLinkExpiresAt is when the owner's pending DM link code stops working; nil when no
	// link is pending. The code itself is shown once, when the link is started.
	DMLinkExpiresAt *time.Time `json:"dm_link_expires_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// DiscordBotCreate is what is stored when a bot is added (after its token was
// validated against Discord).
type DiscordBotCreate struct {
	PersonalityID  uuid.UUID
	ApplicationID  string
	BotUserID      string
	BotUsername    string
	Token          string
	MessageContent bool
}

// DiscordBotPatch changes a bot; nil fields are left alone.
type DiscordBotPatch struct {
	Token          *string
	BotUsername    *string
	MessageContent *bool
	Status         *DiscordBotStatus
	// LastError: a pointer to "" clears it.
	LastError *string
}

// DiscordBotCredentials is what the relay needs to act as a bot. It carries the
// decrypted token, so it never leaves the server.
type DiscordBotCredentials struct {
	ID             uuid.UUID
	OwnerID        uuid.UUID
	PersonalityID  uuid.UUID
	BotUserID      string
	Token          string `json:"-"`
	MessageContent bool
	Status         DiscordBotStatus
}

// DiscordBindingStatus is the health of a binding.
type DiscordBindingStatus string

const (
	DiscordBindingActive DiscordBindingStatus = "active"
	DiscordBindingBroken DiscordBindingStatus = "broken"
)

// DiscordBindingKind is what a binding connects: a server channel, or the bot's
// direct messages with its owner.
type DiscordBindingKind string

const (
	DiscordBindingChannel DiscordBindingKind = "channel"
	DiscordBindingDM      DiscordBindingKind = "dm"
)

// RelayPlatformDiscordDM is the relay platform of the owner's own Discord DM thread
// (datastore.RelayPlatformForChat), which picks the DM wording of the memory extraction note.
const RelayPlatformDiscordDM = "Discord DM"

// DiscordBinding ties one channel, seen by one bot, to a relay thread.
type DiscordBinding struct {
	ID             uuid.UUID          `json:"id"`
	BotID          uuid.UUID          `json:"bot_id"`
	ChatID         uuid.UUID          `json:"chat_id"`
	Kind           DiscordBindingKind `json:"kind"`
	GuildID        string             `json:"guild_id"`
	ChannelID      string             `json:"channel_id"`
	GuildName      string             `json:"guild_name"`
	ChannelName    string             `json:"channel_name"`
	InboundEnabled bool               `json:"inbound_enabled"`
	AllowUserIDs   []string           `json:"allow_user_ids"`
	DenyUserIDs    []string           `json:"deny_user_ids"`
	// AnswerAgents lets other bots (other personas' among them) start turns, within the
	// relay's loop guard (docs/adr/0x031).
	AnswerAgents bool `json:"answer_agents"`
	// AnswerName lets a message that names the bot (its username, server nickname or
	// persona's name) start a turn, like a tag. Needs the bot's Message Content intent.
	AnswerName bool `json:"answer_name"`
	// Listen lets the bot join a conversation in the channel without being addressed, when the
	// account's simple background model decides it has something to add after a lull. Needs
	// Message Content. ListenDailyChecks caps those decisions a day.
	Listen            bool `json:"listen"`
	ListenDailyChecks int  `json:"listen_daily_checks"`
	// AllowUnrestricted is the owner's stored acknowledgement for a thread that needs one: it is not
	// sandboxed, or in a shared sandbox. Without it the relay does not answer there.
	AllowUnrestricted bool `json:"allow_unrestricted"`
	// PostWithoutAsking lets the persona post here from its other threads without asking the
	// owner first, although the bound thread is sandboxed.
	PostWithoutAsking bool `json:"post_without_asking"`
	// ChatSandboxed is whether the bound thread is sandboxed on its own right now (false in a shared sandbox).
	// Computed by the API on read, never stored; nil when the thread could not be loaded.
	ChatSandboxed  *bool                `json:"chat_sandboxed,omitempty"`
	Status         DiscordBindingStatus `json:"status"`
	LastError      *string              `json:"last_error,omitempty"`
	LastActivityAt *time.Time           `json:"last_activity_at,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

// DefaultDiscordListenDailyChecks and MaxDiscordListenDailyChecks bound a binding's daily
// listening decisions (DiscordBinding.ListenDailyChecks).
const (
	DefaultDiscordListenDailyChecks = 100
	MaxDiscordListenDailyChecks     = 500
)

// DiscordBindingCreate is a new binding.
type DiscordBindingCreate struct {
	ChatID uuid.UUID
	// Kind defaults to a channel binding, which needs a GuildID; a DM binding has none.
	Kind           DiscordBindingKind
	GuildID        string
	ChannelID      string
	GuildName      string
	ChannelName    string
	InboundEnabled bool
	AllowUserIDs   []string
	DenyUserIDs    []string
	AnswerAgents   bool
	AnswerName     bool
	Listen         bool
	// ListenDailyChecks of zero takes the default (DefaultDiscordListenDailyChecks).
	ListenDailyChecks int
	// AllowUnrestricted records the acknowledgement for a thread that is not sandboxed.
	AllowUnrestricted bool
	PostWithoutAsking bool
}

// DiscordBindingPatch changes a binding; nil fields are left alone.
type DiscordBindingPatch struct {
	ChatID            *uuid.UUID
	ChannelName       *string
	GuildName         *string
	InboundEnabled    *bool
	AllowUserIDs      *[]string
	DenyUserIDs       *[]string
	AnswerAgents      *bool
	AnswerName        *bool
	Listen            *bool
	ListenDailyChecks *int
	AllowUnrestricted *bool
	PostWithoutAsking *bool
	Status            *DiscordBindingStatus
	// LastError: a pointer to "" clears it.
	LastError *string
}

// DiscordBindingTarget is a binding resolved for the relay: the binding and the
// bot and owner it acts as.
type DiscordBindingTarget struct {
	Binding DiscordBinding
	Bot     DiscordBotCredentials
}

// Live reports whether the relay may act through t now: the owner has not paused the bot and the
// binding is not broken. Checked before every post, so a pause also stops replies already queued
// or armed. A bot without the Message Content intent can still post, and one whose token was
// refused is found out by the post itself.
func (t DiscordBindingTarget) Live() bool {
	return t.Bot.Status != DiscordBotDisabled && t.Binding.Status == DiscordBindingActive
}

// DiscordLinkStatus is where a crossing message is.
type DiscordLinkStatus string

const (
	DiscordLinkReceived DiscordLinkStatus = "received"
	DiscordLinkPending  DiscordLinkStatus = "pending"
	DiscordLinkSent     DiscordLinkStatus = "sent"
	DiscordLinkFailed   DiscordLinkStatus = "failed"
)

// DiscordMessageLink is one message that crossed between a relay thread and its
// channel.
type DiscordMessageLink struct {
	ID               uuid.UUID         `json:"id"`
	BindingID        uuid.UUID         `json:"binding_id"`
	Direction        string            `json:"direction"`
	ChatMessageID    *uuid.UUID        `json:"chat_message_id,omitempty"`
	DiscordMessageID *string           `json:"discord_message_id,omitempty"`
	DiscordChannelID string            `json:"discord_channel_id"`
	PostedMessageIDs []string          `json:"posted_message_ids"`
	AuthorID         string            `json:"author_id,omitempty"`
	AuthorName       string            `json:"author_name,omitempty"`
	ReplyToLinkID    *uuid.UUID        `json:"reply_to_link_id,omitempty"`
	Status           DiscordLinkStatus `json:"status"`
	Error            *string           `json:"error,omitempty"`
	Attempts         int               `json:"attempts"`
	// AgentDepth (inbound): consecutive agent-started turns on the binding, this one
	// included; 0 when a person wrote it.
	AgentDepth int       `json:"agent_depth"`
	CreatedAt  time.Time `json:"created_at"`
}

// DiscordInbound is a Discord message about to become a user message.
type DiscordInbound struct {
	BindingID        uuid.UUID
	DiscordMessageID string
	DiscordChannelID string
	AuthorID         string
	AuthorName       string
	AgentDepth       int
}

// DiscordPendingPostSource is what asked for the next reply to be posted.
type DiscordPendingPostSource string

const (
	DiscordPostFromComposer DiscordPendingPostSource = "composer"
	DiscordPostFromTool     DiscordPendingPostSource = "tool"
)

// DiscordMentionable is someone a persona may tag in a bound channel: a person or bot it
// answered there, or another persona's bot.
type DiscordMentionable struct {
	UserID string
	// Name is their display name when they last spoke, or the bot's username.
	Name string
	Bot  bool
}

// DiscordMaxMentions is how many people and bots one reply may notify in Discord, besides the
// author it replies to.
const DiscordMaxMentions = 3

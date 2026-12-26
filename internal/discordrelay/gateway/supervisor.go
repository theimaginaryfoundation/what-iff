// Package gateway holds the Discord Gateway connections for every active bot.
//
// Exactly one process may hold a bot's connection, or every API task would
// answer every mention. The supervisor (relaykit.Supervisor) therefore runs only
// while it holds a leader lock (the same Postgres advisory lock mechanism the
// agent-job scheduler uses, on its own key). The leader opens one connection per
// active bot and reconciles the set periodically; the other tasks wait to take over.
//
// Nothing here depends on running inside the API server: Run takes a lock, a
// bot source and a sink. In-process, the sink calls the relay directly; split
// into its own service, the same Run would POST to an internal route.
package gateway

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/discordrelay"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// Bot is what the supervisor needs to connect one bot.
type Bot struct {
	ID        uuid.UUID
	OwnerID   uuid.UUID // the account the bot belongs to, for reading its bindings
	Token     string
	BotUserID string
	// MessageContent is true when the bot's application has the privileged
	// Message Content intent switched on, so it may be requested.
	MessageContent bool
}

// fingerprint changes when a reconnect is needed (a new token or intent set).
func (b Bot) fingerprint() string {
	if b.MessageContent {
		return b.Token + "|content"
	}
	return b.Token
}

// BotSource lists the bots that should be connected right now.
type BotSource interface {
	ActiveBots(ctx context.Context) ([]Bot, error)
}

// StatusStore records a bot Discord refused to connect, so the owner sees why and the
// bot leaves the active list instead of being redialled every reconcile.
type StatusStore interface {
	SetDiscordBotStatus(ctx context.Context, id uuid.UUID, status models.DiscordBotStatus, lastError string) error
}

// Sink receives what a bot sees: messages, renames of channels, and each server's channels
// when a connection opens. It is called on the connection's event goroutine, so it must
// return quickly (hand work off) and be safe for concurrent use across bots.
type Sink interface {
	HandleInbound(ctx context.Context, bot Bot, msg discordrelay.InboundMessage)
	// HandleEdit and HandleDelete are told of edited and deleted messages (MESSAGE_UPDATE,
	// MESSAGE_DELETE and MESSAGE_DELETE_BULK). They look links up before returning, which holds
	// up no other event: discordgo runs each handler on a goroutine of its own (SyncEvents is
	// left off).
	HandleEdit(ctx context.Context, bot Bot, msg discordrelay.InboundMessage)
	HandleDelete(ctx context.Context, bot Bot, deleted discordrelay.DeletedMessages)
	ChannelRenamed(ctx context.Context, bot Bot, channelID, name string)
	// ChannelsSeen is a server's text channels as they are now (ID to name), from GUILD_CREATE.
	ChannelsSeen(ctx context.Context, bot Bot, channels map[string]string)
}

// Handlers are a connection's event callbacks.
type Handlers struct {
	Message func(discordrelay.InboundMessage)
	// Edited is told of an edited message; Deleted of deleted ones.
	Edited  func(discordrelay.InboundMessage)
	Deleted func(discordrelay.DeletedMessages)
	// ChannelRenamed is told a channel's new name (CHANNEL_UPDATE).
	ChannelRenamed func(channelID, name string)
	// ChannelsSeen is told a server's channels, ID to name, when the connection opens
	// (GUILD_CREATE), so renames made while it was closed are picked up.
	ChannelsSeen func(channels map[string]string)
}

// Lock, Locker and Conn are relaykit's.
type (
	Lock   = relaykit.Lock
	Locker = relaykit.Locker
	Conn   = relaykit.Conn
)

// Dialer opens a connection for bot and delivers its events to on.
type Dialer func(ctx context.Context, bot Bot, on Handlers) (Conn, error)

// Supervisor keeps the connection set in line with BotSource while it leads. It is the
// Discord face of relaykit.Supervisor: one connection per active bot, reopened when the
// bot's token or intents change.
type Supervisor struct {
	Locker Locker
	Source BotSource
	Sink   Sink
	Dial   Dialer
	Logger *zap.Logger
	// Status, when set, records a connection Discord refused for good (a rejected token,
	// a refused intent). Without it such a bot is redialled every reconcile.
	Status StatusStore

	// ReconcileEvery is how often the leader re-reads the bot list and checks its
	// lock. RetryEvery is how often a follower tries to take the lock. Both get
	// jitter so tasks do not move in lockstep.
	ReconcileEvery time.Duration
	RetryEvery     time.Duration

	// OnLead is relaykit.Supervisor's.
	OnLead func(ctx context.Context, until <-chan struct{})

	once sync.Once
	sup  *relaykit.Supervisor[Bot]
}

// Defaults for the intervals when zero.
const (
	DefaultReconcileEvery = relaykit.DefaultReconcileEvery
	DefaultRetryEvery     = relaykit.DefaultRetryEvery
)

func (s *Supervisor) inner() *relaykit.Supervisor[Bot] {
	s.once.Do(func() {
		s.sup = &relaykit.Supervisor[Bot]{
			Name:   "discord gateway",
			Locker: s.Locker,
			List:   s.Source.ActiveBots,
			Key:    func(b Bot) uuid.UUID { return b.ID },
			Fingerprint: func(b Bot) string {
				return b.fingerprint()
			},
			Dial: func(ctx context.Context, bot Bot) (relaykit.Conn, error) {
				conn, err := s.Dial(ctx, bot, Handlers{
					Message: func(msg discordrelay.InboundMessage) { s.Sink.HandleInbound(ctx, bot, msg) },
					Edited:  func(msg discordrelay.InboundMessage) { s.Sink.HandleEdit(ctx, bot, msg) },
					Deleted: func(d discordrelay.DeletedMessages) { s.Sink.HandleDelete(ctx, bot, d) },
					ChannelRenamed: func(channelID, name string) {
						s.Sink.ChannelRenamed(ctx, bot, channelID, name)
					},
					ChannelsSeen: func(channels map[string]string) {
						s.Sink.ChannelsSeen(ctx, bot, channels)
					},
				})
				if err != nil {
					s.recordRefusal(ctx, bot, err)
				}
				return conn, err
			},
			Logger:         s.Logger,
			ReconcileEvery: s.ReconcileEvery,
			RetryEvery:     s.RetryEvery,
			OnLead:         s.OnLead,
		}
	})
	return s.sup
}

// recordRefusalTimeout bounds recording a refused bot's status.
const recordRefusalTimeout = 5 * time.Second

// recordRefusal marks a bot Discord will keep refusing. Other dial errors (network, a
// Discord outage) leave it active for the next reconcile to retry.
func (s *Supervisor) recordRefusal(ctx context.Context, bot Bot, err error) {
	if s.Status == nil {
		return
	}
	var status models.DiscordBotStatus
	var reason string
	switch {
	case errors.Is(err, discordrelay.ErrInvalidToken):
		status, reason = models.DiscordBotInvalidToken, discordrelay.InvalidTokenReason
	case errors.Is(err, discordrelay.ErrDisallowedIntents):
		status, reason = models.DiscordBotIntentDisabled, discordrelay.DisallowedIntentsReason
	default:
		return
	}
	// Recorded even when the reconcile is being cancelled (a lost lock, shutdown): otherwise the
	// next leader dials the bot again. The timeout keeps a stuck store from holding the reconcile.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordRefusalTimeout)
	defer cancel()
	if serr := s.Status.SetDiscordBotStatus(recordCtx, bot.ID, status, reason); serr != nil {
		s.Logger.Warn("discord gateway: record refused connection", zap.String("id", bot.ID.String()), zap.Error(serr))
	}
}

// Run blocks until ctx is cancelled or Stop is called, leading whenever it can. On
// return every connection is closed and the lock released.
func (s *Supervisor) Run(ctx context.Context) { s.inner().Run(ctx) }

// Stop ends Run without ending its context, so that events already delivered are
// still dealt with (relaykit.Supervisor.Stop).
func (s *Supervisor) Stop(ctx context.Context) { s.inner().Stop(ctx) }

// Reconcile opens connections for new bots, reopens ones whose token or intents
// changed, and closes ones that are no longer active. A failure to list bots
// leaves the current connections alone.
func (s *Supervisor) Reconcile(ctx context.Context) { s.inner().Reconcile(ctx) }

// Kick asks the leader to reconcile now rather than at its next interval (relaykit.Supervisor.Kick).
func (s *Supervisor) Kick() { s.inner().Kick() }

// Connected returns the ids of the bots with an open connection.
func (s *Supervisor) Connected() []uuid.UUID { return s.inner().Connected() }

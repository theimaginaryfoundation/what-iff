package discordrelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
)

// Store is the storage the relay needs (the datastore satisfies it).
type Store interface {
	FindDiscordBindingTarget(ctx context.Context, botID uuid.UUID, channelID string) (*models.DiscordBindingTarget, error)
	GetDiscordBindingTarget(ctx context.Context, bindingID uuid.UUID) (*models.DiscordBindingTarget, error)
	RecordInboundDiscordMessage(ctx context.Context, in models.DiscordInbound) (*models.DiscordMessageLink, bool, error)
	AttachDiscordLinkMessage(ctx context.Context, linkID, chatMessageID uuid.UUID) error
	DeleteDiscordLink(ctx context.Context, linkID uuid.UUID) error
	FindInboundDiscordLink(ctx context.Context, chatMessageID uuid.UUID) (*models.DiscordMessageLink, error)
	// RecentDiscordSpeakers and DiscordPeerBots are who a reply may tag (mentions.go): the authors
	// the binding answered since a time, and the other personas' bots that would answer a tag there.
	RecentDiscordSpeakers(ctx context.Context, bindingID uuid.UUID, since time.Time) ([]models.DiscordMentionable, error)
	DiscordPeerBots(ctx context.Context, bindingID uuid.UUID) ([]models.DiscordMentionable, error)
	// UnansweredDiscordLinks, ClaimDiscordNotice, ReleaseDiscordNotice, SettleDiscordTurn and LatestTurnJob are
	// for the messages a restart left without an answer (restart.go).
	UnansweredDiscordLinks(ctx context.Context, since time.Time) ([]models.DiscordMessageLink, error)
	ClaimDiscordNotice(ctx context.Context, linkID uuid.UUID) (bool, error)
	ReleaseDiscordNotice(ctx context.Context, linkID uuid.UUID) error
	SettleDiscordTurn(ctx context.Context, turn uuid.UUID) error
	LatestTurnJob(ctx context.Context, userMessageID uuid.UUID) (*models.Job, error)
	StartOutboundDiscordLink(ctx context.Context, bindingID, chatMessageID uuid.UUID, channelID string, replyTo *uuid.UUID) (*models.DiscordMessageLink, bool, error)
	FinishOutboundDiscordLink(ctx context.Context, linkID uuid.UUID, postedIDs []string, postErr error) error
	ConsumeDiscordPendingPosts(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error)
	SetDiscordBindingStatus(ctx context.Context, id uuid.UUID, status models.DiscordBindingStatus, lastError string) error
	// WithdrawDiscordBindingAcknowledgement clears the "not sandboxed" acknowledgement on a binding.
	WithdrawDiscordBindingAcknowledgement(ctx context.Context, id uuid.UUID) error
	SetDiscordBotStatus(ctx context.Context, id uuid.UUID, status models.DiscordBotStatus, lastError string) error
	TouchDiscordBinding(ctx context.Context, id uuid.UUID) error
	// LastInboundDiscordLink is the binding's newest inbound message since a time, for the
	// loop guard; RenameDiscordChannel records a channel's current name on the bot's bindings.
	LastInboundDiscordLink(ctx context.Context, bindingID uuid.UUID, since time.Time) (*models.DiscordMessageLink, error)
	RenameDiscordChannel(ctx context.Context, botID uuid.UUID, channelID, name string) error
	// FindInboundDiscordLinkByMessage and FindOutboundDiscordLinkByPosted find what an edited or
	// deleted Discord message was to the relay: a message it took, or part of a reply it posted.
	// ChatMessageInChat tells whether that message is in the binding's relay chat now.
	FindInboundDiscordLinkByMessage(ctx context.Context, bindingID uuid.UUID, discordMessageID string) (*models.DiscordMessageLink, error)
	FindOutboundDiscordLinkByPosted(ctx context.Context, bindingID uuid.UUID, discordMessageID string) (*models.DiscordMessageLink, error)
	ChatMessageInChat(ctx context.Context, chatMessageID, chatID uuid.UUID) (bool, error)
	// ListDiscordBindings lists the owner's bindings, to refresh their channel names from a
	// server's full channel list (ChannelsSeen).
	ListDiscordBindings(ctx context.Context, userID uuid.UUID) ([]models.DiscordBinding, error)
	GetChatMessage(ctx context.Context, userID, id uuid.UUID) (*models.ChatMessage, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
	// GetChat reads the bound thread, for the sandbox check on every tag.
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
	// CheckRelayPersona is datastore.ErrPersonalityNotFound when the persona was deleted.
	CheckRelayPersona(ctx context.Context, ownerID, personalityID uuid.UUID) error
	// DiscordBotNames are the stored names a bot answers to for the name trigger: its persona's
	// name and its Discord username as last synced.
	DiscordBotNames(ctx context.Context, botID uuid.UUID) ([]string, error)
	// DiscordListeningChannels are the channels where a bot listens; UseDiscordListenCheck takes
	// one of a binding's listening checks for a UTC day (false: the day's are used up).
	DiscordListeningChannels(ctx context.Context, botID uuid.UUID) ([]string, error)
	UseDiscordListenCheck(ctx context.Context, bindingID uuid.UUID, day string) (bool, error)
	// RedeemDiscordDMLink uses up the owner's pending DM link code; CreateChat, LinkDiscordDM
	// and DeleteChat make the DM binding and its relay thread (direct_messages.go).
	RedeemDiscordDMLink(ctx context.Context, botID uuid.UUID, code string) (*models.DiscordBotCredentials, error)
	CreateChat(ctx context.Context, userID uuid.UUID, chat models.Chat) (*models.Chat, error)
	LinkDiscordDM(ctx context.Context, userID, botID, chatID uuid.UUID, in models.DiscordInbound) (*models.DiscordBinding, error)
	DeleteChat(ctx context.Context, userID, id uuid.UUID) error
}

// Notices posted to Discord when a tag cannot be answered. They are neutral on
// purpose: nothing about the owner's account (credits, plan) is revealed.
const (
	NoticeFailed = "Sorry, I couldn't reply to that just now."
	NoticeBusy   = "I'm getting a lot of messages at once, so I skipped some. Tag me again if I missed yours."
	// NoticeRestarted is for a tag a restart of the server left without an answer.
	NoticeRestarted = "I was restarted before I could answer. Please ask me again."
)

// ThreadDeletedError is recorded on a binding (status broken) when its relay thread no longer
// exists, so the app shows why tags go unanswered. Repointing the binding clears it.
const ThreadDeletedError = "The relay thread was deleted. Connect this channel to another thread."

// TurnSource is how the relay's turns are metered (metering.TurnSource): a turn a stranger
// starts from Discord is not the owner's own chat traffic.
const TurnSource = "discord"

// UnrestrictedWarning is recorded on a binding (its last_error, shown in the app,
// never posted to Discord) when tags are being dropped because the bound thread
// is no longer sandboxed and the binding carries no acknowledgement.
const UnrestrictedWarning = "Paused: this thread is no longer sandboxed, so Discord tags are not answered. " +
	"Sandbox the thread again, or acknowledge that anyone allowed to tag the bot may use everything the thread can read."

// busyNoticeEvery bounds how often one binding posts NoticeBusy, so a flood of
// tags cannot make the bot flood the channel back.
const busyNoticeEvery = time.Minute

// botNamesTTL is how long the name trigger trusts a bot's cached stored names before reading
// them again, so a renamed persona is answered to under its new name within a few minutes.
// botNamesRetry is how soon a failed read is tried again.
const (
	botNamesTTL   = 5 * time.Minute
	botNamesRetry = time.Minute
)

// RelayThreadOpenWithoutAcknowledgement reports whether a thread may be driven from
// Discord without the owner's acknowledgement: only a sandboxed one
// (relaykit.RelayThreadOpenWithoutAcknowledgement).
func RelayThreadOpenWithoutAcknowledgement(chat *models.Chat) bool {
	return relaykit.RelayThreadOpenWithoutAcknowledgement(chat)
}

// Service is the relay: it turns tags into turns in the relay thread and posts
// replies back out.
type Service struct {
	Store   Store
	Discord Discord
	Turns   plugins.TurnStarter
	Logger  *zap.Logger
	// Files reads the files saved with a reply, to upload them to Discord. Nil
	// posts text only.
	Files FileReader
	// Ingest saves the files posted with a tag to the relay thread, and Fetch
	// downloads them from Discord. Either nil leaves files out, with a note to the
	// persona.
	Ingest plugins.AttachmentIngester
	Fetch  Fetcher
	// Background makes the listening decisions on the owner's simple background model. Nil turns
	// listening off.
	Background plugins.BackgroundCaller
	// Connected reports whether this instance holds a bot's gateway connection. Listening checks
	// it before spending a check and before joining, so a paused bot, or one another instance
	// now leads, stays quiet. Nil treats every bot as connected.
	Connected func(botID uuid.UUID) bool
	// Listening paces listening (zero fields take the defaults).
	Listening ListenTiming

	// TypingEvery refreshes the typing indicator (Discord shows it for ~10 s).
	TypingEvery time.Duration
	// PollEvery is how often a waiting turn checks its job for failure.
	PollEvery time.Duration
	// TurnTimeout bounds how long one inbound turn holds its thread's queue.
	TurnTimeout time.Duration
	// Policy paces turns: how many tags may wait as the next batch, and the agent-to-agent
	// loop guard (relaykit.Policy; zero fields take the defaults).
	Policy relaykit.Policy
	// Stopping is how the relay ends its work when the server stops (Drain), and Recovery how it
	// looks for what an earlier server left (Recover).
	Stopping relaykit.Stopping
	Recovery relaykit.RecoveryTiming
	// PostRetries is how many times a failed post is retried (transient errors only).
	PostRetries int
	// RetryBackoff is the wait before the first retry; it doubles each time.
	RetryBackoff time.Duration

	once sync.Once
	// turns runs one inbound turn at a time per relay thread, batching the tags that wait.
	turns relaykit.TurnQueue[inboundWork]
	// guard bounds exchanges with other bots.
	guard *relaykit.LoopGuard
	// replies matches finished replies with the inbound turns waiting for them.
	replies relaykit.Replies
	// busy throttles NoticeBusy per binding.
	busy relaykit.Throttle
	// botNames caches each bot's stored names for the name trigger (storedNames), so reading
	// them costs at most one database read per bot every botNamesTTL.
	botNames *botCache[[]string]
	// listenChannels caches each bot's listening channels (hear); listening holds each place's
	// conversation and spoke when the bot last posted there (listen.go), under listenMu.
	listenChannels *botCache[[]string]
	listenMu       sync.Mutex
	listening      map[string]*listenPlace
	spoke          map[string]time.Time
	// edits holds edits and deletes not yet delivered (edits.go).
	edits editState
	// told is who got NoticeRestarted while this server stops.
	told relaykit.Told
}

type inboundWork struct {
	target models.DiscordBindingTarget
	msg    InboundMessage
	// reason is why the message is answered; a name trigger is re-checked against the
	// binding's answer_name when its turn comes.
	reason TriggerReason
}

func (s *Service) defaults() {
	s.once.Do(s.setDefaults)
}

// setDefaults fills unset tuning fields; it runs once (defaults is called from
// concurrent goroutines).
func (s *Service) setDefaults() {
	if s.TypingEvery <= 0 {
		s.TypingEvery = 8 * time.Second
	}
	if s.PollEvery <= 0 {
		s.PollEvery = 3 * time.Second
	}
	if s.TurnTimeout <= 0 {
		s.TurnTimeout = 10 * time.Minute
	}
	if s.PostRetries < 0 {
		s.PostRetries = 0
	} else if s.PostRetries == 0 {
		s.PostRetries = 2
	}
	if s.RetryBackoff <= 0 {
		s.RetryBackoff = 2 * time.Second
	}
	s.botNames = &botCache[[]string]{ttl: botNamesTTL, retry: botNamesRetry, read: s.Store.DiscordBotNames, what: "the bot's names for the name trigger"}
	s.listenChannels = &botCache[[]string]{ttl: listenChannelsTTL, retry: listenChannelsTTL, read: s.Store.DiscordListeningChannels, what: "the bot's listening channels"}
	s.setListenDefaults()
	s.turns.Max = s.Policy.BatchMax
	if s.Policy.Gather != 0 {
		s.turns.Gather = s.Policy.Gather
	}
	s.turns.Place = func(w inboundWork) string { return placeKey(w.target.Binding.ID, w.msg.ChannelID) }
	// Overheard messages ride along with what they belong to and never take a real tag's place.
	s.turns.Counts = func(w inboundWork) bool { return addressed(w.reason) }
	s.turns.Run = s.runInbound
	s.turns.Logger = s.Logger
	s.turns.Left = s.expectNotice
	s.guard = s.Policy.Guard()
	s.replies.TTL = s.TurnTimeout
	s.busy.Every = busyNoticeEvery
}

// HandleInbound is called for every message a connected bot sees. It returns at
// once; an accepted tag starts a turn, or, while one runs in the relay thread, waits
// with the other tags of its place to be answered together (relaykit.TurnQueue).
func (s *Service) HandleInbound(ctx context.Context, botID uuid.UUID, botUserID string, msg InboundMessage) {
	s.defaults()
	// ctx stays the connection's: turns and listening timers started from here outlive this call.
	_, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	reason, ok := s.trigger(ctx, botID, botUserID, msg)
	if !ok {
		// Nobody addressed the bot: where it listens, the message is part of the conversation.
		s.hear(ctx, botID, botUserID, msg)
		return
	}
	target, err := s.Store.FindDiscordBindingTarget(ctx, botID, msg.BindingChannelID())
	if err != nil {
		// Not a bound channel (the common case for a tag elsewhere) or a lookup error. A DM
		// that is not linked yet may be the owner's link code.
		if msg.DirectMessage {
			s.linkDirectMessage(ctx, botID, msg)
		}
		return
	}
	b := target.Binding
	s.refreshChannelName(ctx, *target, msg)
	if !b.InboundEnabled || !target.Live() {
		return
	}
	if reason == TriggerName && !b.AnswerName {
		s.hearIn(ctx, *target, msg)
		return
	}
	if msg.AuthorIsBot && !b.AnswerAgents {
		return
	}
	if !Allowed(msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
		return
	}
	if !s.threadOpen(ctx, *target) {
		return
	}
	if msg.sender(b) == relaykit.Agent && s.guard.Closed(b.ID, s.lastInbound(ctx, b.ID)) {
		// Past the loop guard's cap: dropped now, so it takes no place from people in the queue.
		s.Logger.Info("discord relay: loop guard: too many bot turns in a row; dropping tag",
			zap.String("binding_id", b.ID.String()), zap.String("discord_message_id", msg.ID))
		return
	}

	// Marked before it is queued, in one step with the check: an edit handled meanwhile
	// (HandleEdit) or a redelivered event does not queue it again.
	if !s.edits.markTagged(target.Bot.ID, msg.ID) {
		return
	}
	if s.queueTag(ctx, inboundWork{target: *target, msg: msg, reason: reason}) {
		return
	}
	if s.turns.Closed() {
		s.leave(ctx, []inboundWork{{target: *target, msg: msg, reason: reason}}) // the server is stopping
		return
	}
	s.Logger.Warn("discord relay: queue full; dropping tag",
		zap.String("binding_id", b.ID.String()), zap.String("discord_message_id", msg.ID))
	// Never to a bot: a notice it answers would feed the flood. Nor to someone who only said the
	// bot's name: they may have been talking about it, not to it.
	if !msg.AuthorIsBot && reason != TriggerName && s.busyNoticeDue(b.ID) {
		relaykit.Go(s.Logger, "a Discord notice", func() { s.channelNotice(ctx, b.ID, msg, NoticeBusy) })
	}
}

// queueTag queues the turn for a message that addressed the persona, and reports whether there was
// room. Where the bot listens, the conversation heard there since it last spoke comes along, so the
// persona sees what the tag is about, and it is not checked again. The queue is taken under
// listenMu, as a listening check's is, so a check that finishes now cannot add its own turn for the
// same conversation.
func (s *Service) queueTag(ctx context.Context, tag inboundWork) bool {
	b := tag.target.Binding
	key := placeKey(b.ID, tag.msg.ChannelID)
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	// Without the tag itself: a tag added by an edit was overheard first, and that copy would be
	// recorded in its place, leaving nothing in the turn that addressed the persona.
	heard := slices.DeleteFunc(s.heardIn(key, b.ChatID), func(w inboundWork) bool { return w.msg.ID == tag.msg.ID })
	works := append(heard, tag)
	return s.queueTogether(ctx, key, works, works)
}

// trigger is why msg may be answered: it tags the bot (Triggered), or a person names it (TriggerName),
// which counts only where the binding answers to its name: the caller checks that. A message with
// no text (the bot has no Message Content) names nobody; the bot's stored names cost at most one
// read per bot every botNamesTTL.
func (s *Service) trigger(ctx context.Context, botID uuid.UUID, botUserID string, msg InboundMessage) (TriggerReason, bool) {
	if reason, ok := Triggered(msg, botUserID); ok {
		return reason, true
	}
	// Only a person can call the bot by name. A persona's "@Vix" that the relay left as text
	// (mentions.go), such as in the last reply of an exchange, must not start another.
	if msg.AuthorIsBot || strings.TrimSpace(msg.Content) == "" || !NamedBy(msg, botUserID, append(slices.Clone(msg.BotNames), s.storedNames(ctx, botID)...)) {
		return "", false
	}
	return TriggerName, true
}

// storedNames are the names botID answers to from the store (its persona's name and its last
// synced username), cached for botNamesTTL. A failed read is logged, keeps the names read before
// (or none) so the trigger carries on with the bot's other names, and is tried again after
// botNamesRetry.
func (s *Service) storedNames(ctx context.Context, botID uuid.UUID) []string {
	return s.botNames.get(ctx, botID, s.Logger)
}

// refreshChannelName records the bound channel's current name when a message carries one that
// differs from the binding's (the channel was renamed in Discord). Renames are also caught as
// they happen (ChannelRenamed) and when a connection opens (ChannelsSeen); see channel_names.go.
func (s *Service) refreshChannelName(ctx context.Context, t models.DiscordBindingTarget, msg InboundMessage) {
	name := strings.TrimPrefix(msg.BindingChannelName, "#")
	if name == "" || name == t.Binding.ChannelName {
		return
	}
	s.ChannelRenamed(ctx, t.Bot.ID, t.Binding.ChannelID, name)
}

// ChannelRenamed records a Discord channel's new name on the bot's bindings of it, so the app
// and the relayed speaker labels show it. The gateway calls it on CHANNEL_UPDATE.
func (s *Service) ChannelRenamed(ctx context.Context, botID uuid.UUID, channelID, name string) {
	s.defaults()
	if err := s.Store.RenameDiscordChannel(ctx, botID, channelID, name); err != nil {
		s.Logger.Warn("discord relay: record channel rename", zap.String("discord_channel_id", channelID), zap.Error(err))
	}
}

// busyNoticeDue reports whether the binding may post NoticeBusy now, and records it.
func (s *Service) busyNoticeDue(bindingID uuid.UUID) bool {
	return s.busy.Due(bindingID)
}

// threadOpen is the relay's fail-closed check that the bound thread may be driven from
// Discord (relaykit.ThreadOpen): sandboxed, or acknowledged by the owner, read fresh on every
// tag. When it closes, the reason is recorded on the binding so the app can show it; nothing
// is posted to Discord. The owner's DMs need no acknowledgement: only the owner can write there.
func (s *Service) threadOpen(ctx context.Context, t models.DiscordBindingTarget) bool {
	b := t.Binding
	chat, err := s.Store.GetChat(ctx, t.Bot.OwnerID, b.ChatID)
	open := relaykit.ThreadOpen(relaykit.Gate{
		Chat: chat, ChatErr: err,
		PersonaErr:   s.Store.CheckRelayPersona(ctx, t.Bot.OwnerID, t.Bot.PersonalityID),
		Acknowledged: b.AllowUnrestricted || b.Kind == models.DiscordBindingDM, Broken: b.Status == models.DiscordBindingBroken, LastError: b.LastError,
		Warning: UnrestrictedWarning, DeletedError: ThreadDeletedError,
		MarkBroken: func(reason string) {
			_ = s.Store.SetDiscordBindingStatus(ctx, b.ID, models.DiscordBindingBroken, reason)
		},
		SetLastError: func(msg string) { _ = s.Store.SetDiscordBindingStatus(ctx, b.ID, b.Status, msg) },
		Withdraw: func() {
			if !b.AllowUnrestricted {
				return // a DM's, which is not stored
			}
			if err := s.Store.WithdrawDiscordBindingAcknowledgement(ctx, b.ID); err != nil {
				s.Logger.Warn("discord relay: could not withdraw a stale acknowledgement",
					zap.String("binding_id", b.ID.String()), zap.Error(err))
			}
		},
	})
	if !open {
		s.Logger.Warn("discord relay: bound thread is missing, or not sandboxed and not acknowledged; dropping tag",
			zap.String("binding_id", b.ID.String()), zap.String("chat_id", b.ChatID.String()), zap.Error(err))
	}
	return open
}

// setWaiter registers ch to be closed when the reply to user message id is posted
// (relaykit.Replies). If that already happened, ch is closed at once.
func (s *Service) setWaiter(id uuid.UUID, ch chan struct{}) { s.replies.Wait(id, ch) }

func (s *Service) clearWaiter(id uuid.UUID) { s.replies.Forget(id) }

func (s *Service) release(id uuid.UUID) { s.replies.Release(id) }

// OnReply is the reply hook: it posts a finished reply to Discord when the turn
// came from Discord (back to where it came from) or when a post was requested
// for the chat (by the composer toggle or the post_to_discord tool).
func (s *Service) OnReply(ctx context.Context, ev replyhook.Event) {
	s.defaults()
	ctx, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		// Too late to post. The next server posts a reply to someone in Discord (Recover). A post the
		// owner asked for is lost, but not left to go out with a later reply they did not mean.
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		if _, err := s.Store.ConsumeDiscordPendingPosts(record, ev.UserID, ev.ChatID); err != nil {
			s.Logger.Warn("discord relay: drop pending posts", zap.Error(err))
		}
		return
	}
	defer end()
	postedTo := map[uuid.UUID]bool{}

	if ev.TriggerMessageID != nil {
		inbound, err := s.Store.FindInboundDiscordLink(ctx, *ev.TriggerMessageID)
		if err != nil {
			s.Logger.Warn("discord relay: find inbound link", zap.Error(err))
		}
		if inbound != nil {
			s.postInboundReply(ctx, inbound, ev, postedTo)
		} else if err == nil {
			s.keepOrphan(ev)
			// runInbound attaches the link right after the turn starts, then takes any orphan.
			// If it attached between the lookup above and keepOrphan, it found no orphan and
			// nobody would post: look once more, and post it ourselves if the link is there now.
			if again, err := s.Store.FindInboundDiscordLink(ctx, *ev.TriggerMessageID); err == nil && again != nil {
				if _, mine := s.takeOrphan(*ev.TriggerMessageID); mine {
					s.postInboundReply(ctx, again, ev, postedTo)
				}
			}
		}
	}

	bindings, err := s.Store.ConsumeDiscordPendingPosts(ctx, ev.UserID, ev.ChatID)
	if err != nil {
		s.Logger.Warn("discord relay: pending posts", zap.Error(err))
		return
	}
	for _, id := range bindings {
		if postedTo[id] {
			continue
		}
		target, err := s.Store.GetDiscordBindingTarget(ctx, id)
		if err != nil {
			relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrDiscordBindingNotFound, id, ev.MessageID)
			continue
		}
		if target.Bot.OwnerID != ev.UserID {
			continue
		}
		s.post(ctx, *target, ev, target.Binding.ChannelID, "", nil)
	}
}

// post sends one saved reply to a channel, at most once: whoever creates the outbound link
// sends it, and any other caller (an armed post racing the tag's reply) leaves it alone. It
// retries transient failures, with the same nonces so that a part Discord already took is not
// posted again, and marks the bot or binding when Discord says the token or channel is no
// longer usable. A post that failed and certainly left no message may be claimed by a later call,
// which sends the parts still missing. Nonces only last minutes, so one Discord may have taken
// stays claimed.
// answered is the inbound message the reply answers (nil: none).
//
// Only a reply written in the binding's own relay thread can tag anyone. One posted from another
// thread (post_to_discord) notifies nobody, so text injected there cannot make the persona ping
// a channel's people.
func (s *Service) post(ctx context.Context, target models.DiscordBindingTarget, ev replyhook.Event, channelID, replyTo string, answered *models.DiscordMessageLink) {
	s.defaults()
	b, bot, messageID := target.Binding, target.Bot, ev.MessageID
	replied := "" // whom the reply itself notifies
	if answered != nil && replyTo != "" {
		replied = answered.AuthorID
	}
	var replyToLink *uuid.UUID
	if answered != nil {
		replyToLink = &answered.ID
	}
	log := s.Logger.With(zap.String("binding_id", b.ID.String()), zap.String("message_id", messageID.String()))
	if !target.Live() {
		// Paused, or broken since the post was asked for: a pause also stops replies already armed
		// or in flight.
		log.Info("discord relay: binding not live; not posting")
		return
	}

	link, created, err := s.Store.StartOutboundDiscordLink(ctx, b.ID, messageID, channelID, replyToLink)
	if err != nil {
		log.Error("discord relay: start outbound", zap.Error(err))
		return
	}
	if !created {
		log.Info("discord relay: reply already claimed for this channel; not posting it again",
			zap.String("link_id", link.ID.String()), zap.String("status", string(link.Status)))
		return
	}
	ids := link.PostedMessageIDs // by an earlier claim that failed partway
	if len(ids) > 0 || link.DiscordChannelID != channelID {
		channelID, replyTo = link.DiscordChannelID, "" // stay where that claim was posting
	}
	reply, err := s.Store.GetChatMessage(ctx, bot.OwnerID, messageID)
	if err != nil {
		log.Error("discord relay: read reply", zap.Error(err))
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		_ = s.Store.FinishOutboundDiscordLink(record, link.ID, ids, err)
		return
	}
	parts, mentions := SplitForDiscord(relaykit.ReplyText(reply)), []string(nil)
	// A reply to something said in Discord is posted with what it answers, whose depth the loop guard
	// needs. A later claim that lost it (the link says there was one) tags nobody. A reply with no
	// such link answers nobody there, so no exchange of bot turns is running and it may tag.
	known := answered != nil || link.ReplyToLinkID == nil
	if ev.ChatID == b.ChatID && known && slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(p, "@") }) {
		parts, mentions = resolveMentions(parts, s.roster(ctx, b, bot.BotUserID, answered, replied), models.DiscordMaxMentions)
	}
	files, skipped := s.loadReplyFiles(ctx, reply)
	if len(skipped) > 0 {
		parts = withNote(parts, skippedNote(skipped))
	}
	if len(parts) == 0 && len(files) == 0 || len(ids) > 0 && len(ids) >= len(parts) {
		_ = s.Store.FinishOutboundDiscordLink(ctx, link.ID, ids, nil)
		return
	}
	if len(parts) == 0 {
		// Files alone: Discord accepts an empty body when the message carries an upload.
		parts = []string{""}
	}

	backoff := s.RetryBackoff
	attempt := 0
	unsure := false // Discord may have taken the next part, though no answer said so
	for ; ; attempt++ {
		nonces := make([]string, 0, len(parts)-len(ids))
		for i := len(ids); i < len(parts); i++ {
			nonces = append(nonces, postNonce("reply", b.ID.String(), messageID.String(), strconv.Itoa(i)))
		}
		var posted []string
		posted, err = s.Discord.Post(ctx, bot.Token, channelID, replyTo, parts[len(ids):], nonces, toFiles(files), mentions)
		ids = append(ids, posted...)
		if len(ids) > 0 {
			replyTo = "" // the first part went out as the reply; another would notify the author again
		}
		unsure = (unsure && len(posted) == 0) || (err != nil && !notTaken(err))
		if errors.Is(err, ErrNoAccess) && len(files) > 0 && len(ids) < len(parts) {
			// Missing the Attach Files permission is common and does not stop
			// the text: send it alone, with a note, before judging the channel.
			files = nil
			parts = withNote(parts, noPermissionNote)
			continue
		}
		if err == nil || attempt >= s.PostRetries || errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrNoAccess) {
			break
		}
		log.Warn("discord relay: post attempt failed; sending again with the same nonces",
			zap.Int("attempt", attempt+1), zap.Int("parts", len(parts)), zap.Int("parts_posted", len(ids)), zap.Error(err))
		if !sleepCtx(ctx, backoff) {
			break
		}
		backoff *= 2
	}
	record, cancel := relaykit.RecordContext(ctx)
	defer cancel()
	if ferr := s.Store.FinishOutboundDiscordLink(record, link.ID, ids, relaykit.Unconfirmed(err, unsure)); ferr != nil {
		log.Error("discord relay: finish outbound", zap.Error(ferr))
	}
	switch {
	case errors.Is(err, ErrInvalidToken):
		_ = s.Store.SetDiscordBotStatus(ctx, bot.ID, models.DiscordBotInvalidToken, InvalidTokenReason)
	case errors.Is(err, ErrNoAccess) && channelID == b.ChannelID:
		_ = s.Store.SetDiscordBindingStatus(ctx, b.ID, models.DiscordBindingBroken, "The bot can no longer post in this channel.")
	case errors.Is(err, ErrNoAccess):
		// A Discord thread inside the bound channel (locked, archived or deleted): the binding
		// itself still works, so only this reply is lost.
		log.Warn("discord relay: cannot post in the Discord thread; the channel binding is left as is",
			zap.String("discord_channel_id", channelID), zap.Error(err))
	case err != nil:
		log.Warn("discord relay: post failed", zap.Error(err))
	default:
		log.Info("discord relay: reply posted", zap.String("link_id", link.ID.String()), zap.Strings("discord_message_ids", ids),
			zap.Int("attempts", attempt+1), zap.Bool("narration_folded", relaykit.ReplyText(reply) != reply.Message))
		_ = s.Store.TouchDiscordBinding(ctx, b.ID)
		s.spokeIn(b.ID, channelID)
	}
}

// postInboundReply posts a finished reply back to the channel (or Discord thread) its inbound
// link came from, and records the binding it went to.
func (s *Service) postInboundReply(ctx context.Context, inbound *models.DiscordMessageLink, ev replyhook.Event, postedTo map[uuid.UUID]bool) {
	if !s.replies.Answer(*ev.TriggerMessageID) {
		postedTo[inbound.BindingID] = true // whoever asked was told to ask again (cutOff)
		return
	}
	if target, err := s.Store.GetDiscordBindingTarget(ctx, inbound.BindingID); err != nil {
		relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrDiscordBindingNotFound, inbound.BindingID, ev.MessageID)
	} else {
		if !target.Live() {
			// Kept in the app. Settled, or the next server would post it once the channel is back on.
			if err := s.Store.SettleDiscordTurn(ctx, *ev.TriggerMessageID); err != nil {
				s.Logger.Warn("discord relay: settle a turn whose reply is kept back", zap.Error(err))
			}
		}
		replyTo := ""
		// A conversation the persona joined is answered with an ordinary message: a reply would
		// ping someone who never addressed the bot. The saved turn says so (it opens with
		// listenNote), so a regenerated or retried reply, on any instance, is posted the same way.
		// A failed read posts it plainly too: better a reply without a ping than a wrong ping.
		trigger, err := s.Store.GetChatMessage(ctx, target.Bot.OwnerID, *ev.TriggerMessageID)
		joined := err != nil || strings.HasPrefix(trigger.Message, listenNote)
		// Nor is a bot replied to, since every reply is a tag to it and two personas could not stop
		// thanking each other. The persona brings it back in by tagging it (roster).
		if inbound.DiscordMessageID != nil && !joined && inbound.AgentDepth == 0 {
			replyTo = *inbound.DiscordMessageID
		}
		channel := inbound.DiscordChannelID
		if channel == "" {
			channel = target.Binding.ChannelID
		}
		s.post(ctx, *target, ev, channel, replyTo, inbound)
		postedTo[target.Binding.ID] = true
	}
	s.release(*ev.TriggerMessageID)
}

// keepOrphan remembers a reply whose trigger has no inbound link yet, when a relay
// turn is running in its thread (so ordinary chats' replies are never kept).
func (s *Service) keepOrphan(ev replyhook.Event) {
	if s.turns.Active(ev.ChatID) {
		s.replies.KeepOrphan(ev)
	}
}

// takeOrphan returns and forgets the reply kept for a user message, if any.
func (s *Service) takeOrphan(messageID uuid.UUID) (replyhook.Event, bool) {
	return s.replies.TakeOrphan(messageID)
}

// channelNotice posts a notice under msg in a binding's channel, and reports whether the notice is
// there, or may be. The binding is read again first: a notice can come long after the turn started,
// and nothing is posted once the bot is paused or the binding broken.
func (s *Service) channelNotice(ctx context.Context, bindingID uuid.UUID, msg InboundMessage, text string) bool {
	fresh := s.liveTarget(ctx, bindingID)
	return fresh != nil && s.notice(ctx, fresh.Bot.Token, msg.ChannelID, msg.ID, text)
}

// liveTarget is the binding as it is now, or nil when nothing may be posted through it or it cannot
// be read.
func (s *Service) liveTarget(ctx context.Context, bindingID uuid.UUID) *models.DiscordBindingTarget {
	fresh, err := s.Store.GetDiscordBindingTarget(ctx, bindingID)
	if err != nil || fresh == nil || !fresh.Live() {
		return nil
	}
	return fresh
}

// notice posts a short reply to the triggering message; a failure is not retried. It reports
// whether the notice is there, or may be.
func (s *Service) notice(ctx context.Context, token, channelID, replyTo, text string) bool {
	_, err := s.Discord.Post(ctx, token, channelID, replyTo, []string{text}, []string{postNonce("notice", channelID, replyTo, text)}, nil, nil)
	if err != nil {
		s.Logger.Debug("discord relay: notice failed", zap.Error(err))
	}
	return err == nil || !notTaken(err)
}

func sleepCtx(ctx context.Context, d time.Duration) bool { return relaykit.SleepCtx(ctx, d) }

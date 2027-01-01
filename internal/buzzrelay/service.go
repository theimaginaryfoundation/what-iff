package buzzrelay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/buzzrelay/nostr"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
)

// Store is the storage the relay needs (the datastore satisfies it).
type Store interface {
	GetBuzzBindingTarget(ctx context.Context, bindingID uuid.UUID) (*models.BuzzBindingTarget, error)
	IsBuzzAgentPubKey(ctx context.Context, pubkey string) (bool, error)
	RecordInboundBuzzMessage(ctx context.Context, in models.BuzzInbound) (*models.BuzzMessageLink, bool, error)
	AttachBuzzLinkMessage(ctx context.Context, linkID, chatMessageID uuid.UUID) error
	DeleteBuzzLink(ctx context.Context, linkID uuid.UUID) error
	FindInboundBuzzLink(ctx context.Context, chatMessageID uuid.UUID) (*models.BuzzMessageLink, error)
	BuzzThreadContinues(ctx context.Context, bindingID uuid.UUID, root, parent, author string) (bool, error)
	// UnansweredBuzzLinks, ClaimBuzzNotice, ReleaseBuzzNotice, SettleBuzzTurn and LatestTurnJob are
	// for the messages a restart left without an answer (restart.go).
	UnansweredBuzzLinks(ctx context.Context, since time.Time) ([]models.BuzzMessageLink, error)
	ClaimBuzzNotice(ctx context.Context, linkID uuid.UUID) (bool, error)
	ReleaseBuzzNotice(ctx context.Context, linkID uuid.UUID) error
	SettleBuzzTurn(ctx context.Context, turn uuid.UUID) error
	LatestTurnJob(ctx context.Context, userMessageID uuid.UUID) (*models.Job, error)
	StartOutboundBuzzLink(ctx context.Context, bindingID, chatMessageID uuid.UUID, threadRoot string, replyTo *uuid.UUID) (*models.BuzzMessageLink, bool, error)
	FinishOutboundBuzzLink(ctx context.Context, linkID uuid.UUID, postedIDs []string, postErr error) error
	ConsumeBuzzPendingPosts(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error)
	SetBuzzBindingStatus(ctx context.Context, id uuid.UUID, status models.BuzzBindingStatus, lastError string) error
	WithdrawBuzzBindingAcknowledgement(ctx context.Context, id uuid.UUID) error
	TouchBuzzBinding(ctx context.Context, id uuid.UUID) error
	// LastInboundBuzzLink is the binding's newest inbound message since a time, for the loop
	// guard; RenameBuzzChannel records a channel's current name on a binding.
	LastInboundBuzzLink(ctx context.Context, bindingID uuid.UUID, since time.Time) (*models.BuzzMessageLink, error)
	RenameBuzzChannel(ctx context.Context, bindingID uuid.UUID, name string) error
	SetBuzzCommunityState(ctx context.Context, id uuid.UUID, status models.BuzzCommunityStatus, lastError string) error
	GetChatMessage(ctx context.Context, userID, id uuid.UUID) (*models.ChatMessage, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
	// CheckRelayPersona is datastore.ErrPersonalityNotFound when the persona was deleted.
	CheckRelayPersona(ctx context.Context, ownerID, personalityID uuid.UUID) error
	GetPersonality(ctx context.Context, userID, id uuid.UUID) (*models.Personality, error)
}

// Relay is how the service reaches a community (*Client satisfies it).
type Relay interface {
	Publish(ctx context.Context, ep Endpoint, s Signer, ev *nostr.Event) error
	Query(ctx context.Context, ep Endpoint, s Signer, filters ...Filter) ([]nostr.Event, error)
	Upload(ctx context.Context, ep Endpoint, s Signer, name, contentType string, data []byte) (*Blob, error)
	FetchMedia(ctx context.Context, ep Endpoint, s Signer, rawURL string, max int64) ([]byte, error)
}

// Notices posted to Buzz when a mention cannot be answered. They are neutral on purpose:
// nothing about the owner's account (credits, plan) is revealed.
const (
	NoticeFailed = "Sorry, I couldn't reply to that just now."
	NoticeBusy   = "I'm getting a lot of messages at once, so I skipped some. Mention me again if I missed yours."
	// NoticeRestarted is for a mention a restart of the server left without an answer.
	NoticeRestarted = "I was restarted before I could answer. Please ask me again."
)

// TurnSource is how the relay's turns are metered (metering.TurnSource).
const TurnSource = "buzz"

// UnrestrictedWarning and ThreadDeletedError are recorded on a binding (shown in the app,
// never posted to Buzz) when mentions are dropped because of the bound thread.
const (
	UnrestrictedWarning = "Paused: this thread is no longer sandboxed, so Buzz mentions are not answered. " +
		"Sandbox the thread again, or acknowledge that anyone allowed to mention the persona may use everything the thread can read."
	ThreadDeletedError = "The relay thread was deleted. Connect this channel to another thread."
)

// busyNoticeEvery bounds how often one binding posts NoticeBusy.
const busyNoticeEvery = time.Minute

// bindingSkew tolerates clock differences when dropping events older than their binding.
const bindingSkew = 5 * time.Second

// Service is the relay: it turns mentions in bound channels into turns in their relay threads
// and publishes replies back.
type Service struct {
	Store  Store
	Relay  Relay
	Turns  plugins.TurnStarter
	Logger *zap.Logger
	// Files reads the files saved with a reply, to upload them to the community. Nil posts
	// text only.
	Files relaykit.FileReader
	// Ingest saves the files posted with a mention to the relay thread. Nil leaves them out,
	// with a note to the persona.
	Ingest plugins.AttachmentIngester

	// TypingEvery refreshes the typing indicator while a turn runs.
	TypingEvery time.Duration
	// PollEvery is how often a waiting turn checks its job for failure.
	PollEvery time.Duration
	// TurnTimeout bounds how long one inbound turn holds its thread's queue.
	TurnTimeout time.Duration
	// Policy paces turns: how many mentions may wait as the next batch, and the agent-to-agent
	// loop guard (relaykit.Policy; zero fields take the defaults).
	Policy relaykit.Policy
	// Stopping is how the relay ends its work when the server stops (Drain), and Recovery how it
	// looks for what an earlier server left (Recover).
	Stopping relaykit.Stopping
	Recovery relaykit.RecoveryTiming
	// PostRetries is how many times a failed publish is retried (transient errors only).
	PostRetries int
	// RetryBackoff is the wait before the first retry; it doubles each time.
	RetryBackoff time.Duration

	once    sync.Once
	turns   relaykit.TurnQueue[inboundWork]
	guard   *relaykit.LoopGuard
	replies relaykit.Replies
	busy    relaykit.Throttle
	names   nameCache
	// channels remembers when each binding's channel name was last checked.
	channels channelCheck
	// told is who got NoticeRestarted while this server stops.
	told relaykit.Told
}

type inboundWork struct {
	target models.BuzzBindingTarget
	ev     nostr.Event
	// agent: the author is an agent (an owner attestation, or a bot profile).
	agent bool
}

func (s *Service) defaults() { s.once.Do(s.setDefaults) }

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
	if s.Logger == nil {
		s.Logger = zap.NewNop()
	}
	s.turns.Max = s.Policy.BatchMax
	if s.Policy.Gather != 0 {
		s.turns.Gather = s.Policy.Gather
	}
	// A thread's mentions batch together, and so do the channel's top-level ones (root "").
	s.turns.Place = func(w inboundWork) string { return w.target.Binding.ID.String() + "/" + ThreadOf(w.ev).Root }
	s.turns.Run = s.runInbound
	s.turns.Logger = s.Logger
	s.turns.Left = s.expectNotice
	s.guard = s.Policy.Guard()
	s.replies.TTL = s.TurnTimeout
	s.busy.Every = busyNoticeEvery
	s.names.ttl = 10 * time.Minute
	s.channels.ttl = 10 * time.Minute
}

// SignerFor is who the relay acts as for a persona: its key, with its owner's attestation when
// it has one. An attestation that no longer parses is left off (the relay then judges the
// persona on its own membership).
func SignerFor(agent models.BuzzAgentCredentials, authTag string) (Signer, error) {
	keys, err := nostr.KeysFromHex(agent.SecretKey)
	if err != nil {
		return Signer{}, err
	}
	s := Signer{Keys: keys}
	if authTag != "" {
		if att, err := nostr.ParseAttestation(authTag); err == nil {
			s.Attestation = att
		}
	}
	return s, nil
}

// EndpointFor is a stored community's endpoint (stored URLs were validated when added).
func EndpointFor(c models.BuzzCommunity) (Endpoint, error) {
	ep, _, err := ParseEndpoint(c.RelayURL, true)
	return ep, err
}

// HandleEvent is called for every event a binding's subscription delivers. It returns at once;
// an accepted mention starts a turn, or, while one runs in the relay thread, waits with the
// other mentions of its thread to be answered together (relaykit.TurnQueue).
func (s *Service) HandleEvent(ctx context.Context, bindingID uuid.UUID, ev nostr.Event) {
	s.defaults()
	_, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	target, err := s.Store.GetBuzzBindingTarget(ctx, bindingID)
	if err != nil || target == nil {
		return
	}
	agent, ok := s.admits(ctx, *target, ev)
	if !ok || !s.threadOpen(ctx, *target) {
		return
	}
	if agent && s.guard.Closed(bindingID, s.lastInbound(ctx, bindingID)) {
		// Past the loop guard's cap: dropped now, so it takes no place from people in the queue.
		s.Logger.Info("buzz relay: loop guard: too many agent turns in a row; dropping mention",
			zap.String("binding_id", bindingID.String()), zap.String("event_id", ev.ID))
		return
	}
	if s.turns.Enqueue(ctx, target.Binding.ChatID, inboundWork{target: *target, ev: ev, agent: agent}) {
		return
	}
	if s.turns.Closed() {
		return // the server is stopping; the next one asks the community for this event again
	}
	s.Logger.Warn("buzz relay: queue full; dropping mention",
		zap.String("binding_id", bindingID.String()), zap.String("event_id", ev.ID))
	// Never to an agent: a notice it answers would feed the flood.
	if !agent && s.busy.Due(bindingID) {
		relaykit.Go(s.Logger, "a Buzz notice", func() { s.notice(context.WithoutCancel(ctx), *target, ev, NoticeBusy) })
	}
}

// admits applies the trigger rules to an event on a binding: a message in the bound channel,
// newer than the binding, not the persona's own, from someone the lists allow, that mentions
// the persona or continues a conversation with it, and not from an agent unless the binding
// answers agents; the persona, community and binding must be live. It reports whether the
// author is an agent. Cheap checks run first; the agent lookups only for events that would
// otherwise start a turn. The bound thread is checked apart (threadOpen).
func (s *Service) admits(ctx context.Context, t models.BuzzBindingTarget, ev nostr.Event) (agent, ok bool) {
	b := t.Binding
	if !MayConcern(ev, t.Agent.PubKey) || !IsChannelMessage(ev, b.ChannelID) {
		return false, false
	}
	if !b.InboundEnabled || !t.Live() {
		return false, false
	}
	if time.Unix(ev.CreatedAt, 0).Before(b.CreatedAt.Add(-bindingSkew)) {
		return false, false // said before the channel was bound
	}
	if !relaykit.Allowed(ev.PubKey, b.AllowPubKeys, b.DenyPubKeys) {
		return false, false
	}
	if !Mentions(ev, t.Agent.PubKey) {
		thread := ThreadOf(ev)
		if thread.Root == "" {
			return false, false
		}
		ok, err := s.Store.BuzzThreadContinues(ctx, b.ID, thread.Root, thread.Parent, ev.PubKey)
		if err != nil || !ok {
			return false, false
		}
	}
	agent = s.isAgent(ctx, t, ev)
	if agent && !b.AnswerAgents {
		return true, false
	}
	return agent, true
}

// isAgent reports whether ev's author is an agent: the event carries an owner attestation
// (FromAgent), the author is another persona's identity on this server (of any owner), or
// the author's profile says bot (NIP-24; What Iff personas publish it, and so does a persona
// joined by invite, which has no attestation). A lookup that fails counts as an agent: the
// mention is dropped rather than risk a loop.
func (s *Service) isAgent(ctx context.Context, t models.BuzzBindingTarget, ev nostr.Event) bool {
	if FromAgent(ev) {
		return true
	}
	if ours, err := s.Store.IsBuzzAgentPubKey(ctx, ev.PubKey); err != nil || ours {
		return true
	}
	ep, err := EndpointFor(t.Community)
	if err != nil {
		return true
	}
	signer, err := SignerFor(t.Agent, t.AuthTag)
	if err != nil {
		return true
	}
	// A profile that could not be read counts as a bot: the loop guard fails closed.
	p := s.names.profile(ctx, s.Relay, ep, signer, ev.PubKey)
	return p.bot || p.unknown
}

// threadOpen is the fail-closed check on the bound thread (relaykit.ThreadOpen).
func (s *Service) threadOpen(ctx context.Context, t models.BuzzBindingTarget) bool {
	b := t.Binding
	chat, err := s.Store.GetChat(ctx, t.Agent.OwnerID, b.ChatID)
	open := relaykit.ThreadOpen(relaykit.Gate{
		Chat: chat, ChatErr: err,
		PersonaErr:   s.Store.CheckRelayPersona(ctx, t.Agent.OwnerID, t.Agent.PersonalityID),
		Acknowledged: b.AllowUnrestricted, Broken: b.Status == models.BuzzBindingBroken, LastError: b.LastError,
		Warning: UnrestrictedWarning, DeletedError: ThreadDeletedError,
		MarkBroken: func(reason string) {
			_ = s.Store.SetBuzzBindingStatus(ctx, b.ID, models.BuzzBindingBroken, reason)
		},
		SetLastError: func(msg string) { _ = s.Store.SetBuzzBindingStatus(ctx, b.ID, b.Status, msg) },
		Withdraw: func() {
			if err := s.Store.WithdrawBuzzBindingAcknowledgement(ctx, b.ID); err != nil {
				s.Logger.Warn("buzz relay: could not withdraw a stale acknowledgement",
					zap.String("binding_id", b.ID.String()), zap.Error(err))
			}
		},
	})
	if !open {
		s.Logger.Warn("buzz relay: bound thread is missing, or not sandboxed and not acknowledged; dropping mention",
			zap.String("binding_id", b.ID.String()), zap.String("chat_id", b.ChatID.String()), zap.Error(err))
	}
	return open
}

// OnReply is the reply hook: it publishes a finished reply when the turn came from Buzz (back
// into the thread it came from) or when a post was requested for the chat (the composer
// toggle or the post_to_buzz tool).
func (s *Service) OnReply(ctx context.Context, ev replyhook.Event) {
	s.defaults()
	ctx, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		// Too late to post. The next server posts a reply to someone in Buzz (Recover). A post the
		// owner asked for is lost, but not left to go out with a later reply they did not mean.
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		if _, err := s.Store.ConsumeBuzzPendingPosts(record, ev.UserID, ev.ChatID); err != nil {
			s.Logger.Warn("buzz relay: drop pending posts", zap.Error(err))
		}
		return
	}
	defer end()
	postedTo := map[uuid.UUID]bool{}

	if ev.TriggerMessageID != nil {
		inbound, err := s.Store.FindInboundBuzzLink(ctx, *ev.TriggerMessageID)
		if err != nil {
			s.Logger.Warn("buzz relay: find inbound link", zap.Error(err))
		}
		if inbound != nil {
			s.postInboundReply(ctx, inbound, ev, postedTo)
		} else if err == nil && s.turns.Active(ev.ChatID) {
			s.replies.KeepOrphan(ev)
			// runInbound attaches the link right after the turn starts, then takes any orphan.
			// If it attached between the lookup above and KeepOrphan, look once more.
			if again, err := s.Store.FindInboundBuzzLink(ctx, *ev.TriggerMessageID); err == nil && again != nil {
				if _, mine := s.replies.TakeOrphan(*ev.TriggerMessageID); mine {
					s.postInboundReply(ctx, again, ev, postedTo)
				}
			}
		}
	}

	bindings, err := s.Store.ConsumeBuzzPendingPosts(ctx, ev.UserID, ev.ChatID)
	if err != nil {
		s.Logger.Warn("buzz relay: pending posts", zap.Error(err))
		return
	}
	for _, id := range bindings {
		if postedTo[id] {
			continue
		}
		target, err := s.Store.GetBuzzBindingTarget(ctx, id)
		if err != nil {
			relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrBuzzBindingNotFound, id, ev.MessageID)
			continue
		}
		if target.Agent.OwnerID != ev.UserID {
			continue
		}
		s.post(ctx, *target, ev.MessageID, nil, "", nil)
	}
}

// postInboundReply publishes a finished reply into the thread its inbound link came from,
// mentioning the person who asked.
func (s *Service) postInboundReply(ctx context.Context, inbound *models.BuzzMessageLink, ev replyhook.Event, postedTo map[uuid.UUID]bool) {
	if !s.replies.Answer(*ev.TriggerMessageID) {
		postedTo[inbound.BindingID] = true // whoever asked was told to ask again (cutOff)
		return
	}
	if target, err := s.Store.GetBuzzBindingTarget(ctx, inbound.BindingID); err != nil {
		relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrBuzzBindingNotFound, inbound.BindingID, ev.MessageID)
	} else {
		if !target.Live() {
			// Kept in the app. Settled, or the next server would post it once the channel is back on.
			if err := s.Store.SettleBuzzTurn(ctx, *ev.TriggerMessageID); err != nil {
				s.Logger.Warn("buzz relay: settle a turn whose reply is kept back", zap.Error(err))
			}
		}
		thread := linkThread(*inbound)
		linkID := inbound.ID
		s.post(ctx, *target, ev.MessageID, thread, inbound.AuthorPubKey, &linkID)
		postedTo[target.Binding.ID] = true
	}
	s.replies.Release(*ev.TriggerMessageID)
}

// linkThread is where an answer to an inbound link's message goes: its thread, under it. Nil when
// the link has no event.
func linkThread(l models.BuzzMessageLink) *ThreadRef {
	if l.EventID == nil {
		return nil
	}
	root := l.ThreadRoot
	if root == "" {
		root = *l.EventID
	}
	return &ThreadRef{Root: root, Parent: *l.EventID}
}

// post publishes one saved reply to a binding's channel, at most once (the outbound link is
// the record), retrying transient failures and recording on the binding or community when the
// relay says the persona may no longer post. A post that failed and certainly left no message may be
// claimed by a later call, which sends the parts still missing; one the relay may have taken stays
// claimed, since a new event for it would be a second message.
func (s *Service) post(ctx context.Context, t models.BuzzBindingTarget, messageID uuid.UUID, thread *ThreadRef, mention string, replyToLink *uuid.UUID) {
	s.defaults()
	b := t.Binding
	log := s.Logger.With(zap.String("binding_id", b.ID.String()), zap.String("message_id", messageID.String()))
	if !t.Live() {
		// Paused (persona or community) or broken since the post was asked for: a pause also
		// stops replies already armed or in flight.
		log.Info("buzz relay: binding not live; not posting")
		return
	}
	root := ""
	if thread != nil {
		root = thread.Root
	}
	link, created, err := s.Store.StartOutboundBuzzLink(ctx, b.ID, messageID, root, replyToLink)
	if err != nil {
		log.Error("buzz relay: start outbound", zap.Error(err))
		return
	}
	if !created {
		log.Info("buzz relay: reply already claimed for this channel; not posting it again",
			zap.String("link_id", link.ID.String()), zap.String("status", string(link.Status)))
		return
	}
	ids := link.PostedEventIDs // by an earlier claim that failed partway
	if link.ThreadRoot != root {
		thread = nil // stay where that claim was posting
		if link.ThreadRoot != "" {
			thread = &ThreadRef{Root: link.ThreadRoot, Parent: link.ThreadRoot}
		}
	}
	ep, err := EndpointFor(t.Community)
	if err != nil {
		_ = s.Store.FinishOutboundBuzzLink(ctx, link.ID, ids, err)
		return
	}
	signer, err := SignerFor(t.Agent, t.AuthTag)
	if err != nil {
		_ = s.Store.FinishOutboundBuzzLink(ctx, link.ID, ids, err)
		return
	}
	reply, err := s.Store.GetChatMessage(ctx, t.Agent.OwnerID, messageID)
	if err != nil {
		log.Error("buzz relay: read reply", zap.Error(err))
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		_ = s.Store.FinishOutboundBuzzLink(record, link.ID, ids, err)
		return
	}

	var media [][]string
	var skipped []string
	if len(ids) == 0 { // files go with the first part
		media, skipped = s.uploadReplyFiles(ctx, ep, signer, reply)
	}
	text := relaykit.ReplyText(reply)
	if len(skipped) > 0 {
		text = strings.TrimRight(text, "\n") + "\n\n_" + skippedNote(skipped) + "_"
	}
	parts := SplitMessage(text)
	if len(parts) == 0 && len(media) == 0 {
		_ = s.Store.FinishOutboundBuzzLink(ctx, link.ID, ids, nil)
		return
	}
	if len(parts) == 0 {
		parts = []string{""}
	}

	var mentions []string
	if mention != "" {
		mentions = []string{mention}
	}
	for i := len(ids); i < len(parts); i++ {
		var partMedia [][]string
		partMentions := mentions
		if i == 0 {
			partMedia = media
		} else {
			partMentions = nil // notify once
		}
		var id string
		id, err = s.publishWithRetry(ctx, ep, signer, func() (*nostr.Event, error) {
			return MessageEvent(signer, b.ChannelID, parts[i], thread, partMentions, partMedia)
		})
		if err != nil {
			break
		}
		ids = append(ids, id)
	}
	record, cancel := relaykit.RecordContext(ctx)
	defer cancel()
	if ferr := s.Store.FinishOutboundBuzzLink(record, link.ID, ids, err); ferr != nil {
		log.Error("buzz relay: finish outbound", zap.Error(ferr))
	}
	s.recordPublishError(ctx, t, err)
	if err == nil {
		_ = s.Store.TouchBuzzBinding(ctx, b.ID)
	} else {
		log.Warn("buzz relay: publish failed", zap.Error(err))
	}
}

// publishWithRetry builds and publishes an event, retrying only transient failures, and returns
// its id. It is built and signed once: an event's id covers its time, so signing again for a
// retry would make a second message when the relay took the first and its answer was lost. The error
// says when the relay may have taken the event all the same (relaykit.Unconfirmed).
func (s *Service) publishWithRetry(ctx context.Context, ep Endpoint, signer Signer, build func() (*nostr.Event, error)) (string, error) {
	ev, err := build()
	if err != nil {
		return "", err
	}
	backoff := s.RetryBackoff
	unsure := false // the relay may have taken the event, though no answer said so
	for attempt := 0; ; attempt++ {
		err := s.Relay.Publish(ctx, ep, signer, ev)
		unsure = unsure || err != nil && !notTaken(err)
		var rejected *RejectedError
		if err == nil || attempt > 0 && errors.As(err, &rejected) && strings.HasPrefix(rejected.Reason, "duplicate:") {
			return ev.ID, nil // taken now, or by an attempt whose answer was lost (NIP-01's "duplicate:")
		}
		if attempt >= s.PostRetries || errors.As(err, &rejected) || errors.Is(err, ErrNoAccess) {
			return "", relaykit.Unconfirmed(err, unsure)
		}
		if !relaykit.SleepCtx(ctx, backoff) {
			return "", relaykit.Unconfirmed(err, unsure)
		}
		backoff *= 2
	}
}

// recordPublishError marks the community or binding when the relay refused the persona, so
// the app can say why replies stop arriving. Transient failures leave both alone.
func (s *Service) recordPublishError(ctx context.Context, t models.BuzzBindingTarget, err error) {
	var rejected *RejectedError
	switch {
	case err == nil:
	case errors.Is(err, ErrNoAccess):
		_ = s.Store.SetBuzzCommunityState(ctx, t.Community.ID, models.BuzzCommunityNeedsAccess,
			"The community no longer lets this persona post. Ask an admin to add it again.")
	case errors.As(err, &rejected) && IsAccessReason(rejected.Reason):
		_ = s.Store.SetBuzzBindingStatus(ctx, t.Binding.ID, models.BuzzBindingBroken,
			"Buzz refused the persona's message: "+rejected.Reason)
	}
}

// liveTarget is the binding as it is now, or nil when nothing may be posted through it or it cannot
// be read.
func (s *Service) liveTarget(ctx context.Context, bindingID uuid.UUID) *models.BuzzBindingTarget {
	fresh, err := s.Store.GetBuzzBindingTarget(ctx, bindingID)
	if err != nil || fresh == nil || !fresh.Live() {
		return nil
	}
	return fresh
}

// notice publishes a short reply to the triggering message.
func (s *Service) notice(ctx context.Context, t models.BuzzBindingTarget, ev nostr.Event, text string) {
	s.noticeIn(ctx, t.Binding.ID, ReplyThread(ev), text)
}

// noticeIn publishes a short message in a thread; a failure is not retried. It reports whether the
// notice is there, or may be. The binding is read again first: a notice can come long after the
// turn started, and nothing is posted once the persona or community is paused or the binding broken.
func (s *Service) noticeIn(ctx context.Context, bindingID uuid.UUID, thread ThreadRef, text string) bool {
	t := s.liveTarget(ctx, bindingID)
	if t == nil {
		return false
	}
	ep, err := EndpointFor(t.Community)
	if err != nil {
		return false
	}
	signer, err := SignerFor(t.Agent, t.AuthTag)
	if err != nil {
		return false
	}
	msg, err := MessageEvent(signer, t.Binding.ChannelID, text, &thread, nil, nil)
	if err != nil {
		return false
	}
	err = s.Relay.Publish(ctx, ep, signer, msg)
	if err != nil {
		s.Logger.Debug("buzz relay: notice failed", zap.Error(err))
	}
	return err == nil || !notTaken(err)
}

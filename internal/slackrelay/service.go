package slackrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	FindSlackBindingTarget(ctx context.Context, appID uuid.UUID, channelID string) (*models.SlackBindingTarget, error)
	GetSlackBindingTarget(ctx context.Context, bindingID uuid.UUID) (*models.SlackBindingTarget, error)
	RecordInboundSlackMessage(ctx context.Context, in models.SlackInbound) (*models.SlackMessageLink, bool, error)
	AttachSlackLinkMessage(ctx context.Context, linkID, chatMessageID uuid.UUID) error
	DeleteSlackLink(ctx context.Context, linkID uuid.UUID) error
	FindInboundSlackLink(ctx context.Context, chatMessageID uuid.UUID) (*models.SlackMessageLink, error)
	SlackThreadContinues(ctx context.Context, bindingID uuid.UUID, threadTS, author string) (bool, error)
	// UnansweredSlackLinks, ClaimSlackNotice, ReleaseSlackNotice, SettleSlackTurn and LatestTurnJob are
	// for the messages a restart left without an answer (restart.go).
	UnansweredSlackLinks(ctx context.Context, since time.Time) ([]models.SlackMessageLink, error)
	ClaimSlackNotice(ctx context.Context, linkID uuid.UUID) (bool, error)
	ReleaseSlackNotice(ctx context.Context, linkID uuid.UUID) error
	SettleSlackTurn(ctx context.Context, turn uuid.UUID) error
	LatestTurnJob(ctx context.Context, userMessageID uuid.UUID) (*models.Job, error)
	StartOutboundSlackLink(ctx context.Context, bindingID, chatMessageID uuid.UUID, threadTS string, replyTo *uuid.UUID) (*models.SlackMessageLink, bool, error)
	// RecordSlackPartsPosted records what of a long reply is in the channel while the rest goes out.
	RecordSlackPartsPosted(ctx context.Context, linkID uuid.UUID, threadTS string, postedTS []string) error
	FinishOutboundSlackLink(ctx context.Context, linkID uuid.UUID, threadTS string, postedTS []string, postErr error) error
	ConsumeSlackPendingPosts(ctx context.Context, userID, chatID uuid.UUID) ([]uuid.UUID, error)
	SetSlackBindingStatus(ctx context.Context, id uuid.UUID, status models.SlackBindingStatus, lastError string) error
	WithdrawSlackBindingAcknowledgement(ctx context.Context, id uuid.UUID) error
	TouchSlackBinding(ctx context.Context, id uuid.UUID) error
	// LastInboundSlackLink is the binding's newest inbound message since a time, for the loop
	// guard.
	LastInboundSlackLink(ctx context.Context, bindingID uuid.UUID, since time.Time) (*models.SlackMessageLink, error)
	// RenameSlackChannel and BreakSlackChannel follow a channel's rename, and the app's removal
	// from it, on the app's bindings of it.
	RenameSlackChannel(ctx context.Context, appID uuid.UUID, channelID, name string) error
	BreakSlackChannel(ctx context.Context, appID uuid.UUID, channelID, reason string) error
	SetSlackAppState(ctx context.Context, id uuid.UUID, status models.SlackAppStatus, lastError string) error
	GetChatMessage(ctx context.Context, userID, id uuid.UUID) (*models.ChatMessage, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
	GetChat(ctx context.Context, userID, id uuid.UUID) (*models.Chat, error)
	// CheckRelayPersona is datastore.ErrPersonalityNotFound when the persona was deleted.
	CheckRelayPersona(ctx context.Context, ownerID, personalityID uuid.UUID) error
}

// Slack is how the service reaches Slack's Web API (*API satisfies it).
type Slack interface {
	// PostMessage posts text; key, when set, marks the message for FindPosted.
	PostMessage(ctx context.Context, botToken, channel, threadTS, text, key string) (string, error)
	// FindPosted is the ts of the message posted under key since a time ("" for none).
	FindPosted(ctx context.Context, botToken, channel, threadTS, key string, since time.Time) (string, error)
	AddReaction(ctx context.Context, botToken, channel, ts, name string) error
	RemoveReaction(ctx context.Context, botToken, channel, ts, name string) error
	UserInfo(ctx context.Context, botToken, userID string) (*User, error)
	ThreadParent(ctx context.Context, botToken, channel, threadTS string) (*Message, error)
	Download(ctx context.Context, botToken, rawURL string, limit int64) ([]byte, error)
	// UploadFile gives Slack a file and returns its id; ShareFile posts it in the channel.
	UploadFile(ctx context.Context, botToken, name string, data []byte) (string, error)
	ShareFile(ctx context.Context, botToken, channel, threadTS, fileID, name string) error
}

// Notices posted to Slack when a mention cannot be answered. They are neutral on purpose:
// nothing about the owner's account (credits, plan) is revealed.
const (
	NoticeFailed = "Sorry, I couldn't reply to that just now."
	NoticeBusy   = "I'm getting a lot of messages at once, so I skipped some. Mention me again if I missed yours."
	// NoticeRestarted is for a mention a restart of the server left without an answer.
	NoticeRestarted = "I was restarted before I could answer. Please ask me again."
)

// TurnSource is how the relay's turns are metered (metering.TurnSource).
const TurnSource = "slack"

// WorkingReaction is the emoji the persona's bot puts on the message it is answering while the
// turn runs (Slack has no typing indicator for apps).
const WorkingReaction = "eyes"

// Recorded on a binding or app (shown in the app, never posted to Slack).
const (
	UnrestrictedWarning = "Paused: this thread is no longer sandboxed, so Slack mentions are not answered. " +
		"Sandbox the thread again, or acknowledge that anyone allowed to mention the persona may use everything the thread can read."
	ThreadDeletedError     = "The relay thread was deleted. Connect this channel to another thread."
	RemovedFromChannel     = "The persona's app was removed from this channel. Invite it back in Slack (/invite), then reactivate."
	AppUninstalledError    = "The app was uninstalled from the workspace, or its token was revoked. Reinstall it and paste the new bot token."
	invalidBotTokenMessage = "Slack refused the app's bot token (%s). Paste a new one."
)

// Limits on the files a reply posts.
const (
	MaxReplyFiles = 4
	MaxReplyBytes = 50 << 20
)

// busyNoticeEvery bounds how often one binding posts NoticeBusy.
const busyNoticeEvery = time.Minute

// bindingSkew tolerates clock differences when dropping messages older than their binding.
const bindingSkew = 5 * time.Second

// Service is the relay: it turns mentions in bound channels into turns in their relay threads
// and posts replies back.
type Service struct {
	Store  Store
	Slack  Slack
	Turns  plugins.TurnStarter
	Logger *zap.Logger
	// Files reads the files saved with a reply, to upload them to Slack. Nil posts text only.
	Files relaykit.FileReader
	// Ingest saves the files posted with a mention to the relay thread. Nil leaves them out,
	// with a note to the persona.
	Ingest plugins.AttachmentIngester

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
	// PostRetries is how many times a failed post is retried (transient errors only).
	PostRetries int
	// RetryBackoff is the wait before the first retry; it doubles each time. A rate limit
	// waits as long as Slack says instead.
	RetryBackoff time.Duration

	once    sync.Once
	turns   relaykit.TurnQueue[inboundWork]
	guard   *relaykit.LoopGuard
	replies relaykit.Replies
	busy    relaykit.Throttle
	names   nameCache
	// told is who got NoticeRestarted while this server stops.
	told relaykit.Told
}

type inboundWork struct {
	target models.SlackBindingTarget
	msg    Message
	// agent: another app's bot wrote it.
	agent bool
}

func (s *Service) defaults() { s.once.Do(s.setDefaults) }

func (s *Service) setDefaults() {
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
	// A thread's mentions batch together, and so do the channel's top-level ones (thread "").
	s.turns.Place = func(w inboundWork) string { return w.target.Binding.ID.String() + "/" + w.msg.ThreadTS }
	s.turns.Run = s.runInbound
	s.turns.Logger = s.Logger
	s.turns.Left = s.expectNotice
	s.guard = s.Policy.Guard()
	s.replies.TTL = s.TurnTimeout
	s.busy.Every = busyNoticeEvery
	s.names.ttl = 10 * time.Minute
}

// HandleEvent is called for every Events API payload an app's Socket Mode connection delivers.
// It returns at once; an accepted mention starts a turn, or, while one runs in the relay
// thread, waits with the other mentions of its thread to be answered together.
func (s *Service) HandleEvent(ctx context.Context, app models.SlackAppCredentials, cb EventCallback) {
	s.defaults()
	_, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	if cb.Type != "event_callback" || (cb.TeamID != "" && cb.TeamID != app.TeamID) || (cb.AppID != "" && cb.AppID != app.AppID) {
		return
	}
	log := s.Logger.With(zap.String("slack_app_id", app.ID.String()))
	switch cb.EventType() {
	case "message":
		var m Message
		if json.Unmarshal(cb.Event, &m) == nil {
			s.handleMessage(ctx, app, m)
		}
	case "channel_rename", "group_rename":
		var ev struct {
			Channel ChannelRef `json:"channel"`
		}
		if json.Unmarshal(cb.Event, &ev) == nil && ev.Channel.ID != "" {
			if err := s.Store.RenameSlackChannel(ctx, app.ID, ev.Channel.ID, ev.Channel.Name); err != nil {
				log.Warn("slack relay: record channel rename", zap.Error(err))
			}
		}
	case "channel_left", "group_left":
		var ev struct {
			Channel string `json:"channel"`
		}
		if json.Unmarshal(cb.Event, &ev) == nil && ev.Channel != "" {
			if err := s.Store.BreakSlackChannel(ctx, app.ID, ev.Channel, RemovedFromChannel); err != nil {
				log.Warn("slack relay: record removal from channel", zap.Error(err))
			}
		}
	case "tokens_revoked":
		var ev struct {
			Tokens struct {
				Bot []string `json:"bot"`
			} `json:"tokens"`
		}
		if json.Unmarshal(cb.Event, &ev) != nil || len(ev.Tokens.Bot) == 0 {
			return // only user tokens, which the relay does not hold
		}
		fallthrough
	case "app_uninstalled":
		if err := s.Store.SetSlackAppState(ctx, app.ID, models.SlackAppInvalidToken, AppUninstalledError); err != nil {
			log.Warn("slack relay: record uninstall", zap.Error(err))
		}
	}
}

// handleMessage applies the trigger rules to a message and queues an accepted mention.
func (s *Service) handleMessage(ctx context.Context, app models.SlackAppCredentials, m Message) {
	if m.Channel == "" {
		return
	}
	target, err := s.Store.FindSlackBindingTarget(ctx, app.ID, m.Channel)
	if err != nil || target == nil {
		return // not a bound channel
	}
	agent, ok := s.admits(ctx, *target, m)
	if !ok || !s.threadOpen(ctx, *target) {
		return
	}
	if agent && s.guard.Closed(target.Binding.ID, s.lastInbound(ctx, target.Binding.ID)) {
		// Past the loop guard's cap: dropped now, so it takes no place from people in the queue.
		s.Logger.Info("slack relay: loop guard: too many agent turns in a row; dropping mention",
			zap.String("binding_id", target.Binding.ID.String()), zap.String("ts", m.TS))
		return
	}
	w := inboundWork{target: *target, msg: m, agent: agent}
	if s.turns.Enqueue(ctx, target.Binding.ChatID, w) {
		return
	}
	if s.turns.Closed() {
		s.leave(ctx, []inboundWork{w}) // the server is stopping
		return
	}
	s.Logger.Warn("slack relay: queue full; dropping mention",
		zap.String("binding_id", target.Binding.ID.String()), zap.String("ts", m.TS))
	// Never to an agent: a notice it answers would feed the flood.
	if !agent && s.busy.Due(target.Binding.ID) {
		relaykit.Go(s.Logger, "a Slack notice", func() {
			s.notice(context.WithoutCancel(ctx), target.Binding.ID, m.ThreadRoot(), NoticeBusy)
		})
	}
}

// admits applies the trigger rules to a message on a binding: something someone wrote in the
// bound channel, newer than the binding, not the persona's own nor an integration's, from
// someone the lists allow, that mentions the persona or continues a thread with it, and not
// from another app's bot unless the binding answers agents. It reports whether the author is
// a bot. The bound thread is checked apart (threadOpen).
func (s *Service) admits(ctx context.Context, t models.SlackBindingTarget, m Message) (agent, ok bool) {
	b, app := t.Binding, t.App
	if !m.IsPlain() || m.Channel != b.ChannelID {
		return false, false
	}
	if m.User == app.BotUserID || (app.BotID != "" && m.BotID == app.BotID) {
		return false, false // the persona's own
	}
	if m.SentThrough(app.AppID, app.BotUserID) {
		// Posted as a person through the persona's app, as its Slack connector does with the
		// owner's token. The footer Slack adds tags the persona, which would answer itself.
		s.Logger.Info("slack relay: ignoring a message sent through the persona's own app",
			zap.String("binding_id", b.ID.String()), zap.String("ts", m.TS),
			zap.Bool("has_app_id", m.AppID != ""), zap.Bool("has_bot_id", m.BotID != ""))
		return false, false
	}
	if m.User == "" {
		return false, false // an incoming webhook or another integration: nobody to answer
	}
	if !b.InboundEnabled || !t.Live() {
		return false, false
	}
	if m.Time().Before(b.CreatedAt.Add(-bindingSkew)) {
		return false, false // said before the channel was bound
	}
	if !relaykit.Allowed(m.User, b.AllowUserIDs, b.DenyUserIDs) {
		return false, false
	}
	if !m.MentionsUser(app.BotUserID) {
		if !m.InThread() {
			return false, false
		}
		ok, err := s.Store.SlackThreadContinues(ctx, b.ID, m.ThreadTS, m.User)
		if err != nil || !ok {
			return false, false
		}
	}
	if m.FromBot() && !b.AnswerAgents {
		return true, false
	}
	return m.FromBot(), true
}

// threadOpen is the fail-closed check on the bound thread (relaykit.ThreadOpen).
func (s *Service) threadOpen(ctx context.Context, t models.SlackBindingTarget) bool {
	b := t.Binding
	chat, err := s.Store.GetChat(ctx, t.App.OwnerID, b.ChatID)
	open := relaykit.ThreadOpen(relaykit.Gate{
		Chat: chat, ChatErr: err,
		PersonaErr:   s.Store.CheckRelayPersona(ctx, t.App.OwnerID, t.App.PersonalityID),
		Acknowledged: b.AllowUnrestricted, Broken: b.Status == models.SlackBindingBroken, LastError: b.LastError,
		Warning: UnrestrictedWarning, DeletedError: ThreadDeletedError,
		MarkBroken: func(reason string) {
			_ = s.Store.SetSlackBindingStatus(ctx, b.ID, models.SlackBindingBroken, reason)
		},
		SetLastError: func(msg string) { _ = s.Store.SetSlackBindingStatus(ctx, b.ID, b.Status, msg) },
		Withdraw: func() {
			if err := s.Store.WithdrawSlackBindingAcknowledgement(ctx, b.ID); err != nil {
				s.Logger.Warn("slack relay: could not withdraw a stale acknowledgement",
					zap.String("binding_id", b.ID.String()), zap.Error(err))
			}
		},
	})
	if !open {
		s.Logger.Warn("slack relay: bound thread is missing, or not sandboxed and not acknowledged; dropping mention",
			zap.String("binding_id", b.ID.String()), zap.String("chat_id", b.ChatID.String()), zap.Error(err))
	}
	return open
}

// OnReply is the reply hook: it posts a finished reply when the turn came from Slack (into the
// thread it came from) or when a post was requested for the chat (the composer toggle or the
// post_to_slack tool).
func (s *Service) OnReply(ctx context.Context, ev replyhook.Event) {
	s.defaults()
	ctx, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		// Too late to post. The next server posts a reply to someone in Slack (Recover). A post the
		// owner asked for is lost, but not left to go out with a later reply they did not mean.
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		if _, err := s.Store.ConsumeSlackPendingPosts(record, ev.UserID, ev.ChatID); err != nil {
			s.Logger.Warn("slack relay: drop pending posts", zap.Error(err))
		}
		return
	}
	defer end()
	postedTo := map[uuid.UUID]bool{}

	if ev.TriggerMessageID != nil {
		inbound, err := s.Store.FindInboundSlackLink(ctx, *ev.TriggerMessageID)
		if err != nil {
			s.Logger.Warn("slack relay: find inbound link", zap.Error(err))
		}
		if inbound != nil {
			s.postInboundReply(ctx, inbound, ev, postedTo)
		} else if err == nil && s.turns.Active(ev.ChatID) {
			s.replies.KeepOrphan(ev)
			// runInbound attaches the link right after the turn starts, then takes any orphan.
			// If it attached between the lookup above and KeepOrphan, look once more.
			if again, err := s.Store.FindInboundSlackLink(ctx, *ev.TriggerMessageID); err == nil && again != nil {
				if _, mine := s.replies.TakeOrphan(*ev.TriggerMessageID); mine {
					s.postInboundReply(ctx, again, ev, postedTo)
				}
			}
		}
	}

	bindings, err := s.Store.ConsumeSlackPendingPosts(ctx, ev.UserID, ev.ChatID)
	if err != nil {
		s.Logger.Warn("slack relay: pending posts", zap.Error(err))
		return
	}
	for _, id := range bindings {
		if postedTo[id] {
			continue
		}
		target, err := s.Store.GetSlackBindingTarget(ctx, id)
		if err != nil {
			relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrSlackBindingNotFound, id, ev.MessageID)
			continue
		}
		if target.App.OwnerID != ev.UserID {
			continue
		}
		s.post(ctx, *target, ev.MessageID, "", nil)
	}
}

// postInboundReply posts a finished reply into the thread its inbound link came from.
func (s *Service) postInboundReply(ctx context.Context, inbound *models.SlackMessageLink, ev replyhook.Event, postedTo map[uuid.UUID]bool) {
	if !s.replies.Answer(*ev.TriggerMessageID) {
		postedTo[inbound.BindingID] = true // whoever asked was told to ask again (cutOff)
		return
	}
	if target, err := s.Store.GetSlackBindingTarget(ctx, inbound.BindingID); err != nil {
		relaykit.LogUnreadBinding(s.Logger, err, datastore.ErrSlackBindingNotFound, inbound.BindingID, ev.MessageID)
	} else {
		if !target.Live() {
			// Kept in the app. Settled, or the next server would post it once the channel is back on.
			if err := s.Store.SettleSlackTurn(ctx, *ev.TriggerMessageID); err != nil {
				s.Logger.Warn("slack relay: settle a turn whose reply is kept back", zap.Error(err))
			}
		}
		linkID := inbound.ID
		s.post(ctx, *target, ev.MessageID, inbound.ThreadTS, &linkID)
		postedTo[target.Binding.ID] = true
	}
	s.replies.Release(*ev.TriggerMessageID)
}

// post sends one saved reply to a binding's channel, at most once (the outbound link is the
// record): into threadTS, or, when it is "", as a new message with any further parts and files
// in its thread. Transient failures are retried; Slack refusing the token or the channel is
// recorded on the app or binding. A post that failed and certainly left no message may be claimed
// by a later call, which sends the parts still missing; one Slack may have taken stays claimed.
func (s *Service) post(ctx context.Context, t models.SlackBindingTarget, messageID uuid.UUID, threadTS string, replyToLink *uuid.UUID) {
	s.defaults()
	b, app := t.Binding, t.App
	log := s.Logger.With(zap.String("binding_id", b.ID.String()), zap.String("message_id", messageID.String()))
	if !t.Live() {
		// Paused or broken since the post was asked for: a pause also stops replies already
		// armed or in flight.
		log.Info("slack relay: binding not live; not posting")
		return
	}
	link, created, err := s.Store.StartOutboundSlackLink(ctx, b.ID, messageID, threadTS, replyToLink)
	if err != nil {
		log.Error("slack relay: start outbound", zap.Error(err))
		return
	}
	if !created {
		log.Info("slack relay: reply already claimed for this channel; not posting it again",
			zap.String("link_id", link.ID.String()), zap.String("status", string(link.Status)))
		return
	}
	reply, err := s.Store.GetChatMessage(ctx, app.OwnerID, messageID)
	if err != nil {
		log.Error("slack relay: read reply", zap.Error(err))
		record, cancel := relaykit.RecordContext(ctx)
		defer cancel()
		_ = s.Store.FinishOutboundSlackLink(record, link.ID, "", link.PostedTS, err)
		return
	}

	files, skipped := relaykit.LoadReplyFiles(ctx, s.Files, reply, MaxReplyFiles, MaxReplyBytes, log)
	text := ToMrkdwn(relaykit.ReplyText(reply))
	if len(skipped) > 0 {
		text = strings.TrimRight(text, "\n") + "\n\n_" + escapeMrkdwn(skippedNote(skipped)) + "_"
	}
	parts := relaykit.SplitText(text, MaxMessageRunes)
	if len(parts) == 0 && len(files) == 0 {
		_ = s.Store.FinishOutboundSlackLink(ctx, link.ID, "", link.PostedTS, nil)
		return
	}

	thread := threadTS
	posted := link.PostedTS // by an earlier claim that failed partway
	if len(posted) > 0 {
		thread = link.ThreadTS
	}
	for i := len(posted); i < len(parts); i++ {
		var ts string
		ts, err = s.postPart(ctx, app.BotToken, b.ChannelID, thread, parts[i], link.ID.String()+"/"+strconv.Itoa(i), log)
		if err != nil {
			break
		}
		posted = append(posted, ts)
		if thread == "" {
			thread = ts // the rest goes in the first part's thread
		}
		if i < len(parts)-1 || len(files) > 0 {
			// People answer this part while the rest goes out (SlackThreadContinues).
			record, cancel := relaykit.RecordContext(ctx)
			rerr := s.Store.RecordSlackPartsPosted(record, link.ID, thread, posted)
			cancel()
			if rerr != nil {
				log.Warn("slack relay: record a posted part", zap.Error(rerr))
			}
		}
	}
	if err == nil {
		ferr := s.postFiles(ctx, app.BotToken, b.ChannelID, thread, files, link.ID, log)
		if len(parts) == 0 {
			err = ferr // the files were the whole reply
		}
	}
	record, cancel := relaykit.RecordContext(ctx)
	defer cancel()
	if ferr := s.Store.FinishOutboundSlackLink(record, link.ID, thread, posted, err); ferr != nil {
		log.Error("slack relay: finish outbound", zap.Error(ferr))
	}
	s.recordPostError(ctx, t, err)
	if err == nil {
		_ = s.Store.TouchSlackBinding(ctx, b.ID)
	} else {
		log.Warn("slack relay: post failed", zap.Error(err))
	}
}

// postFiles posts a reply's files into thread, and names those that failed in a note there. It
// returns an error when none of them was posted.
func (s *Service) postFiles(ctx context.Context, token, channel, thread string, files []relaykit.ReplyFile, linkID uuid.UUID, log *zap.Logger) error {
	var failed []string
	var errs []error
	for _, f := range files {
		if err := s.postFile(ctx, token, channel, thread, f); err != nil {
			log.Warn("slack relay: post reply file", zap.String("file", f.Name), zap.Error(err))
			failed, errs = append(failed, f.Name), append(errs, err)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	note := "_" + escapeMrkdwn(skippedNote(failed)) + "_"
	if _, err := s.postPart(ctx, token, channel, thread, note, linkID.String()+"/files", log); err != nil {
		log.Warn("slack relay: say which files were not posted", zap.Error(err))
	}
	if len(failed) < len(files) {
		return nil
	}
	return errors.Join(errs...)
}

// postFile uploads one file and shares it in thread, retrying transient failures. Slack cannot be
// asked whether a share whose answer was lost went through, and a second one would show the file
// twice, so only a share that was certainly not taken is tried again.
func (s *Service) postFile(ctx context.Context, token, channel, thread string, f relaykit.ReplyFile) error {
	id, err := s.withRetry(ctx, func() (string, error) { return s.Slack.UploadFile(ctx, token, f.Name, f.Data) })
	if err != nil {
		return err
	}
	var lost error
	_, err = s.withRetry(ctx, func() (string, error) {
		err := s.Slack.ShareFile(ctx, token, channel, thread, id, f.Name)
		if err != nil && !notTaken(err) {
			lost = relaykit.Unconfirmed(err, true)
			return "", nil
		}
		return "", err
	})
	return errors.Join(err, lost)
}

// postPart posts one part of a reply under key, retrying transient failures. chat.postMessage
// has no way to refuse a repeat, so after a failure that leaves open whether Slack took the
// message (a timeout, a 5xx) the channel is searched for key before posting again. When the
// search fails too, the part is posted: a possible repeat is better than a lost reply. The error
// says when Slack may have taken the part all the same (relaykit.Unconfirmed).
func (s *Service) postPart(ctx context.Context, token, channel, thread, text, key string, log *zap.Logger) (string, error) {
	started, unsure := time.Now(), false
	ts, err := s.withRetry(ctx, func() (string, error) {
		if unsure {
			ts, err := s.Slack.FindPosted(ctx, token, channel, thread, key, started)
			if err != nil {
				log.Warn("slack relay: could not check for a post whose answer was lost; posting again", zap.Error(err))
			} else if ts != "" {
				log.Info("slack relay: an earlier attempt had posted this part", zap.String("ts", ts))
				return ts, nil
			}
		}
		ts, err := s.Slack.PostMessage(ctx, token, channel, thread, text, key)
		unsure = unsure || err != nil && !notTaken(err)
		return ts, err
	})
	return ts, relaykit.Unconfirmed(err, unsure)
}

// withRetry runs a call, retrying transient failures: after Slack's Retry-After for a rate
// limit, with doubling backoff otherwise.
func (s *Service) withRetry(ctx context.Context, call func() (string, error)) (string, error) {
	backoff := s.RetryBackoff
	for attempt := 0; ; attempt++ {
		out, err := call()
		if err == nil || attempt >= s.PostRetries || !IsTransient(err) {
			return out, err
		}
		wait := backoff
		var slackErr *Error
		if errors.As(err, &slackErr) && slackErr.RetryAfter > 0 {
			wait = slackErr.RetryAfter
		} else {
			backoff *= 2
		}
		if !relaykit.SleepCtx(ctx, wait) {
			return out, err
		}
	}
}

// recordPostError marks the app or binding when Slack refused the post for good, so the app
// can say why replies stop arriving. Transient failures leave both alone.
func (s *Service) recordPostError(ctx context.Context, t models.SlackBindingTarget, err error) {
	switch {
	case err == nil:
	case IsAuthError(err):
		_ = s.Store.SetSlackAppState(ctx, t.App.ID, models.SlackAppInvalidToken, invalidBotToken(err))
	case IsChannelError(err):
		_ = s.Store.SetSlackBindingStatus(ctx, t.Binding.ID, models.SlackBindingBroken,
			"Slack refused the persona's message in this channel ("+codeOf(err)+"). Check the app is in the channel, then reactivate.")
	}
}

func invalidBotToken(err error) string { return fmt.Sprintf(invalidBotTokenMessage, codeOf(err)) }

// notice posts a short reply in a thread; a failure is not retried. It reports whether the notice
// is there, or may be.
func (s *Service) notice(ctx context.Context, bindingID uuid.UUID, threadTS, text string) bool {
	// Read again first: a notice can come long after the turn started, and nothing is posted
	// once the app is paused or its tokens refused, or the binding broken.
	t, err := s.Store.GetSlackBindingTarget(ctx, bindingID)
	if err != nil || t == nil || !t.Live() {
		return false
	}
	_, err = s.Slack.PostMessage(ctx, t.App.BotToken, t.Binding.ChannelID, threadTS, escapeMrkdwn(text), "")
	if err != nil {
		s.Logger.Debug("slack relay: notice failed", zap.Error(err))
	}
	return err == nil || !notTaken(err)
}

// skippedNote names the reply's files that were not posted.
func skippedNote(names []string) string { return relaykit.SkippedNote("Slack", names) }

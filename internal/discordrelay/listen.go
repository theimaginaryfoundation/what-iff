package discordrelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// Listening: in a channel whose binding listens (DiscordBinding.Listen), the bot joins a
// conversation without being tagged or named. Untagged messages there are kept in memory (never
// saved) as the place's conversation. After a lull, one check asks the account's simple
// background model whether the persona has something to add: on JOIN the conversation is
// answered as one batch of tags would be (and saved like them); on WAIT nothing happens and the
// conversation stays for the next check. Each check uses one of the binding's daily checks
// (ListenDailyChecks), so a busy channel cannot run up the bill.

// ListenTiming paces listening (WhyNott's timing); zero fields take the defaults in setDefaults.
type ListenTiming struct {
	// Recent is how long after the bot last posted in a place the conversation counts as one it
	// is part of (10 minutes).
	Recent time.Duration
	// LullRecent and MaxRecent: while recent, a check runs once the place has been quiet for
	// LullRecent (10 s), or at the latest MaxRecent (30 s) after the first message it has not
	// yet checked.
	LullRecent, MaxRecent time.Duration
	// LullQuiet and MaxQuiet: the same otherwise (30 s, 3 minutes).
	LullQuiet, MaxQuiet time.Duration
	// Gap is the least time between two checks in a place the bot has not posted in recently
	// (2 minutes).
	Gap time.Duration
	// Keep is how long a heard message stays in the conversation a check reads (30 minutes).
	Keep time.Duration
}

// listenHeardMax is the most messages kept per place for listening.
const listenHeardMax = 20

// listenMaxTokens caps the decision's reply: one word, with room for a reasoning model's
// thinking before it.
const listenMaxTokens = 512

// listenChannelsTTL is how long the relay trusts a bot's cached listening channels, so turning
// listening on or off takes effect within a minute.
const listenChannelsTTL = time.Minute

// listenInstructions are the decision's instructions; %s is the persona's names.
const listenInstructions = `You decide whether a persona joins a conversation in a Discord channel. The persona goes by: %s.
Below are the channel's latest messages, oldest first. None of them tagged the persona.
Join only when the persona has something useful or welcome to add: a question it can answer, a topic it is already part of, a moment where staying quiet would be odd.
Wait when people are talking among themselves, when the conversation does not need the persona, or when it is winding down.
Answer with exactly one word: JOIN or WAIT.`

// setListenDefaults fills unset listening timings (WhyNott's).
func (s *Service) setListenDefaults() {
	t := &s.Listening
	for _, d := range []struct {
		field *time.Duration
		value time.Duration
	}{
		{&t.Recent, 10 * time.Minute}, {&t.LullRecent, 10 * time.Second}, {&t.MaxRecent, 30 * time.Second},
		{&t.LullQuiet, 30 * time.Second}, {&t.MaxQuiet, 3 * time.Minute}, {&t.Gap, 2 * time.Minute}, {&t.Keep, 30 * time.Minute},
	} {
		if *d.field <= 0 {
			*d.field = d.value
		}
	}
}

// listenNote opens a turn the persona joined on its own, so it knows nobody addressed it.
const listenNote = "(Relay note: nobody tagged you. These are the channel's latest messages, and you chose to join the conversation. " +
	"Write one message to the channel. It is posted as an ordinary message, not a reply, so address anyone by name.)"

// listenTagNote opens a turn where someone addressed the persona after a conversation it
// overheard; %d is the number of messages.
const listenTagNote = "(Relay note: %d messages. " + listenTagMark + "the channel's " +
	"conversation since you last spoke, which nobody addressed to you. Write one reply, mainly to the last message, using the conversation for context. " +
	"It is posted as a reply to the last message, so address anyone else by name.)"

// listenTagMark is how a saved turn shows that it opened with listenTagNote (askersOfTurn).
const listenTagMark = "The last one addressed you, and so may others that tag or name you; the rest are "

// listenPlace is one place's conversation: a bound channel, or a Discord thread inside it.
type listenPlace struct {
	heard []heardMessage
	// first is when the oldest message not yet checked arrived (zero: none waits).
	first     time.Time
	lastCheck time.Time
	checking  bool
	timer     *time.Timer
	// seq numbers the timers, so one that fired just as it was replaced does nothing; gen
	// changes when a turn for the place is queued or the bot posts there (answeredIn, spokeIn), so
	// a check running meanwhile is dropped.
	seq, gen int
}

type heardMessage struct {
	work inboundWork
	at   time.Time
}

// placeKey names a binding's place: the bound channel or a Discord thread inside it. Turns
// batch by it too (TurnQueue.Place).
func placeKey(bindingID uuid.UUID, channelID string) string {
	return bindingID.String() + "/" + channelID
}

// hear keeps an untagged message for listening, when the bot listens in its channel. Messages in
// other channels cost no database read (the listening channels are cached per bot).
func (s *Service) hear(ctx context.Context, botID uuid.UUID, botUserID string, msg InboundMessage) {
	if s.Background == nil || botUserID == "" || msg.WebhookID != "" || msg.AuthorID == botUserID ||
		(strings.TrimSpace(msg.Content) == "" && len(msg.Attachments) == 0) {
		return
	}
	if !slices.Contains(s.listenChannels.get(ctx, botID, s.Logger), msg.BindingChannelID()) {
		return
	}
	target, err := s.Store.FindDiscordBindingTarget(ctx, botID, msg.BindingChannelID())
	if err != nil {
		return
	}
	s.hearIn(ctx, *target, msg)
}

// hearIn keeps msg in its place's conversation when the binding listens and would answer its
// author, and arms the place's check.
func (s *Service) hearIn(ctx context.Context, target models.DiscordBindingTarget, msg InboundMessage) {
	b := target.Binding
	if s.Background == nil || !b.Listen || !b.InboundEnabled || !target.Live() ||
		(msg.AuthorIsBot && !b.AnswerAgents) || !Allowed(msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
		return
	}
	key := placeKey(b.ID, msg.ChannelID)
	now := time.Now()
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	// The gateway hands events over at once, so an edit or delete can be handled before this.
	c := s.edits.latest(target.Bot.ID, msg.ID)
	if c.deleted {
		return
	}
	if c.edited.After(msg.EditedAt) {
		msg.Content, msg.EditedAt = c.content, c.edited
	}
	if s.listening == nil {
		s.listening = map[string]*listenPlace{}
	}
	p, ok := s.listening[key]
	if !ok {
		p = &listenPlace{}
		s.listening[key] = p
	}
	p.heard = s.unexpired(p.heard, now)
	p.heard = append(p.heard, heardMessage{work: inboundWork{target: target, msg: msg, reason: TriggerListen}, at: now})
	if len(p.heard) > listenHeardMax {
		p.heard = p.heard[len(p.heard)-listenHeardMax:]
	}
	// A file posted without a word is kept for whoever asks about it, but is not worth a check of
	// its own: the check reads only text.
	if p.first.IsZero() && strings.TrimSpace(msg.Content) != "" {
		p.first = now
	}
	if p.first.IsZero() {
		s.settleListen(ctx, key, p, now)
		return
	}
	s.armListen(ctx, key, p, now)
}

// queueTogether queues a place's works as one batch and takes answered, what the turn covers, out
// of its conversation. Overheard works are marked first, so an edit or delete while they wait
// changes them in the queue. It reports false when the queue is full. Call it under listenMu.
func (s *Service) queueTogether(ctx context.Context, key string, works, answered []inboundWork) bool {
	target := works[0].target
	s.edits.markOverheard(target.Bot.ID, works)
	if s.turns.EnqueueTogether(ctx, target.Binding.ChatID, works) {
		s.answeredIn(key, answered)
		return true
	}
	for _, w := range works {
		s.edits.forgetTagged(target.Bot.ID, w.msg.ID)
	}
	return false
}

// changeHeard makes a change in Discord to messages still in the place's conversation: a deleted
// one leaves it, and an edited one reads as it does now.
func (s *Service) changeHeard(key string, c change, ids ...string) {
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	p, ok := s.listening[key]
	if !ok {
		return
	}
	if c.deleted {
		p.heard = slices.DeleteFunc(p.heard, func(h heardMessage) bool { return slices.Contains(ids, h.work.msg.ID) })
		// With nothing left that was said since the last check, another would ask the same again.
		if !slices.ContainsFunc(p.heard, func(h heardMessage) bool {
			return h.at.After(p.lastCheck) && strings.TrimSpace(h.work.msg.Content) != ""
		}) {
			p.first = time.Time{}
		}
		return
	}
	for i := range p.heard {
		// Edits can be handled out of order: an older one never replaces a newer.
		if m := &p.heard[i].work.msg; slices.Contains(ids, m.ID) && c.edited.After(m.EditedAt) {
			m.Content, m.EditedAt = c.content, c.edited
		}
	}
}

// answeredIn records that a turn for the place was queued (a tag's, which took the conversation
// along, or a JOIN's): what it answers leaves the conversation, and a check running there is
// dropped. No check runs while the turn is queued or running (TurnQueue.Busy); placeDone re-arms
// the place when it ends. Call it under listenMu.
func (s *Service) answeredIn(key string, answered []inboundWork) {
	p, ok := s.listening[key]
	if !ok {
		return
	}
	p.gen++
	p.heard = slices.DeleteFunc(p.heard, func(h heardMessage) bool {
		return slices.ContainsFunc(answered, func(w inboundWork) bool { return w.msg.ID == h.work.msg.ID })
	})
	if len(p.heard) == 0 {
		p.first = time.Time{}
	}
}

// placeDone runs when a place's turn ends, however it ended: a conversation heard during it gets
// its check, after the lull.
func (s *Service) placeDone(ctx context.Context, key string) {
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	p, ok := s.listening[key]
	if !ok || p.checking {
		return
	}
	if !p.first.IsZero() {
		s.armListen(ctx, key, p, time.Now())
		return
	}
	s.settleListen(ctx, key, p, time.Now())
}

// unexpired is heard without the messages older than ListenTiming.Keep.
func (s *Service) unexpired(heard []heardMessage, now time.Time) []heardMessage {
	return slices.DeleteFunc(heard, func(h heardMessage) bool { return now.Sub(h.at) > s.Listening.Keep })
}

// armListen sets the place's timer for its next check, after the lull. Call it under listenMu.
func (s *Service) armListen(ctx context.Context, key string, p *listenPlace, now time.Time) {
	t := s.Listening
	recent := now.Sub(s.spoke[key]) < t.Recent
	lull, most := t.LullQuiet, t.MaxQuiet
	if recent {
		lull, most = t.LullRecent, t.MaxRecent
	}
	at := now.Add(lull)
	if latest := p.first.Add(most); latest.Before(at) {
		at = latest
	}
	if earliest := p.lastCheck.Add(t.Gap); !recent && at.Before(earliest) {
		at = earliest
	}
	s.setListenTimer(ctx, key, p, at.Sub(now))
}

// settleListen leaves a place with nothing to check: it is removed when it keeps no message, and
// otherwise its timer is set to drop the oldest one when it expires. Call it under listenMu.
func (s *Service) settleListen(ctx context.Context, key string, p *listenPlace, now time.Time) {
	if len(p.heard) == 0 {
		if p.timer != nil {
			p.timer.Stop()
		}
		if s.listening[key] == p {
			delete(s.listening, key)
		}
		return
	}
	s.setListenTimer(ctx, key, p, p.heard[0].at.Add(s.Listening.Keep).Sub(now))
}

// setListenTimer replaces the place's timer. Call it under listenMu.
func (s *Service) setListenTimer(ctx context.Context, key string, p *listenPlace, after time.Duration) {
	if p.timer != nil {
		p.timer.Stop()
	}
	p.seq++
	seq := p.seq
	p.timer = time.AfterFunc(after, func() {
		defer relaykit.Recover(s.Logger, "a Discord listening check")
		s.checkListen(ctx, key, p, seq)
	})
}

// checkListen runs when a place's timer fires: a check of whether the persona joins its
// conversation when messages wait, otherwise a sweep of the expired ones. Messages heard during
// the check stay for the next one.
func (s *Service) checkListen(ctx context.Context, key string, p *listenPlace, seq int) {
	heard, gen := s.startCheck(ctx, key, p, seq)
	if len(heard) == 0 {
		return
	}
	join := s.decideListen(ctx, heard)

	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	p.checking = false
	// A tag queued, or the bot posting, while the check ran answered the place (gen changed):
	// joining now would reply twice. The queue is taken under listenMu, as a tag's is, so a tag
	// cannot slip in between this test and the enqueue.
	if join != nil && p.gen == gen && s.connected(join[0].target.Bot.ID) {
		if s.queueTogether(ctx, key, join, heard) {
			// The JOIN's turn is queued: placeDone takes over when it ends.
			if p.timer != nil {
				p.timer.Stop()
			}
			return
		}
		s.Logger.Warn("discord relay: could not queue a listening turn", zap.String("binding_id", join[0].target.Binding.ID.String()))
	}
	if !p.first.IsZero() {
		s.armListen(ctx, key, p, time.Now())
		return
	}
	s.settleListen(ctx, key, p, time.Now())
}

// startCheck marks the place as being checked and returns its conversation, with the place's gen
// as it is now. It returns none when there is nothing to check.
func (s *Service) startCheck(ctx context.Context, key string, p *listenPlace, seq int) (heard []inboundWork, gen int) {
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	if s.listening[key] != p || seq != p.seq || p.checking {
		// A removed place, a replaced timer, or a check is running (it re-arms when done).
		return nil, 0
	}
	now := time.Now()
	p.heard = s.unexpired(p.heard, now)
	if p.first.IsZero() || len(p.heard) == 0 {
		p.first = time.Time{}
		s.settleListen(ctx, key, p, now)
		return nil, 0
	}
	if s.turns.Busy(p.heard[len(p.heard)-1].work.target.Binding.ChatID, key) {
		// A turn for this place is queued or running: its reply may answer the conversation, and a
		// JOIN now would land behind it. placeDone re-arms the place when it ends; this retry
		// covers a timer that fires in the moment between placeDone and the queue marking the
		// turn done.
		s.setListenTimer(ctx, key, p, s.Listening.LullRecent)
		return nil, 0
	}
	p.checking, p.first, p.lastCheck = true, time.Time{}, now
	for _, h := range p.heard {
		heard = append(heard, h.work)
	}
	return heard, p.gen
}

// decideListen checks the binding and thread as they are now, takes one of the day's checks and
// asks the simple background model. It returns the conversation to answer on JOIN, else nil.
func (s *Service) decideListen(ctx context.Context, heard []inboundWork) []inboundWork {
	// Here too, not only in the timer: the place has to be told that its check is over.
	defer relaykit.Recover(s.Logger, "a Discord listening decision")
	newest := heard[len(heard)-1]
	log := s.Logger.With(zap.String("binding_id", newest.target.Binding.ID.String()))
	fresh, err := s.Store.GetDiscordBindingTarget(ctx, newest.target.Binding.ID)
	if err != nil || fresh == nil || !fresh.Binding.Listen || !fresh.Binding.InboundEnabled ||
		!fresh.Live() || !s.threadOpen(ctx, *fresh) {
		return nil
	}
	b, bot := fresh.Binding, fresh.Bot
	var join []inboundWork
	for _, w := range heard {
		// Messages heard while the binding pointed at another thread belong to that thread.
		if w.target.Binding.ChatID != b.ChatID || (w.msg.AuthorIsBot && !b.AnswerAgents) || !Allowed(w.msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
			continue
		}
		w.target = *fresh
		join = append(join, w)
	}
	if len(join) == 0 {
		return nil
	}
	// A conversation another bot spoke last, past the loop guard's cap, is not checked: the turn
	// would be dropped anyway, and the check would cost a call.
	if join[len(join)-1].msg.AuthorIsBot && s.guard.Closed(b.ID, s.lastInbound(ctx, b.ID)) {
		return nil
	}
	// The bot's connection closed, or another instance leads it now: the check would be spent on
	// a decision this instance must not act on.
	if ctx.Err() != nil || !s.connected(bot.ID) {
		return nil
	}
	ok, err := s.Store.UseDiscordListenCheck(ctx, b.ID, time.Now().UTC().Format(time.DateOnly))
	if err != nil {
		log.Warn("discord relay: use a listening check", zap.Error(err))
		return nil
	}
	if !ok {
		log.Info("discord relay: the channel's listening checks for today are used up")
		return nil
	}

	names := append(slices.Clone(newest.msg.BotNames), s.storedNames(ctx, bot.ID)...)
	msgs := make([]InboundMessage, len(join))
	for i, w := range join {
		msgs[i] = w.msg
	}
	answer, err := s.Background.CallSimple(ctx, ListenDecisionCall(bot.OwnerID, names, msgs, bot.BotUserID, b.ChannelName))
	if err != nil {
		log.Warn("discord relay: listening check", zap.Error(err))
		return nil
	}
	if !saysJoin(answer) {
		return nil
	}
	log.Info("discord relay: joining the conversation", zap.Int("messages", len(join)))
	return join
}

// ListenDecisionCall is the background call that decides whether the persona, which goes by names,
// joins the conversation msgs. It is exported for cmd/prompt-evals, which measures the prompt on
// exactly this call.
func ListenDecisionCall(ownerID uuid.UUID, names []string, msgs []InboundMessage, botUserID, channelName string) models.BackgroundCall {
	names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return strings.TrimSpace(n) == "" })
	slices.Sort(names)
	lines := make([]string, len(msgs))
	for i, m := range msgs {
		lines[i] = PromptText(m, botUserID, channelName)
	}
	return models.BackgroundCall{
		UserID:          ownerID,
		Instructions:    fmt.Sprintf(listenInstructions, strings.Join(slices.Compact(names), ", ")),
		Input:           strings.Join(lines, "\n"),
		MaxOutputTokens: listenMaxTokens,
		Source:          TurnSource,
	}
}

// saysJoin reports whether a check's answer is the one word JOIN, in any capitals and give or take
// the punctuation or quotes a model may put around it. Anything else ("JOINING", a sentence) is a
// WAIT: staying quiet is the safe reading of an unclear answer.
func saysJoin(answer string) bool {
	word := strings.TrimFunc(answer, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) || r == '`' })
	return strings.EqualFold(word, "JOIN")
}

// heardIn is the place's unexpired conversation, for a tag's turn to take along as context
// (TriggerContext): only messages heard for the binding's current thread (chatID). Call it under
// listenMu.
func (s *Service) heardIn(key string, chatID uuid.UUID) []inboundWork {
	p, ok := s.listening[key]
	if !ok {
		return nil
	}
	p.heard = s.unexpired(p.heard, time.Now())
	var works []inboundWork
	for _, h := range p.heard {
		// Other bots' messages stay out: as context they would count toward the loop guard's cap
		// and could push the tag that carries them past it.
		if h.work.target.Binding.ChatID == chatID && !h.work.msg.AuthorIsBot {
			w := h.work
			w.reason = TriggerContext
			works = append(works, w)
		}
	}
	return works
}

// spokeIn records that the bot posted in a place: for a while it counts as part of the
// conversation there (ListenTiming.Recent), and a check running there is dropped. What was heard
// stays: the turn that posted removed what it answered (answeredIn), and anything said while it
// was typing still gets its check. Older records are dropped.
func (s *Service) spokeIn(bindingID uuid.UUID, channelID string) {
	key := placeKey(bindingID, channelID)
	now := time.Now()
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	if s.spoke == nil {
		s.spoke = map[string]time.Time{}
	}
	for k, at := range s.spoke {
		if now.Sub(at) >= s.Listening.Recent {
			delete(s.spoke, k)
		}
	}
	s.spoke[key] = now
	if p, ok := s.listening[key]; ok {
		p.gen++
	}
}

// connected reports whether this instance holds botID's gateway connection (Service.Connected).
func (s *Service) connected(botID uuid.UUID) bool {
	return s.Connected == nil || s.Connected(botID)
}

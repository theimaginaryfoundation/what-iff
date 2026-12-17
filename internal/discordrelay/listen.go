package discordrelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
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

// listenPlace is one place's conversation: a bound channel, or a Discord thread inside it.
type listenPlace struct {
	heard []heardMessage
	// first is when the oldest message not yet checked arrived (zero: none waits).
	first     time.Time
	lastCheck time.Time
	checking  bool
	timer     *time.Timer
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
	if s.Background == nil || botUserID == "" || msg.WebhookID != "" || msg.AuthorID == botUserID || strings.TrimSpace(msg.Content) == "" {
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
	if s.Background == nil || !b.Listen || !b.InboundEnabled || b.Status != models.DiscordBindingActive ||
		(msg.AuthorIsBot && !b.AnswerAgents) || !Allowed(msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
		return
	}
	key := placeKey(b.ID, msg.ChannelID)
	now := time.Now()
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	if s.listening == nil {
		s.listening = map[string]*listenPlace{}
	}
	p, ok := s.listening[key]
	if !ok {
		p = &listenPlace{}
		s.listening[key] = p
	}
	p.heard = slices.DeleteFunc(p.heard, func(h heardMessage) bool { return now.Sub(h.at) > s.Listening.Keep })
	p.heard = append(p.heard, heardMessage{work: inboundWork{target: target, msg: msg, reason: TriggerListen}, at: now})
	if len(p.heard) > listenHeardMax {
		p.heard = p.heard[len(p.heard)-listenHeardMax:]
	}
	if p.first.IsZero() {
		p.first = now
	}
	s.armListen(ctx, key, p, now)
}

// armListen (re)starts the place's check timer for the next lull. Call it under listenMu.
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
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(at.Sub(now), func() { s.checkListen(ctx, key) })
}

// checkListen runs a place's check: whether the persona joins its conversation. Messages heard
// during the check stay for the next one.
func (s *Service) checkListen(ctx context.Context, key string) {
	s.listenMu.Lock()
	p := s.listening[key]
	if p == nil || p.checking || p.first.IsZero() || len(p.heard) == 0 {
		// Nothing new since the last check, or a check is running (it re-arms when done).
		s.listenMu.Unlock()
		return
	}
	p.checking, p.first, p.lastCheck = true, time.Time{}, time.Now()
	heard := make([]inboundWork, len(p.heard))
	for i, h := range p.heard {
		heard[i] = h.work
	}
	s.listenMu.Unlock()

	join := s.decideListen(ctx, heard)

	s.listenMu.Lock()
	p.checking = false
	if join != nil {
		// What was answered leaves the conversation.
		p.heard = slices.DeleteFunc(p.heard, func(h heardMessage) bool {
			return slices.ContainsFunc(heard, func(w inboundWork) bool { return w.msg.ID == h.work.msg.ID })
		})
	}
	if !p.first.IsZero() {
		s.armListen(ctx, key, p, time.Now())
	}
	s.listenMu.Unlock()

	if join != nil && !s.turns.EnqueueTogether(ctx, join[0].target.Binding.ChatID, join) {
		s.Logger.Warn("discord relay: queue full; dropping a listening turn", zap.String("binding_id", join[0].target.Binding.ID.String()))
	}
}

// decideListen checks the binding and thread as they are now, takes one of the day's checks and
// asks the simple background model. It returns the conversation to answer on JOIN, else nil.
func (s *Service) decideListen(ctx context.Context, heard []inboundWork) []inboundWork {
	newest := heard[len(heard)-1]
	log := s.Logger.With(zap.String("binding_id", newest.target.Binding.ID.String()))
	fresh, err := s.Store.GetDiscordBindingTarget(ctx, newest.target.Binding.ID)
	if err != nil || fresh == nil || fresh.Binding.ChatID != newest.target.Binding.ChatID || !fresh.Binding.Listen ||
		!fresh.Binding.InboundEnabled || fresh.Binding.Status != models.DiscordBindingActive || !s.threadOpen(ctx, *fresh) {
		return nil
	}
	b, bot := fresh.Binding, fresh.Bot
	var join []inboundWork
	for _, w := range heard {
		if (w.msg.AuthorIsBot && !b.AnswerAgents) || !Allowed(w.msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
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
	names = slices.DeleteFunc(names, func(n string) bool { return strings.TrimSpace(n) == "" })
	slices.Sort(names)
	lines := make([]string, len(join))
	for i, w := range join {
		lines[i] = PromptText(w.msg, bot.BotUserID, b.ChannelName)
	}
	answer, err := s.Background.CallSimple(ctx, models.BackgroundCall{
		UserID:          bot.OwnerID,
		Instructions:    fmt.Sprintf(listenInstructions, strings.Join(slices.Compact(names), ", ")),
		Input:           strings.Join(lines, "\n"),
		MaxOutputTokens: listenMaxTokens,
		Source:          TurnSource,
	})
	if err != nil {
		log.Warn("discord relay: listening check", zap.Error(err))
		return nil
	}
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(answer)), "JOIN") {
		return nil
	}
	log.Info("discord relay: joining the conversation", zap.Int("messages", len(join)))
	return join
}

// spokeIn records that the bot posted in a place: the conversation heard there is answered, and
// for a while the bot counts as part of it (ListenTiming.Recent).
func (s *Service) spokeIn(bindingID uuid.UUID, channelID string) {
	key := placeKey(bindingID, channelID)
	s.listenMu.Lock()
	defer s.listenMu.Unlock()
	if s.spoke == nil {
		s.spoke = map[string]time.Time{}
	}
	s.spoke[key] = time.Now()
	s.forgetHeard(key)
}

// forgetHeard drops a place's conversation and its pending check. Call it under listenMu.
func (s *Service) forgetHeard(key string) {
	p, ok := s.listening[key]
	if !ok {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	p.heard, p.first = nil, time.Time{}
}

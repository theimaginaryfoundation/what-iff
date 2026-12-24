package discordrelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"go.uber.org/zap"
)

// runInbound turns a batch of tags (one, or those that waited together) into one turn, and
// waits for its reply to be posted (or the turn to fail), keeping the typing indicator up
// meanwhile. Each tag passes the loop guard first; the reply answers the newest.
func (s *Service) runInbound(ctx context.Context, batch []inboundWork) {
	s.defaults()
	newest := batch[len(batch)-1]
	// Whatever happens to this turn, a conversation heard in its place meanwhile gets its check
	// once it ends.
	defer s.placeDone(ctx, placeKey(newest.target.Binding.ID, newest.msg.ChannelID))
	ctx, end, ok := s.Stopping.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	if s.turns.Closed() {
		s.leave(ctx, batch) // taken off the queue just as the server stopped
		return
	}
	log := s.Logger.With(zap.String("binding_id", newest.target.Binding.ID.String()), zap.String("discord_message_id", newest.msg.ID),
		zap.Int("batch", len(batch)))
	// Tags dropped before the prompt is fixed (below) are no longer queued: an edit or a
	// redelivery may enqueue them again. Those taken are kept (forgetTagged). Only on a return
	// before then: after it, the turn runs for minutes, and a dropped tag may be queued again.
	batchIDs := make([]string, len(batch))
	for i, w := range batch {
		batchIDs[i] = w.msg.ID
	}
	sealed := false
	defer func() {
		if !sealed {
			s.edits.forgetTagged(newest.target.Bot.ID, batchIDs...)
		}
	}()

	// The tags may have waited behind a running turn for minutes; re-check against the
	// binding and thread as they are now, and act on that state from here on. A binding
	// repointed to another thread meanwhile drops them: they were accepted for this one.
	fresh, err := s.Store.GetDiscordBindingTarget(ctx, newest.target.Binding.ID)
	if err != nil || fresh == nil || fresh.Binding.ChatID != newest.target.Binding.ChatID ||
		!fresh.Binding.InboundEnabled || !fresh.Live() ||
		!s.threadOpen(ctx, *fresh) {
		log.Info("discord relay: binding or thread no longer open; dropping queued tags")
		return
	}
	b, bot := fresh.Binding, fresh.Bot

	msgs := make([]InboundMessage, 0, len(batch))
	reasons := make([]TriggerReason, 0, len(batch))
	for _, w := range batch {
		if (w.msg.AuthorIsBot && !b.AnswerAgents) || (w.reason == TriggerName && !b.AnswerName) || (!addressed(w.reason) && !b.Listen) ||
			!Allowed(w.msg.AuthorID, b.AllowUserIDs, b.DenyUserIDs) {
			continue
		}
		if s.edits.dropped(newest.target.Bot.ID, w.msg.ID) {
			continue // deleted in Discord while it waited, or its tag edited out
		}
		msgs = append(msgs, w.msg)
		reasons = append(reasons, w.reason)
	}
	// Context goes with the tag that took it along. Kept without one, it would become a turn no
	// JOIN decided, or, behind an earlier tag, the last message: the one the reply answers.
	for i := len(reasons) - 1; i >= 0 && !addressed(reasons[i]); i-- {
		if reasons[i] == TriggerContext {
			msgs, reasons = slices.Delete(msgs, i, i+1), slices.Delete(reasons, i, i+1)
		}
	}
	depths, turnDepth, ok := s.guardBatch(ctx, b, msgs, log)
	if !ok {
		return
	}

	var tags []recorded
	for i, msg := range msgs {
		if depths[i] < 0 {
			continue // past the loop guard's cap
		}
		link, created, err := s.Store.RecordInboundDiscordMessage(ctx, models.DiscordInbound{
			BindingID:        b.ID,
			DiscordMessageID: msg.ID,
			DiscordChannelID: msg.ChannelID,
			AuthorID:         msg.AuthorID,
			AuthorName:       msg.AuthorName,
			AgentDepth:       depths[i],
		})
		if err != nil {
			log.Error("discord relay: record inbound", zap.Error(err))
			continue
		}
		if !created {
			continue // already answered (a redelivered event)
		}
		tags = append(tags, recorded{msg: msg, reason: reasons[i], link: link})
	}
	// Nothing but context left (the loop guard or the dedupe dropped every tag): it is let go too,
	// before any file is fetched.
	if !slices.ContainsFunc(tags, func(r recorded) bool { return r.reason != TriggerContext }) {
		for _, tag := range tags {
			_ = s.Store.DeleteDiscordLink(ctx, tag.link.ID)
		}
		return
	}

	// Files first: downloading them can take a while, and an edit or delete meanwhile still
	// changes the tag.
	type ingested struct {
		attachments []*models.FileAttachment
		notes       []string
	}
	files := make([]ingested, len(tags))
	// Those posted with messages that addressed the persona first, then those it overheard, the
	// newest first in each, so older chatter never takes the room of a tag's own.
	room := MaxInboundAttachments
	for _, toPersona := range []bool{true, false} {
		for i := len(tags) - 1; i >= 0; i-- {
			if addressed(tags[i].reason) != toPersona || s.edits.dropped(bot.ID, tags[i].msg.ID) {
				continue // the other pass's, or deleted or untagged meanwhile: its files are not saved (seal drops it)
			}
			atts, tried, notes := s.ingestInbound(ctx, bot.OwnerID, b.ChatID, tags[i].msg, room)
			files[i] = ingested{attachments: atts, notes: notes}
			room -= tried
		}
	}
	// Then the tags as they now read and the chat's waiting notes, in one step (edits.go): from
	// here on a change to them becomes a note for the next turn instead.
	msgs = make([]InboundMessage, len(tags))
	for i, tag := range tags {
		msgs[i] = tag.msg
	}
	current, gone, notes := s.edits.seal(bot.ID, b.ChatID, msgs)
	s.edits.forgetTagged(bot.ID, batchIDs...)
	sealed = true
	// The same again: the tag that context came along with may have been dropped since. The chat
	// never sees that context, so it is unsealed: a tag edited into it later is still answered.
	var letGo []string
	for i := len(tags) - 1; i >= 0 && (gone[i] || !addressed(tags[i].reason)); i-- {
		if !gone[i] && tags[i].reason == TriggerContext {
			gone[i] = true
			letGo = append(letGo, tags[i].msg.ID)
		}
	}
	s.edits.unseal(bot.ID, b.ChatID, letGo)
	var (
		kept        []recorded
		lines       []string
		attachments []*models.FileAttachment
	)
	for i, tag := range tags {
		if gone[i] {
			_ = s.Store.DeleteDiscordLink(ctx, tag.link.ID) // deleted in Discord while it waited, or let go
			continue
		}
		kept = append(kept, recorded{msg: current[i], reason: tag.reason, link: tag.link})
		attachments = append(attachments, files[i].attachments...)
		line := PromptText(current[i], bot.BotUserID, b.ChannelName)
		if len(files[i].notes) > 0 {
			line += "\n" + strings.Join(files[i].notes, "\n")
		}
		lines = append(lines, line)
	}
	tags = kept
	if len(tags) == 0 {
		s.edits.putBackNotes(b.ChatID, notes)
		return
	}
	last := tags[len(tags)-1].msg
	// Who is told when the turn fails: the newest person in the batch who addressed the bot.
	// Never a bot, which would answer the notice, nor someone the bot only overheard while
	// listening; when there is no such person, nobody is told.
	var asker *recorded
	for i := len(tags) - 1; i >= 0; i-- {
		if tags[i].tellable() {
			asker = &tags[i]
			break
		}
	}
	if s.turns.Closed() {
		s.tellRestarted(ctx, askersOf(tags), &s.told) // no turn starts on a stopping server
		return
	}

	// Nobody addressed the persona: it joined on its own, or whoever did deleted that message.
	listenOnly := !slices.ContainsFunc(tags, func(r recorded) bool { return addressed(r.reason) })
	overheard := slices.ContainsFunc(tags, func(r recorded) bool { return !addressed(r.reason) })
	prompt := relaykit.BatchPrompt(lines)
	switch {
	case listenOnly:
		prompt = strings.Join(lines, "\n")
	case overheard:
		// Someone addressed the persona after a conversation it overheard (a tag that took it along).
		prompt = fmt.Sprintf(listenTagNote, len(lines)) + "\n" + strings.Join(lines, "\n")
	}
	// Edits and deletes of messages already in the thread, since its last turn, go first.
	prompt = withNotes(notes, prompt)
	if listenOnly {
		// Above even those: a saved turn that opens with it is answered without a ping
		// (postInboundReply).
		prompt = listenNote + "\n" + prompt
	}
	if hint := s.guard.Hint(turnDepth); hint != "" {
		prompt += "\n" + hint
	}
	done := make(chan struct{})
	resp, err := s.Turns.StartUserTurn(ctx, plugins.UserTurn{
		// No timezone: the turn's timestamps use the server default, so the owner's
		// local time zone is not shown to whoever tagged the bot.
		UserID: bot.OwnerID,
		// Metered as a Discord turn (metering.TurnSource), apart from the owner's own chats.
		Source: TurnSource,
		Message: models.ChatMessage{
			ChatID:      b.ChatID,
			Message:     prompt,
			Attachments: attachments,
		},
	})
	if err != nil {
		log.Warn("discord relay: start turn", zap.Error(err))
		ids := make([]string, len(tags))
		for i, tag := range tags {
			_ = s.Store.DeleteDiscordLink(ctx, tag.link.ID)
			ids[i] = tag.msg.ID
		}
		s.edits.putBackNotes(b.ChatID, notes)
		s.edits.unseal(bot.ID, b.ChatID, ids)
		if asker != nil {
			s.channelNotice(ctx, b.ID, asker.msg, NoticeFailed)
		}
		return
	}
	s.setWaiter(resp.ID, done)
	defer s.clearWaiter(resp.ID)
	// Newest first: the reply hook posts to the newest attached link, so a reply that finishes
	// while these are attached must already find the newest, not the oldest, tag.
	for i := len(tags) - 1; i >= 0; i-- {
		if err := s.Store.AttachDiscordLinkMessage(ctx, tags[i].link.ID, resp.ID); err != nil {
			log.Error("discord relay: attach inbound message", zap.Error(err))
		}
	}
	_ = s.Store.TouchDiscordBinding(ctx, b.ID)
	// A reply that finished before the links were attached found none; post it now.
	if ev, ok := s.takeOrphan(resp.ID); ok {
		s.OnReply(ctx, ev)
	}

	jobID, _ := uuid.Parse(resp.JobID)
	s.waitForReply(ctx, *fresh, last, jobID, done, func() {
		if s.failureIsNews(ctx, tags, asker) {
			s.channelNotice(ctx, b.ID, asker.msg, NoticeFailed)
		}
	}, func() { s.cutOff(ctx, *fresh, tags, resp.ID, jobID) })
}

// recorded is a message of a batch that passed the loop guard and was recorded.
type recorded struct {
	msg    InboundMessage
	reason TriggerReason
	link   *models.DiscordMessageLink
}

// tellable reports whether the author hears about it when there is no reply: a person who
// addressed the persona. A bot would answer the notice, and nobody overheard asked for anything.
func (r recorded) tellable() bool { return !r.msg.AuthorIsBot && addressed(r.reason) }

// lastInbound is the binding's previous message for the loop guard (nil: none within its
// Since). A failed read counts as the chain at its cap (LoopGuard.Saturated): bots are dropped,
// people still answered, rather than a failed read restarting an exchange.
func (s *Service) lastInbound(ctx context.Context, bindingID uuid.UUID) *relaykit.LastInbound {
	last, err := s.Store.LastInboundDiscordLink(ctx, bindingID, s.guard.Since())
	if err != nil {
		s.Logger.Warn("discord relay: read the loop guard's previous message", zap.String("binding_id", bindingID.String()), zap.Error(err))
		return s.guard.Saturated()
	}
	if last == nil {
		return nil
	}
	return &relaykit.LastInbound{Depth: last.AgentDepth, At: last.CreatedAt}
}

// guardBatch applies the loop guard to a batch's tags (relaykit.LoopGuard.Batch), from the
// binding's newest inbound link: each tag's agent depth, or -1 when it is dropped past the cap.
func (s *Service) guardBatch(ctx context.Context, b models.DiscordBinding, msgs []InboundMessage, log *zap.Logger) (depths []int, turnDepth int, ok bool) {
	prev := s.lastInbound(ctx, b.ID)
	from := make([]relaykit.Sender, len(msgs))
	for i, m := range msgs {
		from[i] = m.sender(b)
	}
	depths, turnDepth, ok = s.guard.Batch(b.ID, from, prev)
	for i, d := range depths {
		if d < 0 {
			log.Info("discord relay: loop guard: too many bot turns in a row; dropping tag", zap.String("dropped_message_id", msgs[i].ID))
		}
	}
	if !ok && slices.ContainsFunc(depths, func(d int) bool { return d > 0 }) {
		log.Info("discord relay: loop guard: hourly budget of bot-started turns spent; dropping tags")
	}
	return depths, turnDepth, ok
}

// waitForReply waits until the turn's reply is posted (done). failed runs when there will be none,
// and cutOff ends the turn when the server stops first.
func (s *Service) waitForReply(ctx context.Context, t models.DiscordBindingTarget, msg InboundMessage, jobID uuid.UUID, done <-chan struct{}, failed, cutOff func()) {
	bot := t.Bot
	_ = s.Discord.Typing(ctx, bot.Token, msg.ChannelID)
	typing := time.NewTicker(s.TypingEvery)
	defer typing.Stop()
	poll := time.NewTicker(s.PollEvery)
	defer poll.Stop()
	deadline := time.NewTimer(s.TurnTimeout)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-deadline.C:
			s.Logger.Warn("discord relay: turn timed out", zap.String("job_id", jobID.String()))
			return
		case <-s.Stopping.Cut():
			cutOff()
			return
		case <-typing.C:
			if fresh := s.liveTarget(ctx, t.Binding.ID); fresh != nil { // paused meanwhile: no reply will come
				_ = s.Discord.Typing(ctx, fresh.Bot.Token, msg.ChannelID)
			}
		case <-poll.C:
			if jobID == uuid.Nil {
				continue
			}
			job, err := s.Store.GetJob(ctx, bot.OwnerID, jobID)
			if err != nil || job == nil {
				continue
			}
			if job.Status == models.JobStatusFailed || job.Status == models.JobStatusCancelled {
				failed()
				return
			}
			if job.Status == models.JobStatusComplete {
				if s.turns.Closed() {
					cutOff() // the server may stop before the reply hook runs
				}
				// The reply hook posts it; the thread's next tag need not wait for that.
				return
			}
		}
	}
}

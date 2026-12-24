package discordrelay

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
)

// A server stops on every deployment, usually with something in hand. Drain finishes what it can
// and tells the people whose tag will get no answer; Recover does both for what a server that ended
// left behind.

// Drain ends the relay's work before the server stops, by ctx's deadline at the latest. No tag
// starts a turn any more, posts in progress finish, and running turns get a moment to end. disconnect
// closes the connections and lets another instance lead.
func (s *Service) Drain(ctx context.Context, disconnect func(context.Context)) {
	s.defaults()
	waiting := s.turns.Close() // before a running turn can be cut off (expectNotice)
	s.Stopping.Drain(ctx, func(ctx context.Context) {
		left := s.recordLeft(ctx, waiting)
		var closing sync.WaitGroup
		closing.Go(func() { disconnect(ctx) })
		s.tellRestarted(ctx, left, &s.told)
		closing.Wait()
	})
}

// expectNotice has the notice go under w when w's turn will not start, not under an older tag of the
// same person in the place, whose running turn may be cut off first.
func (s *Service) expectNotice(w inboundWork) {
	if (recorded{msg: w.msg, reason: w.reason}).tellable() {
		s.told.Expect(noticeKey(w.target.Binding.ID, w.msg.ChannelID, w.msg.AuthorID), w.msg.ID)
	}
}

// noticeKey is who gets one notice: a person in a place.
func noticeKey(bindingID uuid.UUID, channelID, author string) string {
	return placeKey(bindingID, channelID) + "/" + author
}

// leave deals with messages whose turn will not start because the server is stopping.
func (s *Service) leave(ctx context.Context, works []inboundWork) {
	s.tellRestarted(ctx, s.recordLeft(ctx, works), &s.told)
}

// recordLeft records the messages whose turn will not start and whose author is told, so that a
// redelivery is not answered as well and the next server can give the notice if this one does not
// get to it. The rest are dropped.
func (s *Service) recordLeft(ctx context.Context, works []inboundWork) []models.DiscordMessageLink {
	var out []models.DiscordMessageLink
	for _, w := range works {
		if !(recorded{msg: w.msg, reason: w.reason}).tellable() {
			continue
		}
		key := noticeKey(w.target.Binding.ID, w.msg.ChannelID, w.msg.AuthorID)
		if s.edits.dropped(w.target.Bot.ID, w.msg.ID) {
			s.told.Drop(key, w.msg.ID)
			continue
		}
		link, created, err := s.Store.RecordInboundDiscordMessage(ctx, models.DiscordInbound{
			BindingID: w.target.Binding.ID, DiscordMessageID: w.msg.ID, DiscordChannelID: w.msg.ChannelID,
			AuthorID: w.msg.AuthorID, AuthorName: w.msg.AuthorName,
		})
		if err != nil {
			s.Logger.Error("discord relay: record a tag left by the restart", zap.String("discord_message_id", w.msg.ID), zap.Error(err))
		}
		if err != nil || !created {
			s.told.Drop(key, w.msg.ID)
			continue
		}
		out = append(out, *link)
	}
	return out
}

// cutOff ends a turn the stopping server cannot wait for: with its reply when that is saved, else
// with the notice.
func (s *Service) cutOff(ctx context.Context, t models.DiscordBindingTarget, tags []recorded, turn, jobID uuid.UUID) {
	if job, err := s.Store.GetJob(ctx, t.Bot.OwnerID, jobID); err == nil && job != nil {
		if reply := relaykit.SavedReply(job); reply != nil {
			s.OnReply(ctx, replyhook.Event{UserID: t.Bot.OwnerID, ChatID: t.Binding.ChatID, MessageID: *reply, TriggerMessageID: &turn, JobID: &jobID})
			return
		}
	}
	if s.replies.Leave(turn) { // else the reply is being posted
		s.tellRestarted(ctx, askersOf(tags), &s.told)
	}
}

// askersOf are the messages of a batch whose authors are told when there is no reply.
func askersOf(tags []recorded) []models.DiscordMessageLink {
	var links []models.DiscordMessageLink
	for _, r := range tags {
		if r.tellable() {
			links = append(links, *r.link)
		}
	}
	return links
}

// tellRestarted gives each person who wrote one of links, oldest first, one notice per place (the
// channel, or a Discord thread in it), under the newest of their messages there.
func (s *Service) tellRestarted(ctx context.Context, links []models.DiscordMessageLink, told *relaykit.Told) {
	for i := len(links) - 1; i >= 0; i-- {
		l := links[i]
		if l.DiscordMessageID == nil {
			continue
		}
		under := InboundMessage{ChannelID: l.DiscordChannelID, ID: *l.DiscordMessageID}
		told.Tell(noticeKey(l.BindingID, l.DiscordChannelID, l.AuthorID), under.ID,
			func() bool { return s.claimNotice(ctx, l.ID) },
			func() bool { return s.channelNotice(ctx, l.BindingID, under, NoticeRestarted) },
			func() {
				record, cancel := relaykit.RecordContext(ctx)
				defer cancel()
				if err := s.Store.ReleaseDiscordNotice(record, l.ID); err != nil {
					s.Logger.Warn("discord relay: release a restart notice", zap.Error(err))
				}
			})
	}
}

// failureIsNews takes every message of a turn that failed, so that no server later puts it down to a
// restart, and reports whether this server is the one to tell asker (nil: there is nobody to tell).
func (s *Service) failureIsNews(ctx context.Context, tags []recorded, asker *recorded) bool {
	mine := false
	for _, r := range tags {
		if s.claimNotice(ctx, r.link.ID) && asker != nil && r.link.ID == asker.link.ID {
			mine = true
		}
	}
	return mine
}

// claimNotice takes a message that gets no reply, so that its author is told so once, by one server.
func (s *Service) claimNotice(ctx context.Context, linkID uuid.UUID) bool {
	mine, err := s.Store.ClaimDiscordNotice(ctx, linkID)
	if err != nil {
		s.Logger.Warn("discord relay: claim a notice", zap.Error(err))
	}
	return mine
}

// Recover runs when this instance starts leading, until until is closed or nothing can be left to
// find: it posts the replies and gives the notices that an earlier server did not get to. Both wait
// until the bot is connected. A reply for a bot that was paused meanwhile stays in the app.
func (s *Service) Recover(ctx context.Context, until <-chan struct{}) {
	s.defaults()
	open := func(ctx context.Context, bindingID uuid.UUID) *models.DiscordBindingTarget {
		if t := s.liveTarget(ctx, bindingID); t != nil && s.connected(t.Bot.ID) {
			return t
		}
		return nil
	}
	relaykit.Recovery[models.DiscordMessageLink]{
		Unanswered: s.Store.UnansweredDiscordLinks,
		Of: func(l models.DiscordMessageLink) (*uuid.UUID, time.Time, bool) {
			return l.ChatMessageID, l.CreatedAt, l.Status == models.DiscordLinkFailed
		},
		Job: s.Store.LatestTurnJob,
		Post: func(ctx context.Context, from []models.DiscordMessageLink, job *models.Job, reply uuid.UUID) bool {
			newest := from[len(from)-1]
			t, err := s.Store.GetDiscordBindingTarget(ctx, newest.BindingID)
			if err != nil || t.Live() && !s.connected(t.Bot.ID) {
				return false
			}
			ev := replyhook.Event{UserID: job.UserID, MessageID: reply, TriggerMessageID: newest.ChatMessageID, JobID: &job.ID}
			// The binding may point at another thread by now; only a reply from its own can tag anyone.
			if in, err := s.Store.ChatMessageInChat(ctx, *newest.ChatMessageID, t.Binding.ChatID); err == nil && in {
				ev.ChatID = t.Binding.ChatID
			}
			s.postInboundReply(ctx, &newest, ev, map[uuid.UUID]bool{})
			return true
		},
		Tell: func(ctx context.Context, from []models.DiscordMessageLink, told *relaykit.Told) {
			if t := open(ctx, from[0].BindingID); t != nil {
				s.tellRestarted(ctx, s.askersOfTurn(ctx, *t, from), told)
			}
		},
		Stopping: &s.Stopping, Logger: s.Logger, RecoveryTiming: s.Recovery,
	}.Run(ctx, until)
}

// askersOfTurn are the messages of a turn a server left whose authors are told, as far as what is
// saved shows who addressed the persona: the saved turn says whether it was a conversation the
// persona joined (nobody) or overheard before a tag (the newest message's author, the only one sure
// to have). A listening channel's message that never became a turn may be either: nobody is told.
func (s *Service) askersOfTurn(ctx context.Context, t models.DiscordBindingTarget, from []models.DiscordMessageLink) []models.DiscordMessageLink {
	if turn := from[0].ChatMessageID; turn != nil {
		saved, err := s.Store.GetChatMessage(ctx, t.Bot.OwnerID, *turn)
		switch {
		case err != nil || strings.HasPrefix(saved.Message, listenNote):
			return nil
		case strings.Contains(saved.Message, listenTagMark):
			from = from[len(from)-1:]
		}
	} else if t.Binding.Listen {
		return nil
	}
	var people []models.DiscordMessageLink
	for _, l := range from {
		if l.AgentDepth == 0 { // a bot would answer the notice
			people = append(people, l)
		}
	}
	return people
}

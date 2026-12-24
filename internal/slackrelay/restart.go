package slackrelay

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/relaykit"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
)

// A server stops on every deployment, usually with something in hand. Drain finishes what it can
// and tells the people whose mention will get no answer; Recover does both for what a server that
// ended left behind.

// Drain ends the relay's work before the server stops, by ctx's deadline at the latest. No mention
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

// expectNotice has the notice go under w when w's turn will not start, not under an older mention
// of the same person in the thread, whose running turn may be cut off first.
func (s *Service) expectNotice(w inboundWork) {
	if !w.agent {
		s.told.Expect(noticeKey(w.target.Binding.ID, w.msg.ThreadRoot(), w.msg.TS, w.msg.User), w.msg.TS)
	}
}

// noticeKey is who gets one notice: the author of the message ts in its thread. The channel's
// top-level messages, each its own thread's root, count as one thread.
func noticeKey(bindingID uuid.UUID, threadRoot, ts, author string) string {
	if threadRoot == ts {
		threadRoot = ""
	}
	return bindingID.String() + "/" + threadRoot + "/" + author
}

// leave deals with mentions whose turn will not start because the server is stopping.
func (s *Service) leave(ctx context.Context, works []inboundWork) {
	s.tellRestarted(ctx, s.recordLeft(ctx, works), &s.told)
}

// recordLeft records mentions whose turn will not start, so that a redelivery is not answered as
// well and the next server can give the notice if this one does not get to it. An app's bot gets no
// notice, so its mentions are dropped.
func (s *Service) recordLeft(ctx context.Context, works []inboundWork) []models.SlackMessageLink {
	var out []models.SlackMessageLink
	for _, w := range works {
		if w.agent {
			continue
		}
		link, created, err := s.Store.RecordInboundSlackMessage(ctx, models.SlackInbound{
			BindingID: w.target.Binding.ID, MessageTS: w.msg.TS, ThreadTS: w.msg.ThreadRoot(), AuthorUserID: w.msg.User,
		})
		if err != nil {
			s.Logger.Error("slack relay: record a mention left by the restart", zap.String("ts", w.msg.TS), zap.Error(err))
		}
		if err != nil || !created {
			s.told.Drop(noticeKey(w.target.Binding.ID, w.msg.ThreadRoot(), w.msg.TS, w.msg.User), w.msg.TS)
			continue
		}
		out = append(out, *link)
	}
	return out
}

// cutOff ends a turn the stopping server cannot wait for: with its reply when that is saved, else
// with the notice.
func (s *Service) cutOff(ctx context.Context, t models.SlackBindingTarget, mentions []recorded, turn, jobID uuid.UUID) {
	if job, err := s.Store.GetJob(ctx, t.App.OwnerID, jobID); err == nil && job != nil {
		if reply := relaykit.SavedReply(job); reply != nil {
			s.OnReply(ctx, replyhook.Event{UserID: t.App.OwnerID, ChatID: t.Binding.ChatID, MessageID: *reply, TriggerMessageID: &turn, JobID: &jobID})
			return
		}
	}
	if !s.replies.Leave(turn) {
		return // the reply is being posted
	}
	s.tellRestarted(ctx, linksOf(mentions), &s.told)
}

func linksOf(mentions []recorded) []models.SlackMessageLink {
	links := make([]models.SlackMessageLink, 0, len(mentions))
	for _, m := range mentions {
		links = append(links, *m.link)
	}
	return links
}

// tellRestarted gives each person who wrote one of links, oldest first, one notice per thread,
// under the newest of their messages there. The channel's top-level messages count as one thread.
func (s *Service) tellRestarted(ctx context.Context, links []models.SlackMessageLink, told *relaykit.Told) {
	for i := len(links) - 1; i >= 0; i-- {
		l := links[i]
		if l.AgentDepth > 0 {
			continue // an app's bot, which would answer the notice
		}
		ts := ""
		if l.MessageTS != nil {
			ts = *l.MessageTS
		}
		told.Tell(noticeKey(l.BindingID, l.ThreadTS, ts, l.AuthorUserID), ts,
			func() bool { return s.claimNotice(ctx, l.ID) },
			func() bool { return s.notice(ctx, l.BindingID, l.ThreadTS, NoticeRestarted) },
			func() {
				record, cancel := relaykit.RecordContext(ctx)
				defer cancel()
				if err := s.Store.ReleaseSlackNotice(record, l.ID); err != nil {
					s.Logger.Warn("slack relay: release a restart notice", zap.Error(err))
				}
			})
	}
}

// failureIsNews takes every mention of a turn that failed, so that no server later puts it down to a
// restart, and reports whether this server is the one to tell asker (nil: there is nobody to tell).
func (s *Service) failureIsNews(ctx context.Context, mentions []recorded, asker *recorded) bool {
	mine := false
	for _, r := range mentions {
		if s.claimNotice(ctx, r.link.ID) && asker != nil && r.link.ID == asker.link.ID {
			mine = true
		}
	}
	return mine
}

// claimNotice takes a mention that gets no reply, so that its author is told so once, by one server.
func (s *Service) claimNotice(ctx context.Context, linkID uuid.UUID) bool {
	mine, err := s.Store.ClaimSlackNotice(ctx, linkID)
	if err != nil {
		s.Logger.Warn("slack relay: claim a notice", zap.Error(err))
	}
	return mine
}

// Recover runs when this instance starts leading, until until is closed or nothing can be left to
// find: it posts the replies and gives the notices that an earlier server did not get to.
func (s *Service) Recover(ctx context.Context, until <-chan struct{}) {
	s.defaults()
	relaykit.Recovery[models.SlackMessageLink]{
		Unanswered: s.Store.UnansweredSlackLinks,
		Of: func(l models.SlackMessageLink) (*uuid.UUID, time.Time, bool) {
			return l.ChatMessageID, l.CreatedAt, l.Status == models.SlackLinkFailed
		},
		Job: s.Store.LatestTurnJob,
		Post: func(ctx context.Context, from []models.SlackMessageLink, job *models.Job, reply uuid.UUID) bool {
			newest := from[len(from)-1]
			s.postInboundReply(ctx, &newest, replyhook.Event{UserID: job.UserID, MessageID: reply, TriggerMessageID: newest.ChatMessageID, JobID: &job.ID}, map[uuid.UUID]bool{})
			return true
		},
		Tell:     s.tellRestarted,
		Stopping: &s.Stopping, Logger: s.Logger, RecoveryTiming: s.Recovery,
	}.Run(ctx, until)
}

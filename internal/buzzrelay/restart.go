package buzzrelay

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
// closes the connections and lets another instance lead. The waiting mentions are recorded before
// that: the next server asks the community again for the last minute or so, and would answer them too.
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
		s.told.Expect(w.noticeKey(), w.ev.ID)
	}
}

// noticeKey is who gets one notice: w's author in w's thread, as for its link (tellRestarted).
func (w inboundWork) noticeKey() string {
	return noticeKey(w.target.Binding.ID, ThreadOf(w.ev).Root, w.ev.PubKey)
}

// noticeKey names a person in a thread, "" for the channel's top-level messages.
func noticeKey(bindingID uuid.UUID, thread, author string) string {
	return bindingID.String() + "/" + thread + "/" + author
}

// recordLeft records mentions whose turn will not start, so that a redelivery is not answered as
// well and the next server can give the notice if this one does not get to it. An agent gets no
// notice, so its mentions are dropped.
func (s *Service) recordLeft(ctx context.Context, works []inboundWork) []models.BuzzMessageLink {
	var out []models.BuzzMessageLink
	for _, w := range works {
		if w.agent {
			continue
		}
		link, created, err := s.Store.RecordInboundBuzzMessage(ctx, models.BuzzInbound{
			BindingID: w.target.Binding.ID, EventID: w.ev.ID, ThreadRoot: ReplyThread(w.ev).Root, AuthorPubKey: w.ev.PubKey,
		})
		if err != nil {
			s.Logger.Error("buzz relay: record a mention left by the restart", zap.String("event_id", w.ev.ID), zap.Error(err))
		}
		if err != nil || !created {
			s.told.Drop(w.noticeKey(), w.ev.ID)
			continue
		}
		out = append(out, *link)
	}
	return out
}

// cutOff ends a turn the stopping server cannot wait for: with its reply when that is saved, else
// with the notice.
func (s *Service) cutOff(ctx context.Context, t models.BuzzBindingTarget, mentions []recorded, turn, jobID uuid.UUID) {
	if job, err := s.Store.GetJob(ctx, t.Agent.OwnerID, jobID); err == nil && job != nil {
		if reply := relaykit.SavedReply(job); reply != nil {
			s.OnReply(ctx, replyhook.Event{UserID: t.Agent.OwnerID, ChatID: t.Binding.ChatID, MessageID: *reply, TriggerMessageID: &turn, JobID: &jobID})
			return
		}
	}
	if !s.replies.Leave(turn) {
		return // the reply is being posted
	}
	s.tellRestarted(ctx, linksOf(mentions), &s.told)
}

func linksOf(mentions []recorded) []models.BuzzMessageLink {
	links := make([]models.BuzzMessageLink, 0, len(mentions))
	for _, m := range mentions {
		links = append(links, *m.link)
	}
	return links
}

// tellRestarted gives each person who wrote one of links, oldest first, one notice per thread,
// under the newest of their messages there. The channel's top-level messages count as one thread.
func (s *Service) tellRestarted(ctx context.Context, links []models.BuzzMessageLink, told *relaykit.Told) {
	for i := len(links) - 1; i >= 0; i-- {
		l := links[i]
		thread := linkThread(l)
		if l.AgentDepth > 0 || thread == nil {
			continue // an agent, which would answer the notice
		}
		place := thread.Root
		if place == thread.Parent {
			place = ""
		}
		told.Tell(noticeKey(l.BindingID, place, l.AuthorPubKey), thread.Parent,
			func() bool { return s.claimNotice(ctx, l.ID) },
			func() bool { return s.noticeIn(ctx, l.BindingID, *thread, NoticeRestarted) },
			func() {
				record, cancel := relaykit.RecordContext(ctx)
				defer cancel()
				if err := s.Store.ReleaseBuzzNotice(record, l.ID); err != nil {
					s.Logger.Warn("buzz relay: release a restart notice", zap.Error(err))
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
	mine, err := s.Store.ClaimBuzzNotice(ctx, linkID)
	if err != nil {
		s.Logger.Warn("buzz relay: claim a notice", zap.Error(err))
	}
	return mine
}

// Recover runs when this instance starts leading, until until is closed or nothing can be left to
// find: it posts the replies and gives the notices that an earlier server did not get to.
func (s *Service) Recover(ctx context.Context, until <-chan struct{}) {
	s.defaults()
	relaykit.Recovery[models.BuzzMessageLink]{
		Unanswered: s.Store.UnansweredBuzzLinks,
		Of: func(l models.BuzzMessageLink) (*uuid.UUID, time.Time, bool) {
			return l.ChatMessageID, l.CreatedAt, l.Status == models.BuzzLinkFailed
		},
		Job: s.Store.LatestTurnJob,
		Post: func(ctx context.Context, from []models.BuzzMessageLink, job *models.Job, reply uuid.UUID) bool {
			newest := from[len(from)-1]
			s.postInboundReply(ctx, &newest, replyhook.Event{UserID: job.UserID, MessageID: reply, TriggerMessageID: newest.ChatMessageID, JobID: &job.ID}, map[uuid.UUID]bool{})
			return true
		},
		Tell:     s.tellRestarted,
		Stopping: &s.Stopping, Logger: s.Logger, RecoveryTiming: s.Recovery,
	}.Run(ctx, until)
}

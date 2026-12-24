package datastore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// relayInbound is one relay's bookkeeping of messages that came in and what became of them.
type relayInbound struct {
	// receive records message name, as part of turn's user message (uuid.Nil: its turn never began).
	receive func(name string, turn uuid.UUID) (link uuid.UUID)
	// reply claims the posting of a reply to a link, and ends it unless err is nil.
	reply      func(link uuid.UUID, err error)
	unanswered func(since time.Time) []uuid.UUID
	claim      func(link uuid.UUID) bool
	release    func(link uuid.UUID)
	settle     func(turn uuid.UUID)
	// speaker is who a turn that is just starting is credited to.
	speaker func() string
}

func relayInbounds(ctx context.Context) map[string]func(t *testing.T) relayInbound {
	return map[string]func(t *testing.T) relayInbound{
		"slack": func(t *testing.T) relayInbound {
			f := newSlackFixture(t)
			b := f.binding(t, f.app(t, "A1", "T1").ID, "C1")
			return relayInbound{
				receive: func(name string, turn uuid.UUID) uuid.UUID {
					l, _, err := f.ds.RecordInboundSlackMessage(ctx, models.SlackInbound{BindingID: b.ID, MessageTS: name, ThreadTS: name, AuthorUserID: "U1", AuthorName: name})
					require.NoError(t, err)
					if turn != uuid.Nil {
						require.NoError(t, f.ds.AttachSlackLinkMessage(ctx, l.ID, turn))
					}
					return l.ID
				},
				reply: func(link uuid.UUID, err error) {
					out, _, serr := f.ds.StartOutboundSlackLink(ctx, b.ID, uuid.New(), "", &link)
					require.NoError(t, serr)
					if err != nil {
						require.NoError(t, f.ds.FinishOutboundSlackLink(ctx, out.ID, "", nil, err))
					}
				},
				unanswered: func(since time.Time) []uuid.UUID {
					links, err := f.ds.UnansweredSlackLinks(ctx, since)
					require.NoError(t, err)
					return linkIDs(links, func(l models.SlackMessageLink) uuid.UUID { require.Equal(t, b.ID, l.BindingID); return l.ID })
				},
				claim: func(link uuid.UUID) bool {
					ok, err := f.ds.ClaimSlackNotice(ctx, link)
					require.NoError(t, err)
					return ok
				},
				release: func(link uuid.UUID) { require.NoError(t, f.ds.ReleaseSlackNotice(ctx, link)) },
				settle:  func(turn uuid.UUID) { require.NoError(t, f.ds.SettleSlackTurn(ctx, turn)) },
				speaker: func() string {
					name, err := f.ds.ExternalSpeakerForTurn(ctx, f.owner, f.chat, uuid.New())
					require.NoError(t, err)
					return name
				},
			}
		},
		"discord": func(t *testing.T) relayInbound {
			f := newDiscordFixture(t)
			b := f.binding(t, f.bot(t).ID, "c1")
			return relayInbound{
				receive: func(name string, turn uuid.UUID) uuid.UUID {
					l, _, err := f.ds.RecordInboundDiscordMessage(ctx, models.DiscordInbound{BindingID: b.ID, DiscordMessageID: name, DiscordChannelID: "c1", AuthorID: "u1", AuthorName: name})
					require.NoError(t, err)
					if turn != uuid.Nil {
						require.NoError(t, f.ds.AttachDiscordLinkMessage(ctx, l.ID, turn))
					}
					return l.ID
				},
				reply: func(link uuid.UUID, err error) {
					out, _, serr := f.ds.StartOutboundDiscordLink(ctx, b.ID, uuid.New(), "c1", &link)
					require.NoError(t, serr)
					if err != nil {
						require.NoError(t, f.ds.FinishOutboundDiscordLink(ctx, out.ID, nil, err))
					}
				},
				unanswered: func(since time.Time) []uuid.UUID {
					links, err := f.ds.UnansweredDiscordLinks(ctx, since)
					require.NoError(t, err)
					return linkIDs(links, func(l models.DiscordMessageLink) uuid.UUID { require.Equal(t, b.ID, l.BindingID); return l.ID })
				},
				claim: func(link uuid.UUID) bool {
					ok, err := f.ds.ClaimDiscordNotice(ctx, link)
					require.NoError(t, err)
					return ok
				},
				release: func(link uuid.UUID) { require.NoError(t, f.ds.ReleaseDiscordNotice(ctx, link)) },
				settle:  func(turn uuid.UUID) { require.NoError(t, f.ds.SettleDiscordTurn(ctx, turn)) },
				speaker: func() string {
					name, err := f.ds.ExternalSpeakerForTurn(ctx, f.owner, f.chat, uuid.New())
					require.NoError(t, err)
					return name
				},
			}
		},
		"buzz": func(t *testing.T) relayInbound {
			f := newBuzzFixture(t)
			b := f.binding(t, f.community(t, f.agent(t).ID).ID, "chan-1")
			return relayInbound{
				receive: func(name string, turn uuid.UUID) uuid.UUID {
					l, _, err := f.ds.RecordInboundBuzzMessage(ctx, models.BuzzInbound{BindingID: b.ID, EventID: name, ThreadRoot: name, AuthorPubKey: "p1", AuthorName: name})
					require.NoError(t, err)
					if turn != uuid.Nil {
						require.NoError(t, f.ds.AttachBuzzLinkMessage(ctx, l.ID, turn))
					}
					return l.ID
				},
				reply: func(link uuid.UUID, err error) {
					out, _, serr := f.ds.StartOutboundBuzzLink(ctx, b.ID, uuid.New(), "", &link)
					require.NoError(t, serr)
					if err != nil {
						require.NoError(t, f.ds.FinishOutboundBuzzLink(ctx, out.ID, nil, err))
					}
				},
				unanswered: func(since time.Time) []uuid.UUID {
					links, err := f.ds.UnansweredBuzzLinks(ctx, since)
					require.NoError(t, err)
					return linkIDs(links, func(l models.BuzzMessageLink) uuid.UUID { require.Equal(t, b.ID, l.BindingID); return l.ID })
				},
				claim: func(link uuid.UUID) bool {
					ok, err := f.ds.ClaimBuzzNotice(ctx, link)
					require.NoError(t, err)
					return ok
				},
				release: func(link uuid.UUID) { require.NoError(t, f.ds.ReleaseBuzzNotice(ctx, link)) },
				settle:  func(turn uuid.UUID) { require.NoError(t, f.ds.SettleBuzzTurn(ctx, turn)) },
				speaker: func() string {
					name, err := f.ds.ExternalSpeakerForTurn(ctx, f.owner, f.chat, uuid.New())
					require.NoError(t, err)
					return name
				},
			}
		},
	}
}

func linkIDs[L any](links []L, id func(L) uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(links))
	for _, l := range links {
		out = append(out, id(l))
	}
	return out
}

func TestUnansweredLinksLeaveOutWhatIsAnsweredOrBeingAnswered(t *testing.T) {
	for relay, open := range relayInbounds(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			r, recent := open(t), time.Now().Add(-time.Hour)
			neverBegan := r.receive("m1", uuid.Nil)
			cutOff := r.receive("m2", uuid.New())
			batch := uuid.New()
			r.receive("m3", batch) // answered with the batch's newest
			r.reply(r.receive("m4", batch), nil)
			refused := r.receive("m5", uuid.New())
			r.reply(refused, errors.New("refused"))

			assert.Equal(t, []uuid.UUID{neverBegan, cutOff, refused}, r.unanswered(recent))
			assert.Empty(t, r.unanswered(time.Now().Add(time.Hour)), "older than asked for")
		})
	}
}

func TestOneCallerGetsToGiveTheRestartNotice(t *testing.T) {
	for relay, open := range relayInbounds(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			r, recent := open(t), time.Now().Add(-time.Hour)
			batch := uuid.New()
			first, second := r.receive("m1", batch), r.receive("m2", batch)

			assert.True(t, r.claim(second))
			assert.False(t, r.claim(second))
			assert.Equal(t, []uuid.UUID{first, second}, r.unanswered(recent), "someone else in the batch was not told")
			assert.True(t, r.claim(first))
			assert.Empty(t, r.unanswered(recent), "everyone was told")

			r.release(second)
			assert.Equal(t, []uuid.UUID{first, second}, r.unanswered(recent))
			assert.True(t, r.claim(second))

			alone := r.receive("m3", uuid.Nil)
			assert.True(t, r.claim(alone))
			assert.Empty(t, r.unanswered(recent), "a message whose turn never began is on its own")
		})
	}
}

func TestASettledTurnIsOwedNothing(t *testing.T) {
	for relay, open := range relayInbounds(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			r, recent := open(t), time.Now().Add(-time.Hour)
			batch := uuid.New()
			first, second := r.receive("m1", batch), r.receive("m2", batch)
			other := r.receive("m3", uuid.New())

			r.settle(batch)

			assert.Equal(t, []uuid.UUID{other}, r.unanswered(recent))
			assert.False(t, r.claim(first))
			assert.False(t, r.claim(second))
		})
	}
}

// What a turn remembers is credited to those it answers, not to someone told to ask again.
func TestAStartingTurnIsNotCreditedToSomeoneToldToAskAgain(t *testing.T) {
	for relay, open := range relayInbounds(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			r := open(t)
			assert.True(t, r.claim(r.receive("Alice", uuid.Nil)))
			r.receive("Bob", uuid.Nil)

			assert.Equal(t, "Bob", r.speaker())
		})
	}
}

func TestLatestTurnJobIsTheNewestWhateverItsStatus(t *testing.T) {
	ctx := context.Background()
	ds, cleanup := newTestDatastore(t, createGeneratedTestSchema)
	defer cleanup()
	owner := createMoodTestUser(t, ds)
	turn := uuid.New()
	none, err := ds.LatestTurnJob(ctx, turn)
	require.NoError(t, err)
	assert.Nil(t, none)

	for _, status := range []models.JobStatus{models.JobStatusComplete, models.JobStatusFailed} {
		_, err := ds.CreateJob(ctx, owner, models.Job{JobType: "chat_message", Reference: turn.String(), Status: status})
		require.NoError(t, err)
		time.Sleep(2 * time.Millisecond) // the order is by creation time
	}
	latest, err := ds.LatestTurnJob(ctx, turn)
	require.NoError(t, err)
	assert.Equal(t, models.JobStatusFailed, latest.Status)
	assert.Equal(t, owner, latest.UserID)
}

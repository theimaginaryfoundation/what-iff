package datastore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// relayClaim is one relay's claim on posting a reply. claim answers with the parts an earlier
// claim posted and the link's status.
type relayClaim struct {
	claim  func() (id uuid.UUID, posted []string, status string, mine bool)
	finish func(id uuid.UUID, posted []string, err error)
	// use adds an ent hook to the relay's links.
	use func(...ent.Hook)
}

func relayClaims(ctx context.Context) map[string]func(t *testing.T) relayClaim {
	return map[string]func(t *testing.T) relayClaim{
		"discord": func(t *testing.T) relayClaim {
			f := newDiscordFixture(t)
			b, reply := f.binding(t, f.bot(t).ID, "c1"), uuid.New()
			return relayClaim{use: f.ds.dbClient.DiscordMessageLink.Use,
				claim: func() (uuid.UUID, []string, string, bool) {
					l, mine, err := f.ds.StartOutboundDiscordLink(ctx, b.ID, reply, "c1", nil)
					require.NoError(t, err)
					return l.ID, l.PostedMessageIDs, string(l.Status), mine
				},
				finish: func(id uuid.UUID, posted []string, err error) {
					require.NoError(t, f.ds.FinishOutboundDiscordLink(ctx, id, posted, err))
				}}
		},
		"slack": func(t *testing.T) relayClaim {
			f := newSlackFixture(t)
			b, reply := f.binding(t, f.app(t, "A1", "T1").ID, "C1"), uuid.New()
			return relayClaim{use: f.ds.dbClient.SlackMessageLink.Use,
				claim: func() (uuid.UUID, []string, string, bool) {
					l, mine, err := f.ds.StartOutboundSlackLink(ctx, b.ID, reply, "", nil)
					require.NoError(t, err)
					return l.ID, l.PostedTS, string(l.Status), mine
				},
				finish: func(id uuid.UUID, posted []string, err error) {
					require.NoError(t, f.ds.FinishOutboundSlackLink(ctx, id, "", posted, err))
				}}
		},
		"buzz": func(t *testing.T) relayClaim {
			f := newBuzzFixture(t)
			b, reply := f.binding(t, f.community(t, f.agent(t).ID).ID, "chan-1"), uuid.New()
			return relayClaim{use: f.ds.dbClient.BuzzMessageLink.Use,
				claim: func() (uuid.UUID, []string, string, bool) {
					l, mine, err := f.ds.StartOutboundBuzzLink(ctx, b.ID, reply, "", nil)
					require.NoError(t, err)
					return l.ID, l.PostedEventIDs, string(l.Status), mine
				},
				finish: func(id uuid.UUID, posted []string, err error) {
					require.NoError(t, f.ds.FinishOutboundBuzzLink(ctx, id, posted, err))
				}}
		},
	}
}

func TestAFailedPostCanBeClaimedAgain(t *testing.T) {
	for relay, newClaim := range relayClaims(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			c := newClaim(t)
			id, posted, _, mine := c.claim()
			require.True(t, mine)
			assert.Empty(t, posted)
			_, _, _, mine = c.claim()
			assert.False(t, mine, "it is being posted")

			c.finish(id, []string{"p1"}, errors.New("refused"))
			again, posted, status, mine := c.claim()
			assert.True(t, mine)
			assert.Equal(t, id, again)
			assert.Equal(t, []string{"p1"}, posted, "the retry knows what went out")
			assert.Equal(t, "pending", status)
			_, _, _, mine = c.claim()
			assert.False(t, mine, "the retry is being posted")

			c.finish(id, []string{"p1", "p2"}, nil)
			_, _, status, mine = c.claim()
			assert.False(t, mine, "it is posted")
			assert.Equal(t, "sent", status)
		})
	}
}

// Nobody can tell whether it is in the channel, so nobody posts it again.
func TestAnUnconfirmedPostStaysClaimed(t *testing.T) {
	for relay, newClaim := range relayClaims(context.Background()) {
		t.Run(relay, func(t *testing.T) {
			c := newClaim(t)
			id, _, _, _ := c.claim()
			c.finish(id, nil, fmt.Errorf("%w: timeout", models.ErrPostUnconfirmed))
			_, _, status, mine := c.claim()
			assert.False(t, mine)
			assert.Equal(t, "pending", status)
		})
	}
}

// Two callers can both read the failed link before either claims it again. In the second case the
// other caller has even failed again by then: what this one read is out of date (p2 went out).
func TestAFailedPostIsClaimedAgainByOneCaller(t *testing.T) {
	for relay, newClaim := range relayClaims(context.Background()) {
		for _, failsAgain := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the other has failed again %v", relay, failsAgain), func(t *testing.T) {
				c := newClaim(t)
				id, _, _, _ := c.claim()
				c.finish(id, []string{"p1"}, errors.New("refused"))

				raced := false
				c.use(func(next ent.Mutator) ent.Mutator {
					return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
						if !raced {
							raced = true
							_, _, _, mine := c.claim()
							require.True(t, mine)
							if failsAgain {
								c.finish(id, []string{"p1", "p2"}, errors.New("refused"))
							}
						}
						return next.Mutate(ctx, m)
					})
				})
				_, _, _, mine := c.claim()
				assert.True(t, raced)
				assert.False(t, mine, "the other caller has it")
			})
		}
	}
}

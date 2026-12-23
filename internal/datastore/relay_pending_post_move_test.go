package datastore

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// relayMoveFixture is one relay's binding, on the thread bound, seen through what a move touches.
type relayMoveFixture struct {
	ds             *Datastore
	owner, bound   uuid.UUID
	arm            func(chat uuid.UUID, fromTool bool) error
	move           func(chat uuid.UUID) error
	allowUnasked   func() error
	pendingInChat  func(chat uuid.UUID) ([]uuid.UUID, error)
	boundBindingID uuid.UUID
}

func relayMoveFixtures(ctx context.Context) map[string]func(t *testing.T) relayMoveFixture {
	yes := true
	return map[string]func(t *testing.T) relayMoveFixture{
		"discord": func(t *testing.T) relayMoveFixture {
			f := newDiscordFixture(t)
			b := f.binding(t, f.bot(t).ID, "chan-1")
			patch := func(p models.DiscordBindingPatch) error {
				_, err := f.ds.UpdateDiscordBinding(ctx, f.owner, b.ID, p)
				return err
			}
			return relayMoveFixture{ds: f.ds, owner: f.owner, bound: b.ChatID, boundBindingID: b.ID,
				arm: func(chat uuid.UUID, fromTool bool) error {
					source := models.DiscordPostFromComposer
					if fromTool {
						source = models.DiscordPostFromTool
					}
					return f.ds.SetDiscordPendingPost(ctx, f.owner, b.ID, chat, source)
				},
				move:          func(chat uuid.UUID) error { return patch(models.DiscordBindingPatch{ChatID: &chat}) },
				allowUnasked:  func() error { return patch(models.DiscordBindingPatch{PostWithoutAsking: &yes}) },
				pendingInChat: func(chat uuid.UUID) ([]uuid.UUID, error) { return f.ds.ListDiscordPendingPosts(ctx, f.owner, chat) },
			}
		},
		"slack": func(t *testing.T) relayMoveFixture {
			f := newSlackFixture(t)
			b := f.binding(t, f.app(t, "A1", "T1").ID, "C1")
			patch := func(p models.SlackBindingPatch) error {
				_, err := f.ds.UpdateSlackBinding(ctx, f.owner, b.ID, p)
				return err
			}
			return relayMoveFixture{ds: f.ds, owner: f.owner, bound: b.ChatID, boundBindingID: b.ID,
				arm: func(chat uuid.UUID, fromTool bool) error {
					source := models.SlackPostFromComposer
					if fromTool {
						source = models.SlackPostFromTool
					}
					return f.ds.SetSlackPendingPost(ctx, f.owner, b.ID, chat, source)
				},
				move:          func(chat uuid.UUID) error { return patch(models.SlackBindingPatch{ChatID: &chat}) },
				allowUnasked:  func() error { return patch(models.SlackBindingPatch{PostWithoutAsking: &yes}) },
				pendingInChat: func(chat uuid.UUID) ([]uuid.UUID, error) { return f.ds.ListSlackPendingPosts(ctx, f.owner, chat) },
			}
		},
		"buzz": func(t *testing.T) relayMoveFixture {
			f := newBuzzFixture(t)
			b := f.binding(t, f.community(t, f.agent(t).ID).ID, "chan-1")
			patch := func(p models.BuzzBindingPatch) error {
				_, err := f.ds.UpdateBuzzBinding(ctx, f.owner, b.ID, p)
				return err
			}
			return relayMoveFixture{ds: f.ds, owner: f.owner, bound: b.ChatID, boundBindingID: b.ID,
				arm: func(chat uuid.UUID, fromTool bool) error {
					source := models.BuzzPostFromComposer
					if fromTool {
						source = models.BuzzPostFromTool
					}
					return f.ds.SetBuzzPendingPost(ctx, f.owner, b.ID, chat, source)
				},
				move:          func(chat uuid.UUID) error { return patch(models.BuzzBindingPatch{ChatID: &chat}) },
				allowUnasked:  func() error { return patch(models.BuzzBindingPatch{PostWithoutAsking: &yes}) },
				pendingInChat: func(chat uuid.UUID) ([]uuid.UUID, error) { return f.ds.ListBuzzPendingPosts(ctx, f.owner, chat) },
			}
		},
	}
}

// A post a tool marked was allowed for the thread the channel belonged to then. Moving the channel
// before the reply is finished withdraws it, unless the new thread would not need approval either.
func TestMovingARelayBindingWithdrawsThePostsToolsMarked(t *testing.T) {
	ctx := context.Background()
	for relay, newFixture := range relayMoveFixtures(ctx) {
		for name, tc := range map[string]struct {
			composer, unasked, sameThread, fromNewThread bool
			kept                                         bool
		}{
			"marked by the tool":           {},
			"asked for in the composer":    {composer: true, kept: true},
			"channel posts without asking": {unasked: true, kept: true},
			"patched with the same thread": {sameThread: true, kept: true},
			"marked in the new thread":     {fromNewThread: true, kept: true},
		} {
			t.Run(relay+"/"+name, func(t *testing.T) {
				f := newFixture(t)
				caller, target := uuid.New(), uuid.New()
				createTestChat(t, f.ds, caller, f.owner)
				createTestChat(t, f.ds, target, f.owner)
				if tc.sameThread {
					target = f.bound
				}
				if tc.fromNewThread {
					caller = target
				}
				if tc.unasked {
					require.NoError(t, f.allowUnasked())
				}
				require.NoError(t, f.arm(caller, !tc.composer))
				require.NoError(t, f.move(target))

				pending, err := f.pendingInChat(caller)
				require.NoError(t, err)
				if tc.kept {
					assert.Equal(t, []uuid.UUID{f.boundBindingID}, pending)
				} else {
					assert.Empty(t, pending)
				}
			})
		}
	}
}

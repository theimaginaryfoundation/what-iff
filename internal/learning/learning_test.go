package learning

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type fakeStore struct {
	lessons map[uuid.UUID][]string
	addErr  error
}

func (f *fakeStore) ListLessonCompletions(_ context.Context, userID uuid.UUID) ([]string, error) {
	return slices.Clone(f.lessons[userID]), nil
}

func (f *fakeStore) AddLessonCompletion(_ context.Context, userID uuid.UUID, lessonID string) error {
	if f.addErr != nil {
		return f.addErr
	}
	if f.lessons == nil {
		f.lessons = map[uuid.UUID][]string{}
	}
	if !slices.Contains(f.lessons[userID], lessonID) {
		f.lessons[userID] = append(f.lessons[userID], lessonID)
	}
	return nil
}

// fakeRewarder pays each offered lesson once, as a Rewarder must. fail, when set, runs first in
// both calls.
type fakeRewarder struct {
	offers map[string]int64
	fail   func() error
	grants int
}

func (f *fakeRewarder) Offers(context.Context, uuid.UUID) (map[string]int64, error) {
	if f.fail != nil {
		if err := f.fail(); err != nil {
			return nil, err
		}
	}
	return f.offers, nil
}

func (f *fakeRewarder) Grant(ctx context.Context, _ uuid.UUID, lessonID string) (int64, error) {
	f.grants++
	if f.fail != nil {
		if err := f.fail(); err != nil {
			return 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	paid := f.offers[lessonID]
	delete(f.offers, lessonID)
	return paid, nil
}

func link(t *testing.T, r Rewarder) {
	t.Helper()
	SetRewarder(r)
	t.Cleanup(func() { SetRewarder(nil) })
}

func TestCompleteWithoutARewarder(t *testing.T) {
	svc := NewService(&fakeStore{}, zap.NewNop())
	ctx, user := context.Background(), uuid.New()

	p, err := svc.Progress(ctx, user)
	require.NoError(t, err)
	assert.Equal(t, Progress{Completed: []string{}, Rewards: map[string]int64{}}, p, "empty, never null")

	for _, lesson := range []string{"make-a-memory", "first-look", "make-a-memory"} {
		c, err := svc.Complete(ctx, user, lesson)
		require.NoError(t, err)
		assert.Zero(t, c.GrantedCredits)
		assert.Equal(t, map[string]int64{}, c.Rewards)
	}
	p, err = svc.Progress(ctx, user)
	require.NoError(t, err)
	assert.Equal(t, []string{"make-a-memory", "first-look"}, p.Completed)
}

func TestCompletePaysOnce(t *testing.T) {
	link(t, &fakeRewarder{offers: map[string]int64{"first-look": 100, "make-a-memory": 50}})
	svc := NewService(&fakeStore{}, zap.NewNop())
	ctx, user := context.Background(), uuid.New()

	first, err := svc.Complete(ctx, user, "first-look")
	require.NoError(t, err)
	assert.EqualValues(t, 100, first.GrantedCredits)
	assert.Equal(t, map[string]int64{"make-a-memory": 50}, first.Rewards, "no longer offers what it just paid")

	again, err := svc.Complete(ctx, user, "first-look")
	require.NoError(t, err)
	assert.Zero(t, again.GrantedCredits)
	assert.Equal(t, []string{"first-look"}, again.Completed)
}

func TestCompleteSurvivesAFailingRewarderAndRetriesTheGrant(t *testing.T) {
	cases := map[string]func() error{
		"error": func() error { return errors.New("ledger down") },
		"panic": func() error { panic("bug in the build's rewarder") },
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			r := &fakeRewarder{offers: map[string]int64{"first-look": 100}, fail: fail}
			link(t, r)
			svc := NewService(&fakeStore{}, zap.NewNop())
			ctx, user := context.Background(), uuid.New()

			c, err := svc.Complete(ctx, user, "first-look")
			require.NoError(t, err)
			assert.Equal(t, Completion{Progress: Progress{Completed: []string{"first-look"}, Rewards: map[string]int64{}}}, c)

			r.fail = nil
			c, err = svc.Complete(ctx, user, "first-look")
			require.NoError(t, err)
			assert.EqualValues(t, 100, c.GrantedCredits)
		})
	}
}

func TestCompletePaysAfterTheClientHangsUp(t *testing.T) {
	link(t, &fakeRewarder{offers: map[string]int64{"first-look": 100}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c, err := NewService(&fakeStore{}, zap.NewNop()).Complete(ctx, uuid.New(), "first-look")
	require.NoError(t, err)
	assert.EqualValues(t, 100, c.GrantedCredits)
}

func TestCompleteDoesNotPayForWhatItCouldNotSave(t *testing.T) {
	r := &fakeRewarder{offers: map[string]int64{"first-look": 100}}
	link(t, r)
	_, err := NewService(&fakeStore{addErr: errors.New("db down")}, zap.NewNop()).Complete(context.Background(), uuid.New(), "first-look")
	require.Error(t, err)
	assert.Zero(t, r.grants)
}

func TestCompleteChecksTheLessonID(t *testing.T) {
	svc := NewService(&fakeStore{}, zap.NewNop())
	ctx := context.Background()
	for _, id := range []string{"a", "first-look", "lesson-2", strings.Repeat("a", 64)} {
		_, err := svc.Complete(ctx, uuid.New(), id)
		assert.NoError(t, err, "%q", id)
	}
	for _, id := range []string{"", " first-look", "first-look\n", "First-Look", "first_look", "-first", "first-", "first--look", "é", strings.Repeat("a", 65)} {
		_, err := svc.Complete(ctx, uuid.New(), id)
		assert.ErrorIs(t, err, ErrInvalidLessonID, "%q", id)
	}
}

func TestCompleteCapsLessonsPerAccount(t *testing.T) {
	svc := NewService(&fakeStore{}, zap.NewNop())
	ctx, user := context.Background(), uuid.New()
	for i := range MaxLessons {
		_, err := svc.Complete(ctx, user, fmt.Sprintf("lesson-%d", i))
		require.NoError(t, err)
	}
	_, err := svc.Complete(ctx, user, "one-more")
	assert.ErrorIs(t, err, ErrTooManyLessons)
	_, err = svc.Complete(ctx, user, "lesson-0")
	assert.NoError(t, err, "a finished lesson can still be repeated")
	_, err = svc.Complete(ctx, uuid.New(), "one-more")
	assert.NoError(t, err, "the cap is per account")
}

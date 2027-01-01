package relaykit

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestAClosedQueueGivesBackWhatWaitsAndTakesNoMore(t *testing.T) {
	started, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	q := &TurnQueue[string]{Run: func(_ context.Context, batch []string) {
		assert.Equal(t, []string{"running"}, batch)
		close(started)
		<-release
		close(ended)
	}}
	chat := uuid.New()
	require.True(t, q.Enqueue(t.Context(), chat, "running"))
	<-started
	require.True(t, q.Enqueue(t.Context(), chat, "one"))
	require.True(t, q.Enqueue(t.Context(), chat, "two"))
	var left []string
	q.Left = func(s string) { left = append(left, s) }

	assert.False(t, q.Closed())
	assert.Equal(t, []string{"one", "two"}, q.Close())
	assert.Equal(t, []string{"one", "two"}, left)
	assert.True(t, q.Closed())
	assert.False(t, q.Enqueue(t.Context(), chat, "three"))
	assert.False(t, q.Enqueue(t.Context(), uuid.New(), "elsewhere"))
	close(release)
	<-ended
}

// slowConn takes until release to close.
type slowConn struct {
	closing chan<- struct{}
	release <-chan struct{}
}

func (c slowConn) Close() error { c.closing <- struct{}{}; <-c.release; return nil }

type countedLocker struct{ held atomic.Int32 }

func (l *countedLocker) TryAcquire(context.Context) (Lock, bool, error) {
	l.held.Add(1)
	return countedLock{l}, true, nil
}

type countedLock struct{ l *countedLocker }

func (countedLock) IsHealthy(context.Context) (bool, error) { return true, nil }
func (c countedLock) Release(context.Context) error         { c.l.held.Add(-1); return nil }

// The lock goes to the next server only once every connection is closed, and what the connections
// delivered keeps its context.
func TestStoppingASupervisorHandsTheLockOverAndCancelsNothing(t *testing.T) {
	closing, release := make(chan struct{}), make(chan struct{})
	locker := &countedLocker{}
	var handed context.Context
	led, noLonger := make(chan struct{}), make(chan struct{})
	s := &Supervisor[uuid.UUID]{
		Name: "test", Locker: locker, Logger: zap.NewNop(),
		List:        func(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{{1}, {2}}, nil },
		Key:         func(id uuid.UUID) uuid.UUID { return id },
		Fingerprint: func(uuid.UUID) string { return "" },
		Dial: func(ctx context.Context, _ uuid.UUID) (Conn, error) {
			handed = ctx
			return slowConn{closing, release}, nil
		},
		OnLead: func(_ context.Context, until <-chan struct{}) { close(led); <-until; close(noLonger) },
	}
	go s.Run(t.Context())
	<-led
	require.Eventually(t, func() bool { return len(s.Connected()) == 2 }, time.Second, time.Millisecond)

	stopped := make(chan struct{})
	go func() { s.Stop(t.Context()); close(stopped) }()
	<-closing
	<-closing // both at once: neither has finished
	assert.EqualValues(t, 1, locker.held.Load())
	close(release)
	<-stopped
	<-noLonger
	assert.EqualValues(t, 0, locker.held.Load())
	assert.NoError(t, handed.Err())

	s.Run(t.Context()) // returns: a stopped supervisor never leads again
	assert.EqualValues(t, 0, locker.held.Load())
}

func TestADrainWaitsForWorkCutsTurnsAndThenGivesUp(t *testing.T) {
	s := &Stopping{Grace: 10 * time.Millisecond}
	turn, turnEnds, ok := s.Begin(t.Context())
	require.True(t, ok)
	post, postEnds, ok := s.Begin(t.Context())
	require.True(t, ok)
	go func() {
		<-s.Cut()
		assert.NoError(t, turn.Err(), "a turn that is cut off still has to tell people")
		turnEnds()
		<-post.Done()
		postEnds()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), recordMargin+50*time.Millisecond)
	defer cancel()
	first := false
	s.Drain(ctx, func(context.Context) { first = true })

	assert.True(t, first)
	assert.NoError(t, ctx.Err(), "what was given up on had time left to record that")
	_, _, ok = s.Begin(t.Context())
	assert.False(t, ok, "nothing begins after a drain")
}

func TestAnIdleRelayDrainsAtOnce(t *testing.T) {
	s := &Stopping{Grace: time.Hour}
	s.Drain(t.Context(), func(context.Context) {})
}

func TestAPersonIsToldOnceAndAgainOnlyIfItNeverArrived(t *testing.T) {
	var told Told
	claims, posts, releases := 0, 0, 0
	tell := func(who string, arrives bool) {
		told.Tell(t.Context(), who, "m", func(context.Context) bool { claims++; return true }, func() bool { posts++; return arrives }, func(context.Context) { releases++ })
	}
	tell("alice", false)
	assert.Equal(t, []int{1, 1, 1}, []int{claims, posts, releases})
	tell("alice", true)
	tell("alice", true)
	tell("bob", true)
	assert.Equal(t, []int{5, 3, 1}, []int{claims, posts, releases}, "her other messages are claimed all the same, the one given back once more")

	told.Tell(t.Context(), "carol", "m", func(context.Context) bool { return false }, func() bool { t.Error("another server has it"); return true }, func(context.Context) {})
}

// Two messages of hers got no notice before one did. That one covers them, so nobody else tells her
// about them.
func TestANoticeThatArrivesCoversTheMessagesGivenBackBefore(t *testing.T) {
	var told Told
	free := map[string]bool{"one": true, "two": true, "three": true}
	tell := func(message string, arrives bool) {
		told.Tell(t.Context(), "alice", message, func(context.Context) bool { was := free[message]; free[message] = false; return was },
			func() bool { return arrives }, func(context.Context) { free[message] = true })
	}
	tell("three", false)
	tell("two", false)
	assert.Equal(t, map[string]bool{"one": true, "two": true, "three": true}, free)
	tell("one", true)
	assert.Equal(t, map[string]bool{"one": false, "two": false, "three": false}, free)
}

// Her first message's turn is cut off before the notice for her newest one, which waited, is on its
// way.
func TestANoticeGoesUnderTheNewestMessage(t *testing.T) {
	for _, tt := range []struct {
		name string
		// arrives: whether the notice for "two" does. dropped: "two" gets none after all, or is taken by
		// another server.
		arrives, dropped, taken bool
		posted                  []string
		free                    map[string]bool
	}{
		{name: "it covers the older one", arrives: true, posted: []string{"two"}, free: map[string]bool{"one": false, "two": false}},
		{name: "it is refused", posted: []string{"two"}, free: map[string]bool{"one": true, "two": true}},
		{name: "it is not needed", dropped: true, arrives: true, posted: []string{"one"}, free: map[string]bool{"one": false, "two": true}},
		{name: "another server gives it", taken: true, arrives: true, posted: []string{"one"}, free: map[string]bool{"one": false, "two": false}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var told Told
			var posted []string
			free := map[string]bool{"one": true, "two": !tt.taken}
			tell := func(message string) {
				told.Tell(t.Context(), "alice", message, func(context.Context) bool { was := free[message]; free[message] = false; return was },
					func() bool { posted = append(posted, message); return tt.arrives }, func(context.Context) { free[message] = true })
			}
			told.Expect("alice", "one")
			told.Expect("alice", "two")
			told.Drop("alice", "one") // not the one expected any more
			tell("one")
			assert.Empty(t, posted)
			assert.True(t, free["one"], "the next server finds it if this one ends here")
			if tt.dropped {
				told.Drop("alice", "two")
			} else {
				tell("two")
			}
			if tt.dropped || tt.taken {
				tell("one") // an older one of hers that waited too
			}
			assert.Equal(t, tt.posted, posted)
			assert.Equal(t, tt.free, free)
		})
	}
}

// A turn's context ends with it, which can be before the notice that covers its message arrives, or
// while that notice is still being posted.
func TestAMessageIsCoveredAfterItsOwnTurnEnded(t *testing.T) {
	ended, end := context.WithCancel(t.Context())
	end()
	var told Told
	free := map[string]bool{"one": true, "two": true, "three": true}
	tell := func(ctx context.Context, message string) {
		told.Tell(ctx, "alice", message, func(ctx context.Context) bool {
			if ctx.Err() != nil {
				return false
			}
			was := free[message]
			free[message] = false
			return was
		}, func() bool { return true }, func(context.Context) { t.Error("the notice arrived") })
	}
	told.Expect("alice", "three")
	tell(ended, "one")
	tell(t.Context(), "three")
	tell(ended, "two")
	assert.Equal(t, map[string]bool{"one": false, "two": false, "three": false}, free)
}

// A relay that was given up on cannot post, so it leaves the message to the next server.
func TestNothingIsTakenForANoticeOnceTheRelayWasGivenUpOn(t *testing.T) {
	ended, end := context.WithCancel(t.Context())
	end()
	var told Told
	told.Tell(ended, "alice", "one", func(ctx context.Context) bool { return ctx.Err() == nil },
		func() bool { t.Error("it cannot be posted"); return false }, func(context.Context) { t.Error("it was not taken") })
}

func TestAReplyAndARestartNoticeExcludeEachOther(t *testing.T) {
	r := Replies{TTL: time.Minute}
	answered, left := uuid.New(), uuid.New()
	assert.True(t, r.Answer(answered))
	assert.True(t, r.Answer(answered), "a later attempt at the same reply")
	assert.False(t, r.Leave(answered))
	assert.True(t, r.Leave(left))
	assert.False(t, r.Answer(left))
}

type leftover struct {
	name string
	turn *uuid.UUID
	at   time.Time
}

func TestRecoveryPostsTellsOrLeavesAloneByHowTheTurnEnded(t *testing.T) {
	now, reply := time.Now(), uuid.New()
	fresh, stale := now, now.Add(-time.Hour)
	for _, tt := range []struct {
		name string
		job  *models.Job
		// began is false for a message whose turn never started; at is when it came.
		began bool
		at    time.Time
		// told: someone in the turn got a notice.
		told bool
		want string
	}{
		{"a saved reply", &models.Job{Status: models.JobStatusComplete, ResultID: &reply}, true, stale, false, "post"},
		{"a reply saved before the turn's last steps", &models.Job{Status: models.JobStatusInferenceComplete, ResultID: &reply}, true, stale, false, "post"},
		{"a reply saved after the first notices", &models.Job{Status: models.JobStatusComplete, ResultID: &reply}, true, stale, true, "tell"},
		{"a failed turn", &models.Job{Status: models.JobStatusFailed}, true, stale, false, "tell"},
		{"a failed turn with part of a reply", &models.Job{Status: models.JobStatusFailed, ResultID: &reply}, true, stale, false, "tell"},
		{"a turn gone quiet", &models.Job{Status: models.JobStatusProcessing, UpdatedAt: stale}, true, stale, false, "tell"},
		{"a turn another server runs", &models.Job{Status: models.JobStatusProcessing, UpdatedAt: now.Add(time.Hour)}, true, stale, false, ""},
		{"a reply saved a moment before the server was killed", &models.Job{Status: models.JobStatusProcessing, ResultID: &reply, UpdatedAt: stale}, true, stale, false, "post"},
		{"a turn the owner stopped", &models.Job{Status: models.JobStatusCancelled}, true, stale, false, ""},
		{"a turn the owner stopped with part of a reply", &models.Job{Status: models.JobStatusCancelled, ResultID: &reply}, true, stale, false, ""},
		{"a turn that never began", nil, false, stale, false, "tell"},
		{"a turn about to begin", nil, false, fresh, false, ""},
		{"a message that came since", &models.Job{Status: models.JobStatusFailed}, true, now.Add(time.Hour), false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := leftover{name: "m", at: tt.at}
			if tt.began {
				id := uuid.New()
				l.turn = &id
			}
			var mu sync.Mutex
			did := ""
			looks := 0
			until := make(chan struct{})
			Recovery[leftover]{
				Unanswered: func(context.Context, time.Time) ([]leftover, error) {
					if looks++; looks == 2 {
						close(until)
					}
					return []leftover{l}, nil
				},
				Of:  func(l leftover) (*uuid.UUID, time.Time, bool) { return l.turn, l.at, tt.told },
				Job: func(context.Context, uuid.UUID) (*models.Job, error) { return tt.job, nil },
				Post: func(_ context.Context, _ []leftover, _ *models.Job, id uuid.UUID) bool {
					mu.Lock()
					defer mu.Unlock()
					assert.Equal(t, reply, id)
					did += "post"
					return true
				},
				Tell:     func(context.Context, []leftover, *Told) { mu.Lock(); defer mu.Unlock(); did += "tell" },
				Stopping: &Stopping{}, Logger: zap.NewNop(), RecoveryTiming: RecoveryTiming{Every: 5 * time.Millisecond, Stale: time.Minute},
			}.Run(t.Context(), until)
			assert.Equal(t, tt.want, did)
		})
	}
}

// Someone with a message in each of two ended turns is told once, so the newer turn comes first.
func TestRecoveryTellsTheNewestTurnFirst(t *testing.T) {
	at, first, second := time.Now().Add(-time.Hour), uuid.New(), uuid.New()
	until := make(chan struct{})
	var order []string
	Recovery[leftover]{
		Unanswered: func(context.Context, time.Time) ([]leftover, error) {
			return []leftover{{"one", &first, at}, {"two", &second, at.Add(time.Minute)}, {"three", nil, at.Add(2 * time.Minute)}}, nil
		},
		Of: func(l leftover) (*uuid.UUID, time.Time, bool) { return l.turn, l.at, false },
		Job: func(context.Context, uuid.UUID) (*models.Job, error) {
			return &models.Job{Status: models.JobStatusFailed}, nil
		},
		Tell: func(_ context.Context, from []leftover, _ *Told) {
			if order = append(order, from[0].name); len(order) == 3 {
				close(until)
			}
		},
		Stopping: &Stopping{}, Logger: zap.NewNop(), RecoveryTiming: RecoveryTiming{Every: time.Hour, Stale: time.Minute},
	}.Run(t.Context(), until)
	assert.Equal(t, []string{"three", "two", "one"}, order)
}

func TestRecoveryTakesATurnsMessagesTogetherAndEnds(t *testing.T) {
	at, turn, reply := time.Now().Add(-time.Hour), uuid.New(), uuid.New()
	var posts [][]leftover
	links := []leftover{{"one", &turn, at}, {"two", &turn, at}}
	Recovery[leftover]{
		Unanswered: func(context.Context, time.Time) ([]leftover, error) { return links, nil },
		Of:         func(l leftover) (*uuid.UUID, time.Time, bool) { return l.turn, l.at, false },
		Job: func(context.Context, uuid.UUID) (*models.Job, error) {
			return &models.Job{Status: models.JobStatusComplete, ResultID: &reply}, nil
		},
		Post: func(_ context.Context, from []leftover, _ *models.Job, _ uuid.UUID) bool {
			posts = append(posts, from)
			return len(posts) == 2 // the first time the platform is not connected yet
		},
		Tell:     func(context.Context, []leftover, *Told) { t.Error("there is a reply") },
		Stopping: &Stopping{}, Logger: zap.NewNop(), RecoveryTiming: RecoveryTiming{Every: 5 * time.Millisecond, Stale: 20 * time.Millisecond},
	}.Run(t.Context(), make(chan struct{}))
	assert.Equal(t, [][]leftover{links, links}, posts)
}

// One message that can't be dealt with does not keep the others from their answer, nor the server
// from stopping in order.
func TestRecoveryGoesOnAfterAMessageThatPanics(t *testing.T) {
	at, bad, good, reply := time.Now().Add(-time.Hour), uuid.New(), uuid.New(), uuid.New()
	posted := 0
	stopping := &Stopping{}
	Recovery[leftover]{
		Unanswered: func(context.Context, time.Time) ([]leftover, error) {
			return []leftover{{"bad", &bad, at}, {"good", &good, at}}, nil
		},
		Of: func(l leftover) (*uuid.UUID, time.Time, bool) { return l.turn, l.at, false },
		Job: func(context.Context, uuid.UUID) (*models.Job, error) {
			return &models.Job{Status: models.JobStatusComplete, ResultID: &reply}, nil
		},
		Post: func(_ context.Context, from []leftover, _ *models.Job, _ uuid.UUID) bool {
			if from[0].name == "bad" {
				panic("oh")
			}
			posted++
			return true
		},
		Stopping: stopping, Logger: zap.NewNop(), RecoveryTiming: RecoveryTiming{Every: 5 * time.Millisecond, Stale: 20 * time.Millisecond},
	}.Run(t.Context(), make(chan struct{}))
	assert.Equal(t, 1, posted)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopping.Drain(ctx, func(context.Context) {})
	assert.NoError(t, ctx.Err(), "nothing is left running")
}

func TestRecoveryGoesOnAfterANoticeThatPanics(t *testing.T) {
	at, bad, good := time.Now().Add(-time.Hour), uuid.New(), uuid.New()
	told := 0
	stopping := &Stopping{}
	Recovery[leftover]{
		Unanswered: func(context.Context, time.Time) ([]leftover, error) {
			return []leftover{{"good", &good, at}, {"bad", &bad, at}}, nil
		},
		Of: func(l leftover) (*uuid.UUID, time.Time, bool) { return l.turn, l.at, false },
		Job: func(context.Context, uuid.UUID) (*models.Job, error) {
			return &models.Job{Status: models.JobStatusFailed}, nil
		},
		Tell: func(_ context.Context, from []leftover, _ *Told) {
			if from[0].name == "bad" {
				panic("oh")
			}
			told++
		},
		Stopping: stopping, Logger: zap.NewNop(), RecoveryTiming: RecoveryTiming{Every: 5 * time.Millisecond, Stale: 20 * time.Millisecond},
	}.Run(t.Context(), make(chan struct{}))
	assert.Positive(t, told)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stopping.Drain(ctx, func(context.Context) {})
	assert.NoError(t, ctx.Err(), "nothing is left running")
}

func TestAPanicWhenLeadingBeginsLeavesTheConnectionsOpen(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	s := &Supervisor[uuid.UUID]{
		Name: "test", Locker: SingleInstanceLocker{}, Logger: zap.New(core),
		List:        func(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{{1}}, nil },
		Key:         func(id uuid.UUID) uuid.UUID { return id },
		Fingerprint: func(uuid.UUID) string { return "" },
		Dial:        func(context.Context, uuid.UUID) (Conn, error) { return idleConn{}, nil },
		OnLead:      func(context.Context, <-chan struct{}) { panic("oh") },
	}
	go s.Run(t.Context())
	require.Eventually(t, func() bool { return logs.Len() == 1 && len(s.Connected()) == 1 }, time.Second, time.Millisecond)
	s.Stop(t.Context())
}

type idleConn struct{}

func (idleConn) Close() error { return nil }

// tellDuring runs each of others while the notice for "one" is being posted, and reports which
// messages the next server would still find.
func tellDuring(t *testing.T, arrives bool, others ...string) (free map[string]bool, posted []string, told *Told, tell func(string, func() bool)) {
	t.Helper()
	told = &Told{}
	free = map[string]bool{"one": true, "two": true, "three": true}
	tell = func(message string, post func() bool) {
		told.Tell(t.Context(), "alice", message, func(context.Context) bool { was := free[message]; free[message] = false; return was },
			post, func(context.Context) { free[message] = true })
	}
	tell("one", func() bool {
		posted = append(posted, "one")
		for _, message := range others {
			tell(message, func() bool { posted = append(posted, message); return true })
		}
		return arrives
	})
	return free, posted, told, tell
}

// Another of her messages comes up while her notice is still on its way. It must not count as told
// before the notice arrives, or a failed one leaves it without a notice or a late reply.
func TestAMessageTooLateForItsOwnNoticeWaitsForTheOneOnItsWay(t *testing.T) {
	free, posted, _, _ := tellDuring(t, true, "two")
	assert.Equal(t, []string{"one"}, posted)
	assert.Equal(t, map[string]bool{"one": false, "two": false, "three": true}, free)

	free, posted, told, tell := tellDuring(t, false, "two")
	assert.Equal(t, []string{"one"}, posted)
	assert.Equal(t, map[string]bool{"one": true, "two": true, "three": true}, free, "the next server finds both")
	told.Expect("alice", "three")
	tell("three", func() bool { return true })
	assert.Equal(t, map[string]bool{"one": false, "two": false, "three": false}, free, "the next notice covers both")
}

// The newest message is told about while an older one's notice is on its way, which then fails.
func TestAMessageExpectedDuringAFailingNoticeHoldsNobodyUp(t *testing.T) {
	var told Told
	posts := 0
	tell := func(message string, post func() bool) {
		told.Tell(t.Context(), "alice", message, func(context.Context) bool { return true }, post, func(context.Context) {})
	}
	tell("one", func() bool {
		told.Expect("alice", "two")
		tell("two", func() bool { posts++; return true })
		return false
	})
	tell("one", func() bool { posts++; return true })
	assert.Equal(t, 1, posts, "nothing waits for a message that already came")
}

// Two messages are taken at the same moment, before either notice is on its way.
func TestTwoMessagesTakenAtOnceAreBothGivenBackWhenTheNoticeFails(t *testing.T) {
	for _, arrives := range []bool{true, false} {
		var told Told
		var mu sync.Mutex
		taken := map[string]bool{}
		claim := func(message string) bool {
			mu.Lock()
			defer mu.Unlock()
			was := taken[message]
			taken[message] = true
			return !was
		}
		release := func(message string) func(context.Context) {
			return func(context.Context) { mu.Lock(); defer mu.Unlock(); taken[message] = false }
		}
		posting, secondDone, firstDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
		told.Tell(t.Context(), "alice", "two", func(context.Context) bool {
			go func() {
				defer close(firstDone)
				told.Tell(context.Background(), "alice", "one", func(context.Context) bool { return claim("one") },
					func() bool { close(posting); <-secondDone; return arrives }, release("one"))
			}()
			<-posting // "one" is on its way by the time "two" is taken
			return claim("two")
		}, func() bool { t.Error("she gets one notice"); return true }, release("two"))
		close(secondDone)
		<-firstDone
		assert.Equal(t, map[string]bool{"one": arrives, "two": arrives}, taken)
	}
}

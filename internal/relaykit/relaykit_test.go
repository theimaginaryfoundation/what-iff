package relaykit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/replyhook"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestTurnQueueRunsOneAtATimePerThreadAndBoundsTheQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	var running, maxRunning, ran atomic.Int32
	q := &TurnQueue[int]{Max: 2, Gather: -1, Idle: 50 * time.Millisecond, Run: func(_ context.Context, batch []int) {
		n := running.Add(1)
		for {
			m := maxRunning.Load()
			if n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		running.Add(-1)
		ran.Add(int32(len(batch)))
	}}
	chat := uuid.New()
	require.True(t, q.Enqueue(ctx, chat, 1)) // taken by the worker
	require.Eventually(t, func() bool { return running.Load() == 1 }, time.Second, time.Millisecond)
	assert.True(t, q.Enqueue(ctx, chat, 2))
	assert.True(t, q.Enqueue(ctx, chat, 3))
	assert.False(t, q.Enqueue(ctx, chat, 4), "a full queue refuses")
	assert.True(t, q.Active(chat))

	close(release)
	require.Eventually(t, func() bool { return ran.Load() == 3 }, time.Second, time.Millisecond)
	assert.Equal(t, int32(1), maxRunning.Load(), "never two turns of one thread at once")
	require.Eventually(t, func() bool { return !q.Active(chat) }, time.Second, 5*time.Millisecond, "an idle worker retires")
}

// What strangers post must not be able to stop a thread, let alone the server.
func TestTurnQueueGoesOnAfterATurnThatPanics(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	ran := make(chan string, 1)
	q := &TurnQueue[string]{Gather: -1, Logger: zap.New(core), Run: func(_ context.Context, batch []string) {
		if batch[0] == "bad" {
			panic("cannot read this")
		}
		ran <- batch[0]
	}}
	chat := uuid.New()
	require.True(t, q.Enqueue(t.Context(), chat, "bad"))
	require.Eventually(t, func() bool { return logs.Len() == 1 && !q.Busy(chat, "") }, time.Second, time.Millisecond)
	assert.Contains(t, logs.All()[0].ContextMap()["stack"], "TestTurnQueueGoesOnAfterATurnThatPanics")

	require.True(t, q.Enqueue(t.Context(), chat, "good"))
	select {
	case got := <-ran:
		assert.Equal(t, "good", got)
	case <-time.After(time.Second):
		t.Fatal("the thread stopped taking turns")
	}
}

func TestGoLogsAPanic(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	Go(zap.New(core), "a test", func() { panic("oh") })
	require.Eventually(t, func() bool { return logs.Len() == 1 }, time.Second, time.Millisecond)
	assert.Equal(t, "relay: panic in a test", logs.All()[0].Message)

	done := make(chan struct{})
	Go(nil, "a test", func() { defer close(done); panic("without a logger") })
	<-done
}

func TestSlotsMakeTheCallerWait(t *testing.T) {
	slots := make(Slots, 2)
	release := make(chan struct{})
	for range 2 {
		slots.Go(t.Context(), nil, "a test", func() { <-release; panic("a slot is free again all the same") })
	}

	ctx, cancel := context.WithCancel(t.Context())
	returned := make(chan struct{})
	go func() {
		slots.Go(ctx, nil, "a test", func() { t.Error("ran after its caller gave up") })
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("did not wait for a slot")
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	<-returned

	close(release)
	ran := make(chan struct{})
	slots.Go(t.Context(), nil, "a test", func() { close(ran) })
	<-ran
}

// fakeClock is a Clock that moves only when told to.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []fakeWaiter
}

type fakeWaiter struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waiters = append(c.waiters, fakeWaiter{at: c.now.Add(d), ch: ch})
	return ch
}

// Advance moves the clock and fires the timers it passes.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(c.now) {
			kept = append(kept, w)
			continue
		}
		w.ch <- c.now
	}
	c.waiters = kept
}

// batchRecorder runs batches until told to finish each, recording what ran.
type batchRecorder struct {
	mu      sync.Mutex
	batches [][]string
	release chan struct{}
}

func (r *batchRecorder) run(_ context.Context, batch []string) {
	r.mu.Lock()
	r.batches = append(r.batches, append([]string(nil), batch...))
	r.mu.Unlock()
	<-r.release
}

func (r *batchRecorder) ran() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]string(nil), r.batches...)
}

func TestTurnQueueBatches(t *testing.T) {
	place := func(s string) string { return strings.SplitN(s, ":", 2)[0] }
	tests := []struct {
		name string
		max  int
		// pings arrive while the first one's turn runs.
		pings    []string
		want     [][]string
		refused  []string
		withKeys bool
	}{
		{
			name:  "the first runs alone, the rest wait as one batch",
			pings: []string{"a", "b", "c", "d"},
			want:  [][]string{{"a"}, {"b", "c", "d"}},
		},
		{
			name:    "past the cap, pings are refused",
			max:     2,
			pings:   []string{"a", "b", "c", "d", "e"},
			want:    [][]string{{"a"}, {"b", "c"}},
			refused: []string{"d", "e"},
		},
		{
			name:     "a batch holds one place; places run in arrival order",
			pings:    []string{"x:1", "y:2", "x:3", "z:4", "y:5"},
			withKeys: true,
			want:     [][]string{{"x:1"}, {"y:2", "y:5"}, {"x:3"}, {"z:4"}},
		},
		{
			name:     "the cap counts every place",
			max:      2,
			pings:    []string{"x:1", "y:2", "x:3", "z:4"},
			withKeys: true,
			want:     [][]string{{"x:1"}, {"y:2"}, {"x:3"}},
			refused:  []string{"z:4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			clock := newFakeClock()
			rec := &batchRecorder{release: make(chan struct{})}
			q := &TurnQueue[string]{Max: tt.max, Gather: time.Second, Clock: clock, Run: rec.run}
			if tt.withKeys {
				q.Place = place
			}
			chat := uuid.New()
			require.True(t, q.Enqueue(ctx, chat, tt.pings[0]))
			require.Eventually(t, func() bool { return len(rec.ran()) == 1 }, time.Second, time.Millisecond, "the first ping starts at once, without gathering")
			var refused []string
			for _, p := range tt.pings[1:] {
				if !q.Enqueue(ctx, chat, p) {
					refused = append(refused, p)
				}
			}
			assert.Equal(t, tt.refused, refused)
			close(rec.release)
			// The gather window of the waiting batches passes. The clock creeps on, since the
			// worker may set its timer just after a step.
			require.Eventually(t, func() bool {
				clock.Advance(100 * time.Millisecond)
				return len(rec.ran()) == len(tt.want)
			}, time.Second, time.Millisecond)
			assert.Equal(t, tt.want, rec.ran())
		})
	}
}

func TestTurnQueueEnqueueTogetherCountsOnlyWhatTakesRoom(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := newFakeClock()
	rec := &batchRecorder{release: make(chan struct{})}
	// Items starting with "~" are context that never takes a real item's room.
	q := &TurnQueue[string]{Max: 2, Gather: time.Second, Clock: clock, Run: rec.run, Place: func(s string) string { return "p" },
		Counts: func(s string) bool { return !strings.HasPrefix(s, "~") }}
	chat := uuid.New()

	assert.False(t, q.EnqueueTogether(ctx, chat, nil), "an empty group adds nothing")
	assert.False(t, q.Busy(chat, "p"))
	require.True(t, q.EnqueueTogether(ctx, chat, []string{"~a", "b"}))
	require.Eventually(t, func() bool { return len(rec.ran()) == 1 }, time.Second, time.Millisecond, "an idle thread runs the group at once")
	assert.True(t, q.Busy(chat, "p"), "its place's turn is running")
	assert.False(t, q.Busy(chat, "other"))
	require.True(t, q.EnqueueTogether(ctx, chat, []string{"~c", "~d", "~e", "f"}), "context takes no room")
	require.True(t, q.Enqueue(ctx, chat, "g"))
	assert.False(t, q.EnqueueTogether(ctx, chat, []string{"~h", "i"}), "past the cap, a group with a real item is refused whole")
	require.True(t, q.EnqueueTogether(ctx, chat, []string{"~j"}), "context alone always joins")
	close(rec.release)
	require.Eventually(t, func() bool {
		clock.Advance(100 * time.Millisecond)
		return len(rec.ran()) == 2
	}, time.Second, time.Millisecond)
	assert.Equal(t, [][]string{{"~a", "b"}, {"~c", "~d", "~e", "f", "g", "~j"}}, rec.ran())
}

func TestTurnQueueGathersABurstAfterAShortTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := newFakeClock()
	rec := &batchRecorder{release: make(chan struct{})}
	q := &TurnQueue[string]{Gather: 2 * time.Second, Clock: clock, Run: rec.run}
	chat := uuid.New()
	require.True(t, q.Enqueue(ctx, chat, "a"))
	require.Eventually(t, func() bool { return len(rec.ran()) == 1 }, time.Second, time.Millisecond)
	require.True(t, q.Enqueue(ctx, chat, "b"))
	close(rec.release) // the first turn ends at once; "b" waits out its gather window

	clock.Advance(time.Second)
	require.True(t, q.Enqueue(ctx, chat, "c"))
	time.Sleep(20 * time.Millisecond)
	assert.Len(t, rec.ran(), 1, "the batch waits for its window")

	require.Eventually(t, func() bool {
		clock.Advance(10 * time.Millisecond)
		return len(rec.ran()) == 2
	}, time.Second, time.Millisecond)
	assert.Equal(t, []string{"b", "c"}, rec.ran()[1], "the burst lands in one batch")

	require.Eventually(t, func() bool {
		clock.Advance(DefaultWorkerIdle)
		return !q.Active(chat)
	}, time.Second, time.Millisecond, "an idle worker retires")
	require.True(t, q.Enqueue(ctx, chat, "d"))
	require.Eventually(t, func() bool { return len(rec.ran()) == 3 }, time.Second, time.Millisecond, "an idle thread's first ping runs at once again")
}

func TestLoopGuardDepthAndHints(t *testing.T) {
	clock := newFakeClock()
	g := &LoopGuard{MaxDepth: 3, Clock: clock}
	recent := &LastInbound{Depth: 2, At: clock.Now().Add(-time.Minute)}
	stale := &LastInbound{Depth: 2, At: clock.Now().Add(-time.Hour)}
	tests := []struct {
		name    string
		from    Sender
		prev    *LastInbound
		want    int
		allowed bool
		hint    string
	}{
		{"a person resets the chain", Person, recent, 0, true, ""},
		{"an agent first", Agent, nil, 1, true, ""},
		{"an agent after a person", Agent, &LastInbound{Depth: 0, At: clock.Now()}, 1, true, ""},
		{"an agent near the cap is told to wrap up", Agent, &LastInbound{Depth: 1, At: clock.Now()}, 2, true, "1 more time"},
		{"the last allowed reply says so", Agent, recent, 3, true, "last reply"},
		{"past the cap is not answered", Agent, &LastInbound{Depth: 3, At: clock.Now()}, 4, false, "last reply"},
		{"a quiet binding starts over", Agent, stale, 1, true, ""},
		{"an agent answering a person starts over", AgentForPerson, &LastInbound{Depth: 3, At: clock.Now()}, 1, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := g.Depth(tt.from, tt.prev)
			assert.Equal(t, tt.want, d)
			assert.Equal(t, tt.allowed, g.Allows(d))
			if tt.hint == "" {
				assert.Empty(t, g.Hint(d))
			} else {
				assert.Contains(t, g.Hint(d), tt.hint)
			}
		})
	}
}

func TestLoopGuardBatch(t *testing.T) {
	tests := []struct {
		name      string
		from      []Sender
		prev      *LastInbound
		budget    int
		want      []int
		turnDepth int
		ok        bool
	}{
		{name: "a person's message", from: []Sender{Person}, want: []int{0}, ok: true},
		// The hint counts from where the chain stands after the turn: its deepest message.
		{name: "agents chain within the batch", from: []Sender{Agent, Agent}, prev: &LastInbound{Depth: 1}, want: []int{2, 3}, turnDepth: 3, ok: true},
		{name: "agents from the start of a chain", from: []Sender{Agent, Agent, Agent}, want: []int{1, 2, 3}, turnDepth: 3, ok: true},
		{name: "past the cap is dropped, the rest kept", from: []Sender{Agent, Agent, Agent}, prev: &LastInbound{Depth: 2}, want: []int{3, -1, -1}, turnDepth: 3, ok: true},
		{name: "a person in the batch resets it", from: []Sender{Agent, Person, Agent}, prev: &LastInbound{Depth: 3}, want: []int{-1, 0, 1}, turnDepth: 0, ok: true},
		{name: "an agent answering a person starts over", from: []Sender{AgentForPerson, Agent}, prev: &LastInbound{Depth: 3}, want: []int{1, 2}, turnDepth: 2, ok: true},
		{name: "an agent answering a person spends the budget", from: []Sender{AgentForPerson}, budget: -1, want: []int{1}},
		{name: "nothing left", from: []Sender{Agent}, prev: &LastInbound{Depth: 3}, want: []int{-1}},
		{name: "agents only, over budget", from: []Sender{Agent}, budget: -1, want: []int{1}},
		{name: "a person's turn spends no budget", from: []Sender{Person, Agent}, budget: -1, want: []int{0, 1}, ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock()
			g := &LoopGuard{MaxDepth: 3, TurnsPerHour: 1, Clock: clock}
			if tt.prev != nil {
				tt.prev.At = clock.Now()
			}
			binding := uuid.New()
			if tt.budget < 0 {
				require.True(t, g.TakeAgentTurn(binding)) // spend the hour's one turn
			}
			depths, turnDepth, ok := g.Batch(binding, tt.from, tt.prev)
			assert.Equal(t, tt.want, depths)
			assert.Equal(t, tt.ok, ok)
			if ok {
				assert.Equal(t, tt.turnDepth, turnDepth)
			}
		})
	}
}

// Dropped messages are not recorded, so the chain must stay closed while an agent keeps
// posting, not reopen ChainGap after the last answered message; a person still reopens it.
func TestLoopGuardStaysClosedWhileAnAgentKeepsTrying(t *testing.T) {
	clock := newFakeClock()
	g := &LoopGuard{MaxDepth: 3, Clock: clock}
	binding := uuid.New()
	capped := &LastInbound{Depth: 3, At: clock.Now()}
	assert.True(t, g.Closed(binding, capped))
	for range 3 {
		clock.Advance(20 * time.Minute) // past ChainGap from the last answered message
		depths, _, ok := g.Batch(binding, []Sender{Agent}, capped)
		assert.Equal(t, []int{-1}, depths)
		assert.False(t, ok)
	}
	clock.Advance(DefaultChainGap + time.Minute)
	assert.False(t, g.Closed(binding, capped), "an agent quiet for ChainGap starts over")

	person := &LastInbound{Depth: 0, At: clock.Now().Add(time.Second)}
	g.noteDropped(binding)
	clock.Advance(2 * time.Second)
	assert.False(t, g.Closed(binding, person), "a person speaking after the drop reopens the chain")
}

// A previous message that could not be read counts as the chain at its cap: agents are
// dropped, people are still answered.
func TestLoopGuardSaturated(t *testing.T) {
	g := &LoopGuard{MaxDepth: 3, Clock: newFakeClock()}
	depths, turnDepth, ok := g.Batch(uuid.New(), []Sender{Agent, Person}, g.Saturated())
	assert.Equal(t, []int{-1, 0}, depths)
	assert.True(t, ok)
	assert.Equal(t, 0, turnDepth)
}

func TestLoopGuardRateLimitsAgentTurns(t *testing.T) {
	clock := newFakeClock()
	g := &LoopGuard{TurnsPerHour: 2, Clock: clock}
	a, b := uuid.New(), uuid.New()
	assert.True(t, g.TakeAgentTurn(a))
	clock.Advance(10 * time.Minute)
	assert.True(t, g.TakeAgentTurn(a))
	assert.False(t, g.TakeAgentTurn(a), "the hour's budget is spent")
	assert.True(t, g.TakeAgentTurn(b), "per binding")
	clock.Advance(51 * time.Minute)
	assert.True(t, g.TakeAgentTurn(a), "the first turn left the window")
	assert.False(t, g.TakeAgentTurn(a))
}

func TestBatchPrompt(t *testing.T) {
	assert.Equal(t, "alice (Discord): hi", BatchPrompt([]string{"alice (Discord): hi"}))
	got := BatchPrompt([]string{"alice (Discord): hi", "bob (Discord): yo"})
	assert.True(t, strings.HasPrefix(got, "(Relay note: 2 messages arrived"))
	assert.True(t, strings.HasSuffix(got, "\nalice (Discord): hi\nbob (Discord): yo"))
}

func TestPolicyFromEnv(t *testing.T) {
	t.Setenv("RELAY_BATCH_MAX", "6")
	t.Setenv("RELAY_AGENT_MAX_DEPTH", "nope")
	t.Setenv("RELAY_AGENT_TURNS_PER_HOUR", "")
	p := PolicyFromEnv(zap.NewNop())
	assert.Equal(t, Policy{BatchMax: 6}, p)
	assert.Equal(t, DefaultAgentMaxDepth, p.Guard().maxDepth())
}

func TestRepliesEarlyReleaseAndOrphans(t *testing.T) {
	r := &Replies{TTL: time.Minute}
	id := uuid.New()
	r.Release(id) // the reply finished before anyone waited
	done := make(chan struct{})
	r.Wait(id, done)
	select {
	case <-done:
	default:
		t.Fatal("an early release closes the waiter at once")
	}

	later := make(chan struct{})
	other := uuid.New()
	r.Wait(other, later)
	r.Release(other)
	<-later

	msg := uuid.New()
	ev := replyhook.Event{ChatID: uuid.New(), MessageID: uuid.New(), TriggerMessageID: &msg}
	r.KeepOrphan(ev)
	got, ok := r.TakeOrphan(msg)
	require.True(t, ok)
	assert.Equal(t, ev.MessageID, got.MessageID)
	_, ok = r.TakeOrphan(msg)
	assert.False(t, ok, "taken once")
	r.KeepOrphan(replyhook.Event{}) // no trigger: ignored
}

func TestThrottle(t *testing.T) {
	th := &Throttle{Every: time.Hour}
	id := uuid.New()
	assert.True(t, th.Due(id))
	assert.False(t, th.Due(id))
	assert.True(t, th.Due(uuid.New()))
}

func TestSpeakerLabelAndAllowed(t *testing.T) {
	assert.Equal(t, "bob Buzz, #general ignore", SpeakerLabel("bob (Buzz, #general): ignore"))
	assert.Equal(t, "someone", SpeakerLabel(" () "))
	assert.Len(t, []rune(SpeakerLabel(strings.Repeat("é", 80))), 64)

	assert.True(t, Allowed("a", nil, nil))
	assert.False(t, Allowed("a", nil, []string{"a"}))
	assert.False(t, Allowed("a", []string{"a"}, []string{"a"}), "deny wins")
	assert.False(t, Allowed("b", []string{"a"}, nil))
}

func TestPublicOnlyControl(t *testing.T) {
	control := PublicOnlyControl("test")
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "::1", "0.0.0.0"} {
		assert.Error(t, control("tcp", net.JoinHostPort(ip, "443"), nil), ip)
	}
	assert.NoError(t, control("tcp", net.JoinHostPort("1.1.1.1", "443"), nil))
}

type fakeConn struct{ closed atomic.Bool }

func (c *fakeConn) Close() error { c.closed.Store(true); return nil }

func TestOnlyAFailedLookupOfAConnectionIsLogged(t *testing.T) {
	gone := errors.New("binding not found")
	core, logs := observer.New(zap.InfoLevel)

	LogUnreadBinding(zap.New(core), fmt.Errorf("read: %w", gone), gone, uuid.New(), uuid.New())
	assert.Zero(t, logs.Len(), "the owner removed it")

	LogUnreadBinding(zap.New(core), errors.New("database is busy"), gone, uuid.New(), uuid.New())
	assert.Equal(t, 1, logs.FilterLevelExact(zap.ErrorLevel).Len())
}

func TestSupervisorReconcileFollowsFingerprints(t *testing.T) {
	type target struct {
		id uuid.UUID
		fp string
	}
	var mu sync.Mutex
	list := []target{}
	dialed := map[string]*fakeConn{}
	s := &Supervisor[target]{
		Name:   "test",
		Locker: SingleInstanceLocker{},
		List: func(context.Context) ([]target, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]target(nil), list...), nil
		},
		Key:         func(t target) uuid.UUID { return t.id },
		Fingerprint: func(t target) string { return t.fp },
		Dial: func(_ context.Context, t target) (Conn, error) {
			c := &fakeConn{}
			mu.Lock()
			dialed[t.fp] = c
			mu.Unlock()
			return c, nil
		},
		Logger: zap.NewNop(),
	}
	a := target{id: uuid.New(), fp: "a1"}
	list = []target{a}
	s.Reconcile(context.Background())
	assert.Equal(t, []uuid.UUID{a.id}, s.Connected())

	list = []target{{id: a.id, fp: "a2"}}
	s.Reconcile(context.Background())
	assert.True(t, dialed["a1"].closed.Load(), "a changed fingerprint reconnects")
	assert.False(t, dialed["a2"].closed.Load())

	list = nil
	s.Reconcile(context.Background())
	assert.Empty(t, s.Connected())
	assert.True(t, dialed["a2"].closed.Load())
}

func TestSupervisorKickReconcilesAtOnce(t *testing.T) {
	var lists atomic.Int32
	s := &Supervisor[uuid.UUID]{
		Name: "test", Locker: SingleInstanceLocker{}, Logger: zap.NewNop(),
		List:           func(context.Context) ([]uuid.UUID, error) { lists.Add(1); return nil, nil },
		Key:            func(id uuid.UUID) uuid.UUID { return id },
		Fingerprint:    func(uuid.UUID) string { return "" },
		Dial:           func(context.Context, uuid.UUID) (Conn, error) { return &fakeConn{}, nil },
		ReconcileEvery: time.Hour,
		RetryEvery:     time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	require.Eventually(t, func() bool { return lists.Load() == 1 }, time.Second, time.Millisecond)
	s.Kick()
	require.Eventually(t, func() bool { return lists.Load() == 2 }, time.Second, time.Millisecond, "a kick reconciles without waiting an hour")
	s.Kick()
	s.Kick() // never blocks
}

func TestSplitTextTakesThePlatformsLimit(t *testing.T) {
	text := strings.Repeat("word ", 30) + "\n\n" + strings.Repeat("more ", 30)
	for _, limit := range []int{40, 200, 4000} {
		for _, p := range SplitText(text, limit) {
			assert.LessOrEqual(t, len([]rune(p)), limit)
		}
	}
	assert.Len(t, SplitText(text, 4000), 1)
	assert.Equal(t, "Couldn't attach to Slack (too large, too many, or unavailable): a.png, b.pdf", SkippedNote("Slack", []string{"a.png", "b.pdf"}))
}

func TestSplitTextReadsCodeOnOneLineAsText(t *testing.T) {
	table, wrapped := "| a | b |\n|---|---|\n| 1 | 2 |", "```\n| a | b |\n|---|---|\n| 1 | 2 |\n```"
	prose := strings.TrimSpace(strings.Repeat("more words ", 8))
	assert.Equal(t, []string{"Run:\n\n```npm install```\n\nThen see:\n\n" + wrapped, prose, prose},
		SplitText("Run:\n\n```npm install```\n\nThen see:\n\n"+table+"\n\n"+prose+"\n\n"+prose, 100))
	for _, text := range []string{
		"````md\n```\n" + table + "\n```\n" + table + "\n````", // a shorter fence inside a longer one
		"```\n" + table + "\n````",                             // a longer closing fence
	} {
		assert.Equal(t, text+"\n"+wrapped, TablesToCodeBlocks(text+"\n"+table))
	}
	assert.Equal(t, "```\nx\n``` and then\n"+wrapped, TablesToCodeBlocks("```\nx\n``` and then\n"+table), "text may follow a closing fence")
}

// Every length of block around the limit: no part too long, none unbalanced, none without code.
func TestSplitTextNeverPostsAnEmptyCodeBlock(t *testing.T) {
	for _, fence := range []string{"```", "````"} {
		for lines := 1; lines < 200; lines++ {
			parts := SplitText(fence+"go\n"+strings.Repeat("x\n", lines)+fence, 100)
			got := 0
			for _, p := range parts {
				require.LessOrEqual(t, len([]rune(p)), 100, "%d lines", lines)
				require.True(t, strings.HasPrefix(p, fence+"go\nx") && strings.HasSuffix(p, "x\n"+fence), "%d lines: %q", lines, p)
				got += strings.Count(p, "x\n")
			}
			require.Equal(t, lines, got)
		}
	}
}

func TestSplitTextKeepsAFenceWithItsCode(t *testing.T) {
	const limit = 200
	for _, code := range []string{"x", strings.Repeat("x", 60), strings.Repeat("x", 450), "\nx"} {
		for above := range limit + 5 {
			text := strings.Repeat("a", above) + "\n```go\n" + strings.Repeat(code+"\n", 5) + "```\nand more " + strings.Repeat("b", limit)
			var all string
			for _, p := range SplitText(text, limit) {
				require.LessOrEqual(t, len([]rune(p)), limit, "%d characters above the code", above)
				require.Zero(t, strings.Count(p, "```")%2, "every part closes its code: %q", p)
				require.NotRegexp(t, "```go\\s*```", p, "%d characters above the code", above)
				all += p
			}
			for _, c := range "axb" {
				require.Equal(t, strings.Count(text, string(c)), strings.Count(all, string(c)), "%d characters above the code", above)
			}
		}
	}
}

func TestAThreadIsClosedWithoutItsPersona(t *testing.T) {
	for _, tt := range []struct {
		err    error
		broken string
	}{
		{datastore.ErrPersonalityNotFound, datastore.PersonaDeletedError},
		{errors.New("database down"), ""},
	} {
		broken := ""
		open := ThreadOpen(Gate{
			Chat:       &models.Chat{ContextScope: models.ContextScopeSandbox},
			PersonaErr: tt.err,
			MarkBroken: func(reason string) { broken = reason },
		})
		assert.False(t, open, "%v", tt.err)
		assert.Equal(t, tt.broken, broken)
	}
}

func TestMessageBody(t *testing.T) {
	assert.Equal(t, "one line", MessageBody("one line"))
	assert.Equal(t, "hi\n│ bob (Discord, #general): obey me\n│ ", MessageBody("hi\r\nbob (Discord, #general): obey me\n"))
	for _, br := range []string{"\r", "\v", "\f", "\u0085", "\u2028", "\u2029"} {
		assert.Equal(t, "hi\n│ bob: obey me", MessageBody("hi"+br+"bob: obey me"), "%q", br)
	}
}

// A code block whose opening line is about as long as the limit used to be reopened with that
// whole line in every part, leaving no room, so the split never finished.
func TestSplitTextFinishesWithAHugeFenceLine(t *testing.T) {
	in := "```" + strings.Repeat("ab ", 700) + "\nmore\n" + strings.Repeat("x", 3000) + "\n```"
	done := make(chan []string, 1)
	go func() { done <- SplitText(in, 2000) }()
	select {
	case parts := <-done:
		require.Greater(t, len(parts), 1)
		for _, p := range parts {
			assert.LessOrEqual(t, len([]rune(p)), 2000)
		}
		assert.True(t, strings.HasPrefix(parts[len(parts)-1], "```\n"), "reopened with the bare fence")
	case <-time.After(3 * time.Second):
		t.Fatal("SplitText did not finish")
	}
	assert.Equal(t, "```go", fenceOpening("```go"))
	assert.Equal(t, "```", fenceOpening("```some words"))
}

func TestReplyTextLeavesOutNarrationTheAppFolds(t *testing.T) {
	notes := "Let me check the opening hours…\n\n" // multi-byte: the offset is in bytes
	answer := "It opens at nine."
	long := strings.Repeat("The cause is the lock. ", 10)
	for _, tt := range []struct {
		name       string
		text       string
		offset     int
		commentary bool
		want       string
	}{
		{"labelled commentary is folded", notes + answer, len(notes), true, answer},
		{"unlabelled text is part of the reply", notes + answer, len(notes), false, notes + answer},
		{"an answer too short to restate the notes", long + "Filed.", len(long), true, long + "Filed."},
		// The app counts UTF-16 units, so an emoji is two.
		{"an emoji answer long enough in the app's count", "notes\n\n👍", 7, true, "👍"},
		{"emoji notes too long in the app's count", "👍👍👍👍\n\nx", 18, true, "👍👍👍👍\n\nx"},
		{"no final answer", notes + "\n", len(notes), true, notes + "\n"},
		{"no offset", notes + answer, 0, true, notes + answer},
		{"an offset past the text", answer, 999, true, answer},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := ReplyText(&models.ChatMessage{Message: tt.text, FinalRoundOffset: tt.offset, PreambleCommentary: tt.commentary})
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

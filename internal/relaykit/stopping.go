package relaykit

import (
	"context"
	"sync"
	"time"
)

// DefaultTurnGrace is how long the turns running when the server stops may still finish.
const DefaultTurnGrace = 5 * time.Second

// recordMargin is kept free at the end of a drain, for the posts given up on to record how far
// they got.
const recordMargin = time.Second

// Stopping lets a relay end its work in order when its server stops (Drain): posts in progress
// finish, and running turns get a moment to end before they are cut off. The zero value is ready.
type Stopping struct {
	// Grace is how long running turns may still finish (DefaultTurnGrace when zero).
	Grace time.Duration

	once sync.Once
	// cut is closed when running turns must end.
	cut chan struct{}
	// given ends when what still runs is given up on.
	given  context.Context
	giveUp context.CancelFunc

	mu      sync.Mutex
	running int
	quiet   chan struct{} // closed when running reaches zero; nil while nobody waits for it
	over    bool
}

func (s *Stopping) init() {
	s.once.Do(func() {
		s.cut = make(chan struct{})
		s.given, s.giveUp = context.WithCancel(context.Background())
	})
}

// Begin counts one piece of work, which a drain waits for until end is called. The context it
// returns ends with end, and when the drain has to give up on it. ok is false once a drain is over:
// the work must not start, since the process may end at any moment.
func (s *Stopping) Begin(ctx context.Context) (work context.Context, end func(), ok bool) {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over {
		return ctx, func() {}, false
	}
	s.running++
	work, cancel := context.WithCancel(ctx)
	unhook := context.AfterFunc(s.given, cancel)
	return work, sync.OnceFunc(func() {
		unhook()
		cancel()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.running--
		if s.running == 0 && s.quiet != nil {
			close(s.quiet)
			s.quiet = nil
		}
	}), true
}

// Cut is closed when a running turn must stop waiting for its reply.
func (s *Stopping) Cut() <-chan struct{} {
	s.init()
	return s.cut
}

// Drain runs first, and returns once it and everything begun has ended, or ctx has. Turns that
// outlast Grace are told through Cut. Shortly before ctx's deadline what still runs has its
// context cancelled, which leaves it time to record that.
func (s *Stopping) Drain(ctx context.Context, first func(context.Context)) {
	work, end, ok := s.Begin(ctx)
	if !ok {
		return
	}
	go func() {
		defer end()
		first(work)
	}()

	grace := s.Grace
	if grace <= 0 {
		grace = DefaultTurnGrace
	}
	limited, cancel := context.WithTimeout(ctx, grace)
	done := s.settle(limited)
	cancel()
	close(s.cut)
	if !done {
		until := ctx
		if at, ok := ctx.Deadline(); ok {
			until, cancel = context.WithDeadline(ctx, at.Add(-recordMargin))
			defer cancel()
		}
		done = s.settle(until)
	}
	s.giveUp()
	if !done {
		s.settle(ctx)
	}
	s.mu.Lock()
	s.over = true
	s.mu.Unlock()
}

// settle waits until nothing runs, after which nothing may begin. It reports false when ctx ended
// first.
func (s *Stopping) settle(ctx context.Context) bool {
	for {
		s.mu.Lock()
		if s.running == 0 {
			s.over = true
			s.mu.Unlock()
			return true
		}
		if s.quiet == nil {
			s.quiet = make(chan struct{})
		}
		quiet := s.quiet
		s.mu.Unlock()
		select {
		case <-quiet:
		case <-ctx.Done():
			return false
		}
	}
}

// RecordContext is for writing down how something ended, which must happen even when the context
// it ran under was cancelled: a post whose outcome is not recorded stays claimed for good.
func RecordContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

// Told remembers who got the restart notice, so that each person gets one per thread however many
// of their messages went unanswered. While a server stops, several goroutines tell people at once;
// the notice goes under the newest message all the same (Expect).
type Told struct {
	mu  sync.Mutex
	who map[string]*toldPerson
}

type toldPerson struct {
	// told: the notice arrived, or is on its way.
	told bool
	// expected is the message the notice will be for, while that is not on its way yet.
	expected string
	// owed take the messages without a notice of their own, once a notice does arrive.
	owed []func() bool
}

// person is who's record. The caller holds the lock.
func (t *Told) person(who string) *toldPerson {
	if t.who == nil {
		t.who = map[string]*toldPerson{}
	}
	p := t.who[who]
	if p == nil {
		p = &toldPerson{}
		t.who[who] = p
	}
	return p
}

// Expect says that Tell will be called for this message of who's, newer than any before it. Until
// then no older message of theirs gets the notice: Tell leaves those to it.
func (t *Told) Expect(who, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.person(who).expected = message
}

// Drop takes an Expect back: this message gets no notice after all.
func (t *Told) Drop(who, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p := t.person(who); p.expected == message {
		p.expected = ""
	}
}

// leaves reports whether the notice is for another message, still to come. That notice then covers
// this one too, which claim takes; if it never arrives, the next server finds both.
func (t *Told) leaves(who, message string, claim func() bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	p := t.person(who)
	if p.expected == "" || p.expected == message {
		return false
	}
	p.owed = append(p.owed, claim)
	return true
}

// Tell posts the notice to who (a person in a thread) for one unanswered message, unless a newer
// one is expected to get it (Expect). claim takes the message, so that no other server gives a
// notice for it; false leaves it alone. post reports whether the notice may have arrived. When it
// certainly did not, release gives the message back for a later attempt, by this server or the next.
// A notice for another message of theirs that arrives meanwhile covers it.
func (t *Told) Tell(who, message string, claim, post func() bool, release func()) {
	if t.leaves(who, message, claim) {
		return
	}
	if !claim() {
		t.Drop(who, message)
		return
	}
	t.mu.Lock()
	p := t.person(who)
	told := p.told
	p.told, p.expected = true, ""
	t.mu.Unlock()
	if told {
		return
	}
	arrived := post()
	if !arrived {
		release()
	}
	t.mu.Lock()
	var owed []func() bool
	if arrived {
		owed, p.owed = p.owed, nil
	} else {
		p.told, p.owed = false, append(p.owed, claim)
	}
	t.mu.Unlock()
	for _, take := range owed {
		take()
	}
}

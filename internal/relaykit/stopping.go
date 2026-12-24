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
// of their messages went unanswered.
type Told struct {
	mu  sync.Mutex
	who map[string]*toldPerson
}

type toldPerson struct {
	// told: the notice arrived, or is on its way.
	told bool
	// owed take the messages that were given back, once a notice does arrive.
	owed []func() bool
}

// Tell posts the notice to who (a person in a thread) for one unanswered message. claim takes the
// message, so that no other server gives a notice for it; false leaves it alone. post reports
// whether the notice may have arrived. When it certainly did not, release gives the message back
// for a later attempt, by this server or the next. A notice for another message of theirs that
// arrives meanwhile covers it.
func (t *Told) Tell(who string, claim, post func() bool, release func()) {
	if !claim() {
		return
	}
	t.mu.Lock()
	if t.who == nil {
		t.who = map[string]*toldPerson{}
	}
	p := t.who[who]
	if p == nil {
		p = &toldPerson{}
		t.who[who] = p
	}
	told := p.told
	p.told = true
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

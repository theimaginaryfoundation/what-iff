package user

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
)

// Limits on sign-in and registration attempts from one visitor address. They are kept in memory, so
// each server process counts on its own and a restart forgets them.
//
// Nothing here is counted per account alone: that would let anyone keep an account's owner from
// signing in. The per-address limit is generous, as an office or a phone network shares one.
const (
	signInWindow          = 15 * time.Minute
	signInAccountFailures = 10  // failed sign-ins to one account
	signInAddressFailures = 100 // failed sign-ins to any account
	registerWindow        = time.Hour
	registerAttempts      = 20
	// maxTrackedKeys bounds the memory a limiter uses.
	maxTrackedKeys = 10000
	// maxIdentifierKey bounds how much of a typed username is kept; no username or email is longer.
	maxIdentifierKey = 255
)

// attemptLimiter counts attempts by key, each key in its own window that starts with its first one.
type attemptLimiter struct {
	limit   int
	window  time.Duration
	now     func() time.Time
	mu      sync.Mutex
	windows map[string]attemptWindow
}

type attemptWindow struct {
	count int
	ends  time.Time
}

func newAttemptLimiter(limit int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{limit: limit, window: window, now: time.Now, windows: map[string]attemptWindow{}}
}

// take counts one attempt. When key has used up its window it counts nothing and returns how long
// is left of it. Attempts are counted as they start, so that many at once cannot slip through
// before the first one fails; giveBack undoes one that turns out not to count.
func (l *attemptLimiter) take(key string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w, found := l.windows[key]
	if found && !now.Before(w.ends) {
		found = false
	}
	if !found {
		l.makeRoom(now)
		w = attemptWindow{ends: now.Add(l.window)}
	}
	if w.count >= l.limit {
		return w.ends.Sub(now), false
	}
	w.count++
	l.windows[key] = w
	return 0, true
}

func (l *attemptLimiter) giveBack(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w, found := l.windows[key]; found && w.count > 0 {
		w.count--
		l.windows[key] = w
	}
}

// makeRoom drops the windows that ended once the limiter is full, and any one if none has.
func (l *attemptLimiter) makeRoom(now time.Time) {
	if len(l.windows) < maxTrackedKeys {
		return
	}
	for key, w := range l.windows {
		if !now.Before(w.ends) {
			delete(l.windows, key)
		}
	}
	for key := range l.windows {
		if len(l.windows) < maxTrackedKeys {
			return
		}
		delete(l.windows, key)
	}
}

// attemptLimits are the handler's limiters and how it tells visitors apart.
type attemptLimits struct {
	// visitor names where a request comes from. ok is false when that is not known, and then
	// nothing is limited: counting everyone together would lock them all out at once.
	visitor         func(*http.Request) (address string, ok bool)
	signInByAccount *attemptLimiter
	signInByAddress *attemptLimiter
	register        *attemptLimiter
}

// WithAttemptLimits limits failed sign-ins and registrations from one address, as visitor reports
// it. Without it nothing is limited.
func (h *Handler) WithAttemptLimits(visitor func(*http.Request) (string, bool)) *Handler {
	h.limits = &attemptLimits{
		visitor:         visitor,
		signInByAccount: newAttemptLimiter(signInAccountFailures, signInWindow),
		signInByAddress: newAttemptLimiter(signInAddressFailures, signInWindow),
		register:        newAttemptLimiter(registerAttempts, registerWindow),
	}
	return h
}

// beginSignIn counts a sign-in attempt as failed until the caller says otherwise: notFailed takes
// it back. When the visitor has to wait it answers the request and returns ok false.
func (h *Handler) beginSignIn(w http.ResponseWriter, r *http.Request, identifier string) (notFailed func(), ok bool) {
	if h.limits == nil {
		return func() {}, true
	}
	address, known := h.limits.visitor(r)
	if !known {
		return func() {}, true
	}
	identifier = strings.ToLower(strings.TrimSpace(identifier))
	account := address + " " + identifier[:min(len(identifier), maxIdentifierKey)]

	if wait, ok := h.limits.signInByAddress.take(address); !ok {
		h.respondTooManyAttempts(w, wait)
		return nil, false
	}
	if wait, ok := h.limits.signInByAccount.take(account); !ok {
		h.limits.signInByAddress.giveBack(address)
		h.respondTooManyAttempts(w, wait)
		return nil, false
	}
	return func() {
		h.limits.signInByAddress.giveBack(address)
		h.limits.signInByAccount.giveBack(account)
	}, true
}

// allowRegistration counts a registration attempt, successful or not, as each one says whether a
// name is taken. When the visitor has to wait it answers the request and returns false.
func (h *Handler) allowRegistration(w http.ResponseWriter, r *http.Request) bool {
	if h.limits == nil {
		return true
	}
	address, known := h.limits.visitor(r)
	if !known {
		return true
	}
	wait, ok := h.limits.register.take(address)
	if !ok {
		h.respondTooManyAttempts(w, wait)
	}
	return ok
}

func (h *Handler) respondTooManyAttempts(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet,
		"Too many attempts. Please wait a few minutes and try again", nil)
}

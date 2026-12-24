package user

import (
	"net/http"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/attemptlimit"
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
	// maxIdentifierKey bounds how much of a typed username is kept; no username or email is longer.
	maxIdentifierKey = 255
)

// attemptLimits are the handler's limiters and how it tells visitors apart.
type attemptLimits struct {
	// visitor names where a request comes from. ok is false when that is not known, and then
	// nothing is limited: counting everyone together would lock them all out at once.
	visitor         func(*http.Request) (address string, ok bool)
	signInByAccount *attemptlimit.Limiter
	signInByAddress *attemptlimit.Limiter
	register        *attemptlimit.Limiter
}

// WithAttemptLimits limits failed sign-ins and registrations from one address, as visitor reports
// it. Without it nothing is limited.
func (h *Handler) WithAttemptLimits(visitor func(*http.Request) (string, bool)) *Handler {
	h.limits = &attemptLimits{
		visitor:         visitor,
		signInByAccount: attemptlimit.New(signInAccountFailures, signInWindow),
		signInByAddress: attemptlimit.New(signInAddressFailures, signInWindow),
		register:        attemptlimit.New(registerAttempts, registerWindow),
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

	if wait, ok := h.limits.signInByAddress.Take(address); !ok {
		handlerutils.RespondTooManyAttempts(w, h.logger, wait)
		return nil, false
	}
	if wait, ok := h.limits.signInByAccount.Take(account); !ok {
		h.limits.signInByAddress.GiveBack(address)
		handlerutils.RespondTooManyAttempts(w, h.logger, wait)
		return nil, false
	}
	return func() {
		h.limits.signInByAddress.GiveBack(address)
		h.limits.signInByAccount.GiveBack(account)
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
	wait, ok := h.limits.register.Take(address)
	if !ok {
		handlerutils.RespondTooManyAttempts(w, h.logger, wait)
	}
	return ok
}

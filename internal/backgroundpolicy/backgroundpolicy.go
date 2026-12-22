// Package backgroundpolicy is the boundary between the core and which models an account may run its
// background work on where the deployment supplies the provider keys, and so pays (ADR 0x027
// section 6).
//
// Where accounts bring their own keys, they choose any model they can use and nothing here applies.
// Where the deployment supplies the keys, only its own choices count unless a build links an Allows:
// then an account, or one of its personalities, may choose among the models it allows.
package backgroundpolicy

import (
	"errors"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ErrModelNotAllowed is a model the deployment doesn't pay to run background work on.
var ErrModelNotAllowed = errors.New("this deployment doesn't run background work on that model")

// Allows reports whether the deployment pays for an account's background work on m. The
// implementation sets it in its init(); nil when none is linked, and accounts then don't choose.
// It is set once, before the server starts, and never changed after. It must be safe for concurrent
// use and cheap (no I/O): it is asked again at every call, so a model that stops being allowed is
// passed over for the next choice, and for every listed model when the choices are shown.
var Allows func(m *models.Model) bool

// AccountsChoose reports whether an account's own choices count at all.
func AccountsChoose(accountsSupplyKeys bool) bool {
	return accountsSupplyKeys || Allows != nil
}

// Check refuses, with ErrModelNotAllowed, a model an account's choice can't run on. A connection's
// model is refused where the deployment supplies the keys: background work there stays on the
// catalog, whatever an account's chats run on (ADR 0x027 section 7).
func Check(accountsSupplyKeys bool, m *models.Model) error {
	if accountsSupplyKeys || (Allows != nil && m.ConnectionID == nil && Allows(m)) {
		return nil
	}
	return ErrModelNotAllowed
}

package accountdeletion

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// Event describes the deletion a hook runs for.
type Event struct {
	UserID uuid.UUID
	// Email is the account's address while the account exists. A purge retried after the user
	// row is already gone has none; hooks needing an identifier then should read Refs.
	Email        string
	RequestedAt  time.Time
	ScheduledFor time.Time
	// Refs are the references hooks recorded so far (OnSchedule's, earlier OnPurge's).
	Refs map[string]string
}

// Hook is a build's side effects around an account deletion: billing, an external identity
// provider, anything the open-source mechanism does not know about. Every field is optional.
//
// The core runs every registered hook for each event, in registration order.
type Hook struct {
	// Name identifies the hook in logs and in the refs it marks done; keep it stable.
	Name string

	// SelfService says whether the account may delete itself through the app. Returning false
	// refuses it, with reason shown to the owner (for example an account a partner provisioned,
	// whose deletion that partner manages).
	SelfService func(ctx context.Context, userID uuid.UUID) (allowed bool, reason string, err error)

	// OnSchedule runs after a deletion is confirmed and the account locked. The refs it returns
	// are kept on the tombstone (opaque billing references, never content). Failure is logged and
	// does not undo the schedule; OnPurge must still do what it needs on its own.
	OnSchedule func(ctx context.Context, ev Event) (refs map[string]string, err error)

	// OnRestore runs after the owner restored the account. ev.Refs is what OnSchedule returned,
	// so a hook can undo exactly what it did. Failure is logged.
	OnRestore func(ctx context.Context, ev Event) error

	// OnPurge runs when the grace period is over, before any data is deleted (so the user row is
	// still there on the first try). An error stops this attempt and the purge is retried later;
	// once a hook succeeds it is marked done in the refs and not run again for this account. Like
	// OnSchedule it may return refs to keep on the tombstone.
	OnPurge func(ctx context.Context, ev Event) (refs map[string]string, err error)
}

var (
	hooksMu   sync.RWMutex
	hooks     []Hook
	factories []func(Deps) *Hook
)

// Deps is what a hook factory gets at server setup.
type Deps struct {
	DataStore *datastore.Datastore
	Logger    *zap.Logger
}

// RegisterHook adds a hook that needs nothing from the server.
func RegisterHook(h Hook) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	hooks = append(hooks, h)
}

// RegisterHookFactory adds a hook built at server setup, for one that needs the datastore. A
// private build calls it from an init() in a package its cmd/api-server blank-imports; the
// open-source build registers none. A factory returning nil (say, billing not configured) adds
// nothing.
func RegisterHookFactory(f func(Deps) *Hook) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	factories = append(factories, f)
}

// InitHooks builds the registered factories' hooks. The server calls it once at setup.
func InitHooks(d Deps) {
	hooksMu.Lock()
	fs := factories
	factories = nil
	hooksMu.Unlock()
	for _, f := range fs {
		if h := f(d); h != nil {
			RegisterHook(*h)
		}
	}
}

func registeredHooks() []Hook {
	hooksMu.RLock()
	defer hooksMu.RUnlock()
	return append([]Hook(nil), hooks...)
}

// resetHooksForTest clears the registry.
func resetHooksForTest() {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	hooks = nil
	factories = nil
}

// purgeHookDoneRef is the ref that marks a hook's OnPurge as done for the account.
func purgeHookDoneRef(name string) string { return "purge_hook_done:" + name }

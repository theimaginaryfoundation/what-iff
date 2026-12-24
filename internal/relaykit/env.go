package relaykit

import (
	"os"
	"strconv"
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"go.uber.org/zap"
)

// EnvFlag reports whether an operator set the switch name to true, 1 or on. Read it when it is
// needed, not at package init: the server's .env file is loaded after that.
func EnvFlag(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "true", "1", "on":
		return true
	}
	return false
}

// LockerFromEnv is how a relay's gateway (SLACK_GATEWAY, say) elects its leader: through the
// advisory lock <gateway>_LOCK_KEY names (key when unset), or without a lock when
// <gateway>_SINGLE_INSTANCE is set, for a server that runs as one process.
func LockerFromEnv(gateway string, ds *datastore.Datastore, key int64, logger *zap.Logger) Locker {
	if EnvFlag(gateway + "_SINGLE_INSTANCE") {
		logger.Info("relay: single-instance gateway (no leader lock)")
		return SingleInstanceLocker{}
	}
	name := gateway + "_LOCK_KEY"
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			key = parsed
		} else {
			logger.Warn("relay: ignoring invalid setting", zap.String("name", name), zap.String("value", v))
		}
	}
	return AdvisoryLocker{DS: ds, Key: key}
}

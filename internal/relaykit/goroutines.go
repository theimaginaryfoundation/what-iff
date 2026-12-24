package relaykit

import (
	"go.uber.org/zap"
)

// Recover ends a panic of the goroutine or callback that defers it, and logs it as what. The relays
// handle whatever strangers post, on goroutines of their own: an unrecovered panic there would end
// the whole server, not one message.
func Recover(logger *zap.Logger, what string) {
	if v := recover(); v != nil {
		if logger == nil {
			logger = zap.NewNop()
		}
		logger.Error("relay: panic in "+what, zap.Any("panic", v), zap.Stack("stack"))
	}
}

// Go runs fn on its own goroutine, under Recover.
func Go(logger *zap.Logger, what string, fn func()) {
	go func() {
		defer Recover(logger, what)
		fn()
	}()
}

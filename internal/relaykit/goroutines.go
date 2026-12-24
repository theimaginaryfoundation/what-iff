package relaykit

import (
	"context"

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

// Slots bounds how many goroutines run at once: make(Slots, n) lets n.
type Slots chan struct{}

// Go is Go once a slot is free. It waits for one, so a caller that reads events takes no more of them
// meanwhile, and gives up without running fn when ctx ends first.
func (s Slots) Go(ctx context.Context, logger *zap.Logger, what string, fn func()) {
	select {
	case s <- struct{}{}:
	case <-ctx.Done():
		return
	}
	Go(logger, what, func() {
		defer func() { <-s }()
		fn()
	})
}

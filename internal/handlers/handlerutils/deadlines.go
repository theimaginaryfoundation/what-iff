package handlerutils

import (
	"net/http"
	"time"

	"go.uber.org/zap"
)

// The server gives every request a few seconds to send its body and receive its answer
// (server.Config's ReadTimeout and WriteTimeout), which keeps stalled clients from holding
// connections. Both run from the request's headers and cover whole bodies and the handler's own
// work, so a route that moves a large file or waits on another service asks for more time here.
//
// Ask before the slow part starts: a deadline that has already passed cannot be moved. Ask after
// the caller is authorized, so that only they can hold a connection for longer. Routes open to
// anyone keep the server's own limits.

const (
	// slowestTransferRate is the connection speed, in bytes a second, that large transfers are
	// given time for: about 1 Mbps.
	slowestTransferRate = 128 << 10
	// transferMargin is added to a transfer's time, for reading from or writing to storage.
	transferMargin = time.Minute
	// maxTransferTime caps one transfer. Only a very large account export reaches it, and its
	// download can be resumed.
	maxTransferTime = time.Hour
)

// transferTime is how long a transfer of size bytes may take.
func transferTime(size int64) time.Duration {
	seconds := size / slowestTransferRate
	if seconds >= int64(maxTransferTime/time.Second) {
		return maxTransferTime
	}
	return min(time.Duration(seconds)*time.Second+transferMargin, maxTransferTime)
}

// RefreshResponseWriteDeadline gives the handler d from now to finish its response, however much
// of the server's WriteTimeout is left. Call it before waiting on something slow, with that
// thing's own limit and a margin.
func RefreshResponseWriteDeadline(w http.ResponseWriter, logger *zap.Logger, d time.Duration) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d)); err != nil {
		logger.Warn("could not extend the response deadline", zap.Error(err))
	}
}

// AllowSlowUpload gives a request time to send a body of up to maxBytes, the route's own limit,
// over a slow connection. Call it before reading the body.
func AllowSlowUpload(w http.ResponseWriter, logger *zap.Logger, maxBytes int64) {
	d := transferTime(maxBytes)
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(d)); err != nil {
		logger.Warn("could not extend the request deadline", zap.Error(err))
	}
	// The answer comes after the upload, so its deadline moves too.
	RefreshResponseWriteDeadline(w, logger, d+transferMargin)
}

// AllowSlowDownload gives a response of size bytes time to reach a client on a slow connection.
// Call it before writing the body.
func AllowSlowDownload(w http.ResponseWriter, logger *zap.Logger, size int64) {
	RefreshResponseWriteDeadline(w, logger, transferTime(size))
}

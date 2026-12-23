// Package yearreview serves "Your year": the signed-in person's year with their personalities.
package yearreview

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// queryTimeout ends a review the database cannot work out in reasonable time, along with its query,
// so a very large account cannot hold a connection for as long as the browser waits.
const queryTimeout = 15 * time.Second

type store interface {
	GetYearInReview(ctx context.Context, userID uuid.UUID, year int, tz string, now time.Time) (*models.YearInReview, error)
}

// Handler serves GET /user/year/{year}.
type Handler struct {
	store   store
	logger  *zap.Logger
	timeout time.Duration
	now     func() time.Time
}

// NewHandler builds the handler.
func NewHandler(store store, logger *zap.Logger) *Handler {
	return &Handler{store: store, logger: logger, timeout: queryTimeout, now: time.Now}
}

// RegisterRoutes mounts the route on the authenticated router.
func (h *Handler) RegisterRoutes(router *mux.Router) {
	router.HandleFunc("/user/year/{year:[0-9]{4}}", h.Get).Methods(http.MethodGet)
}

// Get answers with the caller's own year; there is no way to ask for anyone else's. The optional tz
// query parameter is the browser's timezone, for an account that has none of its own.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return
	}
	year, err := strconv.Atoi(mux.Vars(r)["year"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid year", err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()
	review, err := h.store.GetYearInReview(ctx, userID, year, r.URL.Query().Get("tz"), h.now())
	switch {
	case err == nil:
		// It quotes the person's own message, so no cache should keep it.
		w.Header().Set("Cache-Control", "no-store")
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, review)
	case errors.Is(err, datastore.ErrInvalidTimezone):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid timezone: must be a valid IANA timezone (e.g. America/New_York)", nil)
	case errors.Is(err, datastore.ErrYearNotAvailable):
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "There is nothing from that year", nil)
	case errors.Is(err, datastore.ErrUserNotFound):
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "User not found", nil)
	// Postgres reports the cancelled query in its own words, so ask the context instead.
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		handlerutils.RespondWithError(w, h.logger, http.StatusServiceUnavailable, handlerutils.CodeNotSet, "This is taking too long right now. Please try again later.", err)
	default:
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Error reading the year", err)
	}
}

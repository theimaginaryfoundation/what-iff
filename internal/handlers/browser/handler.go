// Package browser serves the shared browser's routes (ADR 0x066): opening and closing a thread's
// browser, and the WebSocket of its live view.
package browser

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/theimaginaryfoundation/what-iff/internal/browser"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// Browsers is what the handler needs from the browser service. *browser.Service satisfies it.
type Browsers interface {
	Get(ctx context.Context, userID, chatID uuid.UUID) (*models.BrowserSession, error)
	OpenAt(ctx context.Context, userID, chatID uuid.UUID, address string) (*models.BrowserSession, error)
	Close(ctx context.Context, session *models.BrowserSession, reason string) error
	Ticket(ctx context.Context, session *models.BrowserSession) (string, error)
	Redeem(ctx context.Context, ticket string) (*models.BrowserSession, error)
	Live(ctx context.Context, ws *websocket.Conn, session *models.BrowserSession)
}

// Chats checks whose a chat is. *datastore.Datastore satisfies it.
type Chats interface {
	GetChatName(ctx context.Context, userID, chatID uuid.UUID) (string, error)
}

// Handler serves the routes. With no browser service (BROWSER_HOST unset) it only says so.
type Handler struct {
	browsers  Browsers
	chats     Chats
	upgrader  websocket.Upgrader
	lifecycle context.Context
	logger    *zap.Logger
}

// NewHandler builds the handler. browsers is nil when the feature is off. allowedOrigin decides
// which web pages may open a live view, and live views end with lifecycle.
func NewHandler(lifecycle context.Context, browsers Browsers, chats Chats, allowedOrigin func(string) bool, logger *zap.Logger) *Handler {
	return &Handler{
		browsers: browsers, chats: chats, lifecycle: lifecycle, logger: logger,
		upgrader: websocket.Upgrader{
			HandshakeTimeout: 10 * time.Second,
			ReadBufferSize:   4 << 10,
			WriteBufferSize:  64 << 10,
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				u, err := url.Parse(origin)
				return allowedOrigin(origin) || (err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host))
			},
		},
	}
}

// RegisterRoutes mounts the routes that need a signed-in person on authed, and the live view on
// public: a browser can't send our Authorization header with a WebSocket, so a single-use ticket
// from an authenticated request stands in for it.
func (h *Handler) RegisterRoutes(authed, public *mux.Router) {
	authed.HandleFunc("/chat/{chatId}/browser", h.Get).Methods(http.MethodGet)
	if h.browsers == nil {
		return
	}
	authed.HandleFunc("/chat/{chatId}/browser", h.Open).Methods(http.MethodPost)
	authed.HandleFunc("/chat/{chatId}/browser", h.Close).Methods(http.MethodDelete)
	authed.HandleFunc("/chat/{chatId}/browser/ticket", h.Ticket).Methods(http.MethodPost)
	public.HandleFunc("/browser/live", h.Live).Methods(http.MethodGet)
}

// state is what the app knows about a thread's browser outside the live view.
type state struct {
	Enabled bool     `json:"enabled"`
	Browser *summary `json:"browser"`
}

type summary struct {
	ID        uuid.UUID `json:"id"`
	Control   string    `json:"control"`
	CreatedAt time.Time `json:"created_at"`
}

func stateOf(s *models.BrowserSession) state {
	if s == nil {
		return state{Enabled: true}
	}
	return state{Enabled: true, Browser: &summary{ID: s.ID, Control: s.Control, CreatedAt: s.CreatedAt}}
}

// owned returns the account and its chat, or answers the request itself.
func (h *Handler) owned(w http.ResponseWriter, r *http.Request) (userID, chatID uuid.UUID, ok bool) {
	userID, ok = middleware.GetUserIDFromContext(r.Context())
	if !ok {
		handlerutils.RespondWithError(w, h.logger, http.StatusUnauthorized, handlerutils.CodeNotSet, "Unauthorized", nil)
		return userID, chatID, false
	}
	chatID, err := uuid.Parse(mux.Vars(r)["chatId"])
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid chat ID", err)
		return userID, chatID, false
	}
	if _, err := h.chats.GetChatName(r.Context(), userID, chatID); err != nil {
		if errors.Is(err, datastore.ErrChatNotFound) {
			handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "Chat not found", err)
		} else {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load the chat", err)
		}
		return userID, chatID, false
	}
	return userID, chatID, true
}

// find returns the thread's open browser, nil if it has none.
func (h *Handler) find(w http.ResponseWriter, r *http.Request) (*models.BrowserSession, bool) {
	userID, chatID, ok := h.owned(w, r)
	if !ok {
		return nil, false
	}
	session, err := h.browsers.Get(r.Context(), userID, chatID)
	if err != nil && !errors.Is(err, browser.ErrNotOpen) {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to load the browser", err)
		return nil, false
	}
	return session, true
}

// Get says whether there are shared browsers here and whether this thread has one open.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	if h.browsers == nil {
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, state{})
		return
	}
	if session, ok := h.find(w, r); ok {
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, stateOf(session))
	}
}

// Open opens the thread's browser, or returns the open one, and goes to url if there is one.
func (h *Handler) Open(w http.ResponseWriter, r *http.Request) {
	userID, chatID, ok := h.owned(w, r)
	if !ok {
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if r.ContentLength != 0 {
		if err := handlerutils.DecodeJSON(r, &body); err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, "Invalid request body", err)
			return
		}
	}
	// Starting a browser can take longer than the server's usual limit on an answer.
	handlerutils.RefreshResponseWriteDeadline(w, h.logger, openLimit+5*time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), openLimit)
	defer cancel()
	session, err := h.browsers.OpenAt(ctx, userID, chatID, body.URL)
	switch {
	case errors.Is(err, browser.ErrOutOfCredits):
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, models.ErrCodeQuotaExceeded, "You're out of credits for the shared browser", nil)
	case errors.Is(err, browser.ErrTooMany):
		handlerutils.RespondWithError(w, h.logger, http.StatusTooManyRequests, handlerutils.CodeNotSet, sentence(err), err)
	case errors.Is(err, browser.ErrBadAddress):
		handlerutils.RespondWithError(w, h.logger, http.StatusBadRequest, handlerutils.CodeNotSet, sentence(err), err)
	case err != nil:
		handlerutils.RespondWithError(w, h.logger, http.StatusBadGateway, handlerutils.CodeNotSet, "The browser couldn't be opened. Please try again.", err)
	default:
		handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, stateOf(session))
	}
}

const openLimit = 40 * time.Second

// sentence makes an error the person may read look like a message.
func sentence(err error) string {
	s := []rune(err.Error())
	if s[0] >= 'a' && s[0] <= 'z' {
		s[0] -= 'a' - 'A'
	}
	return string(s) + "."
}

// Close closes the thread's browser. One that is closed already is fine.
func (h *Handler) Close(w http.ResponseWriter, r *http.Request) {
	session, ok := h.find(w, r)
	if !ok {
		return
	}
	if session != nil {
		if err := h.browsers.Close(r.Context(), session, browser.ClosedByUser); err != nil {
			handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to close the browser", err)
			return
		}
	}
	handlerutils.RespondWithNoContent(w)
}

// Ticket gives the app one ticket for the live view.
func (h *Handler) Ticket(w http.ResponseWriter, r *http.Request) {
	session, ok := h.find(w, r)
	if !ok {
		return
	}
	if session == nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusNotFound, handlerutils.CodeNotSet, "This thread has no open browser", browser.ErrNotOpen)
		return
	}
	ticket, err := h.browsers.Ticket(r.Context(), session)
	if err != nil {
		handlerutils.RespondWithError(w, h.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Failed to connect to the browser", err)
		return
	}
	handlerutils.RespondWithJSON(w, h.logger, http.StatusOK, map[string]string{"ticket": ticket})
}

const ticketWait = 10 * time.Second

// Live is the live view's WebSocket. The first message must be the ticket: in the address it would
// end up in access logs.
func (h *Handler) Live(w http.ResponseWriter, r *http.Request) {
	ws, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Info("live view refused", zap.Error(err)) // Upgrade has answered.
		return
	}
	// The connection is no longer the server's, so its request context and deadlines don't apply.
	_ = ws.UnderlyingConn().SetDeadline(time.Time{})
	ws.SetReadLimit(1 << 10)
	_ = ws.SetReadDeadline(time.Now().Add(ticketWait))
	var first struct {
		Type   string `json:"type"`
		Ticket string `json:"ticket"`
	}
	refuse := func() {
		_ = ws.SetWriteDeadline(time.Now().Add(ticketWait))
		_ = ws.WriteJSON(map[string]string{"type": "closed", "reason": "ticket"})
		_ = ws.Close()
	}
	if err := ws.ReadJSON(&first); err != nil || first.Type != "ticket" || first.Ticket == "" {
		refuse()
		return
	}
	session, err := h.browsers.Redeem(h.lifecycle, first.Ticket)
	if err != nil {
		if !errors.Is(err, browser.ErrNotOpen) {
			h.logger.Error("could not check a live view ticket", zap.Error(err))
		}
		refuse()
		return
	}
	_ = ws.SetReadDeadline(time.Time{})
	h.browsers.Live(h.lifecycle, ws, session)
}

package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/browser"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

const appOrigin = "https://app.test"

type fakeBrowsers struct {
	session *models.BrowserSession
	openErr error
	address string
	ticket  string
	reason  string
}

func (f *fakeBrowsers) Get(context.Context, uuid.UUID, uuid.UUID) (*models.BrowserSession, error) {
	if f.session == nil {
		return nil, browser.ErrNotOpen
	}
	return f.session, nil
}

func (f *fakeBrowsers) OpenAt(_ context.Context, user, chat uuid.UUID, address string) (*models.BrowserSession, error) {
	if f.openErr != nil {
		return nil, f.openErr
	}
	f.address = address
	f.session = &models.BrowserSession{ID: uuid.New(), UserID: user, ChatID: chat, Control: models.BrowserControlAgent}
	return f.session, nil
}

func (f *fakeBrowsers) Close(_ context.Context, _ *models.BrowserSession, reason string) error {
	f.session, f.reason = nil, reason
	return nil
}

func (f *fakeBrowsers) Ticket(context.Context, *models.BrowserSession) (string, error) {
	f.ticket = "secret"
	return f.ticket, nil
}

func (f *fakeBrowsers) Redeem(_ context.Context, ticket string) (*models.BrowserSession, error) {
	if ticket != f.ticket || ticket == "" {
		return nil, browser.ErrNotOpen
	}
	f.ticket = ""
	return f.session, nil
}

func (f *fakeBrowsers) Live(_ context.Context, ws *websocket.Conn, _ *models.BrowserSession) {
	_ = ws.WriteJSON(map[string]string{"type": "state"})
	_ = ws.Close()
}

type ownedChat struct{ user, chat uuid.UUID }

func (o ownedChat) GetChatName(_ context.Context, user, chat uuid.UUID) (string, error) {
	if user != o.user || chat != o.chat {
		return "", datastore.ErrChatNotFound
	}
	return "Groceries", nil
}

type rig struct {
	t       *testing.T
	chat    ownedChat
	handler http.Handler
}

func newRig(t *testing.T, b Browsers) *rig {
	r := &rig{t: t, chat: ownedChat{uuid.New(), uuid.New()}}
	router := mux.NewRouter()
	authed := router.NewRoute().Subrouter()
	authed.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			user, err := uuid.Parse(q.Header.Get("X-Test-User"))
			if err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, q.WithContext(context.WithValue(q.Context(), middleware.UserIDKey, user)))
		})
	})
	NewHandler(context.Background(), b, r.chat, func(o string) bool { return o == appOrigin }, zap.NewNop()).RegisterRoutes(authed, router)
	r.handler = router
	return r
}

func (r *rig) call(method, suffix, body string, user uuid.UUID) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/chat/"+r.chat.chat.String()+"/browser"+suffix, strings.NewReader(body))
	req.Header.Set("X-Test-User", user.String())
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	return rec
}

func TestHandler_SaysWhenThereAreNoBrowsers(t *testing.T) {
	r := newRig(t, nil)
	rec := r.call(http.MethodGet, "", "", r.chat.user)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"enabled":false,"browser":null}`, rec.Body.String())
	assert.NotEqual(t, http.StatusOK, r.call(http.MethodPost, "", "", r.chat.user).Code)
	assert.Equal(t, http.StatusNotFound, r.call(http.MethodPost, "/ticket", "", r.chat.user).Code)
}

func TestHandler_OpensAndCloses(t *testing.T) {
	f := &fakeBrowsers{}
	r := newRig(t, f)
	assert.JSONEq(t, `{"enabled":true,"browser":null}`, r.call(http.MethodGet, "", "", r.chat.user).Body.String())
	assert.Equal(t, http.StatusNotFound, r.call(http.MethodPost, "/ticket", "", r.chat.user).Code)

	rec := r.call(http.MethodPost, "", `{"url":"shop.test"}`, r.chat.user)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "shop.test", f.address)
	var got state
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.Equal(t, f.session.ID, got.Browser.ID)
	assert.JSONEq(t, `{"ticket":"secret"}`, r.call(http.MethodPost, "/ticket", "", r.chat.user).Body.String())

	require.Equal(t, http.StatusOK, r.call(http.MethodPost, "", "", r.chat.user).Code, "the address is optional")
	require.Equal(t, http.StatusNoContent, r.call(http.MethodDelete, "", "", r.chat.user).Code)
	assert.Equal(t, browser.ClosedByUser, f.reason)
	require.Equal(t, http.StatusNoContent, r.call(http.MethodDelete, "", "", r.chat.user).Code, "closing a closed one is fine")
}

func TestHandler_OnlyTheChatsOwner(t *testing.T) {
	f := &fakeBrowsers{session: &models.BrowserSession{ID: uuid.New()}}
	r := newRig(t, f)
	for _, tc := range [][2]string{{http.MethodGet, ""}, {http.MethodPost, ""}, {http.MethodDelete, ""}, {http.MethodPost, "/ticket"}} {
		assert.Equal(t, http.StatusNotFound, r.call(tc[0], tc[1], "", uuid.New()).Code, tc)
	}
	assert.NotNil(t, f.session)
	assert.Empty(t, f.ticket)
}

func TestHandler_SaysWhyItCantOpen(t *testing.T) {
	r := newRig(t, &fakeBrowsers{openErr: fmt.Errorf("%w right now; try again in a few minutes", browser.ErrTooMany)})
	rec := r.call(http.MethodPost, "", "", r.chat.user)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Body.String(), "Too many browsers are open right now")

	r = newRig(t, &fakeBrowsers{openErr: browser.ErrOutOfCredits})
	rec = r.call(http.MethodPost, "", "", r.chat.user)
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Contains(t, rec.Body.String(), models.ErrCodeQuotaExceeded)
	assert.Contains(t, rec.Body.String(), "out of credits")

	r = newRig(t, &fakeBrowsers{openErr: fmt.Errorf("%w", browser.ErrBadAddress)})
	assert.Equal(t, http.StatusBadRequest, r.call(http.MethodPost, "", `{"url":"file:///etc"}`, r.chat.user).Code)

	r = newRig(t, &fakeBrowsers{openErr: errors.New("dial tcp 10.0.0.4:9222: refused")})
	rec = r.call(http.MethodPost, "", "", r.chat.user)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.NotContains(t, rec.Body.String(), "10.0.0.4", "our addresses are nobody's business")
}

func TestLive_NeedsAGoodTicketFromOurApp(t *testing.T) {
	f := &fakeBrowsers{session: &models.BrowserSession{ID: uuid.New()}, ticket: "secret"}
	srv := httptest.NewServer(newRig(t, f).handler)
	t.Cleanup(srv.Close)
	address := "ws" + strings.TrimPrefix(srv.URL, "http") + "/browser/live"
	dial := func(origin string) (*websocket.Conn, *http.Response, error) {
		return websocket.DefaultDialer.Dial(address, http.Header{"Origin": {origin}})
	}
	for _, origin := range []string{"https://evil.test", "", "null"} {
		_, resp, err := dial(origin)
		require.Error(t, err)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, origin)
	}
	first := func(origin string, message any) string {
		ws, _, err := dial(origin)
		require.NoError(t, err)
		defer func() { _ = ws.Close() }()
		require.NoError(t, ws.WriteJSON(message))
		var got map[string]string
		require.NoError(t, ws.ReadJSON(&got))
		return got["type"] + " " + got["reason"]
	}
	assert.Equal(t, "closed ticket", first(appOrigin, map[string]string{"type": "ticket", "ticket": "wrong"}))
	assert.Equal(t, "closed ticket", first(appOrigin, map[string]string{"type": "mouse"}))
	assert.Equal(t, "state ", first(appOrigin, map[string]string{"type": "ticket", "ticket": "secret"}))
	assert.Equal(t, "closed ticket", first(appOrigin, map[string]string{"type": "ticket", "ticket": "secret"}), "it works once")
	f.ticket = "secret"
	assert.Equal(t, "state ", first(srv.URL, map[string]string{"type": "ticket", "ticket": "secret"}), "the app may be on the API's own address")
}

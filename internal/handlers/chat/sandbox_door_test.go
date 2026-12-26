package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeDoor is the store and the agent behind the door's endpoints. It records what reached it.
type fakeDoor struct {
	items   []models.SandboxDoorItem
	err     error
	reached string
	door    models.SandboxDoor
	rulings []models.SandboxDoorRuling
	seen    string
	allow   bool
}

func (f *fakeDoor) SaveSandboxDoor(_ context.Context, _ uuid.UUID, _ *models.Chat, door models.SandboxDoor, rulings []models.SandboxDoorRuling) error {
	f.reached, f.door, f.rulings = "save", door, rulings
	return f.err
}

func (f *fakeDoor) ListSandboxDoorItems(context.Context, uuid.UUID, uuid.UUID) ([]models.SandboxDoorItem, error) {
	return f.items, nil
}

func (f *fakeDoor) RuleSandboxDoorItem(_ context.Context, _ uuid.UUID, _ *models.Chat, id uuid.UUID, seen string, allow bool) (*models.SandboxDoorItem, error) {
	f.reached, f.seen, f.allow = "rule", seen, allow
	return &models.SandboxDoorItem{ID: id, Status: models.SandboxDoorLetIn}, f.err
}

func (f *fakeDoor) DeleteSandboxDoorItem(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	f.reached = "delete"
	return f.err
}

func (f *fakeDoor) PreviewSandboxDoor(_ context.Context, _ *models.Chat, door models.SandboxDoor) (*models.SandboxDoorPreview, error) {
	f.reached, f.door = "preview", door
	return &models.SandboxDoorPreview{Items: []models.SandboxDoorPreviewItem{{Content: "a memory", Verdict: "ask"}}}, f.err
}

// doorRequest sends one request, about a chat of the given scope, to a handler backed by f.
func doorRequest(t *testing.T, f *fakeDoor, scope models.ContextScope, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doorClient(f, scope)(method, path, body)
}

// doorClient sends requests of one account to one handler.
func doorClient(f *fakeDoor, scope models.ContextScope) func(method, path, body string) *httptest.ResponseRecorder {
	userID, chatID := uuid.New(), uuid.New()
	store := &fakeStore{
		SandboxDoorStore: f,
		getChatFn: func(_ context.Context, u, c uuid.UUID) (*models.Chat, error) {
			if u != userID || c != chatID {
				return nil, datastore.ErrChatNotFound
			}
			return &models.Chat{ID: chatID, UserID: userID, ContextScope: scope}, nil
		},
	}
	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	h.doorAgent = f
	router := mux.NewRouter()
	h.RegisterRoutes(router)
	return func(method, path, body string) *httptest.ResponseRecorder {
		path = strings.NewReplacer("{chat}", chatID.String(), "{other}", uuid.NewString(), "{item}", uuid.NewString()).Replace(path)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID)))
		return w
	}
}

func TestSandboxDoor_PreviewsAreLimited(t *testing.T) {
	t.Parallel()
	request := doorClient(&fakeDoor{}, models.ContextScopeSandbox)
	for i := range maxSandboxDoorPreviews {
		if w := request(http.MethodPost, "/chat/{chat}/sandbox-door/preview", `{"rule":"x"}`); w.Code != http.StatusOK {
			t.Fatalf("try %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	w := request(http.MethodPost, "/chat/{chat}/sandbox-door/preview", `{"rule":"x"}`)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("one too many: %d %v", w.Code, w.Header())
	}
	if w := request(http.MethodPut, "/chat/{chat}/sandbox-door", `{"rule":"x","audience":"y","open":true}`); w.Code != http.StatusOK {
		t.Fatalf("saving is not limited: %d", w.Code)
	}
}

func TestSandboxDoor_Requests(t *testing.T) {
	t.Parallel()
	const door, item = "/chat/{chat}/sandbox-door", "/chat/{chat}/sandbox-door/items/{item}"
	long := strings.Repeat("ä", models.MaxSandboxDoorRuleChars)
	for name, tc := range map[string]struct {
		method, path, body string
		scope              models.ContextScope
		err                error
		want               int
		reached            string
	}{
		"open with a rule":                {method: "PUT", path: door, body: `{"rule":"Game things","audience":"My players","open":true}`, want: 200, reached: "save"},
		"close and keep an empty rule":    {method: "PUT", path: door, body: `{"rule":"","open":false}`, want: 200, reached: "save"},
		"the longest rule, in characters": {method: "PUT", path: door, body: `{"rule":"` + long + `","audience":"a","open":true}`, want: 200, reached: "save"},
		"a rule that is too long":         {method: "PUT", path: door, body: `{"rule":"` + long + `x","open":true}`, want: 400},
		"open without a rule":             {method: "PUT", path: door, body: `{"rule":"  ","audience":"a","open":true}`, want: 400},
		"open without saying to whom":     {method: "PUT", path: door, body: `{"rule":"x","audience":" ","open":true}`, want: 400},
		"too many answers":                {method: "PUT", path: door, body: `{"rule":"x","rulings":[{}` + strings.Repeat(",{}", agent.SandboxDoorPreviewSize) + `]}`, want: 400},
		"not JSON":                        {method: "PUT", path: door, body: `rule`, want: 400},
		"a memory changed meanwhile":      {method: "PUT", path: door, body: `{"rule":"x"}`, err: datastore.ErrSandboxDoorStale, want: 409, reached: "save"},
		"preview":                         {method: "POST", path: door + "/preview", body: `{"rule":"Game things"}`, want: 200, reached: "preview"},
		"preview without a rule":          {method: "POST", path: door + "/preview", body: `{}`, err: agent.ErrSandboxDoorNoRule, want: 400, reached: "preview"},
		"no model is chosen":              {method: "POST", path: door + "/preview", body: `{"rule":"x"}`, err: &models.UtilityRoleUnavailableError{Role: models.UtilityRoleSimple, Err: agent.ErrUtilityRoleNotSet}, want: 409, reached: "preview"},
		"the model is away":               {method: "POST", path: door + "/preview", body: `{"rule":"x"}`, err: agent.ErrSandboxDoorNoAnswer, want: 502, reached: "preview"},
		"let one in":                      {method: "PUT", path: item, body: `{"content":"a memory","allow":true}`, want: 200, reached: "rule"},
		"an answer that is neither":       {method: "PUT", path: item, body: `{"content":"a memory"}`, want: 400},
		"an answer about nothing":         {method: "PUT", path: item, body: `{"content":"a","allow":true}`, err: datastore.ErrSandboxDoorItemNotFound, want: 404, reached: "rule"},
		"take an answer back":             {method: "DELETE", path: item, want: 204, reached: "delete"},
		"the store fails":                 {method: "DELETE", path: item, err: errors.New("boom"), want: 500, reached: "delete"},
		"somebody else's thread":          {method: "PUT", path: "/chat/{other}/sandbox-door", body: `{"rule":"x"}`, want: 404},
		"an ordinary thread: save":        {method: "PUT", path: door, body: `{"rule":"x","open":true}`, scope: models.ContextScopeAccount, want: 409},
		"an ordinary thread: read":        {method: "GET", path: door, scope: models.ContextScopeAccount, want: 409},
		"an ordinary thread: preview":     {method: "POST", path: door + "/preview", body: `{"rule":"x"}`, scope: models.ContextScopeAccount, want: 409},
		"an ordinary thread: let one in":  {method: "PUT", path: item, body: `{"content":"a","allow":true}`, scope: models.ContextScopeAccount, want: 409},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeDoor{err: tc.err}
			if tc.scope == "" {
				tc.scope = models.ContextScopeSandbox
			}
			w := doorRequest(t, f, tc.scope, tc.method, tc.path, tc.body)
			if w.Code != tc.want || f.reached != tc.reached {
				t.Fatalf("status %d after %q, want %d after %q: %s", w.Code, f.reached, tc.want, tc.reached, w.Body)
			}
		})
	}
}

func TestSandboxDoor_WhatIsSavedAndShown(t *testing.T) {
	t.Parallel()
	f := &fakeDoor{items: []models.SandboxDoorItem{{Content: "waits", Status: models.SandboxDoorWaiting}}}
	w := doorRequest(t, f, models.ContextScopeSandbox, http.MethodPut, "/chat/{chat}/sandbox-door",
		`{"rule":" Game things \n","audience":" My players ","open":true,"rulings":[{"content":"a memory","allow":true}]}`)
	if want := (models.SandboxDoor{Rule: "Game things", Audience: "My players", Open: true}); f.door != want {
		t.Errorf("saved %+v, want %+v", f.door, want)
	}
	if len(f.rulings) != 1 || f.rulings[0].Content != "a memory" || !f.rulings[0].Allow {
		t.Errorf("saved the answers %+v", f.rulings)
	}
	for _, want := range []string{`"rule":"Game things"`, `"open":true`, `"content":"waits"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("the reply lacks %s: %s", want, w.Body)
		}
	}

	// The answer goes on with the text the owner saw, which is how a changed memory is noticed.
	f = &fakeDoor{}
	doorRequest(t, f, models.ContextScopeSandbox, http.MethodPut, "/chat/{chat}/sandbox-door/items/{item}", `{"content":"what I saw","allow":false}`)
	if f.seen != "what I saw" || f.allow {
		t.Errorf("answered allow=%v about %q", f.allow, f.seen)
	}

	f = &fakeDoor{items: []models.SandboxDoorItem{{Content: "kept", Status: models.SandboxDoorKeptOut}}}
	for i := range maxHeldShown + 5 {
		f.items = append(f.items, models.SandboxDoorItem{Content: fmt.Sprintf("held %d.", i+1), Status: models.SandboxDoorHeld})
	}
	shown := doorRequest(t, f, models.ContextScopeSandbox, http.MethodGet, "/chat/{chat}/sandbox-door", "").Body.String()
	if !strings.Contains(shown, "kept") || !strings.Contains(shown, fmt.Sprintf("held %d.", maxHeldShown)) || strings.Contains(shown, fmt.Sprintf("held %d.", maxHeldShown+1)) {
		t.Errorf("the latest held memories are enough: %s", shown)
	}

	w = doorRequest(t, &fakeDoor{}, models.ContextScopeSandbox, http.MethodGet, "/chat/{chat}/sandbox-door", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"open":false`) || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Errorf("a thread without a door: %d %s", w.Code, w.Body)
	}
}

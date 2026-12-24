package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// sandboxRequest sends one request to a handler wired to a fake store whose chat has the given
// scope, records the chat the handler passes on, and returns it.
func sandboxRequest(t *testing.T, method, path, body string, existingScope models.ContextScope) (code int, saved models.Chat, response string) {
	t.Helper()
	userID, chatID := uuid.New(), uuid.New()
	existing := &models.Chat{ID: chatID, UserID: userID, Name: "Original", Archived: boolPtr(false), ContextScope: existingScope}
	store := &fakeStore{
		getChatFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) { return existing, nil },
		updateChatFn: func(_ context.Context, _ uuid.UUID, chat models.Chat) (*models.Chat, error) {
			saved = chat
			return &chat, nil
		},
	}
	h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	path = strings.ReplaceAll(path, "{id}", chatID.String())
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = mux.SetURLVars(req, map[string]string{"id": chatID.String()})
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w.Code, saved, w.Body.String()
}

// A chat is sandboxed when it is created, never later: PUT and PATCH accept "account" (leaving the
// sandbox is an explicit change) and refuse "sandbox" on a chat that is not one already.
func TestUpdateAndPatchChat_ContextScope(t *testing.T) {
	t.Parallel()
	for _, method := range []string{http.MethodPatch, http.MethodPut} {
		for name, tc := range map[string]struct {
			existing   models.ContextScope
			body       string
			wantStatus int
			wantSet    bool
			wantScope  models.ContextScope
		}{
			"leaving the sandbox is an explicit change": {existing: models.ContextScopeSandbox, body: `{"name":"Renamed","context_scope":"account"}`, wantStatus: http.StatusOK, wantSet: true, wantScope: models.ContextScopeAccount},
			"restating sandbox on a sandbox is allowed": {existing: models.ContextScopeSandbox, body: `{"name":"Renamed","context_scope":"sandbox"}`, wantStatus: http.StatusOK, wantSet: true, wantScope: models.ContextScopeSandbox},
			"sandboxing an existing chat is refused":    {existing: models.ContextScopeAccount, body: `{"name":"Renamed","context_scope":"sandbox"}`, wantStatus: http.StatusBadRequest},
			"an unknown scope is refused":               {existing: models.ContextScopeAccount, body: `{"name":"Renamed","context_scope":"project"}`, wantStatus: http.StatusBadRequest},
			"omitting it leaves the scope alone":        {existing: models.ContextScopeSandbox, body: `{"name":"Renamed"}`, wantStatus: http.StatusOK, wantSet: false},
		} {
			t.Run(method+" "+name, func(t *testing.T) {
				t.Parallel()
				code, saved, body := sandboxRequest(t, method, "/chat/{id}", tc.body, tc.existing)
				if code != tc.wantStatus {
					t.Fatalf("status = %d, want %d: %s", code, tc.wantStatus, body)
				}
				if code != http.StatusOK {
					if saved.SetContextScope {
						t.Fatalf("a refused request must not reach the datastore")
					}
					if strings.Contains(tc.body, `"sandbox"`) && !strings.Contains(body, "when it is created") {
						t.Fatalf("the refusal should say why: %s", body)
					}
					return
				}
				if saved.SetContextScope != tc.wantSet || (tc.wantSet && saved.ContextScope != tc.wantScope) {
					t.Fatalf("saved SetContextScope=%v ContextScope=%q, want %v/%q", saved.SetContextScope, saved.ContextScope, tc.wantSet, tc.wantScope)
				}
			})
		}
	}
}

func TestCreateChat_ContextScope(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		extra      string
		want       models.ContextScope
		wantStatus int
	}{
		"sandboxed":     {extra: `,"context_scope":"sandbox"`, want: models.ContextScopeSandbox, wantStatus: http.StatusCreated},
		"account":       {extra: `,"context_scope":"account"`, want: models.ContextScopeAccount, wantStatus: http.StatusCreated},
		"default":       {extra: ``, want: "", wantStatus: http.StatusCreated},
		"unknown scope": {extra: `,"context_scope":"project"`, wantStatus: http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var captured models.Chat
			store := &createChatStore{
				createChatFn: func(_ context.Context, _ uuid.UUID, chat models.Chat) (*models.Chat, error) {
					captured = chat
					return &models.Chat{ID: uuid.New(), Name: chat.Name, ContextScope: chat.ContextScope.OrDefault()}, nil
				},
			}
			h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
			router := mux.NewRouter()
			router.HandleFunc("/chat", h.CreateChat).Methods(http.MethodPost)

			body := `{"name":"Discord thread","model_id":"` + uuid.NewString() + `","disabled_tools":["list"]` + tc.extra + `}`
			req := httptest.NewRequest(http.MethodPost, "/chat", strings.NewReader(body))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			if w.Code != http.StatusCreated {
				return
			}
			if captured.ContextScope != tc.want {
				t.Fatalf("ContextScope passed to the datastore = %q, want %q", captured.ContextScope, tc.want)
			}
			if captured.DisabledTools != nil {
				t.Fatalf("disabled_tools is not part of create; the datastore decides a sandbox's defaults")
			}
			if !strings.Contains(w.Body.String(), `"context_scope":"`+string(tc.want.OrDefault())+`"`) {
				t.Fatalf("the response should carry the scope: %s", w.Body.String())
			}
		})
	}
}

// A sandboxed thread's context-panel save goes to its own scratchpad for its personality, never to
// the personality's scratchpad; a thread that left the sandbox meanwhile is refused, not redirected.
func TestPatchChatContext_SandboxedThreadSavesItsOwnScratchpad(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		storeErr   error
		wantStatus int
	}{
		"saved to the sandbox":       {wantStatus: http.StatusOK},
		"left the sandbox meanwhile": {storeErr: datastore.ErrChatNotSandboxed, wantStatus: http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			userID, chatID, personalityID := uuid.New(), uuid.New(), uuid.New()
			existing := &models.Chat{ID: chatID, UserID: userID, PersonalityID: personalityID, ContextScope: models.ContextScopeSandbox}
			var savedTo struct {
				chatID, personalityID uuid.UUID
				content               string
			}
			store := &fakeStore{
				getChatFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) { return existing, nil },
				updateScratchpadFn: func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error) {
					t.Fatal("a sandboxed thread must not write the personality's scratchpad")
					return nil, nil
				},
				updateSandboxScratchpadFn: func(_ context.Context, _ uuid.UUID, cID, pID uuid.UUID, content string) error {
					savedTo.chatID, savedTo.personalityID, savedTo.content = cID, pID, content
					return tc.storeErr
				},
				getChatContextFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.ChatContext, error) {
					return &models.ChatContext{ChatID: chatID, ActiveScratchpad: "notes"}, nil
				},
			}
			h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
			router := mux.NewRouter()
			h.RegisterRoutes(router)
			req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"notes"}`))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, userID))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if savedTo.chatID != chatID || savedTo.personalityID != personalityID || savedTo.content != "notes" {
				t.Fatalf("saved to %+v, want this chat and personality", savedTo)
			}
		})
	}
}

// Text edited from one scratchpad is never saved over another: when the save says which scratchpad it
// was read from and the thread has since moved to a different one, it is refused.
func TestPatchChatContext_RefusesTextFromAnotherScratchpad(t *testing.T) {
	t.Parallel()
	current, other := uuid.New(), uuid.New()
	for name, tc := range map[string]struct {
		scope      models.ContextScope
		extra      string
		wantStatus int
	}{
		"same personality and scope": {
			scope:      models.ContextScopeAccount,
			extra:      `,"personality_id":"` + current.String() + `","context_scope":"account"`,
			wantStatus: http.StatusOK,
		},
		"does not say":          {scope: models.ContextScopeAccount, wantStatus: http.StatusOK},
		"another personality":   {scope: models.ContextScopeAccount, extra: `,"personality_id":"` + other.String() + `"`, wantStatus: http.StatusConflict},
		"sandbox text, left it": {scope: models.ContextScopeAccount, extra: `,"context_scope":"sandbox"`, wantStatus: http.StatusConflict},
		"another personality, sandboxed": {
			scope:      models.ContextScopeSandbox,
			extra:      `,"personality_id":"` + other.String() + `","context_scope":"sandbox"`,
			wantStatus: http.StatusConflict,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			chatID, saved := uuid.New(), false
			store := &fakeStore{
				getChatFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Chat, error) {
					return &models.Chat{ID: chatID, PersonalityID: current, ContextScope: tc.scope}, nil
				},
				updateScratchpadFn: func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error) {
					saved = true
					return &models.Personality{ID: current}, nil
				},
				updateSandboxScratchpadFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
					saved = true
					return nil
				},
				getChatContextFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.ChatContext, error) {
					return &models.ChatContext{ChatID: chatID}, nil
				},
			}
			h := NewHandler(store, zap.NewNop(), nil, HandlerConfig{})
			router := mux.NewRouter()
			h.RegisterRoutes(router)
			req := httptest.NewRequest(http.MethodPatch, "/chat/"+chatID.String()+"/context", strings.NewReader(`{"active_scratchpad":"notes"`+tc.extra+`}`))
			req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, uuid.New()))
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if saved != (tc.wantStatus == http.StatusOK) {
				t.Fatalf("saved = %v with status %d", saved, w.Code)
			}
		})
	}
}

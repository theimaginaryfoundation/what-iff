package providerconnections

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
)

// prefixSealer stands in for the token key: reversible, and visibly not the key.
type prefixSealer struct{}

func (prefixSealer) EncryptToken(p string) (string, error) { return "sealed:" + p, nil }
func (prefixSealer) DecryptToken(c string) (string, error) {
	return strings.TrimPrefix(c, "sealed:"), nil
}

// aliceOpenAI is a made-up OpenAI key.
const aliceOpenAI = "sk-alice-key-1234"

// ownerPassword confirms only the password "right".
type ownerPassword struct{}

func (ownerPassword) Confirm(_ context.Context, _ uuid.UUID, proof string) error {
	if proof != "right" {
		return reauth.ErrNotConfirmed
	}
	return nil
}

type fixture struct {
	store      *Store
	router     *mux.Router
	db         *sql.DB
	alice, bob uuid.UUID
	openai     *seen
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1")
	require.NoError(t, err)
	for _, stmt := range []string{
		`CREATE TABLE users (id uuid PRIMARY KEY)`,
		`CREATE TABLE provider_connections (
			id uuid PRIMARY KEY,
			created_at datetime NOT NULL,
			updated_at datetime NOT NULL,
			user_id uuid NULL,
			preset text NOT NULL,
			flavor text NOT NULL DEFAULT '',
			name text NOT NULL,
			base_url text NOT NULL DEFAULT '',
			key text NOT NULL DEFAULT '',
			hint text NOT NULL DEFAULT '',
			source text NOT NULL DEFAULT '',
			builtin text NULL,
			UNIQUE (user_id, builtin),
			FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
		)`,
		`CREATE TABLE models (
			id uuid PRIMARY KEY,
			name text NOT NULL,
			display_name text NOT NULL,
			description text NOT NULL,
			provider text NOT NULL DEFAULT 'openai',
			tool_support bool NOT NULL DEFAULT false,
			reasoning_support_override text NULL,
			vision_support bool NULL,
			base_credits_per_slab integer NOT NULL DEFAULT 1, credits_per_1k_chars real NOT NULL DEFAULT 0, credits_per_minute real NOT NULL DEFAULT 0,
			subscription_tier text NOT NULL DEFAULT 'high',
			deleted bool NOT NULL DEFAULT false,
			is_default bool NOT NULL DEFAULT false,
			kind text NOT NULL DEFAULT 'chat', speech_voices json NULL,
			connection_id uuid NULL,
			UNIQUE (connection_id, name),
			FOREIGN KEY (connection_id) REFERENCES provider_connections(id) ON DELETE CASCADE
		)`,
		// Only the columns the default-model check reads.
		`CREATE TABLE user_preferences (
			id uuid PRIMARY KEY,
			user_preferences uuid UNIQUE REFERENCES users(id) ON DELETE CASCADE,
			default_model uuid NULL REFERENCES models(id)
		)`,
	} {
		_, err := db.Exec(stmt)
		require.NoError(t, err)
	}
	f := fixture{db: db, alice: uuid.New(), bob: uuid.New(), openai: &seen{}}
	for _, id := range []uuid.UUID{f.alice, f.bob} {
		_, err := db.Exec(`INSERT INTO users (id) VALUES (?)`, id)
		require.NoError(t, err)
	}
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })

	// OpenAI's preset points at a fake OpenAI-compatible server.
	srv := openAIServer(t, f.openai)
	presets := Presets(map[models.ModelProvider]string{models.ModelProviderOpenAI: srv.URL + "/v1"}, "localhost")
	f.store = NewStore(client, prefixSealer{})
	f.router = mux.NewRouter()
	NewHandler(f.store, NewLister(nil, false), presets, ownerPassword{}, zap.NewNop()).RegisterRoutes(f.router)
	return f
}

// call sends a request as userID and returns the recorder.
func (f fixture) call(t *testing.T, userID uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var payload *strings.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		payload = strings.NewReader(string(b))
	} else {
		payload = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, payload)
	req = req.WithContext(middleware.ContextWithUser(req.Context(), userID, ""))
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &v), rec.Body.String())
	return v
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Code
}

// localServer is a fake OpenAI-compatible server on this computer.
func localServer(t *testing.T) (string, *seen) {
	s := &seen{}
	return openAIServer(t, s).URL + "/v1", s
}

func TestCreate_BuiltinListsThenStoresAKeyTheResolverReads(t *testing.T) {
	f := newFixture(t)
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": "openai", "key": aliceOpenAI, "current_password": "right",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	got := decode[connected](t, rec)
	require.Equal(t, "OpenAI", got.Connection.Name)
	require.True(t, got.Connection.Builtin)
	require.Equal(t, "1234", got.Connection.Hint)
	require.Equal(t, []ListedModel{{ID: "alpha"}, {ID: "zeta"}}, got.Models)
	require.Equal(t, "Bearer sk-alice-key-1234", f.openai.requests[0].Get("Authorization"), "the key being added is the one tested")
	require.NotContains(t, rec.Body.String(), "sk-alice-key-1234", "write-only")

	key, err := f.store.BuiltinKey(context.Background(), f.alice, models.ModelProviderOpenAI)
	require.NoError(t, err)
	require.Equal(t, "sk-alice-key-1234", key, "the same row the key resolver reads")
}

func TestCreate_SecondBuiltinIsAConflictAndCallsNothing(t *testing.T) {
	f := newFixture(t)
	_, err := f.store.SetBuiltinKey(context.Background(), f.alice, models.ModelProviderOpenAI, "sk-alice-key-1234")
	require.NoError(t, err)

	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": "openai", "key": "sk-alice-key-9999", "current_password": "right",
	})
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Equal(t, models.ErrCodeProviderConnectionExists, errorCode(t, rec))
	require.Empty(t, f.openai.requests, "no listing for a connection that cannot be added")
}

func TestCreate_LocalServerWithoutAKey(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url + "/", "current_password": "right",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	got := decode[connected](t, rec)
	require.Equal(t, "Ollama", got.Connection.Name)
	require.Equal(t, url, got.Connection.BaseURL, "trimmed")
	require.False(t, got.Connection.HasKey)
	require.False(t, got.Connection.Builtin)
	require.Empty(t, got.Connection.Flavor, "a preset implies its flavor; only Custom stores one")
	require.Empty(t, s.requests[0].Get("Authorization"))
}

func TestCreate_Custom(t *testing.T) {
	f := newFixture(t)
	url, _ := localServer(t)
	body := map[string]string{
		"preset": PresetCustom, "name": "Home GPU box", "flavor": "openai", "base_url": url, "current_password": "right",
	}
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Equal(t, FlavorOpenAI, decode[connected](t, rec).Connection.Flavor)

	// Any number of them.
	body["name"] = "Lab server"
	require.Equal(t, http.StatusCreated, f.call(t, f.alice, http.MethodPost, "/provider-connections", body).Code)
	list := decode[[]Connection](t, f.call(t, f.alice, http.MethodGet, "/provider-connections", nil))
	require.Len(t, list, 2)
}

func TestCreate_RejectsBadInputBeforeCallingOut(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	for name, body := range map[string]map[string]string{
		"unknown preset":         {"preset": "acme", "current_password": "right"},
		"built-in without a key": {"preset": "openai", "current_password": "right"},
		"short key":              {"preset": "openai", "key": "short", "current_password": "right"},
		"built-in address":       {"preset": "openai", "key": aliceOpenAI, "base_url": url, "current_password": "right"},
		"custom without flavor":  {"preset": PresetCustom, "name": "Box", "base_url": url, "current_password": "right"},
		"custom without name":    {"preset": PresetCustom, "flavor": "openai", "base_url": url, "current_password": "right"},
		"custom without address": {"preset": PresetCustom, "name": "Box", "flavor": "openai", "current_password": "right"},
		"not a URL":              {"preset": PresetOllama, "base_url": "localhost:11434", "current_password": "right"},
	} {
		t.Run(name, func(t *testing.T) {
			rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
	require.Empty(t, s.requests)
	require.Empty(t, f.openai.requests)
}

func TestRoutes_RefuseAnOversizedBody(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	path := "/provider-connections/" + conn.ID.String()
	long := strings.Repeat("a", handlerutils.MaxJSONBodyBytes)

	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{"preset": long})
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"name": long})
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: long, Enabled: true})
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

func TestCreate_NeedsTheOwnersPassword(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "wrong",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, models.ErrCodeReauthenticationRequired, errorCode(t, rec))
	require.Empty(t, s.requests, "an unconfirmed request reaches no address")
}

func TestCreate_FailedListingStoresNothing(t *testing.T) {
	f := newFixture(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	url := closed.URL + "/v1"
	closed.Close()

	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	})
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Equal(t, models.ErrCodeProviderUnreachable, errorCode(t, rec))
	require.Contains(t, rec.Body.String(), `"preset":"ollama"`)
	require.Empty(t, decode[[]Connection](t, f.call(t, f.alice, http.MethodGet, "/provider-connections", nil)))
}

// deadlineRecorder records the write deadline a handler asks for.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.deadline = t
	return nil
}

// A provider that never answers is reported only when the listing gives up, so the response must be
// allowed to wait at least that long before the provider is asked.
func TestListing_GivesTheResponseTimeToOutlastIt(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	var atRequest time.Time
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atRequest = rec.deadline
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(slow.Close)
	_, err := f.db.Exec(`UPDATE provider_connections SET base_url = ?`, slow.URL+"/v1")
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/provider-connections/"+conn.ID.String()+"/models", nil)
	started := time.Now()
	f.router.ServeHTTP(rec, req.WithContext(middleware.ContextWithUser(req.Context(), f.alice, "")))

	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Greater(t, atRequest.Sub(started), listTimeout)
}

func TestCustomAddressesOff(t *testing.T) {
	saved := CustomAddressesAllowed
	t.Cleanup(func() { CustomAddressesAllowed = saved })
	CustomAddressesAllowed = func() bool { return false }
	f := newFixture(t)
	url, s := localServer(t)

	presets := decode[[]Preset](t, f.call(t, f.alice, http.MethodGet, "/provider-connections/presets", nil))
	for _, p := range presets {
		require.False(t, p.AddressEditable, "not offered: %s", p.ID)
	}
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, models.ErrCodeCustomAddressNotAllowed, errorCode(t, rec))
	require.Empty(t, s.requests)
}

func TestUpdate(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	created := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	}))
	path := "/provider-connections/" + created.Connection.ID.String()
	before := len(s.requests)

	// A rename needs no password and calls nothing.
	rec := f.call(t, f.alice, http.MethodPatch, path, map[string]string{"name": "Desk Ollama"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "Desk Ollama", decode[connected](t, rec).Connection.Name)
	require.Len(t, s.requests, before)

	// A new key needs the owner, and is tested before it is saved.
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"key": "local-key-5678"})
	require.Equal(t, http.StatusForbidden, rec.Code)
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"key": "local-key-5678", "current_password": "right"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "5678", decode[connected](t, rec).Connection.Hint)
	require.Equal(t, "Bearer local-key-5678", s.requests[len(s.requests)-1].Get("Authorization"))

	// A new address that does not answer leaves the connection as it was.
	closed := httptest.NewServer(http.NotFoundHandler())
	dead := closed.URL + "/v1"
	closed.Close()
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"base_url": dead, "current_password": "right"})
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	list := decode[[]Connection](t, f.call(t, f.alice, http.MethodGet, "/provider-connections", nil))
	require.Equal(t, url, list[0].BaseURL)
}

func TestUpdate_BuiltinAddressIsFixed(t *testing.T) {
	f := newFixture(t)
	c, err := f.store.SetBuiltinKey(context.Background(), f.alice, models.ModelProviderOpenAI, "sk-alice-key-1234")
	require.NoError(t, err)
	rec := f.call(t, f.alice, http.MethodPatch, "/provider-connections/"+c.ID.String(), map[string]string{
		"base_url": "http://localhost:9/v1", "current_password": "right",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestModelsAndDelete(t *testing.T) {
	f := newFixture(t)
	url, _ := localServer(t)
	created := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	}))
	path := "/provider-connections/" + created.Connection.ID.String()

	rec := f.call(t, f.alice, http.MethodGet, path+"/models", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, decode[[]ListedModel](t, rec), 2)

	require.Equal(t, http.StatusNoContent, f.call(t, f.alice, http.MethodDelete, path, nil).Code, "no password to remove one")
	require.Equal(t, http.StatusNotFound, f.call(t, f.alice, http.MethodGet, path+"/models", nil).Code)
}

func TestAnotherAccountsConnectionIsNotFound(t *testing.T) {
	f := newFixture(t)
	url, _ := localServer(t)
	created := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	}))
	path := "/provider-connections/" + created.Connection.ID.String()

	require.Equal(t, http.StatusNotFound, f.call(t, f.bob, http.MethodGet, path+"/models", nil).Code)
	require.Equal(t, http.StatusNotFound, f.call(t, f.bob, http.MethodPatch, path, map[string]string{"name": "Mine"}).Code)
	require.Equal(t, http.StatusNotFound, f.call(t, f.bob, http.MethodDelete, path, nil).Code)
	require.Empty(t, decode[[]Connection](t, f.call(t, f.bob, http.MethodGet, "/provider-connections", nil)))
	require.Len(t, decode[[]Connection](t, f.call(t, f.alice, http.MethodGet, "/provider-connections", nil)), 1)
}

func TestRoutesRequireAnAccount(t *testing.T) {
	f := newFixture(t)
	for _, route := range [][2]string{
		{http.MethodGet, "/provider-connections"},
		{http.MethodPost, "/provider-connections"},
		{http.MethodGet, "/provider-connections/presets"},
		{http.MethodPatch, "/provider-connections/" + uuid.NewString()},
		{http.MethodDelete, "/provider-connections/" + uuid.NewString()},
		{http.MethodGet, "/provider-connections/" + uuid.NewString() + "/models"},
	} {
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, httptest.NewRequest(route[0], route[1], strings.NewReader("{}")))
		require.Equal(t, http.StatusUnauthorized, rec.Code, route)
	}
}

// Turning custom addresses off also stops connections already stored with one.
func TestCustomAddressesOff_StopsStoredConnections(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	created := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	}))
	path := "/provider-connections/" + created.Connection.ID.String()
	before := len(s.requests)

	saved := CustomAddressesAllowed
	t.Cleanup(func() { CustomAddressesAllowed = saved })
	CustomAddressesAllowed = func() bool { return false }

	rec := f.call(t, f.alice, http.MethodGet, path+"/models", nil)
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, models.ErrCodeCustomAddressNotAllowed, errorCode(t, rec))
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"key": "local-key-5678", "current_password": "right"})
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Len(t, s.requests, before, "the address is not reached")

	require.Equal(t, http.StatusOK, f.call(t, f.alice, http.MethodPatch, path, map[string]string{"name": "Old box"}).Code, "renaming reaches nothing")
	require.Equal(t, http.StatusNoContent, f.call(t, f.alice, http.MethodDelete, path, nil).Code, "and it can still be removed")
}

// A local server at the preset's own address stores no address, so it follows
// the preset if LOCAL_SERVER_HOST changes; another address is stored.
func TestLocalAddressIsStoredOnlyWhenItDiffers(t *testing.T) {
	f := newFixture(t)
	url, _ := localServer(t)

	require.Equal(t, "", storedAddress("http://localhost:11434/v1", Preset{BaseURL: "http://localhost:11434/v1"}))
	require.Equal(t, "", storedAddress("http://localhost:11434/v1", Preset{BaseURL: "http://localhost:11434/v1/"}), "trailing slash alike")
	require.Equal(t, "http://localhost:11500/v1", storedAddress("http://localhost:11500/v1", Preset{BaseURL: "http://localhost:11434/v1"}))
	require.Equal(t, "http://box:8000/v1", storedAddress("http://box:8000/v1", Preset{}), "Custom has no default")

	// Through the route, an address other than the default is kept.
	created := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	}))
	require.Equal(t, url, created.Connection.BaseURL)
}

// enableModels sends a PUT of model choices for a connection.
func (f fixture) enableModels(t *testing.T, userID uuid.UUID, connID uuid.UUID, choices ...ModelChoice) *httptest.ResponseRecorder {
	t.Helper()
	return f.call(t, userID, http.MethodPut, "/provider-connections/"+connID.String()+"/models", setModelsRequest{Models: choices})
}

func addLocal(t *testing.T, f fixture) Connection {
	t.Helper()
	url, _ := localServer(t)
	return decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	})).Connection
}

func TestModels_EnableShowsInTheListingWithItsCapabilities(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	yes, no := true, false

	rec := f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, ToolSupport: &yes, VisionSupport: &no})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	enabled := decode[[]ConnectionModel](t, rec)
	require.Len(t, enabled, 1)

	listed := decode[[]ConnectionModel](t, f.call(t, f.alice, http.MethodGet, "/provider-connections/"+conn.ID.String()+"/models", nil))
	require.Len(t, listed, 2)
	byID := map[string]ConnectionModel{}
	for _, m := range listed {
		byID[m.ID] = m
	}
	require.True(t, byID["alpha"].Enabled)
	require.True(t, *byID["alpha"].ToolSupport)
	require.False(t, *byID["alpha"].VisionSupport)
	require.False(t, byID["zeta"].Enabled)

	row, err := f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)
	require.Equal(t, "ollama", string(row.Provider), "the preset the connection was made from")
	require.Equal(t, conn.ID, *row.ConnectionID)
}

// A model enabled under a name of the account's keeps it in the listing, so the
// chooser shows it and saving again doesn't put the provider's back.
func TestModels_KeepTheNameTheAccountGaveThem(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID,
		ModelChoice{ID: "alpha", Enabled: true, DisplayName: "My alpha"},
		ModelChoice{ID: "zeta", Enabled: true},
	).Code)

	listed := decode[[]ConnectionModel](t, f.call(t, f.alice, http.MethodGet, "/provider-connections/"+conn.ID.String()+"/models", nil))
	byID := map[string]ConnectionModel{}
	for _, m := range listed {
		byID[m.ID] = m
	}
	require.Equal(t, "My alpha", byID["alpha"].DisplayName)
	require.Empty(t, byID["zeta"].DisplayName, "enabled without a name: the listing's, here none")
}

// Disabling soft-deletes the row, so anything naming it fails clearly; enabling
// again brings the same row back.
func TestModels_DisableThenEnableKeepsTheRow(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	first, err := f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)

	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: false}).Code)
	row, err := f.store.client.Model.Get(context.Background(), first.ID)
	require.NoError(t, err)
	require.True(t, row.Deleted)

	yes := true
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, ToolSupport: &yes}).Code)
	row, err = f.store.client.Model.Get(context.Background(), first.ID)
	require.NoError(t, err)
	require.False(t, row.Deleted)
	require.True(t, row.ToolSupport)
	require.Equal(t, 1, f.store.client.Model.Query().CountX(context.Background()))
}

// The account's default model can't be taken away: neither disabled nor removed
// with its connection, until another default is chosen.
func TestModels_TheDefaultModelIsProtected(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	row, err := f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)
	_, err = f.db.Exec(`INSERT INTO user_preferences (id, user_preferences, default_model) VALUES (?, ?, ?)`, uuid.New(), f.alice, row.ID)
	require.NoError(t, err)

	rec := f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: false})
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Equal(t, models.ErrCodeDefaultModelInUse, errorCode(t, rec))

	rec = f.call(t, f.alice, http.MethodDelete, "/provider-connections/"+conn.ID.String(), nil)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Equal(t, models.ErrCodeDefaultModelInUse, errorCode(t, rec))
	require.Len(t, decode[[]Connection](t, f.call(t, f.alice, http.MethodGet, "/provider-connections", nil)), 1)
}

// An account with no default model gets the first model it enables as its
// default; enabling more leaves it alone (ADR 0x027).
func TestModels_TheFirstEnabledBecomesTheDefault(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	_, err := f.db.Exec(`INSERT INTO user_preferences (id, user_preferences) VALUES (?, ?)`, uuid.New(), f.alice)
	require.NoError(t, err)
	defaultModel := func() string {
		var name sql.NullString
		require.NoError(t, f.db.QueryRow(`SELECT m.name FROM user_preferences p LEFT JOIN models m ON m.id = p.default_model WHERE p.user_preferences = ?`, f.alice).Scan(&name))
		return name.String
	}

	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "zeta", Enabled: true}).Code)
	require.Equal(t, "zeta", defaultModel())

	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	require.Equal(t, "zeta", defaultModel(), "a default already chosen stays")
}

// Removing a connection takes its models with it.
func TestModels_GoWithTheirConnection(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID,
		ModelChoice{ID: "alpha", Enabled: true}, ModelChoice{ID: "zeta", Enabled: true}).Code)
	require.Equal(t, 2, f.store.client.Model.Query().CountX(context.Background()))

	require.Equal(t, http.StatusNoContent, f.call(t, f.alice, http.MethodDelete, "/provider-connections/"+conn.ID.String(), nil).Code)
	require.Zero(t, f.store.client.Model.Query().CountX(context.Background()))
}

func TestModels_RejectBadChoicesAndOtherAccounts(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	require.Equal(t, http.StatusBadRequest, f.enableModels(t, f.alice, conn.ID).Code, "nothing to change")
	require.Equal(t, http.StatusBadRequest, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "  ", Enabled: true}).Code)
	require.Equal(t, http.StatusBadRequest, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: strings.Repeat("m", maxModelIDLen+1), Enabled: true}).Code)
	require.Equal(t, http.StatusNotFound, f.enableModels(t, f.bob, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	require.Zero(t, f.store.client.Model.Query().CountX(context.Background()))
}

// A model enabled for the first time must be one the provider lists; turning
// models already on the connection off and on needs no listing.
func TestModels_NewModelsMustBeListed(t *testing.T) {
	f := newFixture(t)
	url, s := localServer(t)
	conn := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	})).Connection

	rec := f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "made-up", Enabled: true})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "made-up isn't one of this connection's models")
	require.Zero(t, f.store.client.Model.Query().CountX(context.Background()), "nothing is saved")

	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: false}).Code)
	listings := len(s.requests)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true}).Code)
	require.Len(t, s.requests, listings, "a model the connection already has is not listed again")
}

// A connection can't have more than maxEnabledModels models on at once.
func TestSetModels_CapsEnabledModels(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	row, err := f.store.client.ProviderConnection.Get(context.Background(), conn.ID)
	require.NoError(t, err)
	choices := make([]ModelChoice, maxEnabledModels+1)
	for i := range choices {
		choices[i] = ModelChoice{ID: fmt.Sprintf("model-%03d", i), Enabled: true}
	}
	require.ErrorIs(t, f.store.SetModels(context.Background(), f.alice, row, choices), ErrTooManyModels)
	require.Zero(t, f.store.client.Model.Query().CountX(context.Background()), "nothing is saved")
	require.NoError(t, f.store.SetModels(context.Background(), f.alice, row, choices[:maxEnabledModels]))
}

// Each of an account's connections has its own name, ignoring case: a second
// server named after its preset gets the next number, and a name chosen twice
// is refused, on adding and on renaming.
func TestConnectionNames_AreUniquePerAccount(t *testing.T) {
	f := newFixture(t)
	first := addLocal(t, f)
	second := addLocal(t, f)
	require.Equal(t, "Ollama", first.Name)
	require.Equal(t, "Ollama 2", second.Name)

	url, _ := localServer(t)
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "name": "ollama", "current_password": "right",
	})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), models.ErrCodeConnectionNameTaken)

	path := "/provider-connections/" + second.ID.String()
	rec = f.call(t, f.alice, http.MethodPatch, path, map[string]string{"name": "OLLAMA"})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusOK, f.call(t, f.alice, http.MethodPatch, path, map[string]string{"name": "ollama 2"}).Code, "its own name, recased")

	bobs := f.call(t, f.bob, http.MethodPost, "/provider-connections", map[string]string{
		"preset": PresetOllama, "base_url": url, "current_password": "right",
	})
	require.Equal(t, "Ollama", decode[connected](t, bobs).Connection.Name, "another account's names don't count")
}

// A name the account gave a model stays while the model is off, so turning it
// on again keeps it; the listing also says what the name goes back to.
func TestModels_KeepTheirNameWhileOff(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	path := "/provider-connections/" + conn.ID.String() + "/models"
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, DisplayName: "My alpha"}).Code)
	require.Equal(t, http.StatusOK, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: false}).Code)

	listed := decode[[]ConnectionModel](t, f.call(t, f.alice, http.MethodGet, path, nil))
	byID := map[string]ConnectionModel{}
	for _, m := range listed {
		byID[m.ID] = m
	}
	require.False(t, byID["alpha"].Enabled)
	require.Equal(t, "My alpha", byID["alpha"].DisplayName)
	require.Equal(t, "alpha", byID["alpha"].DefaultName)
}

// Two of a connection's models can't share a name, ignoring case, and one on a
// built-in provider's connection can't take the deployment's own model's name.
func TestModels_NamesAreDistinct(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)
	rec := f.enableModels(t, f.alice, conn.ID,
		ModelChoice{ID: "alpha", Enabled: true, DisplayName: "Same"},
		ModelChoice{ID: "zeta", Enabled: true, DisplayName: "same"},
	)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), models.ErrCodeModelNameTaken)
	require.Zero(t, f.store.client.Model.Query().CountX(context.Background()), "nothing is saved")

	long := strings.Repeat("x", maxModelNameLen+1)
	require.Equal(t, http.StatusBadRequest, f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, DisplayName: long}).Code)

	builtin := decode[connected](t, f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": "openai", "key": aliceOpenAI, "current_password": "right",
	})).Connection
	_, err := f.store.client.Model.Create().SetName("gpt-5.4").SetDisplayName("GPT-5.4").SetDescription("").SetProvider("openai").Save(context.Background())
	require.NoError(t, err)
	rec = f.enableModels(t, f.alice, builtin.ID, ModelChoice{ID: "alpha", Enabled: true, DisplayName: "gpt-5.4"})
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "already available from this deployment")
}

// Listed models whose short names would match keep their full ids.
func TestKeepDistinctNames(t *testing.T) {
	listed := []ListedModel{
		{ID: "hf.co/a/Qwen3-0.6B-GGUF:latest", DisplayName: "Qwen3-0.6B-GGUF"},
		{ID: "hf.co/b/Qwen3-0.6B-GGUF:latest", DisplayName: "QWEN3-0.6B-GGUF"},
		{ID: "llama3.2:3b"},
	}
	keepDistinctNames(listed)
	require.Empty(t, listed[0].DisplayName)
	require.Empty(t, listed[1].DisplayName)
	require.Empty(t, listed[2].DisplayName)
}

func addOpenAI(t *testing.T, f fixture) Connection {
	t.Helper()
	rec := f.call(t, f.alice, http.MethodPost, "/provider-connections", map[string]string{
		"preset": "openai", "key": aliceOpenAI, "current_password": "right",
	})
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	return decode[connected](t, rec).Connection
}

func listedByID(t *testing.T, f fixture, connID uuid.UUID) map[string]ConnectionModel {
	t.Helper()
	rec := f.call(t, f.alice, http.MethodGet, "/provider-connections/"+connID.String()+"/models", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	out := map[string]ConnectionModel{}
	for _, m := range decode[[]ConnectionModel](t, rec) {
		out[m.ID] = m
	}
	return out
}

// A built-in provider's known speech models are listed beside its chat models,
// marked with their kind, whether or not the provider lists them (ADR 0x052 §2).
func TestSpeech_KnownModelsAreListedWithTheirKind(t *testing.T) {
	f := newFixture(t)
	conn := addOpenAI(t, f)

	byID := listedByID(t, f, conn.ID)
	require.Contains(t, byID, "alpha")
	require.Empty(t, byID["alpha"].Kind, "a chat model")
	transcribe, ok := byID["gpt-transcribe"]
	require.True(t, ok, "listed though the provider's listing lacks it")
	require.Equal(t, models.ModelKindTranscription, transcribe.Kind)
	require.Equal(t, "GPT Transcribe", transcribe.DisplayName)
	require.False(t, transcribe.Enabled)
}

// Enabling a known speech model needs no listing, takes the table's kind, and
// never makes it the default model.
func TestSpeech_EnablingAKnownModel(t *testing.T) {
	f := newFixture(t)
	conn := addOpenAI(t, f)
	_, err := f.db.Exec(`INSERT INTO user_preferences (id, user_preferences) VALUES (?, ?)`, uuid.New(), f.alice)
	require.NoError(t, err)

	yes := true
	rec := f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "gpt-transcribe", Enabled: true, Kind: models.ModelKindChat, ToolSupport: &yes})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	row, err := f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)
	require.Equal(t, "transcription", string(row.Kind), "the table's kind wins over the request's")
	require.False(t, row.ToolSupport, "a speech model takes no tools")

	var def sql.NullString
	require.NoError(t, f.db.QueryRow(`SELECT default_model FROM user_preferences WHERE user_preferences = ?`, f.alice).Scan(&def))
	require.False(t, def.Valid, "a transcription model is never the default chat model")

	require.True(t, listedByID(t, f, conn.ID)["gpt-transcribe"].Enabled)
}

// On an open-ended connection a speech model is added by id with typed voices,
// without being in the listing; a chat model still must be listed.
func TestSpeech_AddedByIDOnAnOpenEndedConnection(t *testing.T) {
	f := newFixture(t)
	conn := addLocal(t, f)

	rec := f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "phonon", Enabled: true, Kind: models.ModelKindSpeech})
	require.Equal(t, http.StatusBadRequest, rec.Code, "a voice model the table doesn't know needs voices")

	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{
		ID: "phonon", Enabled: true, Kind: models.ModelKindSpeech,
		Voices: []models.SpeechVoice{{ID: " af_bella ", Name: ""}, {ID: "am_adam", Name: "Adam"}, {ID: "af_bella", Name: "dupe"}},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	row, err := f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)
	require.Equal(t, "speech", string(row.Kind))
	require.Equal(t, []models.SpeechVoice{{ID: "af_bella", Name: "af_bella"}, {ID: "am_adam", Name: "Adam"}}, row.SpeechVoices)

	got := listedByID(t, f, conn.ID)["phonon"]
	require.True(t, got.Enabled, "an enabled model shows though the server doesn't list it")
	require.Equal(t, models.ModelKindSpeech, got.Kind)
	require.Len(t, got.Voices, 2)

	// Narrowing the voices of an enabled model.
	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "phonon", Enabled: true, Voices: []models.SpeechVoice{{ID: "am_adam", Name: "Adam"}}})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	row, err = f.store.client.Model.Query().Only(context.Background())
	require.NoError(t, err)
	require.Equal(t, []models.SpeechVoice{{ID: "am_adam", Name: "Adam"}}, row.SpeechVoices)

	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "omega", Enabled: true})
	require.Equal(t, http.StatusBadRequest, rec.Code, "a chat model must still be listed")

	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, Kind: "image"})
	require.Equal(t, http.StatusBadRequest, rec.Code, "an unknown kind, on a listed model")
	require.Contains(t, rec.Body.String(), "kind")
}

// Name limits are in characters, so a name in a script of several bytes a
// character gets as many as any other.
func TestNames_AreCountedInCharacters(t *testing.T) {
	f := newFixture(t)
	url, _ := localServer(t)
	create := func(name string) *httptest.ResponseRecorder {
		return f.call(t, f.alice, http.MethodPost, "/provider-connections",
			map[string]string{"preset": PresetCustom, "name": name, "flavor": "openai", "base_url": url, "current_password": "right"})
	}
	require.Equal(t, http.StatusBadRequest, create(strings.Repeat("名", maxNameLen+1)).Code)
	rec := create(strings.Repeat("名", maxNameLen))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	conn := addLocal(t, f)
	rec = f.call(t, f.alice, http.MethodPatch, "/provider-connections/"+conn.ID.String(), map[string]string{"name": strings.Repeat("箱", maxNameLen)})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = f.enableModels(t, f.alice, conn.ID, ModelChoice{ID: "alpha", Enabled: true, DisplayName: strings.Repeat("声", maxModelNameLen)})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

// Turning a model off, or removing its connection, locks the account's
// preferences whatever its default is: a lock taken only when the default is
// already that model would miss one being set at the same time. Turning one on
// takes the same lock first, so that it and a removal can't deadlock. SQLite
// has no row locks, so this reads the SQL.
func TestModelChanges_LockThePreferencesFirst(t *testing.T) {
	for name, change := range map[string]func(*Store) error{
		"turn a model off": func(s *Store) error {
			return s.SetModels(context.Background(), uuid.New(), &ent.ProviderConnection{ID: uuid.New()}, []ModelChoice{{ID: "alpha"}})
		},
		"turn a model on": func(s *Store) error {
			return s.SetModels(context.Background(), uuid.New(), &ent.ProviderConnection{ID: uuid.New()}, []ModelChoice{{ID: "alpha", Enabled: true}})
		},
		"remove the connection": func(s *Store) error {
			return s.Delete(context.Background(), uuid.New(), uuid.New())
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			store := NewStore(ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db))), prefixSealer{})

			stop := errors.New("stop here")
			mock.ExpectBegin()
			mock.ExpectQuery(`FROM "user_preferences" WHERE [^"]*\(SELECT[^)]*\)[^m]*FOR UPDATE`).
				WillReturnRows(sqlmock.NewRows([]string{"id", "default_model"}).AddRow(uuid.New(), uuid.New()))
			mock.ExpectQuery(`FROM "models"`).WillReturnError(stop)
			mock.ExpectRollback()

			require.ErrorIs(t, change(store), stop)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

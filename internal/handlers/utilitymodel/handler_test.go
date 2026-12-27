package utilitymodel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/backgroundpolicy"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeStore keeps settings in memory and refuses any model not in usable, the way the
// datastore refuses a model the account can't use. It's deliberately simpler than the
// datastore: it doesn't check scope against owner or which models a scope may choose, which
// the datastore's own tests cover.
type fakeStore struct {
	mu       sync.Mutex
	settings []fakeSetting
	usable   map[uuid.UUID]bool
	// catalog holds the models GetModel finds; the rest are not found.
	catalog map[uuid.UUID]*models.Model
	// setErr, when set, is what SetUtilityModel fails with.
	setErr error
	// getErr, when set, is what GetModel fails with.
	getErr error
	// personalities holds the personalities there are, with their background models.
	personalities map[uuid.UUID]*uuid.UUID
}

func (f *fakeStore) ListModelsForUser(context.Context, uuid.UUID) ([]*models.Model, error) {
	var out []*models.Model
	for _, m := range f.catalog {
		out = append(out, m)
	}
	return out, nil
}

func (f *fakeStore) ClearUtilityModel(_ context.Context, scope models.UtilityScope, userID uuid.UUID, role models.UtilityRole) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings = slices.DeleteFunc(f.settings, func(s fakeSetting) bool { return s.Scope == scope && s.Role == role && s.owner == userID })
	return nil
}

func (f *fakeStore) SetPersonalityBackgroundModel(_ context.Context, _, id uuid.UUID, modelID *uuid.UUID) (*models.Personality, error) {
	if _, ok := f.personalities[id]; !ok {
		return nil, datastore.ErrPersonalityNotFound
	}
	if modelID != nil && !f.usable[*modelID] {
		return nil, datastore.ErrModelNotFound
	}
	f.personalities[id] = modelID
	return &models.Personality{ID: id, BackgroundModelID: modelID}, nil
}

func (f *fakeStore) GetModel(_ context.Context, id uuid.UUID) (*models.Model, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	if m, ok := f.catalog[id]; ok {
		return m, nil
	}
	return nil, datastore.ErrModelNotFound
}

// fakeKeys is a key resolver holding keys for the providers in keys.
type fakeKeys struct {
	accountsSupply bool
	keys           map[models.ModelProvider]bool
}

func (k fakeKeys) Key(_ context.Context, p models.ModelProvider) string {
	if k.keys[p] {
		return "key"
	}
	return ""
}

func (k fakeKeys) Configured(p models.ModelProvider) bool { return k.keys[p] }

func (k fakeKeys) AccountsSupplyKeys() bool { return k.accountsSupply }

type fakeSetting struct {
	models.UtilityModelSetting
	owner uuid.UUID
}

func (f *fakeStore) ListUtilityModelSettings(_ context.Context, userID uuid.UUID) ([]models.UtilityModelSetting, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []models.UtilityModelSetting
	for _, s := range f.settings {
		if s.Scope == models.UtilityScopeDeployment || s.owner == userID {
			out = append(out, s.UtilityModelSetting)
		}
	}
	return out, nil
}

func (f *fakeStore) SetUtilityModel(_ context.Context, userID uuid.UUID, setting models.UtilityModelSetting) error {
	if f.setErr != nil {
		return f.setErr
	}
	scope, role := setting.Scope, setting.Role
	if setting.ModelID != nil && !f.usable[*setting.ModelID] {
		return datastore.ErrModelNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	kept := f.settings[:0]
	for _, s := range f.settings {
		if !(s.Scope == scope && s.Role == role && s.owner == userID) {
			kept = append(kept, s)
		}
	}
	f.settings = append(kept, fakeSetting{setting, userID})
	return nil
}

type fixture struct {
	router  *mux.Router
	store   *fakeStore
	account uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{store: &fakeStore{usable: map[uuid.UUID]bool{}}, account: uuid.New()}
	f.router = mux.NewRouter()
	NewHandler(f.store, fakeKeys{accountsSupply: true, keys: map[models.ModelProvider]bool{models.ModelProviderOpenAI: true}}, zap.NewNop()).RegisterRoutes(f.router)
	return f
}

func (f *fixture) do(t *testing.T, method, path, body string, signedIn bool) (*httptest.ResponseRecorder, models.UtilityModels) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if signedIn {
		req = req.WithContext(apicontext.WithUserID(req.Context(), f.account))
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	var got models.UtilityModels
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	}
	return rec, got
}

func roleModel(got models.UtilityModels, role models.UtilityRole) models.UtilityRoleModel {
	for _, r := range got.Roles {
		if r.Role == role {
			return r
		}
	}
	return models.UtilityRoleModel{}
}

func TestList_EveryRoleInOrderWithBothScopes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	deployment, other := uuid.New(), uuid.New()
	f.store.usable[deployment], f.store.usable[other] = true, true
	require.NoError(t, f.store.SetUtilityModel(context.Background(), uuid.Nil, models.UtilityModelSetting{Scope: models.UtilityScopeDeployment, Role: models.UtilityRoleSimple, ModelID: &deployment}))
	require.NoError(t, f.store.SetUtilityModel(context.Background(), uuid.New(), models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleSimple, ModelID: &other}))
	require.NoError(t, f.store.SetUtilityModel(context.Background(), uuid.Nil, models.UtilityModelSetting{Scope: models.UtilityScopeDeployment, Role: models.UtilityRolePersonality}))

	rec, got := f.do(t, http.MethodGet, "/utility-models", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Len(t, got.Roles, len(models.UtilityRoles))
	for i, r := range got.Roles {
		require.Equal(t, models.UtilityRoles[i], r.Role)
	}
	simple := roleModel(got, models.UtilityRoleSimple)
	require.Equal(t, &models.UtilityChoice{ModelID: &deployment}, simple.Deployment)
	require.Nil(t, simple.Account, "another account's choice is not this one's")
	require.Equal(t, &models.UtilityChoice{Off: true}, roleModel(got, models.UtilityRolePersonality).Deployment)
	require.Nil(t, roleModel(got, models.UtilityRoleMemory).Deployment, "a role nobody chose is not set")
	require.Contains(t, rec.Body.String(), `"account":null`, "an unset choice is null, not missing")
	require.True(t, got.AccountsChoose)
}

func TestSet_ModelThenOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	model := uuid.New()
	f.store.usable[model] = true

	rec, got := f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+model.String()+`"}`, true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, &models.UtilityChoice{ModelID: &model}, roleModel(got, models.UtilityRoleMemory).Account)

	rec, got = f.do(t, http.MethodPut, "/utility-models/memory", `{"off":true}`, true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, &models.UtilityChoice{Off: true}, roleModel(got, models.UtilityRoleMemory).Account)

	rec, _ = f.do(t, http.MethodDelete, "/utility-models/memory", "", true)
	require.Equal(t, http.StatusConflict, rec.Code, "a role can't be cleared with no deployment choice behind it")
}

func TestSet_Refusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	model := uuid.New()
	f.store.usable[model] = true
	body := `{"model_id":"` + model.String() + `"}`

	rec, _ := f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+uuid.NewString()+`"}`, true)
	require.Equal(t, http.StatusBadRequest, rec.Code, "a model the account can't use")
	for name, b := range map[string]string{
		"neither":                 `{}`,
		"both":                    `{"model_id":"` + model.String() + `","off":true}`,
		"the nil model":           `{"model_id":"` + uuid.Nil.String() + `"}`,
		"off false with no model": `{"off":false}`,
	} {
		rec, _ = f.do(t, http.MethodPut, "/utility-models/memory", b, true)
		require.Equal(t, http.StatusBadRequest, rec.Code, name)
		require.Contains(t, rec.Body.String(), "Send either model_id or off", name)
	}
	rec, _ = f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":`, true)
	require.Equal(t, http.StatusBadRequest, rec.Code, "unreadable body")
	require.Contains(t, rec.Body.String(), "Invalid request body")
	rec, _ = f.do(t, http.MethodPut, "/utility-models/images", body, true)
	require.Equal(t, http.StatusNotFound, rec.Code, "not a role")
	rec, _ = f.do(t, http.MethodPut, "/utility-models/memory", body, false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	rec, _ = f.do(t, http.MethodGet, "/utility-models", "", false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Empty(t, f.store.settings, "a refused write changes nothing")
}

// Where the deployment supplies the keys it pays for background work, so it chooses: an
// account's writes are refused, and a choice stored before isn't reported as in force.
func TestDeploymentChooses(t *testing.T) {
	t.Parallel()
	store := &fakeStore{usable: map[uuid.UUID]bool{}}
	account, model := uuid.New(), uuid.New()
	store.usable[model] = true
	require.NoError(t, store.SetUtilityModel(context.Background(), account, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleMemory, ModelID: &model}))
	router := mux.NewRouter()
	NewHandler(store, fakeKeys{}, zap.NewNop()).RegisterRoutes(router)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(apicontext.WithUserID(req.Context(), account))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodGet, "/utility-models", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var got models.UtilityModels
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.False(t, got.AccountsChoose)
	require.Nil(t, roleModel(got, models.UtilityRoleMemory).Account)

	require.Equal(t, http.StatusForbidden, do(http.MethodPut, "/utility-models/memory", `{"model_id":"`+model.String()+`"}`).Code)
	require.Equal(t, http.StatusForbidden, do(http.MethodPut, "/utility-models/memory", `{"off":true}`).Code)
}

// A catalog model whose provider the account holds no key for would fail at every call, so
// choosing it is refused as provider_not_configured, naming the provider; a connection model
// carries its own key.
func TestSet_CatalogModelWithoutKeyIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	claude, local, conn := uuid.New(), uuid.New(), uuid.New()
	f.store.usable[claude], f.store.usable[local] = true, true
	f.store.catalog = map[uuid.UUID]*models.Model{
		claude: {ID: claude, Name: "claude-haiku-4-5", Provider: string(models.ModelProviderAnthropic)},
		local:  {ID: local, Name: "qwen3:0.6b", Provider: "ollama", ConnectionID: &conn},
	}

	rec, _ := f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+claude.String()+`"}`, true)
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Contains(t, rec.Body.String(), models.ErrCodeProviderNotConfigured)
	require.Contains(t, rec.Body.String(), `"provider":"anthropic"`)
	require.Empty(t, f.store.settings, "nothing is saved")

	rec, _ = f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+local.String()+`"}`, true)
	require.Equal(t, http.StatusOK, rec.Code, "a connection model needs no catalog key")
}

// An account deleted while the request ran is unauthorized, not a server error.
func TestSet_DeletedAccountIsUnauthorized(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.store.setErr = datastore.ErrUserNotFound
	rec, _ := f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+uuid.New().String()+`"}`, true)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// A model that can't be read is a server error, answered at once rather than passed on to the
// save.
func TestSet_UnreadableModelIsAServerError(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	model := uuid.New()
	f.store.usable[model] = true
	f.store.getErr = errors.New("database is down")
	rec, _ := f.do(t, http.MethodPut, "/utility-models/memory", `{"model_id":"`+model.String()+`"}`, true)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Empty(t, f.store.settings, "nothing is saved")
}

// A model choice keeps the effort and tier it asks for, reported back; a tier goes only on a
// model whose API offers one, and Off takes neither.
func TestSet_EffortAndTier(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	luna, claude := uuid.New(), uuid.New()
	f.store.usable[luna], f.store.usable[claude] = true, true
	f.store.catalog = map[uuid.UUID]*models.Model{
		luna:   {ID: luna, Name: "gpt-5.6-luna", Provider: string(models.ModelProviderOpenAI)},
		claude: {ID: claude, Name: "claude-haiku-4-5", Provider: string(models.ModelProviderAnthropic)},
	}

	rec, got := f.do(t, http.MethodPut, "/utility-models/memory_merge",
		`{"model_id":"`+luna.String()+`","reasoning_effort":"low","service_tier":"flex"}`, true)
	require.Equal(t, http.StatusOK, rec.Code)
	low, flex := models.ReasoningEffortLow, models.UtilityServiceTierFlex
	require.Equal(t, &models.UtilityChoice{ModelID: &luna, ReasoningEffort: &low, ServiceTier: &flex},
		roleModel(got, models.UtilityRoleMemoryMerge).Account)

	for name, c := range map[string]struct{ body, msg string }{
		"unknown effort":    {`{"model_id":"` + luna.String() + `","reasoning_effort":"extreme"}`, "Unknown reasoning effort"},
		"unknown tier":      {`{"model_id":"` + luna.String() + `","service_tier":"scale"}`, "Unknown service tier"},
		"off with effort":   {`{"off":true,"reasoning_effort":"low"}`, "takes no reasoning effort or service tier"},
		"tier on Anthropic": {`{"model_id":"` + claude.String() + `","service_tier":"flex"}`, "offers no service tier"},
	} {
		rec, _ := f.do(t, http.MethodPut, "/utility-models/simple", c.body, true)
		require.Equal(t, http.StatusBadRequest, rec.Code, name)
		require.Contains(t, rec.Body.String(), c.msg, name)
	}
	require.Len(t, f.store.settings, 1, "a refused write changes nothing")
}

// Dictation (ADR 0x052) is listed apart from background work, so nothing asks for it as it
// does for the roles background work needs, and runs only on a transcription model.
func TestSpeechRoles_ListedApartAndKindChecked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	chat, ears := uuid.New(), uuid.New()
	f.store.usable[chat], f.store.usable[ears] = true, true
	f.store.catalog = map[uuid.UUID]*models.Model{
		chat: {ID: chat, Name: "gpt-5.1", DisplayName: "GPT-5.1", Provider: string(models.ModelProviderOpenAI)},
		ears: {ID: ears, Name: "gpt-transcribe", DisplayName: "GPT Transcribe", Provider: string(models.ModelProviderOpenAI), Kind: models.ModelKindTranscription},
	}

	rec, got := f.do(t, http.MethodGet, "/utility-models", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	for _, r := range got.Roles {
		require.NotEqual(t, models.UtilityRoleTranscription, r.Role, "not among the roles background work needs")
	}
	require.Equal(t, []models.UtilityRoleModel{{Role: models.UtilityRoleTranscription}}, got.SpeechRoles)

	rec, _ = f.do(t, http.MethodPut, "/utility-models/transcription", `{"model_id":"`+chat.String()+`"}`, true)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), models.ErrCodeModelWrongKind)
	rec, _ = f.do(t, http.MethodPut, "/utility-models/simple", `{"model_id":"`+ears.String()+`"}`, true)
	require.Equal(t, http.StatusBadRequest, rec.Code, "a transcription model can't do background work")
	require.Contains(t, rec.Body.String(), models.ErrCodeModelWrongKind)
	rec, _ = f.do(t, http.MethodPut, "/utility-models/transcription", `{"model_id":"`+ears.String()+`","service_tier":"flex"}`, true)
	require.Equal(t, http.StatusBadRequest, rec.Code, "dictation takes no tier")
	require.Empty(t, f.store.settings)

	rec, got = f.do(t, http.MethodPut, "/utility-models/transcription", `{"model_id":"`+ears.String()+`"}`, true)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, &models.UtilityChoice{ModelID: &ears}, got.SpeechRoles[0].Account)
}

// Clearing gives the role back to the deployment's choice, so it needs one: otherwise the role
// would quietly stop running.
func TestClear(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	model := uuid.New()
	f.store.usable[model] = true
	body := `{"model_id":"` + model.String() + `"}`
	rec, _ := f.do(t, http.MethodPut, "/utility-models/memory", body, true)
	require.Equal(t, http.StatusOK, rec.Code)
	rec, _ = f.do(t, http.MethodDelete, "/utility-models/memory", "", true)
	require.Equal(t, http.StatusConflict, rec.Code)

	require.NoError(t, f.store.SetUtilityModel(context.Background(), uuid.Nil, models.UtilityModelSetting{Scope: models.UtilityScopeDeployment, Role: models.UtilityRoleMemory, ModelID: &model}))
	rec, got := f.do(t, http.MethodDelete, "/utility-models/memory", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Nil(t, roleModel(got, models.UtilityRoleMemory).Account)
	require.NotNil(t, roleModel(got, models.UtilityRoleMemory).Deployment)
	rec, _ = f.do(t, http.MethodDelete, "/utility-models/memory", "", false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestPersonalityBackgroundModel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	model, noKey, id := uuid.New(), uuid.New(), uuid.New()
	f.store.usable[model], f.store.usable[noKey] = true, true
	f.store.catalog = map[uuid.UUID]*models.Model{noKey: {ID: noKey, Name: "claude-x", Provider: "anthropic"}}
	f.store.personalities = map[uuid.UUID]*uuid.UUID{id: nil}
	path := "/personality/" + id.String() + "/background-model"
	put := func(path, body string) int {
		rec, _ := f.do(t, http.MethodPut, path, body, true)
		return rec.Code
	}

	require.Equal(t, http.StatusOK, put(path, `{"model_id":"`+model.String()+`"}`))
	require.Equal(t, &model, f.store.personalities[id])
	require.Equal(t, http.StatusBadRequest, put(path, `{}`))
	require.Equal(t, http.StatusBadRequest, put(path, `{"model_id":"`+uuid.NewString()+`"}`), "a model the account can't use")
	require.Equal(t, http.StatusConflict, put(path, `{"model_id":"`+noKey.String()+`"}`), "no key for its provider")
	require.Equal(t, http.StatusBadRequest, put("/personality/nope/background-model", `{"model_id":"`+model.String()+`"}`))
	require.Equal(t, http.StatusNotFound, put("/personality/"+uuid.NewString()+"/background-model", `{"model_id":"`+model.String()+`"}`))
	rec, _ := f.do(t, http.MethodDelete, path, "", false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	rec, _ = f.do(t, http.MethodDelete, path, "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Nil(t, f.store.personalities[id])
}

// Where the deployment supplies the keys but offers accounts some models, an account chooses among
// those, and chooses nothing but the model. Serial: the policy is a global.
func TestOfferedModels(t *testing.T) {
	backgroundpolicy.Allows = func(m *models.Model) bool { return m.BaseCreditsPerSlab <= 5 }
	t.Cleanup(func() { backgroundpolicy.Allows = nil })
	cheap, dear, speech, id := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f := &fixture{account: uuid.New(), router: mux.NewRouter(), store: &fakeStore{
		usable: map[uuid.UUID]bool{cheap: true, dear: true},
		catalog: map[uuid.UUID]*models.Model{
			cheap: {ID: cheap, Name: "gpt-cheap", Provider: "openai", BaseCreditsPerSlab: 5},
			dear:  {ID: dear, Name: "gpt-dear", Provider: "openai", BaseCreditsPerSlab: 6},
			// Priced by the character, so its slab price says nothing.
			speech: {ID: speech, Name: "tts", Provider: "openai", Kind: models.ModelKindSpeech},
		},
		personalities: map[uuid.UUID]*uuid.UUID{id: nil},
	}}
	NewHandler(f.store, fakeKeys{keys: map[models.ModelProvider]bool{models.ModelProviderOpenAI: true}}, zap.NewNop()).RegisterRoutes(f.router)
	put := func(path, body string) int {
		rec, _ := f.do(t, http.MethodPut, path, body, true)
		return rec.Code
	}
	choose := func(id uuid.UUID, extra string) string { return `{"model_id":"` + id.String() + `"` + extra + `}` }

	require.Equal(t, http.StatusOK, put("/utility-models/memory", choose(cheap, "")))
	require.Equal(t, http.StatusBadRequest, put("/utility-models/memory", choose(dear, "")))
	require.Equal(t, http.StatusForbidden, put("/utility-models/memory", `{"off":true}`))
	require.Equal(t, http.StatusForbidden, put("/utility-models/memory", choose(cheap, `,"service_tier":"priority"`)))
	require.Equal(t, http.StatusForbidden, put("/utility-models/memory", choose(cheap, `,"reasoning_effort":"high"`)))
	require.Equal(t, http.StatusForbidden, put("/utility-models/transcription", choose(cheap, "")), "dictation stays the deployment's")
	path := "/personality/" + id.String() + "/background-model"
	require.Equal(t, http.StatusOK, put(path, choose(cheap, "")))
	require.Equal(t, http.StatusBadRequest, put(path, choose(dear, "")))

	_, got := f.do(t, http.MethodGet, "/utility-models", "", true)
	require.False(t, got.AccountsChoose, "accounts don't bring keys here")
	require.Equal(t, []uuid.UUID{cheap}, got.OfferedModelIDs)
	require.Equal(t, &cheap, roleModel(got, models.UtilityRoleMemory).Account.ModelID)

	// The deployment pays, so a role it switched off stays off: the account's model no longer counts
	// and can't be chosen again.
	f.store.settings = append(f.store.settings, fakeSetting{models.UtilityModelSetting{Scope: models.UtilityScopeDeployment, Role: models.UtilityRoleMemory}, uuid.Nil})
	_, got = f.do(t, http.MethodGet, "/utility-models", "", true)
	require.Nil(t, roleModel(got, models.UtilityRoleMemory).Account)
	require.Equal(t, http.StatusConflict, put("/utility-models/memory", choose(cheap, "")))
	require.Equal(t, http.StatusOK, put("/utility-models/simple", choose(cheap, "")), "other roles are unaffected")

	backgroundpolicy.Allows = nil
	_, got = f.do(t, http.MethodGet, "/utility-models", "", true)
	require.Nil(t, got.OfferedModelIDs)
	require.Nil(t, roleModel(got, models.UtilityRoleMemory).Account)
	require.Equal(t, http.StatusForbidden, put(path, choose(cheap, "")))
}

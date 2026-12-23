package personality

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Both PUT /personality/{id} paths keep the turn settings and context depth a body leaves out, and
// replace or clear the ones it names. The app's own saves are served by the history-aware path
// (UpdatePersonalityWithPromptHistory), which once dropped context_depth and cleared omitted turn
// settings, so it is pinned here next to the fallback.
func TestPersonalityPut_KeepsOmittedTurnSettingsAndContextDepth(t *testing.T) {
	t.Parallel()
	high, advanced, extended, standardDepth := models.ReasoningEffortHigh, models.AgentLoopAdvanced, models.ContextDepthExtended, models.ContextDepthStandard
	stored := func(id uuid.UUID) *models.Personality {
		return &models.Personality{
			ID: id, Name: "Vix", SystemPrompt: "old",
			TurnSettingValues: models.TurnSettingValues{ReasoningEffort: &high, AgentLoop: &advanced},
			ContextDepth:      &extended,
		}
	}
	cases := map[string]struct {
		body       string
		wantEffort *models.ReasoningEffort
		wantLoop   *models.AgentLoop
		wantDepth  *models.ContextDepth
	}{
		"a prompt-only save keeps all three": {
			body:       `{"name":"Vix","system_prompt":"new"}`,
			wantEffort: &high, wantLoop: &advanced, wantDepth: &extended,
		},
		"setting the depth alone keeps the turn settings": {
			body:       `{"name":"Vix","system_prompt":"old","context_depth":"standard"}`,
			wantEffort: &high, wantLoop: &advanced, wantDepth: &standardDepth,
		},
		"explicit nulls clear": {
			body: `{"name":"Vix","system_prompt":"old","reasoning_effort":null,"agent_loop":null,"context_depth":null}`,
		},
	}
	paths := map[string]func(base *fakeStore) Store{
		"history-aware (app path)": func(base *fakeStore) Store {
			return &promptHistoryFakeStore{fakeStore: base, updateWithHistoryFn: base.updatePersonalityFn}
		},
		"legacy fallback": func(base *fakeStore) Store { return base },
	}
	for pathName, store := range paths {
		for name, tc := range cases {
			t.Run(pathName+"/"+name, func(t *testing.T) {
				t.Parallel()
				userID, id := uuid.New(), uuid.New()
				var saved *models.Personality
				base := &fakeStore{
					getPersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Personality, error) { return stored(id), nil },
					updatePersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
						saved = &p
						return &p, nil
					},
				}
				w := serveUsageStatsRequest(t, store(base), http.MethodPut, "/personality/"+id.String(), tc.body, userID)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				require.NotNil(t, saved)
				require.Equal(t, tc.wantEffort, saved.ReasoningEffort)
				require.Equal(t, tc.wantLoop, saved.AgentLoop)
				require.Equal(t, tc.wantDepth, saved.ContextDepth)
			})
		}
	}
}

// A PUT without system_prompt or scratchpad (a switch on the personality page) tells the datastore to
// leave that text alone; a key that is there replaces it, and an empty scratchpad still clears it.
func TestPersonalityPut_KeepsOmittedText(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body                            string
		wantStatus                      int
		wantKeepPrompt, wantKeepScratch bool
	}{
		"neither sent":                     {`{"name":"Vix","expressions_enabled":false}`, http.StatusOK, true, true},
		"both sent":                        {`{"name":"Vix","system_prompt":"p","scratchpad":"s"}`, http.StatusOK, false, false},
		"prompt only":                      {`{"name":"Vix","system_prompt":"p"}`, http.StatusOK, false, true},
		"empty scratchpad clears":          {`{"name":"Vix","scratchpad":""}`, http.StatusOK, true, false},
		"null scratchpad clears":           {`{"name":"Vix","scratchpad":null}`, http.StatusOK, true, false},
		"an empty prompt is still refused": {`{"name":"Vix","system_prompt":""}`, http.StatusBadRequest, false, false},
		"a null prompt is still refused":   {`{"name":"Vix","system_prompt":null}`, http.StatusBadRequest, false, false},
	}
	paths := map[string]func(base *fakeStore) Store{
		"history-aware (app path)": func(base *fakeStore) Store {
			return &promptHistoryFakeStore{fakeStore: base, updateWithHistoryFn: base.updatePersonalityFn}
		},
		"legacy fallback": func(base *fakeStore) Store { return base },
	}
	for pathName, store := range paths {
		for name, tc := range cases {
			t.Run(pathName+"/"+name, func(t *testing.T) {
				t.Parallel()
				id := uuid.New()
				var saved *models.Personality
				base := &fakeStore{
					getPersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Personality, error) {
						return &models.Personality{ID: id, Name: "Vix", SystemPrompt: "stored", Scratchpad: "stored"}, nil
					},
					updatePersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
						saved = &p
						return &p, nil
					},
				}
				w := serveUsageStatsRequest(t, store(base), http.MethodPut, "/personality/"+id.String(), tc.body, uuid.New())
				require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
				if tc.wantStatus != http.StatusOK {
					require.Nil(t, saved)
					return
				}
				require.NotNil(t, saved)
				require.Equal(t, tc.wantKeepPrompt, saved.KeepSystemPrompt)
				require.Equal(t, tc.wantKeepScratch, saved.KeepScratchpad)
			})
		}
	}
}

// A create still needs a prompt, and an omitted expressions_enabled means on.
func TestCreatePersonality_OmittedFields(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body            string
		wantStatus      int
		wantExpressions bool
	}{
		"omitted is on":         {`{"name":"Vix","system_prompt":"p"}`, http.StatusCreated, true},
		"explicit false is off": {`{"name":"Vix","system_prompt":"p","expressions_enabled":false}`, http.StatusCreated, false},
		"explicit true is on":   {`{"name":"Vix","system_prompt":"p","expressions_enabled":true}`, http.StatusCreated, true},
		"no prompt is refused":  {`{"name":"Vix"}`, http.StatusBadRequest, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cs := newCardStore()
			w := serveCard(t, cs, http.MethodPost, "/personality", tc.body)
			require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
			if tc.wantStatus != http.StatusCreated {
				require.Empty(t, cs.created)
				return
			}
			require.Len(t, cs.created, 1)
			require.Equal(t, tc.wantExpressions, cs.created[0].ExpressionsEnabled)
		})
	}
}

// A save that leaves settings out needs the stored ones; if they can't be read, nothing is saved,
// rather than the omitted settings being cleared. A missing personality is still the update's 404.
func TestPersonalityPut_ReadFailureSavesNothing(t *testing.T) {
	t.Parallel()
	paths := map[string]func(base *fakeStore) Store{
		"history-aware (app path)": func(base *fakeStore) Store {
			return &promptHistoryFakeStore{fakeStore: base, updateWithHistoryFn: base.updatePersonalityFn}
		},
		"legacy fallback": func(base *fakeStore) Store { return base },
	}
	for pathName, store := range paths {
		t.Run(pathName, func(t *testing.T) {
			t.Parallel()
			userID, id := uuid.New(), uuid.New()
			saved := false
			base := &fakeStore{
				getPersonalityFn: func(context.Context, uuid.UUID, uuid.UUID) (*models.Personality, error) {
					return nil, errors.New("connection reset")
				},
				updatePersonalityFn: func(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
					saved = true
					return &p, nil
				},
			}
			w := serveUsageStatsRequest(t, store(base), http.MethodPut, "/personality/"+id.String(), `{"name":"Vix","system_prompt":"new"}`, userID)
			require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
			require.False(t, saved)

			base.getPersonalityFn = func(context.Context, uuid.UUID, uuid.UUID) (*models.Personality, error) {
				return nil, datastore.ErrPersonalityNotFound
			}
			base.updatePersonalityFn = func(context.Context, uuid.UUID, models.Personality) (*models.Personality, error) {
				return nil, datastore.ErrPersonalityNotFound
			}
			w = serveUsageStatsRequest(t, store(base), http.MethodPut, "/personality/"+id.String(), `{"name":"Vix","system_prompt":"new"}`, userID)
			require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
		})
	}
}

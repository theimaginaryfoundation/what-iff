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

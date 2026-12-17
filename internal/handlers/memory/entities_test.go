package memory

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The resolve handler validates before any datastore access, so h.ds stays nil here; the lookup
// itself is covered by datastore.TestAgentEntity_ResolveMatchesLiveKeysInEveryScope.

func TestEntityResolveKeys(t *testing.T) {
	t.Parallel()
	got := entityResolveKeys([]string{
		"Project Orchard",
		"  project   ORCHARD ",
		"Dana Lee|Dana",
		"",
		"|shown only",
		strings.Repeat("x", 201),
		"Rex",
	})
	require.Equal(t, []string{"project orchard", "dana lee", "rex"}, got)
}

func TestResolveAgentEntitiesUnauthorized(t *testing.T) {
	t.Parallel()
	h := &Handler{logger: zap.NewNop()}
	router := mux.NewRouter()
	h.RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/memory/entities/resolve", strings.NewReader(`{"names":["Rex"]}`))
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	require.Equal(t, http.StatusUnauthorized, rr.Code)
}

func TestResolveAgentEntities_BadRequests(t *testing.T) {
	t.Parallel()
	tooMany := make([]string, 201)
	for i := range tooMany {
		tooMany[i] = "name"
	}
	tooManyBody, err := json.Marshal(map[string]any{"names": tooMany})
	require.NoError(t, err)

	for name, body := range map[string][]byte{
		"invalid JSON":   []byte("not json"),
		"too many names": tooManyBody,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := &Handler{logger: zap.NewNop()}
			req := requestWithUserBody(t, http.MethodPost, "/memory/entities/resolve", body)
			rr := httptest.NewRecorder()
			h.ResolveAgentEntities(rr, req)
			require.Equal(t, http.StatusBadRequest, rr.Code, rr.Body.String())
		})
	}
}

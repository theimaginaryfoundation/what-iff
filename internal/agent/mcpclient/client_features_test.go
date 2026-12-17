package mcpclient

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestClientCapabilities_ClaimOnlyWhatTheTurnCanDo(t *testing.T) {
	assert.Empty(t, clientCapabilities(ClientFeatures{}), "an unattended turn claims nothing")

	caps := clientCapabilities(AttendedFeatures)
	assert.Contains(t, caps, "elicitation")
	assert.Contains(t, caps["extensions"], MCPAppsExtension)

	viewsOnly := clientCapabilities(ClientFeatures{Views: true})
	assert.NotContains(t, viewsOnly, "elicitation", "a view's own calls have nobody to answer a form")
	assert.Contains(t, viewsOnly["extensions"], MCPAppsExtension)
}

func TestSessionState_ClientFeatures(t *testing.T) {
	var none SessionState
	assert.Equal(t, ClientFeatures{}, none.ClientFeatures(), "a nil state is unattended")
	none.SetClientFeatures(AttendedFeatures) // no panic

	s := make(SessionState)
	assert.Equal(t, ClientFeatures{}, s.ClientFeatures(), "never set is unattended")
	s.SetClientFeatures(AttendedFeatures)
	assert.Equal(t, AttendedFeatures, s.ClientFeatures())

	server := &models.MCPServer{ID: uuid.New()}
	setSessionID(s, server, "sess-1")
	setProtocolVersion(s, server, ProtocolVersion)

	s.SetClientFeatures(AttendedFeatures)
	assert.Equal(t, "sess-1", getSessionID(s, server), "setting the same features keeps sessions")

	s.SetClientFeatures(ClientFeatures{})
	assert.Equal(t, ClientFeatures{}, s.ClientFeatures())
	assert.Empty(t, getSessionID(s, server), "a session opened with other claims is forgotten")
	assert.Empty(t, getProtocolVersion(s, server))
}

func TestInitialize_UnattendedTurnClaimsNothing(t *testing.T) {
	s, srv := newElicitingServer(t)
	h := &fakeElicitor{result: ElicitationResult{Action: "accept", Content: map[string]any{"name": "Gori"}}}

	_, _ = callGreetWith(t, srv.URL, WithElicitationHandler(context.Background(), h), ClientFeatures{})

	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotNil(t, s.initBody)
	assert.Empty(t, s.initBody["capabilities"], "neither elicitation nor MCP Apps is claimed")
}

func TestDiscoveryCache_SeparatedByFeatures(t *testing.T) {
	server := &models.MCPServer{ID: uuid.New()}
	attended := make(SessionState)
	attended.SetClientFeatures(AttendedFeatures)
	unattended := make(SessionState)

	assert.NotEqual(t, discoveryCacheKey(server, attended), discoveryCacheKey(server, unattended))

	c := New(nil, nil)
	c.cache[discoveryCacheKey(server, attended)] = cacheEntry{}
	c.cache[discoveryCacheKey(server, unattended)] = cacheEntry{}
	other := &models.MCPServer{ID: uuid.New()}
	c.cache[discoveryCacheKey(other, unattended)] = cacheEntry{}
	c.Invalidate(server.ID)
	assert.Len(t, c.cache, 1, "invalidating a connector drops every variant of it, and only it")
}

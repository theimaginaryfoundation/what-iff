package datastore

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

func TestMCPServer_ConnectorSettings_Defaults(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	got, err := ds.CreateMCPServer(ctx, userID, baseMCPServerModel())
	require.NoError(t, err)
	require.Equal(t, models.MCPUnattendedWritesAllow, got.UnattendedWrites)
	require.False(t, got.ViewsDisabled)
	require.Empty(t, got.CustomHeaders)
	require.Empty(t, got.CustomHeaderNames)
}

func TestMCPServer_ConnectorSettings_RoundTripAndClear(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	headers := []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "key-123"}, {Name: "X-Tenant", Value: "acme"}}
	server := baseMCPServerModel()
	server.UnattendedWrites = models.MCPUnattendedWritesReadOnly
	server.ViewsDisabled = true
	server.CustomHeaders = headers
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, models.MCPUnattendedWritesReadOnly, got.UnattendedWrites)
	require.True(t, got.ViewsDisabled)
	require.Equal(t, headers, got.CustomHeaders)
	require.Equal(t, []string{"X-Api-Key", "X-Tenant"}, got.CustomHeaderNames)
	require.Empty(t, got.ErrorMessage)

	// At rest the names are readable and the values are not.
	row, err := ds.dbClient.MCPServer.Get(ctx, created.ID)
	require.NoError(t, err)
	require.Len(t, row.CustomHeaders, 2)
	require.Equal(t, "X-Api-Key", row.CustomHeaders[0].Name)
	require.NotEqual(t, "key-123", row.CustomHeaders[0].Value)
	require.NotContains(t, row.CustomHeaders[0].Value, "key-123")

	// An update that carries the saved model keeps everything.
	renamed := *got
	renamed.Name = "Renamed"
	got, err = ds.UpdateMCPServer(ctx, userID, renamed, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Equal(t, headers, got.CustomHeaders)
	require.True(t, got.ViewsDisabled)

	// An update without headers clears them.
	cleared := *got
	cleared.CustomHeaders = nil
	got, err = ds.UpdateMCPServer(ctx, userID, cleared, models.MCPServerAuthTokenUpdate{}, models.MCPOAuthSecretUpdate{}, nil)
	require.NoError(t, err)
	require.Empty(t, got.CustomHeaders)
	require.Empty(t, got.CustomHeaderNames)
}

func TestMCPServer_ConnectorSettings_RejectsUnknownUnattendedWrites(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	server := baseMCPServerModel()
	server.UnattendedWrites = "sometimes"
	_, err := ds.CreateMCPServer(ctx, userID, server)
	require.ErrorIs(t, err, models.ErrMCPConnectorSettings)
}

func TestMCPServer_CustomHeaderThatCannotBeDecryptedIsDropped(t *testing.T) {
	ds, cleanup := newMCPServerTestDatastore(t)
	defer cleanup()
	ctx := context.Background()
	userID := createMCPServerTestUser(t, ds)

	server := baseMCPServerModel()
	server.CustomHeaders = []modeltypes.MCPCustomHeader{{Name: "X-Api-Key", Value: "key-123"}, {Name: "X-Tenant", Value: "acme"}}
	created, err := ds.CreateMCPServer(ctx, userID, server)
	require.NoError(t, err)

	row, err := ds.dbClient.MCPServer.Get(ctx, created.ID)
	require.NoError(t, err)
	stored := row.CustomHeaders
	stored[0].Value = "not-ciphertext"
	_, err = ds.dbClient.MCPServer.UpdateOneID(created.ID).SetCustomHeaders(stored).Save(ctx)
	require.NoError(t, err)

	got, err := ds.GetMCPServer(ctx, userID, created.ID)
	require.NoError(t, err)
	require.Equal(t, []modeltypes.MCPCustomHeader{{Name: "X-Tenant", Value: "acme"}}, got.CustomHeaders)
	require.NotEmpty(t, got.ErrorMessage)
}

package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/websearch"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// accountKeys stands in for a resolver that takes keys from accounts.
type accountKeys struct {
	providerkeys.DeploymentResolver
}

func (accountKeys) AccountsSupplyKeys() bool { return true }

// Where the deployment supplies the keys, a built-in provider's model on an
// account's own connection would run on the deployment's key, so it is not
// used; a model on a connection to another provider still is.
func TestConnectionFor_BuiltinConnectionModelsNeedAccountKeys(t *testing.T) {
	connID := uuid.New()
	builtin := &models.Model{Name: "gpt-5.1", Provider: string(models.ModelProviderOpenAI), ConnectionID: &connID}
	open := &models.Model{Name: "z-ai/glm-5.2", Provider: "custom", ConnectionID: &connID}
	catalog := &models.Model{Name: "gpt-5.1", Provider: string(models.ModelProviderOpenAI)}
	endpoint := ConnectionEndpoint{Preset: "custom", Flavor: ConnectionFlavorOpenAI, BaseURL: "https://example.com/v1", Key: "k"}
	resolver := ConnectionResolverFunc(func(context.Context, uuid.UUID, uuid.UUID) (ConnectionEndpoint, error) {
		return endpoint, nil
	})
	user := uuid.New()

	deployment := &Agent{keyResolver: providerkeys.NewDeploymentResolver(nil), connections: resolver}
	_, err := deployment.connectionFor(context.Background(), user, builtin)
	require.ErrorIs(t, err, ErrConnectionUnavailable)
	ep, err := deployment.connectionFor(context.Background(), user, open)
	require.NoError(t, err)
	require.Equal(t, endpoint, *ep)
	ep, err = deployment.connectionFor(context.Background(), user, catalog)
	require.NoError(t, err)
	require.Nil(t, ep, "the deployment's own models are unaffected")

	accounts := &Agent{keyResolver: accountKeys{}, connections: resolver}
	ep, err = accounts.connectionFor(context.Background(), user, builtin)
	require.NoError(t, err)
	require.Nil(t, ep, "with account keys it goes through the provider's own path")
}

// The meter is told whose key a call ran on: a connection's is always the account's, and a
// built-in provider's only where accounts supply the keys.
func TestOwnKey(t *testing.T) {
	conn := &ConnectionEndpoint{Preset: "custom"}
	deployment := &Agent{keyResolver: providerkeys.NewDeploymentResolver(nil)}
	accounts := &Agent{keyResolver: accountKeys{}}

	require.True(t, deployment.ownKey(conn))
	require.False(t, deployment.ownKey(nil))
	require.True(t, accounts.ownKey(conn))
	require.True(t, accounts.ownKey(nil))
	require.False(t, (&Agent{}).ownKey(nil), "no resolver: priced as the deployment's")
}

// An Advanced step's record and the quota check before its next call say it too.
func TestOwnKey_AdvancedStepRecord(t *testing.T) {
	for _, conn := range []*ConnectionEndpoint{nil, {Preset: "custom"}} {
		meter := &recordingMeter{allow: true}
		a := &Agent{keyResolver: providerkeys.NewDeploymentResolver(nil), meter: meter}
		chatCtx := &chatContext{model: "z-ai/glm-5.2", connection: conn, chat: &models.Chat{ID: uuid.New(), UserID: uuid.New()}}
		chatCtx.setCalls([]metering.CallUsage{{InputTokens: 10}})

		a.recordAdvancedStep(context.Background(), chatCtx, 1)
		require.Len(t, meter.records, 1)
		require.Equal(t, conn != nil, meter.records[0].OwnKey)
	}
}

// A native search runs on the model's key; a first-party one on the deployment's search service.
func TestOwnKey_WebSearch(t *testing.T) {
	chatCtx := &chatContext{model: "m", webSearchCount: 1, connection: &ConnectionEndpoint{Preset: "openrouter"}}
	native, ok := (&Agent{}).webSearchUsage(uuid.New(), uuid.New(), chatCtx, models.ActionTypeChatMessage)
	require.True(t, ok)
	require.True(t, native.OwnKey)
	firstParty, ok := (&Agent{webSearch: &websearch.Service{}}).webSearchUsage(uuid.New(), uuid.New(), chatCtx, models.ActionTypeChatMessage)
	require.True(t, ok)
	require.False(t, firstParty.OwnKey)
}

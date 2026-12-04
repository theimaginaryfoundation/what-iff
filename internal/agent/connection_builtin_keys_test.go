package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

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

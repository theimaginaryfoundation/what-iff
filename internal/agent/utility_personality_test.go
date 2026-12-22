package agent

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/apicontext"
	"github.com/theimaginaryfoundation/what-iff/internal/backgroundpolicy"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
)

// catalogModel adds a catalog model at a price.
func (f *connectionFixture) catalogModel(t *testing.T, name string, credits int64) *ent.Model {
	t.Helper()
	m, err := f.ent.Model.Create().SetName(name).SetDisplayName(name).SetDescription("").SetProvider("openai").
		SetBaseCreditsPerSlab(credits).Save(context.Background())
	require.NoError(t, err)
	return m
}

// A personality's background model comes before the account's choice, for its own work only, and
// says which model does the work, never whether it is done.
func TestUtilityTargetFor_PersonalityModel(t *testing.T) {
	t.Parallel()
	f := newConnectionFixture(t)
	own := f.catalogModel(t, "gpt-own", 1)
	alice := apicontext.WithUserID(context.Background(), f.alice)
	ctx := withPersonalityModel(alice, &own.ID)

	require.Equal(t, "gpt-own", f.target(t, ctx, provider.UtilityRoleMemory).name, "it runs even where nothing else is chosen")
	for _, role := range models.UtilityRoles {
		f.choose(t, models.UtilityScopeAccount, f.alice, role, f.catalog.ID)
	}
	for _, role := range models.PersonalityUtilityRoles {
		require.Equal(t, "gpt-own", f.target(t, ctx, role).name)
		require.Equal(t, "gpt-5.1", f.target(t, alice, role).name, "work for no personality keeps the account's choice")
		require.Equal(t, "gpt-5.1", f.target(t, withPersonalityModel(ctx, nil), role).name, "and so does another personality's")
	}
	require.Equal(t, "gpt-5.1", f.target(t, ctx, provider.UtilityRolePersonality).name, "generating a personality isn't its work")

	f.switchOff(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleMemory)
	_, err := f.a.utilityTargetFor(ctx, provider.UtilityRoleMemory)
	require.ErrorIs(t, err, ErrUtilityRoleOff)

	_, err = f.ent.Model.UpdateOneID(own.ID).SetDeleted(true).Save(context.Background())
	require.NoError(t, err)
	require.Equal(t, "gpt-5.1", f.target(t, ctx, provider.UtilityRoleSimple).name, "a retired model falls back")
	gone := uuid.New()
	require.Equal(t, "gpt-5.1", f.target(t, withPersonalityModel(alice, &gone), provider.UtilityRoleSimple).name, "and so does one with no row left")
}

// Where the deployment pays, an account's and a personality's choices count only for the models a
// linked policy allows, asked at every call, and never with an Off, an effort or a tier.
// Serial: the policy is a global.
func TestUtilityTargetFor_DeploymentPaysForAllowedModels(t *testing.T) {
	f := newConnectionFixture(t)
	f.a.keyResolver = providerkeys.NewDeploymentResolver(map[models.ModelProvider]string{models.ModelProviderOpenAI: "k"})
	ctx := context.Background()
	alice := apicontext.WithUserID(ctx, f.alice)
	cheap, own := f.catalogModel(t, "gpt-cheap", 5), f.catalogModel(t, "gpt-own", 2)
	f.choose(t, models.UtilityScopeDeployment, uuid.Nil, models.UtilityRoleMemory, f.catalog.ID)
	require.NoError(t, f.a.ds.SetUtilityModel(ctx, f.alice, models.UtilityModelSetting{Scope: models.UtilityScopeAccount, Role: models.UtilityRoleMemory,
		ModelID: &cheap.ID, ReasoningEffort: models.ReasoningEffortHigh, ServiceTier: models.UtilityServiceTierPriority}))
	personality := withPersonalityModel(alice, &own.ID)

	require.Equal(t, "gpt-5.1", f.target(t, personality, provider.UtilityRoleMemory).name, "no policy: only the deployment's choice counts")

	backgroundpolicy.Allows = func(m *models.Model) bool { return m.BaseCreditsPerSlab <= 5 }
	t.Cleanup(func() { backgroundpolicy.Allows = nil })
	got := f.target(t, alice, provider.UtilityRoleMemory)
	require.Equal(t, "gpt-cheap", got.name)
	require.Empty(t, got.reasoningEffort)
	require.Empty(t, got.serviceTier)
	require.Equal(t, "gpt-own", f.target(t, personality, provider.UtilityRoleMemory).name)

	// Both are repriced above the cap: each is passed over, and the chat is told.
	_, err := f.ent.Model.UpdateOneID(own.ID).SetBaseCreditsPerSlab(6).Save(ctx)
	require.NoError(t, err)
	require.Equal(t, "gpt-cheap", f.target(t, personality, provider.UtilityRoleMemory).name)
	_, err = f.ent.Model.UpdateOneID(cheap.ID).SetBaseCreditsPerSlab(6).Save(ctx)
	require.NoError(t, err)
	runCtx, run := withBackgroundRun(personality)
	require.Equal(t, "gpt-5.1", f.target(t, runCtx, provider.UtilityRoleMemory).name)
	require.Len(t, run.outcome().Failed, 1)

	f.switchOff(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleMemory)
	require.Equal(t, "gpt-5.1", f.target(t, alice, provider.UtilityRoleMemory).name, "an account can't switch the deployment's work off")

	f.choose(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleMemory, f.aliceModel.ID)
	require.Equal(t, "gpt-5.1", f.target(t, alice, provider.UtilityRoleMemory).name, "nor run it on a connection")
}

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
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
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
// Serial, because the policy is a global: this package's parallel tests wait until it has finished
// and put the policy back, and every other package's tests run in a process of their own.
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

	// Nor turn on work the deployment switched off, with its own model or a personality's.
	_, err = f.ent.Model.UpdateOneID(cheap.ID).SetBaseCreditsPerSlab(5).Save(ctx)
	require.NoError(t, err)
	f.choose(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleMemory, cheap.ID)
	require.Equal(t, "gpt-cheap", f.target(t, alice, provider.UtilityRoleMemory).name)
	f.switchOff(t, models.UtilityScopeDeployment, uuid.Nil, models.UtilityRoleMemory)
	_, err = f.a.utilityTargetFor(alice, provider.UtilityRoleMemory)
	require.ErrorIs(t, err, ErrUtilityRoleOff)
	_, err = f.a.utilityTargetFor(withPersonalityModel(alice, &cheap.ID), provider.UtilityRoleMemory)
	require.ErrorIs(t, err, ErrUtilityRoleOff)
}

// A plugin's background call (CallSimple) picks by the same rules: an account's choice counts only
// for a model the linked policy allows, and its Off never does. Serial, as above.
func TestSimpleTarget_DeploymentPaysForAllowedModels(t *testing.T) {
	f := newConnectionFixture(t)
	f.a.keyResolver = providerkeys.NewDeploymentResolver(map[models.ModelProvider]string{models.ModelProviderOpenAI: "k"})
	ctx := context.Background()
	cheap := f.catalogModel(t, "gpt-cheap", 5)
	f.choose(t, models.UtilityScopeDeployment, uuid.Nil, models.UtilityRoleSimple, f.catalog.ID)
	f.choose(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleSimple, cheap.ID)
	name := func() string {
		t.Helper()
		got, _, err := f.a.simpleTarget(ctx, f.alice)
		require.NoError(t, err)
		return got.name
	}

	require.Equal(t, "gpt-5.1", name(), "no policy: only the deployment's choice counts")

	backgroundpolicy.Allows = func(m *models.Model) bool { return m.BaseCreditsPerSlab <= 5 }
	t.Cleanup(func() { backgroundpolicy.Allows = nil })
	require.Equal(t, "gpt-cheap", name())

	_, err := f.ent.Model.UpdateOneID(cheap.ID).SetBaseCreditsPerSlab(6).Save(ctx)
	require.NoError(t, err)
	require.Equal(t, "gpt-5.1", name(), "repriced above the cap")

	f.switchOff(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleSimple)
	require.Equal(t, "gpt-5.1", name(), "an account can't switch the deployment's work off")
}

// A personality never starts a role again that is off for the account it works for, whichever scope
// switched it off.
func TestUtilityTargetFor_PersonalityModelLeavesAnOffRoleOff(t *testing.T) {
	t.Parallel()
	f := newConnectionFixture(t)
	own := f.catalogModel(t, "gpt-own", 1)
	ctx := withPersonalityModel(apicontext.WithUserID(context.Background(), f.alice), &own.ID)

	f.switchOff(t, models.UtilityScopeDeployment, uuid.Nil, models.UtilityRoleSimple)
	_, err := f.a.utilityTargetFor(ctx, provider.UtilityRoleSimple)
	require.ErrorIs(t, err, ErrUtilityRoleOff, "off by default here, and the account hasn't turned it on")

	f.choose(t, models.UtilityScopeAccount, f.alice, models.UtilityRoleSimple, f.catalog.ID)
	require.Equal(t, "gpt-own", f.target(t, ctx, provider.UtilityRoleSimple).name, "the account turned it on, so the personality picks its model")
}

// A job that runs as another personality uses that one's background model from the start, so for
// recall too, which runs while the turn's context is prepared.
func TestHandleEphemeralPrompt_RecallRunsOnTheJobPersonalitysModel(t *testing.T) {
	t.Parallel()
	f := newConnectionFixture(t)
	ctx := apicontext.WithUserID(context.Background(), f.alice)
	threads, jobs := f.catalogModel(t, "gpt-thread", 1), f.catalogModel(t, "gpt-job", 1)
	personality := func(name string, model *uuid.UUID) *ent.Personality {
		p, err := f.ent.Personality.Create().SetName(name).SetSystemPrompt("You are " + name).SetUserID(f.alice).SetNillableBackgroundModelID(model).Save(ctx)
		require.NoError(t, err)
		return p
	}
	thread, job, plain := personality("thread", &threads.ID), personality("job", &jobs.ID), personality("plain", nil)
	chat, err := f.ent.Chat.Create().SetName("c").SetOwnerID(f.alice).SetModelID(f.catalog.ID).SetPersonalityID(thread.ID).Save(ctx)
	require.NoError(t, err)

	f.a.meter = &recordingMeter{} // out of credits: recall is all this looks at, so the run ends after it
	for name, tc := range map[string]struct {
		override *uuid.UUID
		want     *uuid.UUID
	}{
		"the thread's own":         {nil, &threads.ID},
		"the job's":                {&job.ID, &jobs.ID},
		"a job's with none chosen": {&plain.ID, nil},
	} {
		t.Run(name, func(t *testing.T) {
			recalled := false
			var got *uuid.UUID
			f.a.testHooks.ChatTurnStore = newFakeChatTurnStore()
			f.a.testHooks.GetMemoriesOverride = func(ctx context.Context, _, _, _ uuid.UUID, _ string) ([]string, error) {
				recalled, got = true, personalityModelFrom(ctx)
				return nil, nil
			}
			_, err := f.a.handleEphemeralPrompt(ctx, chat.ID, "hi", nil, tc.override, nil, nil,
				models.ActionTypeJobRun, telemetry.CallPathAgentJob, ephemeralPromptOptions{})
			require.ErrorIs(t, err, ErrQuotaExceeded)
			require.True(t, recalled)
			require.Equal(t, tc.want, got)
		})
	}
}

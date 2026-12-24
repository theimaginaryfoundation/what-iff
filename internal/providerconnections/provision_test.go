package providerconnections

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// provisioner builds a Provisioner over the fixture's store, with the same
// presets: OpenAI at its fake server.
func (f fixture) provisioner(t *testing.T, builtinAllowed bool) *Provisioner {
	t.Helper()
	presets := Presets(map[models.ModelProvider]string{models.ModelProviderOpenAI: openAIServer(t, f.openai).URL + "/v1"}, "localhost")
	return NewProvisioner(f.store, NewLister(nil, false), presets, builtinAllowed)
}

func customSpec(url, key string, enable ...string) Spec {
	spec := Spec{Name: "nanogpt", Preset: PresetCustom, Flavor: FlavorOpenAI, BaseURL: url, Key: key}
	for _, id := range enable {
		spec.Models = append(spec.Models, ModelChoice{ID: id, Enabled: true})
	}
	return spec
}

func TestEnsure_CreatesListsAndEnables(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)

	got, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)
	require.True(t, got.Changed)
	require.Equal(t, "nanogpt", got.Connection.Name)
	require.Equal(t, "1111", got.Connection.Hint)
	require.Len(t, got.Models, 1)
	require.Equal(t, "alpha", got.Models[0].ID)
	require.True(t, got.Models[0].Enabled)
	require.Len(t, s.requests, 1, "one listing checks the key and the model together")
	require.Equal(t, "Bearer sk-nano-key-1111", s.requests[0].Get("Authorization"))
}

func TestEnsure_UnchangedWritesNothingAndCallsNothing(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)

	got, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)
	require.False(t, got.Changed)
	require.Len(t, got.Models, 1)
	require.Len(t, s.requests, 1, "no provider call when nothing changed")

	// The name matches ignoring case.
	spec := customSpec(url, "sk-nano-key-1111", "alpha")
	spec.Name = "NanoGPT"
	got, err = p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.False(t, got.Changed)
}

func TestEnsure_NewKeyIsCheckedThenStored(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111"))
	require.NoError(t, err)

	got, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-2222"))
	require.NoError(t, err)
	require.True(t, got.Changed)
	require.Equal(t, "2222", got.Connection.Hint)
	require.Len(t, s.requests, 2)
	require.Equal(t, "Bearer sk-nano-key-2222", s.requests[1].Get("Authorization"))
}

func TestEnsure_NewModelIsCheckedAgainstTheListing(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)

	// Adding a model the provider lists: one more listing, then enabled.
	got, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha", "zeta"))
	require.NoError(t, err)
	require.True(t, got.Changed)
	require.Len(t, got.Models, 2)
	require.Len(t, s.requests, 2)

	// One it does not list is refused, and nothing changes.
	_, err = p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "omega"))
	var unknown *UnknownModelError
	require.ErrorAs(t, err, &unknown)
	models, err := p.Models(context.Background(), f.alice, "nanogpt")
	require.NoError(t, err)
	require.Len(t, models, 2)
}

func TestEnsure_CapabilitiesAskedForAreKept(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, _ := localServer(t)
	yes := true
	spec := customSpec(url, "sk-nano-key-1111")
	spec.Models = []ModelChoice{{ID: "alpha", Enabled: true, ToolSupport: &yes}}
	got, err := p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.True(t, *got.Models[0].ToolSupport)
	require.False(t, *got.Models[0].VisionSupport, "unreported and not asked: off")

	// Asking again for the same is no change; turning tools off is one.
	got, err = p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.False(t, got.Changed)
	no := false
	spec.Models[0].ToolSupport = &no
	got, err = p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.True(t, got.Changed)
	require.False(t, *got.Models[0].ToolSupport)
}

// A speech model in the spec is compared with what enabling it again would store,
// so asking for the same voices is no change however they are written.
func TestEnsure_UnchangedSpeechModelWritesNothing(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, _ := localServer(t)
	yes := true
	spec := customSpec(url, "sk-nano-key-1111")
	spec.Models = []ModelChoice{{
		ID: "phonon", Enabled: true, Kind: models.ModelKindSpeech, ToolSupport: &yes,
		Voices: []models.SpeechVoice{{ID: " af_bella ", Name: ""}, {ID: "am_adam", Name: "Adam"}},
	}}
	got, err := p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.True(t, got.Changed)

	got, err = p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.False(t, got.Changed)

	spec.Models[0].Voices = spec.Models[0].Voices[1:]
	got, err = p.Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.True(t, got.Changed, "narrowing the voices is a change")
	require.Equal(t, []models.SpeechVoice{{ID: "am_adam", Name: "Adam"}}, got.Models[0].Voices)

	spec.Models[0].Voices = []models.SpeechVoice{}
	_, err = p.Ensure(context.Background(), f.alice, spec)
	require.ErrorIs(t, err, ErrInvalidVoices)
}

func TestEnsure_BuiltinOnlyWhereAccountsSupplyKeys(t *testing.T) {
	f := newFixture(t)
	spec := Spec{Name: "OpenAI", Preset: "openai", Key: aliceOpenAI}

	_, err := f.provisioner(t, false).Ensure(context.Background(), f.alice, spec)
	require.ErrorIs(t, err, ErrBuiltinNotAllowed)
	require.Empty(t, f.openai.requests, "refused before calling the provider")

	got, err := f.provisioner(t, true).Ensure(context.Background(), f.alice, spec)
	require.NoError(t, err)
	require.True(t, got.Connection.Builtin)
}

func TestEnsure_AnotherPresetUnderTheNameIsRefused(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, _ := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111"))
	require.NoError(t, err)

	_, err = p.Ensure(context.Background(), f.alice, Spec{Name: "nanogpt", Preset: PresetOllama, BaseURL: url})
	require.ErrorIs(t, err, ErrPresetChanged)
}

func TestEnsure_RespectsTheAddressPolicy(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	prev := CustomAddressesAllowed
	CustomAddressesAllowed = func() bool { return false }
	t.Cleanup(func() { CustomAddressesAllowed = prev })

	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111"))
	require.ErrorIs(t, err, ErrAddressNotAllowed)
	require.Empty(t, s.requests)
}

func TestEnsure_AddressPolicyRefusesAnExistingConnectionToo(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)
	require.Len(t, s.requests, 1)

	prev := CustomAddressesAllowed
	CustomAddressesAllowed = func() bool { return false }
	t.Cleanup(func() { CustomAddressesAllowed = prev })

	// Unchanged, a new key, or a new model: all refused before any provider call or write.
	for name, spec := range map[string]Spec{
		"unchanged": customSpec(url, "sk-nano-key-1111", "alpha"),
		"new key":   customSpec(url, "sk-nano-key-2222", "alpha"),
		"new model": customSpec(url, "sk-nano-key-1111", "alpha", "zeta"),
	} {
		_, err := p.Ensure(context.Background(), f.alice, spec)
		require.ErrorIs(t, err, ErrAddressNotAllowed, name)
	}
	require.Len(t, s.requests, 1, "no provider call once custom addresses are off")
	conn, err := p.Find(context.Background(), f.alice, "nanogpt")
	require.NoError(t, err)
	require.Equal(t, "1111", conn.Hint, "the stored key is untouched")
	models, err := p.Models(context.Background(), f.alice, "nanogpt")
	require.NoError(t, err)
	require.Len(t, models, 1, "no model was added")
}

func TestEnsure_NewModelWithANewKeyIsCheckedAgainstThatKeysListing(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)

	// The key change lists the models once, with the new key, and the new model is
	// checked against that same listing rather than an older one.
	got, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-2222", "alpha", "zeta"))
	require.NoError(t, err)
	require.True(t, got.Changed)
	require.Len(t, got.Models, 2)
	require.Len(t, s.requests, 2, "one listing covers the key and the model")
	require.Equal(t, "Bearer sk-nano-key-2222", s.requests[1].Get("Authorization"))

	// Without a key change, a new model still gets a fresh listing, and one the
	// provider doesn't list is refused.
	_, err = p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-2222", "alpha", "zeta", "omega"))
	var unknown *UnknownModelError
	require.ErrorAs(t, err, &unknown)
	require.Len(t, s.requests, 3, "a new model is always checked against a listing")
	models, err := p.Models(context.Background(), f.alice, "nanogpt")
	require.NoError(t, err)
	require.Len(t, models, 2)
}

func TestEnsure_BadSpecs(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, s := localServer(t)
	for name, spec := range map[string]Spec{
		"no name":        {Preset: PresetCustom, Flavor: FlavorOpenAI, BaseURL: url},
		"unknown preset": {Name: "x", Preset: "nope"},
		"no flavor":      {Name: "x", Preset: PresetCustom, BaseURL: url},
		"bad address":    {Name: "x", Preset: PresetCustom, Flavor: FlavorOpenAI, BaseURL: "ftp://example.com"},
		"short key":      {Name: "x", Preset: PresetCustom, Flavor: FlavorOpenAI, BaseURL: url, Key: "short"},
	} {
		_, err := p.Ensure(context.Background(), f.alice, spec)
		var specErr *SpecError
		require.True(t, errors.As(err, &specErr), "%s: %v", name, err)
	}
	require.Empty(t, s.requests)
}

func TestEnsure_FailedListingStoresNothing(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	_, err := p.Ensure(context.Background(), f.alice, customSpec("http://127.0.0.1:1/v1", "sk-nano-key-1111"))
	var ce *ConnectError
	require.ErrorAs(t, err, &ce)
	list, err := p.List(context.Background(), f.alice)
	require.NoError(t, err)
	require.Empty(t, list)
}

func TestProvisioner_FindAndRemoveAreTheAccounts(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, _ := localServer(t)
	_, err := p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)

	_, err = p.Find(context.Background(), f.bob, "nanogpt")
	require.ErrorIs(t, err, ErrNotFound)
	require.ErrorIs(t, p.Remove(context.Background(), f.bob, "nanogpt"), ErrNotFound)

	conn, err := p.Find(context.Background(), f.alice, "NANOGPT")
	require.NoError(t, err)
	require.Equal(t, "nanogpt", conn.Name)
	require.NoError(t, p.Remove(context.Background(), f.alice, "nanogpt"))
	_, err = p.Find(context.Background(), f.alice, "nanogpt")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestProvisioner_RemoveKeepsTheDefaultModel(t *testing.T) {
	f := newFixture(t)
	p := f.provisioner(t, false)
	url, _ := localServer(t)
	_, err := f.db.Exec(`INSERT INTO user_preferences (id, user_preferences) VALUES (?, ?)`, f.alice, f.alice)
	require.NoError(t, err)
	_, err = p.Ensure(context.Background(), f.alice, customSpec(url, "sk-nano-key-1111", "alpha"))
	require.NoError(t, err)

	require.ErrorIs(t, p.Remove(context.Background(), f.alice, "nanogpt"), ErrDefaultModelInUse,
		"the first model enabled became the default")
}

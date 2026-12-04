package onboarding

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

type fakeStore struct {
	mu         sync.Mutex
	claimed    map[uuid.UUID]bool
	claimErr   error
	createErr  error
	created    []models.Personality
	defaults   map[uuid.UUID]uuid.UUID
	records    []datastore.StarterProvisioningRecord
	defaultErr error
}

func newFakeStore() *fakeStore {
	return &fakeStore{claimed: map[uuid.UUID]bool{}, defaults: map[uuid.UUID]uuid.UUID{}}
}

func (f *fakeStore) ClaimStarterProvisioning(_ context.Context, userID uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimErr != nil {
		return false, f.claimErr
	}
	if f.claimed[userID] {
		return false, nil
	}
	f.claimed[userID] = true
	return true, nil
}

func (f *fakeStore) CreatePersonality(_ context.Context, _ uuid.UUID, p models.Personality) (*models.Personality, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return nil, f.createErr
	}
	p.ID = uuid.New()
	f.created = append(f.created, p)
	return &p, nil
}

func (f *fakeStore) SetDefaultPersonality(_ context.Context, userID, personalityID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.defaultErr != nil {
		return f.defaultErr
	}
	f.defaults[userID] = personalityID
	return nil
}

func (f *fakeStore) RecordStarterPersonality(_ context.Context, rec datastore.StarterProvisioningRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, rec)
	return nil
}

func provisioner(store Store, mode Mode, src Source) *Provisioner {
	p := NewProvisioner(store, nil, mode)
	p.source = func() Source { return src }
	return p
}

func TestParseMode(t *testing.T) {
	cases := map[string]struct {
		mode Mode
		ok   bool
	}{
		"":          {ModeAuto, true},
		" Builtin ": {ModeBuiltin, true},
		"off":       {ModeOff, true},
		"nexus":     {ModeAuto, false},
	}
	for in, want := range cases {
		got, ok := ParseMode(in)
		if got != want.mode || ok != want.ok {
			t.Errorf("ParseMode(%q) = %q, %v; want %q, %v", in, got, ok, want.mode, want.ok)
		}
	}
}

func TestEnabled(t *testing.T) {
	src := func(context.Context, uuid.UUID) (Installed, error) { return Installed{}, nil }
	cases := []struct {
		name string
		mode Mode
		src  Source
		want bool
	}{
		{"auto without a source installs nothing", ModeAuto, nil, false},
		{"auto with a source", ModeAuto, src, true},
		{"builtin without a source", ModeBuiltin, nil, true},
		{"off wins over a source", ModeOff, src, false},
	}
	for _, tc := range cases {
		if got := provisioner(newFakeStore(), tc.mode, tc.src).Enabled(); got != tc.want {
			t.Errorf("%s: Enabled() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestProvision_DisabledDoesNothing(t *testing.T) {
	store := newFakeStore()
	provisioner(store, ModeAuto, nil).Provision(context.Background(), uuid.New())
	if len(store.claimed) != 0 || len(store.created) != 0 || len(store.records) != 0 {
		t.Fatalf("disabled provisioning touched the store: %+v", store)
	}
}

func TestProvision_BuiltinInstallsGuideAndMakesItDefault(t *testing.T) {
	store := newFakeStore()
	userID := uuid.New()
	provisioner(store, ModeBuiltin, nil).Provision(context.Background(), userID)

	if len(store.created) != 1 {
		t.Fatalf("created %d personalities, want 1", len(store.created))
	}
	guide := store.created[0]
	if guide.Name != BuiltinStarterName || guide.SystemPrompt != BuiltinStarterSystemPrompt || strings.Contains(guide.SystemPrompt, "<placeholder>") {
		t.Fatalf("unexpected built-in guide: %+v", guide)
	}
	if store.defaults[userID] != guide.ID {
		t.Fatalf("default = %s, want the guide %s", store.defaults[userID], guide.ID)
	}
	if len(store.records) != 1 {
		t.Fatalf("records = %d, want 1", len(store.records))
	}
	rec := store.records[0]
	if rec.PersonalityID != guide.ID || rec.Source != SourceBuiltin || rec.Err != nil || rec.FallbackReason != "" {
		t.Fatalf("unexpected record: %+v", rec)
	}
}

func TestProvision_RunsOncePerAccount(t *testing.T) {
	store := newFakeStore()
	userID := uuid.New()
	p := provisioner(store, ModeBuiltin, nil)
	p.Provision(context.Background(), userID)
	// The user deletes the guide; a second run (a retried hook, say) must not reinstall it.
	p.Provision(context.Background(), userID)
	if len(store.created) != 1 {
		t.Fatalf("created %d personalities across two runs, want 1", len(store.created))
	}
}

func TestProvision_UsesSourceWhenItInstalls(t *testing.T) {
	store := newFakeStore()
	userID := uuid.New()
	installedID := uuid.New()
	var gotUser uuid.UUID
	src := func(_ context.Context, u uuid.UUID) (Installed, error) {
		gotUser = u
		return Installed{PersonalityID: installedID, Name: "Published Guide", Source: "catalog"}, nil
	}
	provisioner(store, ModeAuto, src).Provision(context.Background(), userID)

	if gotUser != userID {
		t.Fatalf("source called for %s, want %s", gotUser, userID)
	}
	if len(store.created) != 0 {
		t.Fatalf("built-in guide installed although the source succeeded")
	}
	if store.defaults[userID] != installedID {
		t.Fatalf("default = %s, want the source's personality", store.defaults[userID])
	}
	if rec := store.records[0]; rec.Source != "catalog" || rec.PersonalityName != "Published Guide" {
		t.Fatalf("unexpected record: %+v", rec)
	}
}

func TestProvision_FallsBackToBuiltin(t *testing.T) {
	cases := []struct {
		name       string
		src        Source
		wantReason string
	}{
		{
			name:       "not configured",
			src:        func(context.Context, uuid.UUID) (Installed, error) { return Installed{}, ErrSourceNotConfigured },
			wantReason: "not configured",
		},
		{
			name:       "source error",
			src:        func(context.Context, uuid.UUID) (Installed, error) { return Installed{}, errors.New("listing gone") },
			wantReason: "listing gone",
		},
		{
			name:       "source installed nothing",
			src:        func(context.Context, uuid.UUID) (Installed, error) { return Installed{}, nil },
			wantReason: "source returned no personality",
		},
		{
			name:       "source panicked",
			src:        func(context.Context, uuid.UUID) (Installed, error) { panic("boom") },
			wantReason: "onboarding: starter source panicked",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore()
			userID := uuid.New()
			provisioner(store, ModeAuto, tc.src).Provision(context.Background(), userID)
			if len(store.created) != 1 || store.created[0].Name != BuiltinStarterName {
				t.Fatalf("built-in guide not installed: %+v", store.created)
			}
			rec := store.records[0]
			if rec.Source != SourceBuiltin || rec.FallbackReason != tc.wantReason {
				t.Fatalf("record = %+v, want builtin with reason %q", rec, tc.wantReason)
			}
			if store.defaults[userID] != store.created[0].ID {
				t.Fatalf("fallback guide is not the default")
			}
		})
	}
}

func TestProvision_RecordsTotalFailure(t *testing.T) {
	store := newFakeStore()
	store.createErr = errors.New("db down")
	userID := uuid.New()
	provisioner(store, ModeBuiltin, nil).Provision(context.Background(), userID)
	if len(store.records) != 1 || store.records[0].Err == nil || store.records[0].PersonalityID != uuid.Nil {
		t.Fatalf("failure not recorded: %+v", store.records)
	}
	if _, ok := store.defaults[userID]; ok {
		t.Fatalf("a default was set although nothing was installed")
	}
}

func TestProvision_ClaimErrorInstallsNothing(t *testing.T) {
	store := newFakeStore()
	store.claimErr = errors.New("db down")
	provisioner(store, ModeBuiltin, nil).Provision(context.Background(), uuid.New())
	if len(store.created) != 0 || len(store.records) != 0 {
		t.Fatalf("installed after a failed claim: %+v", store)
	}
}

func TestProvision_SurvivesCancelledRequest(t *testing.T) {
	store := newFakeStore()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var srcCtxErr error
	src := func(ctx context.Context, _ uuid.UUID) (Installed, error) {
		srcCtxErr = ctx.Err()
		return Installed{PersonalityID: uuid.New(), Name: "x"}, nil
	}
	provisioner(store, ModeAuto, src).Provision(ctx, uuid.New())
	if srcCtxErr != nil {
		t.Fatalf("source saw a cancelled context: %v", srcCtxErr)
	}
	if len(store.records) != 1 {
		t.Fatalf("records = %d, want 1", len(store.records))
	}
}

func TestSetSource(t *testing.T) {
	t.Cleanup(func() { SetSource(nil) })
	if linkedSource() != nil {
		t.Fatalf("a source is linked by default")
	}
	SetSource(func(context.Context, uuid.UUID) (Installed, error) { return Installed{}, nil })
	if linkedSource() == nil {
		t.Fatalf("SetSource did not link the source")
	}
	if !NewProvisioner(newFakeStore(), nil, ModeAuto).Enabled() {
		t.Fatalf("auto mode is not enabled with a linked source")
	}
}

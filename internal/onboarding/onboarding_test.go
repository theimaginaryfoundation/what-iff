package onboarding

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeStore keeps one onboarding state per account, with the datastore's conditional updates.
type fakeStore struct {
	mu         sync.Mutex
	states     map[uuid.UUID]*datastore.OnboardingState
	createErr  error
	created    []models.Personality
	scratch    map[uuid.UUID]string
	defaults   map[uuid.UUID]uuid.UUID
	records    []datastore.OnboardingChoiceRecord
	releases   int
	defaultErr error
	// hasPersonality is what HasPersonality reports: the account already has a personality.
	hasPersonality bool
}

func newFakeStore() *fakeStore {
	return &fakeStore{states: map[uuid.UUID]*datastore.OnboardingState{}, scratch: map[uuid.UUID]string{}, defaults: map[uuid.UUID]uuid.UUID{}}
}

func (f *fakeStore) pending(userID uuid.UUID) {
	f.states[userID] = &datastore.OnboardingState{Status: datastore.OnboardingPending}
}

func (f *fakeStore) MarkOnboardingPending(_ context.Context, userID uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.states[userID] != nil {
		return false, nil
	}
	f.pending(userID)
	return true, nil
}

func (f *fakeStore) GetOnboardingState(_ context.Context, userID uuid.UUID) (datastore.OnboardingState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st := f.states[userID]; st != nil {
		return *st, nil
	}
	return datastore.OnboardingState{}, nil
}

func (f *fakeStore) ClaimOnboardingChoice(_ context.Context, userID uuid.UUID, optionID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.states[userID]
	if st == nil || st.Status != datastore.OnboardingPending {
		return false, nil
	}
	*st = datastore.OnboardingState{Status: datastore.OnboardingChosen, OptionID: optionID}
	return true, nil
}

func (f *fakeStore) ReleaseOnboardingChoice(ctx context.Context, userID uuid.UUID, optionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases++
	if st := f.states[userID]; st != nil && st.Status == datastore.OnboardingChosen && st.OptionID == optionID && st.PersonalityID == nil {
		*st = datastore.OnboardingState{Status: datastore.OnboardingPending}
	}
	return nil
}

func (f *fakeStore) RecordOnboardingChoice(ctx context.Context, rec datastore.OnboardingChoiceRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, rec)
	if rec.PersonalityID != uuid.Nil {
		id := rec.PersonalityID
		f.states[rec.UserID].PersonalityID = &id
	}
	return nil
}

func (f *fakeStore) SkipOnboarding(_ context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.states[userID]
	if st == nil || st.Status != datastore.OnboardingPending {
		return datastore.ErrOnboardingNotPending
	}
	st.Status = datastore.OnboardingSkipped
	return nil
}

func (f *fakeStore) RestartOnboarding(_ context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.states[userID]
	if st == nil {
		st = &datastore.OnboardingState{}
		f.states[userID] = st
	}
	if !(st.Status == "" || st.Status == datastore.OnboardingSkipped || (st.Status == datastore.OnboardingChosen && (st.PersonalityID != nil || st.Abandoned))) {
		return datastore.ErrOnboardingNotRestartable
	}
	*st = datastore.OnboardingState{Status: datastore.OnboardingPending}
	return nil
}

func (f *fakeStore) HasPersonality(context.Context, uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hasPersonality, nil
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

func (f *fakeStore) AppendPersonalityScratchpad(_ context.Context, _ uuid.UUID, personalityID uuid.UUID, note string, _ int) (*models.Personality, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scratch[personalityID] = datastore.JoinScratchpadNote(f.scratch[personalityID], note)
	return &models.Personality{ID: personalityID, Scratchpad: f.scratch[personalityID]}, nil
}

func service(store Store, cfg Config, src CatalogueSource, inst map[string]Installer) *Service {
	s := NewService(store, nil, cfg)
	s.source = func() CatalogueSource { return src }
	s.installer = func(kind string) Installer { return inst[kind] }
	return s
}

// testCatalogue has a nexus-backed option with an inline fallback, one without, and an inline one.
func testCatalogue() *Catalogue {
	return &Catalogue{
		ScratchpadIntro: "They came for {category}.",
		Categories: []Category{{
			ID: "cooking", Label: "Cooking", Activities: []string{"Plan dinners", "Save allergies"},
			Starters: []Starter{{Label: "Dinner?", Prompt: "What's for dinner?"}},
			Options: []Option{
				{ID: "saffron", Name: "Saffron", Source: &SourceRef{Kind: "nexus", Ref: "L1"},
					Personality: &PersonalitySpec{Name: "Saffron", SystemPrompt: "cook"}, Activities: []string{"Plan dinners", "Fridge photo"}},
				{ID: "basil", Name: "Basil", Source: &SourceRef{Kind: "nexus", Ref: "L2"}},
			},
		}, {
			ID: "work", Label: "Work",
			Options: []Option{{ID: "pip", Name: "Pip", AccentColor: "#123456", Personality: &PersonalitySpec{Name: "Pip", SystemPrompt: "work"},
				Starters: []Starter{{Label: "Plan", Prompt: "Plan my week"}}}},
		}},
	}
}

func staticSource(c *Catalogue) CatalogueSource {
	return func(context.Context) (*Catalogue, error) { return c, nil }
}

func TestParseConfig(t *testing.T) {
	cases := map[string]Config{
		"":                {Mode: ModeAuto},
		" builtin ":       {Mode: ModeBuiltin},
		"OFF":             {Mode: ModeOff},
		"/etc/cat.json":   {Mode: ModeFile, File: "/etc/cat.json"},
		"./my/cat.json  ": {Mode: ModeFile, File: "./my/cat.json"},
	}
	for in, want := range cases {
		if got := ParseConfig(in); got != want {
			t.Errorf("ParseConfig(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestBuiltinCatalogueLoadsAndIsValid(t *testing.T) {
	cat, err := BuiltinCatalogue()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cat.Categories); n < 4 || n > MaxCategories {
		t.Fatalf("built-in catalogue has %d categories", n)
	}
	_, eddy, ok := cat.FindOption("eddy")
	if !ok || eddy.Personality == nil || !strings.HasPrefix(eddy.Personality.SystemPrompt, "You are Eddy, a river-otter companion") {
		t.Fatalf("Eddy's prompt was not read from its file: %+v", eddy)
	}
	for _, c := range cat.Categories {
		for _, o := range c.Options {
			if o.Personality == nil || o.Personality.SystemPrompt == "" || o.Personality.SystemPromptFile != "" {
				t.Errorf("option %s: prompt not resolved", o.ID)
			}
		}
	}
	// A copy each time: changing one does not change the next.
	cat.Categories[0].Label = "changed"
	again, _ := BuiltinCatalogue()
	if again.Categories[0].Label == "changed" {
		t.Fatal("BuiltinCatalogue returned shared state")
	}
}

func TestCategoryOffersSeveralStarters(t *testing.T) {
	spec := func(name string) *PersonalitySpec {
		return &PersonalitySpec{Name: name, SystemPrompt: name + " prompt"}
	}
	cat := &Catalogue{Categories: []Category{
		{ID: "work", Label: "Work", Options: []Option{
			{ID: "pip", Name: "Pip", Personality: spec("Pip")},
			{ID: "quill", Name: "Quill", Personality: spec("Quill")},
		}},
		// The same personality may be offered under another category with its own option id.
		{ID: "writing", Label: "Writing", Options: []Option{
			{ID: "quill-writing", Name: "Quill", Personality: spec("Quill")},
			{ID: "marlow", Name: "Marlow", Personality: spec("Marlow")},
		}},
	}}
	if err := cat.Validate(); err != nil {
		t.Fatalf("two starters per category must be valid: %v", err)
	}
	pub := cat.Public()
	for _, c := range pub.Categories {
		if len(c.Options) != 2 {
			t.Fatalf("category %s: the chooser should get both starters, got %d", c.ID, len(c.Options))
		}
	}
	// Each option installs on its own, whichever category it sits under.
	ctx := context.Background()
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(cat), nil)
	choice, err := s.Choose(ctx, user, "quill-writing")
	if err != nil || choice.Name != "Quill" {
		t.Fatalf("choose the second option of a category: %+v, %v", choice, err)
	}
}

func TestValidateReportsProblems(t *testing.T) {
	bad := &Catalogue{Categories: []Category{
		{ID: "Bad ID", Label: "", Options: []Option{{ID: "x", Name: "X"}}},
		{ID: "two", Label: "Two", Options: []Option{{ID: "x", Name: "Dup", Personality: &PersonalitySpec{Name: "D"}}}},
		{ID: "three", Label: "Three"},
	}}
	err := bad.Validate()
	if !errors.Is(err, ErrInvalidCatalogue) {
		t.Fatalf("want ErrInvalidCatalogue, got %v", err)
	}
	for _, want := range []string{"lowercase", "label: required", "needs a source or an inline personality", "used twice", "system_prompt: required", "needs at least one option"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if err := testCatalogue().Validate(); err != nil {
		t.Fatalf("test catalogue invalid: %v", err)
	}
	if err := (&Catalogue{}).Validate(); err == nil {
		t.Fatal("an empty catalogue is invalid")
	}
}

func TestParseCatalogueRejectsUnknownFields(t *testing.T) {
	if _, err := ParseCatalogue([]byte(`{"categories":[],"categorys":[]}`)); !errors.Is(err, ErrInvalidCatalogue) {
		t.Fatalf("want ErrInvalidCatalogue for a typo, got %v", err)
	}
}

func TestEnabledAndMarkNewAccount(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		src  CatalogueSource
		want bool
	}{
		{"auto without source", Config{}, nil, false},
		{"auto with source", Config{}, staticSource(testCatalogue()), true},
		{"builtin", Config{Mode: ModeBuiltin}, nil, true},
		{"off beats a source", Config{Mode: ModeOff}, staticSource(testCatalogue()), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore()
			s := service(store, tc.cfg, tc.src, nil)
			if s.Enabled() != tc.want {
				t.Fatalf("Enabled = %v", !tc.want)
			}
			user := uuid.New()
			s.MarkNewAccount(context.Background(), user)
			st, _ := store.GetOnboardingState(context.Background(), user)
			if (st.Status == datastore.OnboardingPending) != tc.want {
				t.Fatalf("status %q", st.Status)
			}
		})
	}
}

func TestCatalogueResolution(t *testing.T) {
	ctx := context.Background()
	builtin, _ := BuiltinCatalogue()

	got, err := service(newFakeStore(), Config{}, staticSource(testCatalogue()), nil).Catalogue(ctx)
	if err != nil || got.Categories[0].ID != "cooking" {
		t.Fatalf("linked source not used: %v %+v", err, got)
	}
	notConfigured := func(context.Context) (*Catalogue, error) { return nil, ErrCatalogueNotConfigured }
	got, err = service(newFakeStore(), Config{}, notConfigured, nil).Catalogue(ctx)
	if err != nil || got.Categories[0].ID != builtin.Categories[0].ID {
		t.Fatalf("not-configured source should fall back to built-in: %v", err)
	}
	invalid := staticSource(&Catalogue{})
	got, err = service(newFakeStore(), Config{}, invalid, nil).Catalogue(ctx)
	if err != nil || got.Categories[0].ID != builtin.Categories[0].ID {
		t.Fatalf("invalid source should fall back to built-in: %v", err)
	}
	panicky := func(context.Context) (*Catalogue, error) { panic("boom") }
	if _, err = service(newFakeStore(), Config{}, panicky, nil).Catalogue(ctx); err != nil {
		t.Fatalf("panicking source should fall back: %v", err)
	}
	if _, err = service(newFakeStore(), Config{}, nil, nil).Catalogue(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("auto without a source has no catalogue, got %v", err)
	}
	// A file that does not load falls back to the built-in catalogue.
	got, err = service(newFakeStore(), Config{Mode: ModeFile, File: "does-not-exist.json"}, nil, nil).Catalogue(ctx)
	if err != nil || got.Categories[0].ID != builtin.Categories[0].ID {
		t.Fatalf("missing file should fall back: %v", err)
	}
}

func TestStatePublicCatalogueHidesPrompts(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)
	st, err := s.State(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "pending" || st.Catalogue == nil || st.Catalogue.Heading != DefaultHeading {
		t.Fatalf("state %+v", st)
	}
	if len(st.Catalogue.Categories) != 2 || st.Catalogue.Categories[1].Options[0].AccentColor != "#123456" {
		t.Fatalf("public catalogue %+v", st.Catalogue)
	}
	none, _ := s.State(context.Background(), uuid.New())
	if none.Status != "" || none.Catalogue != nil {
		t.Fatalf("an account never offered onboarding gets no catalogue: %+v", none)
	}
}

func TestChooseInlineSeedsScratchpadAndDefaults(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	choice, err := s.Choose(context.Background(), user, "pip")
	if err != nil {
		t.Fatal(err)
	}
	if choice.Name != "Pip" || len(choice.Starters) != 1 || choice.Starters[0].Label != "Plan" {
		t.Fatalf("choice %+v", choice)
	}
	if store.defaults[user] != choice.PersonalityID {
		t.Fatal("starter is not the default")
	}
	if got := store.created[0]; got.SystemPrompt != "work" || got.AccentColor == nil || *got.AccentColor != "#123456" {
		t.Fatalf("created %+v", got)
	}
	// Pip's category has no activities: nothing seeded.
	if store.scratch[choice.PersonalityID] != "" {
		t.Fatalf("unexpected seed %q", store.scratch[choice.PersonalityID])
	}
	st, _ := s.State(context.Background(), user)
	if st.Status != "chosen" || st.StarterPersonalityID == nil || *st.StarterPersonalityID != choice.PersonalityID || len(st.Starters) != 1 {
		t.Fatalf("state after choosing %+v", st)
	}
	if rec := store.records[0]; rec.Source != SourceInline || rec.OptionID != "pip" {
		t.Fatalf("record %+v", rec)
	}

	// Same option again (double click): same starter, nothing new installed.
	again, err := s.Choose(context.Background(), user, "pip")
	if err != nil || again.PersonalityID != choice.PersonalityID || len(store.created) != 1 {
		t.Fatalf("repeat choose: %v %+v", err, again)
	}
	// A different option afterwards is refused.
	if _, err := s.Choose(context.Background(), user, "saffron"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("want ErrNotPending, got %v", err)
	}
}

func TestChooseFromSource(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	installed := uuid.New()
	var gotRef SourceRef
	nexus := func(_ context.Context, _ uuid.UUID, ref SourceRef) (Installed, error) {
		gotRef = ref
		return Installed{PersonalityID: installed, Name: "Saffron (Nexus)"}, nil
	}
	s := service(store, Config{}, staticSource(testCatalogue()), map[string]Installer{"nexus": nexus})

	choice, err := s.Choose(context.Background(), user, "saffron")
	if err != nil {
		t.Fatal(err)
	}
	if choice.PersonalityID != installed || gotRef.Ref != "L1" || len(store.created) != 0 {
		t.Fatalf("source not used: %+v ref=%+v", choice, gotRef)
	}
	seed := store.scratch[installed]
	if !strings.HasPrefix(seed, ScratchpadHeading+"\nThey came for Cooking.\n") {
		t.Fatalf("seed %q", seed)
	}
	// Category activities then the option's, without the repeat.
	if strings.Count(seed, "- Plan dinners") != 1 || !strings.Contains(seed, "- Save allergies\n- Fridge photo\n") {
		t.Fatalf("seed activities %q", seed)
	}
	if rec := store.records[0]; rec.Source != "nexus" || rec.FallbackReason != "" {
		t.Fatalf("record %+v", rec)
	}
}

func TestChooseFallsBackToInline(t *testing.T) {
	failing := map[string]Installer{
		"error": func(context.Context, uuid.UUID, SourceRef) (Installed, error) {
			return Installed{}, errors.New("delisted")
		},
		"nothing": func(context.Context, uuid.UUID, SourceRef) (Installed, error) { return Installed{}, nil },
		"panic":   func(context.Context, uuid.UUID, SourceRef) (Installed, error) { panic("boom") },
	}
	for _, kind := range []string{"error", "nothing", "panic", "unregistered"} {
		t.Run(kind, func(t *testing.T) {
			cat := testCatalogue()
			cat.Categories[0].Options[0].Source.Kind = kind
			store := newFakeStore()
			user := uuid.New()
			store.pending(user)
			s := service(store, Config{}, staticSource(cat), failing)
			choice, err := s.Choose(context.Background(), user, "saffron")
			if err != nil {
				t.Fatal(err)
			}
			if len(store.created) != 1 || store.created[0].Name != "Saffron" || choice.PersonalityID == uuid.Nil {
				t.Fatalf("inline fallback not installed: %+v", store.created)
			}
			if rec := store.records[0]; rec.Source != SourceInline || rec.FallbackReason == "" {
				t.Fatalf("record %+v", rec)
			}
		})
	}
}

func TestChooseFailureReleasesClaim(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	// Basil has a source and no fallback, and no installer is registered.
	if _, err := s.Choose(context.Background(), user, "basil"); !errors.Is(err, ErrInstallFailed) {
		t.Fatalf("want ErrInstallFailed, got %v", err)
	}
	st, _ := store.GetOnboardingState(context.Background(), user)
	if st.Status != datastore.OnboardingPending || store.releases != 1 {
		t.Fatalf("claim not released: %+v", st)
	}
	if rec := store.records[0]; rec.Err == nil || rec.PersonalityID != uuid.Nil {
		t.Fatalf("failure not recorded: %+v", rec)
	}
	// The person can choose again.
	if _, err := s.Choose(context.Background(), user, "pip"); err != nil {
		t.Fatalf("second choice: %v", err)
	}
}

// An install may use all of its time. What follows it still has to reach the account.
func TestChooseSettlesAnInstallThatUsedAllItsTime(t *testing.T) {
	installed := uuid.New()
	for name, tc := range map[string]struct {
		result Installed
		err    error
		status string
	}{
		"installed": {result: Installed{PersonalityID: installed, Name: "Basil"}, status: datastore.OnboardingChosen},
		"failed":    {err: errors.New("too slow"), status: datastore.OnboardingPending},
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeStore()
			user := uuid.New()
			store.pending(user)
			var s *Service
			s = service(store, Config{}, staticSource(testCatalogue()), map[string]Installer{
				"nexus": func(context.Context, uuid.UUID, SourceRef) (Installed, error) {
					time.Sleep(2 * s.timeout)
					return tc.result, tc.err
				},
			})
			s.timeout = 10 * time.Millisecond

			_, _ = s.Choose(context.Background(), user, "basil")
			st, _ := store.GetOnboardingState(context.Background(), user)
			if st.Status != tc.status || len(store.records) != 1 {
				t.Fatalf("state %+v, %d records", st, len(store.records))
			}
			if tc.err == nil && (st.PersonalityID == nil || *st.PersonalityID != installed) {
				t.Fatalf("the starter was not recorded: %+v", st)
			}
		})
	}
}

// A server that stops during an install leaves a choice nobody will finish.
func TestAbandonedChoiceCanRestart(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	user := uuid.New()
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	store.states[user] = &datastore.OnboardingState{Status: datastore.OnboardingChosen, OptionID: "pip"}
	if st, _ := s.State(ctx, user); st.CanRestart {
		t.Fatal("a choice that is still installing cannot restart")
	}
	store.states[user].Abandoned = true
	if st, _ := s.State(ctx, user); !st.CanRestart {
		t.Fatal("an abandoned choice can restart")
	}
	if _, err := s.Choose(ctx, user, "pip"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("choosing does not take over an abandoned choice, got %v", err)
	}
	if err := s.Restart(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Choose(ctx, user, "pip"); err != nil {
		t.Fatalf("choose after restart: %v", err)
	}
}

func TestChooseErrors(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	s := service(store, Config{}, staticSource(testCatalogue()), nil)
	if _, err := s.Choose(context.Background(), user, "nope"); !errors.Is(err, ErrUnknownOption) {
		t.Fatalf("want ErrUnknownOption, got %v", err)
	}
	if _, err := s.Choose(context.Background(), user, "pip"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("an account never offered onboarding cannot choose, got %v", err)
	}
	if _, err := service(store, Config{Mode: ModeOff}, nil, nil).Choose(context.Background(), user, "pip"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}

func TestChooseSurvivesCancelledRequest(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// The fake ignores ctx before the claim; after it, the install runs on a detached context.
	if _, err := s.Choose(ctx, user, "pip"); err != nil {
		t.Fatalf("choose with a hung-up client: %v", err)
	}
}

func TestSkip(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)
	if err := s.Skip(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if err := s.Skip(context.Background(), user); !errors.Is(err, ErrNotPending) {
		t.Fatalf("want ErrNotPending, got %v", err)
	}
	if _, err := s.Choose(context.Background(), user, "pip"); !errors.Is(err, ErrNotPending) {
		t.Fatalf("a skipped account cannot choose, got %v", err)
	}
}

func TestRestart(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	if err := s.Restart(ctx, user); !errors.Is(err, ErrNotRestartable) {
		t.Fatalf("a pending account has nothing to restart, got %v", err)
	}
	if _, err := s.Choose(ctx, user, "pip"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.State(ctx, user)
	if !st.CanRestart {
		t.Fatal("a chosen account with its starter recorded can restart")
	}
	// An account that still has personalities may restart too (the "add" card).
	store.hasPersonality = true
	if err := s.Restart(ctx, user); err != nil {
		t.Fatal(err)
	}
	st, _ = s.State(ctx, user)
	if st.Status != "pending" || st.Catalogue == nil || st.CanRestart {
		t.Fatalf("restart reopens the chooser: %+v", st)
	}
	// The same chooser is usable again, and a skipped account can restart too.
	if err := s.Skip(ctx, user); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.State(ctx, user); !st.CanRestart {
		t.Fatal("a skipped account can restart")
	}
	if err := s.Restart(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Choose(ctx, user, "pip"); err != nil {
		t.Fatalf("choose after restart: %v", err)
	}
}

func TestChooseKeepsTheDefaultOfAnAccountWithPersonalities(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	store.hasPersonality = true
	user := uuid.New()
	store.pending(user)
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	choice, err := s.Choose(ctx, user, "pip")
	if err != nil {
		t.Fatal(err)
	}
	if choice.PersonalityID == uuid.Nil || len(store.created) != 1 {
		t.Fatalf("the starter is still installed: %+v, created %d", choice, len(store.created))
	}
	if _, ok := store.defaults[user]; ok {
		t.Fatal("an account that already has personalities keeps its default")
	}
}

func TestChooseInstallsANoPicturesStarter(t *testing.T) {
	ctx := context.Background()
	off := false
	cat := &Catalogue{Categories: []Category{{ID: "work", Label: "Work", Options: []Option{
		{ID: "plain", Name: "Plain", Personality: &PersonalitySpec{Name: "Plain", SystemPrompt: "p", ImageStyle: "none"}},
		{ID: "quiet", Name: "Quiet", Personality: &PersonalitySpec{Name: "Quiet", SystemPrompt: "q", ExpressionsEnabled: &off}},
		{ID: "lively", Name: "Lively", Personality: &PersonalitySpec{Name: "Lively", SystemPrompt: "l", ImageStyle: "anime"}},
		{ID: "default", Name: "Default", Personality: &PersonalitySpec{Name: "Default", SystemPrompt: "d"}},
	}}}}
	if err := cat.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, style string
		expr      bool
	}{
		{"plain", "none", false},
		{"quiet", "", false},
		{"lively", "anime", true},
		{"default", "", true},
	} {
		store := newFakeStore()
		user := uuid.New()
		store.pending(user)
		s := service(store, Config{}, staticSource(cat), nil)
		if _, err := s.Choose(ctx, user, tc.id); err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
		if len(store.created) != 1 {
			t.Fatalf("%s: created %d", tc.id, len(store.created))
		}
		got := store.created[0]
		if got.ImageStyle != tc.style || got.ExpressionsEnabled != tc.expr {
			t.Fatalf("%s: image style %q expressions %v, want %q %v", tc.id, got.ImageStyle, got.ExpressionsEnabled, tc.style, tc.expr)
		}
	}
}

func TestNoPicturesWinsOverExpressionsEnabled(t *testing.T) {
	on := true
	spec := &PersonalitySpec{ImageStyle: "none", ExpressionsEnabled: &on}
	if !spec.NoPictures() || spec.expressionsOn() {
		t.Fatal(`image style "none" always turns expressions off`)
	}
	if (*PersonalitySpec)(nil).NoPictures() {
		t.Fatal("no spec is not a no-pictures spec")
	}
}

func TestStateShowsPortraitsAndMarksStartersWithoutPictures(t *testing.T) {
	ctx := context.Background()
	cat := &Catalogue{Categories: []Category{{ID: "work", Label: "Work", Options: []Option{
		{ID: "inline", Name: "Inline", Personality: &PersonalitySpec{Name: "Inline", SystemPrompt: "p"}},
		{ID: "portrait", Name: "Portrait", Source: &SourceRef{Kind: "test-present", Ref: "with"}},
		{ID: "plain", Name: "Plain", Source: &SourceRef{Kind: "test-present", Ref: "without"}},
		{ID: "own", Name: "Own", AvatarURL: "https://example.test/own.png", Source: &SourceRef{Kind: "test-present", Ref: "with"}},
		{ID: "unknown", Name: "Unknown", Source: &SourceRef{Kind: "test-present", Ref: "?"}},
		{ID: "panics", Name: "Panics", Source: &SourceRef{Kind: "test-present", Ref: "panic"}},
	}}, {ID: "more", Label: "More", Options: []Option{
		{ID: "unlinked", Name: "Unlinked", Source: &SourceRef{Kind: "nobody", Ref: "x"}},
	}}}}
	if err := cat.Validate(); err != nil {
		t.Fatal(err)
	}
	RegisterPresenter("test-present", func(_ context.Context, ref SourceRef) (Presentation, bool) {
		switch ref.Ref {
		case "with":
			return Presentation{AvatarPath: "/nexus/listings/1/cover"}, true
		case "without":
			return Presentation{NoPictures: true}, true
		case "panic":
			panic("boom")
		}
		return Presentation{}, false
	})
	t.Cleanup(func() { RegisterPresenter("test-present", nil) })

	store := newFakeStore()
	user := uuid.New()
	store.pending(user)
	st, err := service(store, Config{}, staticSource(cat), nil).State(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]PublicOption{}
	for _, c := range st.Catalogue.Categories {
		for _, o := range c.Options {
			got[o.ID] = o
		}
	}
	want := map[string]PublicOption{
		"inline":   {ID: "inline", Name: "Inline", NoPictures: true},
		"portrait": {ID: "portrait", Name: "Portrait", AvatarPath: "/nexus/listings/1/cover"},
		"plain":    {ID: "plain", Name: "Plain", NoPictures: true},
		"own":      {ID: "own", Name: "Own", AvatarURL: "https://example.test/own.png"},
		"unknown":  {ID: "unknown", Name: "Unknown"},
		"panics":   {ID: "panics", Name: "Panics"},
		"unlinked": {ID: "unlinked", Name: "Unlinked"},
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got %+v, want %+v", id, got[id], w)
		}
	}
}

func TestRestartReachesAnAccountNeverOfferedOnboarding(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	user := uuid.New() // made before the deployment had onboarding: no state at all
	s := service(store, Config{}, staticSource(testCatalogue()), nil)

	st, err := s.State(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != "" || st.Catalogue != nil || !st.CanRestart {
		t.Fatalf("never offered: no chooser, but the starters can be picked from the personalities page: %+v", st)
	}
	if err := s.Restart(ctx, user); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.State(ctx, user); st.Status != "pending" || st.Catalogue == nil {
		t.Fatalf("restart opens the chooser: %+v", st)
	}
	if _, err := s.Choose(ctx, user, "pip"); err != nil {
		t.Fatalf("choose after restart: %v", err)
	}
}

func TestRestartNeedsACatalogue(t *testing.T) {
	store := newFakeStore()
	user := uuid.New()
	store.states[user] = &datastore.OnboardingState{Status: datastore.OnboardingSkipped}
	s := service(store, Config{Mode: ModeOff}, nil, nil)
	if err := s.Restart(context.Background(), user); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	if st, _ := s.State(context.Background(), user); st.CanRestart {
		t.Fatal("no catalogue, no restart")
	}
}

func TestScratchpadSeed(t *testing.T) {
	if ScratchpadSeed(nil, nil, nil) != "" {
		t.Fatal("no activities, no seed")
	}
	seed := ScratchpadSeed(&Catalogue{}, &Category{Label: "Learning"}, []string{"  Find  out\nwhat they know "})
	if !strings.Contains(seed, "came for: Learning.") || !strings.Contains(seed, "\n- Find out what they know\n") || !strings.HasSuffix(seed, "delete this whole section.") {
		t.Fatalf("seed %q", seed)
	}
	// The nudge toward the question tool is code, so a catalogue's own intro keeps it.
	custom := ScratchpadSeed(&Catalogue{ScratchpadIntro: "Custom intro."}, &Category{Label: "Learning"}, []string{"Find out what they know"})
	if !strings.Contains(custom, "Custom intro.") || !strings.Contains(custom, "ask_user") {
		t.Fatalf("custom intro dropped the ask_user nudge: %q", custom)
	}
}

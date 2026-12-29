package memorysave

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeStore keeps memories and pages in maps, keyed like the real datastore.
type fakeStore struct {
	memories []models.Memory
	pages    map[string]*models.AgentEntity
	// createErr, when set, is returned by CreateAgentEntity once (after running onCreate).
	createErr error
	onCreate  func()
	updateErr error
	getErr    error
	listErr   error
	// archived are the keys of pages an agent deleted.
	archived    map[string]bool
	archivedErr error
}

func newFakeStore() *fakeStore { return &fakeStore{pages: map[string]*models.AgentEntity{}} }

func (f *fakeStore) CreateMemory(_ context.Context, _ uuid.UUID, mem models.Memory, _ []float32, _ uuid.UUID) (*ent.Memory, error) {
	f.memories = append(f.memories, mem)
	return &ent.Memory{ID: uuid.New()}, nil
}

func (f *fakeStore) GetAgentEntity(_ context.Context, _, _ uuid.UUID, key string) (*models.AgentEntity, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	norm, err := models.NormalizeEntityKey(key)
	if err != nil {
		return nil, err
	}
	if e, ok := f.pages[norm]; ok {
		cp := *e
		return &cp, nil
	}
	return nil, datastore.ErrAgentEntityNotFound
}

func (f *fakeStore) CreateAgentEntity(_ context.Context, _ uuid.UUID, w models.AgentEntityWriter, key, body string) (*models.AgentEntity, error) {
	if f.onCreate != nil {
		f.onCreate()
		f.onCreate = nil
	}
	if err := f.createErr; err != nil {
		f.createErr = nil
		return nil, err
	}
	norm, err := models.NormalizeEntityKey(key)
	if err != nil {
		return nil, err
	}
	if _, ok := f.pages[norm]; ok {
		return nil, datastore.ErrAgentEntityExists
	}
	e := &models.AgentEntity{Key: norm, Title: models.EntityTitle(key), Body: body}
	if w.ChatID != uuid.Nil {
		id := w.ChatID
		e.LastChatID = &id
	}
	f.pages[norm] = e
	return e, nil
}

func (f *fakeStore) UpdateAgentEntity(_ context.Context, _ uuid.UUID, _ models.AgentEntityWriter, key string, change func(string) (string, error)) (*models.AgentEntity, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	norm, _ := models.NormalizeEntityKey(key)
	e, ok := f.pages[norm]
	if !ok {
		return nil, datastore.ErrAgentEntityNotFound
	}
	next, err := change(e.Body)
	if err != nil {
		return nil, err
	}
	if err := models.CheckEntityBody(next); err != nil {
		return nil, err
	}
	e.Body = next
	return e, nil
}

func (f *fakeStore) ListVisibleAgentEntities(_ context.Context, _, _ uuid.UUID, _ string, limit int) ([]*models.AgentEntity, int, error) {
	if f.listErr != nil {
		return nil, 0, f.listErr
	}
	var out []*models.AgentEntity
	for _, e := range f.pages {
		out = append(out, &models.AgentEntity{Key: e.Key, Title: e.Title})
	}
	return out, len(out), nil
}

func (f *fakeStore) HasArchivedAgentEntity(_ context.Context, _, _ uuid.UUID, key string) (bool, error) {
	return f.archived[key], f.archivedErr
}

func agentWritten(body string) *models.AgentEntity {
	chat := uuid.New()
	return &models.AgentEntity{Body: body, LastChatID: &chat}
}

func newTestService(store *fakeStore) *Service {
	return New(store, func(context.Context, string) ([]float32, error) { return []float32{0.1}, nil }, nil)
}

func baseRequest(content string, about ...string) Request {
	return Request{UserID: uuid.New(), ChatID: uuid.New(), PersonalityID: uuid.New(), Content: content, Scope: ScopeUser, About: about, Source: SourceAgentTool}
}

func TestSave_CreatesThenAppends(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(store)

	res, err := svc.Save(context.Background(), baseRequest("  Dana Lee prefers tea ", "Dana Lee"))
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, res.MemoryID)
	require.Equal(t, "Dana Lee prefers tea", res.Content)
	require.Equal(t, []Outcome{{Name: "Dana Lee", Action: ActionCreate, Written: "- Dana Lee prefers tea"}}, res.Entities)
	require.Equal(t, "- Dana Lee prefers tea", store.pages["dana lee"].Body)

	res, err = svc.Save(context.Background(), baseRequest("[[Dana Lee]] lives in Lisbon"))
	require.NoError(t, err)
	require.Equal(t, []Outcome{{Name: "Dana Lee", Action: ActionAppend, Written: "- Dana Lee lives in Lisbon"}}, res.Entities)
	require.Equal(t, "- Dana Lee prefers tea\n- Dana Lee lives in Lisbon", store.pages["dana lee"].Body)

	// Saving the same fact again keeps the memory (recall is unchanged) but leaves the page.
	res, err = svc.Save(context.Background(), baseRequest("Dana Lee lives in Lisbon", "Dana Lee"))
	require.NoError(t, err)
	require.Equal(t, ActionUnchanged, res.Entities[0].Action)
	require.Len(t, store.memories, 3)
}

func TestSave_ScopeAndGuards(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(store)

	req := baseRequest("Dana likes tea", "Dana")
	req.Sandboxed = true
	res, err := svc.Save(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, ScopeChat, res.Scope, "a sandbox saves thread-scoped memories only")
	require.Equal(t, NoEntitiesSandboxed, res.Note)
	require.Empty(t, store.pages)

	req = baseRequest("Dana likes tea", "Dana")
	req.Scope = "Everywhere"
	res, err = svc.Save(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, ScopeChat, res.Scope, "an unknown scope is saved as Chat")
	require.Equal(t, NoEntitiesChatScope, res.Note)

	req = baseRequest("Dana likes tea", "Dana")
	req.Origin = models.MemoryOrigin{Provenance: models.MemoryProvenanceExternal, Speaker: "bob"}
	res, err = svc.Save(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, NoEntitiesExternal, res.Note)
	require.Equal(t, models.MemoryProvenanceExternal, store.memories[len(store.memories)-1].Provenance)
	require.Empty(t, store.pages)
}

func TestSave_UserCuratedPageUntouched(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.pages["dana"] = &models.AgentEntity{Body: "My sister."}
	res, err := newTestService(store).Save(context.Background(), baseRequest("Dana moved to Lisbon", "Dana"))
	require.NoError(t, err)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionSkip, Reason: ReasonUserCurated}}, res.Entities)
	require.Equal(t, "My sister.", store.pages["dana"].Body)
}

// A page created by someone else between the read and the write turns the create into an
// append, unless that page is the user's.
func TestSave_CreateRaceBecomesAppend(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		page     *models.AgentEntity
		want     Outcome
		wantBody string
	}{
		{name: "agent page appears", page: agentWritten("- Lives in Lisbon"), want: Outcome{Name: "Dana", Action: ActionAppend, Written: "- Dana likes tea"}, wantBody: "- Lives in Lisbon\n- Dana likes tea"},
		{name: "user page appears", page: &models.AgentEntity{Body: "Mine."}, want: Outcome{Name: "Dana", Action: ActionSkip, Reason: ReasonUserCurated}, wantBody: "Mine."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newFakeStore()
			store.onCreate = func() { store.pages["dana"] = tc.page }
			res, err := newTestService(store).Save(context.Background(), baseRequest("Dana likes tea", "Dana"))
			require.NoError(t, err)
			require.Equal(t, []Outcome{tc.want}, res.Entities)
			require.Equal(t, tc.wantBody, store.pages["dana"].Body)
		})
	}
}

// A page that cannot be written never fails the save: the memory is stored.
func TestSave_PageFailureKeepsMemory(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.pages["dana"] = agentWritten("- Lives in Lisbon")
	store.updateErr = errors.New("db down")
	res, err := newTestService(store).Save(context.Background(), baseRequest("Dana likes tea", "Dana"))
	require.NoError(t, err)
	require.Len(t, store.memories, 1)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionSkip, Reason: ReasonWriteFailed}}, res.Entities)

	store = newFakeStore()
	store.getErr = errors.New("db down")
	res, err = newTestService(store).Save(context.Background(), baseRequest("Dana likes tea", "Dana"))
	require.NoError(t, err)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionSkip, Reason: ReasonWriteFailed}}, res.Entities)
	require.Empty(t, store.pages, "an unreadable page is not overwritten by a create")
}

func TestSave_ErrorsAreAboutTheMemory(t *testing.T) {
	t.Parallel()
	_, err := newTestService(newFakeStore()).Save(context.Background(), baseRequest("   "))
	require.ErrorIs(t, err, ErrEmptyContent)

	svc := New(newFakeStore(), func(context.Context, string) ([]float32, error) { return nil, errors.New("no embeddings") }, nil)
	_, err = svc.Save(context.Background(), baseRequest("Dana likes tea", "Dana"))
	require.ErrorContains(t, err, "embedding")
}

// The extraction loop stores its own memories and only files facts under pages.
func TestFileUnderEntities_NoMemory(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := New(store, nil, nil)
	req := baseRequest("Dana likes tea", "Dana")
	req.Source = SourceExtraction
	outcomes, note, err := svc.FileUnderEntities(context.Background(), req)
	require.NoError(t, err)
	require.Empty(t, note)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionCreate, Written: "- Dana likes tea"}}, outcomes)
	require.Empty(t, store.memories)

	_, note, err = svc.FileUnderEntities(context.Background(), baseRequest("Today we met [[Dana]]"))
	require.NoError(t, err)
	require.Equal(t, NoEntitiesLogEntry, note)
}

func TestPreview_WritesNothing(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.pages["dana"] = agentWritten("- Lives in Lisbon")
	plan := New(store, nil, nil).Preview(context.Background(), baseRequest("Dana likes tea", "Dana", "Alex"))
	require.Len(t, plan.Subjects, 2)
	require.Equal(t, ActionAppend, plan.Subjects[0].Action)
	require.Equal(t, ActionCreate, plan.Subjects[1].Action)
	require.Equal(t, "- Lives in Lisbon", store.pages["dana"].Body)
	require.Len(t, store.pages, 1)
	require.Empty(t, store.memories)
}

func TestSave_UserAndAssistantKeptOffPages(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	svc := newTestService(store)

	req := baseRequest("Sam prefers blunt code reviews", "Sam")
	req.UserName, req.AssistantName = "Sam", "Wren"
	res, err := svc.Save(context.Background(), req)
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, res.MemoryID, "the memory is saved")
	require.Empty(t, res.Entities)
	require.Equal(t, NoEntitiesSelf, res.Note)
	require.Empty(t, store.pages)

	req = baseRequest("[[Sam]] and [[Wren]] planned [[Project Orchard]]'s launch", "me")
	req.UserName, req.AssistantName = "Sam", "Wren"
	res, err = svc.Save(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, []Outcome{
		{Name: "Project Orchard", Action: ActionCreate, Written: "- [[Sam]] and [[Wren]] planned Project Orchard's launch"},
		{Name: "me", Action: ActionSkip, Reason: ReasonSelf},
		{Name: "Sam", Action: ActionSkip, Reason: ReasonSelf},
		{Name: "Wren", Action: ActionSkip, Reason: ReasonSelf},
	}, res.Entities)
	require.Len(t, store.pages, 1)
	require.Contains(t, store.pages, "project orchard")
	require.Len(t, store.memories, 2)
}

func TestSave_LinksToKnownPages(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.pages["alex rivera"] = agentWritten("- Alex is Dana's brother")
	store.pages["alex rivera"].Key, store.pages["alex rivera"].Title = "alex rivera", "Alex Rivera"
	svc := newTestService(store)

	res, err := svc.Save(context.Background(), baseRequest("Dana moved to Lisbon with Alex Rivera", "Dana"))
	require.NoError(t, err)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionCreate, Written: "- Dana moved to Lisbon with [[Alex Rivera]]"}}, res.Entities)
	require.Equal(t, "- Dana moved to Lisbon with [[Alex Rivera]]", store.pages["dana"].Body)
	require.Equal(t, "Dana moved to Lisbon with Alex Rivera", store.memories[0].Content, "the memory itself is stored as written")
}

func TestSave_ListFailureSavesWithoutLinks(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.listErr = errors.New("db down")
	svc := newTestService(store)

	res, err := svc.Save(context.Background(), baseRequest("Dana moved to Lisbon with Alex Rivera", "Dana"))
	require.NoError(t, err)
	require.Equal(t, ActionCreate, res.Entities[0].Action)
	require.Equal(t, "- Dana moved to Lisbon with Alex Rivera", store.pages["dana"].Body)
}

// A checkpoint runs unattended, so it never makes a page again that an agent deleted. An agent's own
// save still does: it is someone talking about the subject now.
func TestFileUnderEntities_DeletedPageStaysDeletedForExtraction(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.archived = map[string]bool{"dana": true}
	svc := newTestService(store)

	req := baseRequest("Dana and Alex moved to Lisbon", "Dana", "Alex")
	req.Source = SourceExtraction
	got, note, err := svc.FileUnderEntities(context.Background(), req)
	require.NoError(t, err)
	require.Empty(t, note)
	require.Len(t, got, 2)
	require.Equal(t, Outcome{Name: "Dana", Action: ActionSkip, Reason: ReasonDeleted}, got[0])
	require.Equal(t, ActionCreate, got[1].Action, "the other subject is filed as usual")
	require.NotContains(t, store.pages, "dana")

	req.Source = SourceAgentTool
	got, _, err = svc.FileUnderEntities(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, ActionCreate, got[0].Action, "create_memory makes the page again, as before")

	// Once there is a live page again, checkpoints add to it: the old archived copy does not matter.
	req.Source, req.Content = SourceExtraction, "Dana works at the harbour"
	got, _, err = svc.FileUnderEntities(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, ActionAppend, got[0].Action)
}

// When the archive cannot be read, the page is skipped rather than possibly brought back.
func TestFileUnderEntities_ArchiveCheckFailureSkipsThePage(t *testing.T) {
	t.Parallel()
	store := newFakeStore()
	store.archivedErr = errors.New("db down")
	req := baseRequest("Dana moved to Lisbon", "Dana")
	req.Source = SourceExtraction
	got, _, err := newTestService(store).FileUnderEntities(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, []Outcome{{Name: "Dana", Action: ActionSkip, Reason: ReasonWriteFailed}}, got)
	require.Empty(t, store.pages)
}

func TestSaveStoresTheConfidenceOrTheDefault(t *testing.T) {
	for given, want := range map[models.MemoryConfidence]float64{
		"":                          models.DefaultMemoryConfidence,
		models.MemoryConfidenceLow:  0.3,
		models.MemoryConfidenceHigh: 0.9,
	} {
		store := newFakeStore()
		_, err := newTestService(store).Save(context.Background(), Request{UserID: uuid.New(), Content: "Likes tea", Scope: ScopeUser, Confidence: given})
		require.NoError(t, err)
		require.Len(t, store.memories, 1)
		require.InDelta(t, want, store.memories[0].Confidence, 1e-9)
	}
}

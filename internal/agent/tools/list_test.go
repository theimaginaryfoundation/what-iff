package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// ListFileAttachmentsInChatScope mirrors the datastore: files uploaded to the chat, plus the
// personality's documents when a personality id is given.
func (f *fakeListStore) ListFileAttachmentsInChatScope(_ context.Context, _, chatID uuid.UUID, personalityID *uuid.UUID, _ int) ([]*models.FileAttachment, error) {
	var out []*models.FileAttachment
	for _, fa := range f.files {
		if (fa.ChatID != nil && *fa.ChatID == chatID) || (personalityID != nil && fa.PersonalityID != nil && *fa.PersonalityID == *personalityID) {
			out = append(out, fa)
		}
	}
	return out, nil
}

type fakeListStore struct {
	modelsList []*models.Model
	pers       []*models.Personality
	rituals    []*models.Ritual
	files      []*models.FileAttachment
	filesTotal int
	chats      []*models.Chat
	jobs       []*models.AgentJob
	mcp        []*models.MCPServer
	loadedMCP  map[uuid.UUID][]string

	// captured inputs
	lastFileFilters models.FileAttachmentFilters
	lastChatFilters models.ChatFilters
	lastJobFilters  models.AgentJobFilters
	lastPageNum     int
	lastPageSize    int
	lastMCPChatID   uuid.UUID
}

func (f *fakeListStore) ListModels(_ context.Context) ([]*models.Model, error) {
	return f.modelsList, nil
}
func (f *fakeListStore) ListPersonalities(_ context.Context, _ uuid.UUID, pageNum, pageSize int, _ models.PersonalityFilters) (*models.PaginatedResponse, error) {
	f.lastPageNum, f.lastPageSize = pageNum, pageSize
	return paginatePage(toAny(f.pers), pageNum, pageSize), nil
}
func (f *fakeListStore) ListRituals(_ context.Context, _ uuid.UUID, pageNum, pageSize int, _ models.RitualFilters) (*models.PaginatedResponse, error) {
	f.lastPageNum, f.lastPageSize = pageNum, pageSize
	return paginatePage(toAny(f.rituals), pageNum, pageSize), nil
}
func (f *fakeListStore) CountSkillFiles(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]int, error) {
	return map[uuid.UUID]int{}, nil
}
func (f *fakeListStore) ListFileAttachments(_ context.Context, _ uuid.UUID, pageNum, pageSize int, filters models.FileAttachmentFilters) (*models.PaginatedResponse, error) {
	f.lastFileFilters = filters
	f.lastPageNum, f.lastPageSize = pageNum, pageSize
	res := paginatePage(toAny(f.files), pageNum, pageSize)
	if f.filesTotal > 0 {
		res.TotalCount = f.filesTotal
	}
	return res, nil
}
func (f *fakeListStore) ListChats(_ context.Context, _ uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error) {
	f.lastChatFilters = filters
	f.lastPageNum, f.lastPageSize = pageNum, pageSize
	chats := f.chats
	if filters.HasMessages != nil && *filters.HasMessages {
		filtered := make([]*models.Chat, 0, len(chats))
		for _, c := range chats {
			if c != nil && c.LastMessageTime != nil {
				filtered = append(filtered, c)
			}
		}
		chats = filtered
	}
	return paginatePage(toAny(chats), pageNum, pageSize), nil
}
func (f *fakeListStore) ListAgentJobs(_ context.Context, _ uuid.UUID, pageNum, pageSize int, filters models.AgentJobFilters) (*models.PaginatedResponse, error) {
	f.lastJobFilters = filters
	f.lastPageNum, f.lastPageSize = pageNum, pageSize
	return paginatePage(toAny(f.jobs), pageNum, pageSize), nil
}
func (f *fakeListStore) GetAgentJob(_ context.Context, _, id uuid.UUID) (*models.AgentJob, error) {
	for _, j := range f.jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return nil, datastore.ErrAgentJobNotFound
}
func (f *fakeListStore) ListChatMCPServers(_ context.Context, _, chatID uuid.UUID) ([]*models.MCPServer, error) {
	f.lastMCPChatID = chatID
	return f.mcp, nil
}
func (f *fakeListStore) ListChatMCPLoadedTools(_ context.Context, _, _ uuid.UUID) (map[uuid.UUID][]string, error) {
	if f.loadedMCP == nil {
		return map[uuid.UUID][]string{}, nil
	}
	return f.loadedMCP, nil
}

func toAny[T any](in []T) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func paginatePage(items []any, pageNum, pageSize int) *models.PaginatedResponse {
	if pageNum < 1 {
		pageNum = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	total := len(items)
	start := (pageNum - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return &models.PaginatedResponse{
		Results:    items[start:end],
		TotalCount: total,
		Page:       pageNum,
	}
}

func newTestListTool(store listStore) *ListTool {
	return &ListTool{store: store, logger: zap.NewNop()}
}

type fakeMCPDiscoverer struct {
	out mcpclient.DiscoveryResult
	err error
}

func (f fakeMCPDiscoverer) DiscoverTools(_ context.Context, _ uuid.UUID, _ []*models.MCPServer) (mcpclient.DiscoveryResult, error) {
	return f.out, f.err
}

func listTestChat() *models.Chat {
	return &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: uuid.New()}
}

func decodeList(t *testing.T, out string) listResult {
	t.Helper()
	var res listResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("failed to decode list result: %v (%s)", err, out)
	}
	return res
}

func runList(t *testing.T, tool *ListTool, args string) listResult {
	t.Helper()
	out, err := tool.List(context.Background(), listTestChat(), []byte(args))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return decodeList(t, out)
}

func TestListRequiresKind(t *testing.T) {
	res := runList(t, newTestListTool(&fakeListStore{}), `{}`)
	if res.Error == "" {
		t.Fatal("expected error when kind is omitted")
	}
}

func TestListUnknownKind(t *testing.T) {
	res := runList(t, newTestListTool(&fakeListStore{}), `{"kind":"widgets"}`)
	if res.Error == "" {
		t.Fatal("expected error for unknown kind")
	}
}

func TestListModels(t *testing.T) {
	store := &fakeListStore{modelsList: []*models.Model{
		{ID: uuid.New(), Name: "opus", DisplayName: "Opus", Provider: "anthropic", ToolSupport: true},
	}}
	res := runList(t, newTestListTool(store), `{"kind":"models"}`)
	if res.Kind != listKindModels || res.Count != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Items[0].Name != "Opus" || res.Items[0].Provider != "anthropic" || res.Items[0].ToolSupport == nil || !*res.Items[0].ToolSupport {
		t.Fatalf("unexpected model item: %+v", res.Items[0])
	}
}

func TestListFilesAppliesFileTypeAndScope(t *testing.T) {
	chat := listTestChat()
	store := &fakeListStore{
		files:      []*models.FileAttachment{{ID: uuid.New(), Name: "cat.png", FileType: "image/png"}},
		filesTotal: 12,
	}
	tool := newTestListTool(store)

	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"files","file_type":"image","scope":"personality","limit":5}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	if res.Count != 1 || res.Items[0].FileType != "image/png" {
		t.Fatalf("unexpected file item: %+v", res)
	}
	// file_type propagated to the datastore filter.
	if store.lastFileFilters.FileType == nil || *store.lastFileFilters.FileType != "image" {
		t.Fatalf("expected file_type filter 'image', got %+v", store.lastFileFilters.FileType)
	}
	// personality scope -> PersonalityID set + DocsOnly.
	if store.lastFileFilters.PersonalityID == nil || *store.lastFileFilters.PersonalityID != chat.PersonalityID {
		t.Fatalf("expected personality scope to set PersonalityID, got %+v", store.lastFileFilters.PersonalityID)
	}
	if store.lastFileFilters.DocsOnly == nil || !*store.lastFileFilters.DocsOnly {
		t.Fatalf("expected DocsOnly for personality scope")
	}
	if store.lastPageNum != 1 || store.lastPageSize != 5 {
		t.Fatalf("expected page=1 limit=5, got page=%d size=%d", store.lastPageNum, store.lastPageSize)
	}
	// truncation note + has_more when TotalCount exceeds returned.
	if res.Note == "" || !res.HasMore || res.TotalCount != 12 || res.Page != 1 {
		t.Fatalf("expected truncation pagination metadata, got %+v", res)
	}
}

func TestListFilesConversationScope(t *testing.T) {
	store := &fakeListStore{files: []*models.FileAttachment{{ID: uuid.New(), Name: "doc.pdf", FileType: "application/pdf"}}}
	tool := newTestListTool(store)
	_, err := tool.List(context.Background(), listTestChat(), []byte(`{"kind":"files","scope":"conversation"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.lastFileFilters.GlobalOnly == nil || !*store.lastFileFilters.GlobalOnly {
		t.Fatalf("expected GlobalOnly for conversation scope, got %+v", store.lastFileFilters.GlobalOnly)
	}
}

func TestNormalizeFileScopeAcceptsThreadAlias(t *testing.T) {
	if got := normalizeFileScope(listFileScopeThreadAlias); got != listFileScopeConversation {
		t.Fatalf("thread alias normalized to %q, want %q", got, listFileScopeConversation)
	}
}

func TestListConversationsPagination(t *testing.T) {
	now := time.Now()
	chats := make([]*models.Chat, 0, 5)
	for i := 0; i < 5; i++ {
		chats = append(chats, &models.Chat{ID: uuid.New(), Name: "c", LastMessageTime: &now})
	}
	store := &fakeListStore{chats: chats}
	res := runList(t, newTestListTool(store), `{"kind":"conversations","limit":2,"page":2}`)
	if store.lastPageNum != 2 || store.lastPageSize != 2 {
		t.Fatalf("expected page=2 limit=2 passed to store, got page=%d size=%d", store.lastPageNum, store.lastPageSize)
	}
	if res.Count != 2 || res.Page != 2 || res.TotalCount != 5 || !res.HasMore {
		t.Fatalf("unexpected page 2 result: %+v", res)
	}
	if res.Note == "" || !strings.Contains(res.Note, "page=3") {
		t.Fatalf("expected note pointing at page=3, got %q", res.Note)
	}

	last := runList(t, newTestListTool(store), `{"kind":"conversations","limit":2,"page":3}`)
	if last.Count != 1 || last.HasMore {
		t.Fatalf("expected final page without has_more: %+v", last)
	}
}

func TestListJobsDefaultsToActive(t *testing.T) {
	title := "daily standup"
	next := time.Now().Add(24 * time.Hour)
	store := &fakeListStore{jobs: []*models.AgentJob{
		{ID: uuid.New(), Title: &title, Status: models.AgentJobStatusActive, ScheduleInput: "every day at 9am", NextRunAt: &next},
	}}
	tool := newTestListTool(store)

	// Default: active-only filter applied.
	out, _ := tool.List(context.Background(), listTestChat(), []byte(`{"kind":"jobs"}`))
	res := decodeList(t, out)
	if store.lastJobFilters.Status == nil || *store.lastJobFilters.Status != models.AgentJobStatusActive {
		t.Fatalf("expected active status filter by default, got %+v", store.lastJobFilters.Status)
	}
	if res.Items[0].Name != title || res.Items[0].NextRuntime == "" {
		t.Fatalf("unexpected job item: %+v", res.Items[0])
	}

	// include_completed drops the status filter.
	_, _ = tool.List(context.Background(), listTestChat(), []byte(`{"kind":"jobs","include_completed":true}`))
	if store.lastJobFilters.Status != nil {
		t.Fatalf("expected no status filter with include_completed, got %+v", store.lastJobFilters.Status)
	}
}

func TestListJobsOmitsNextRunWhenTerminal(t *testing.T) {
	title := "one-shot"
	staleNext := time.Now().Add(5 * time.Minute)
	store := &fakeListStore{jobs: []*models.AgentJob{
		{ID: uuid.New(), Title: &title, Status: models.AgentJobStatusComplete, ScheduleInput: "in 5 minutes", NextRunAt: &staleNext},
	}}
	res := runList(t, newTestListTool(store), `{"kind":"jobs","include_completed":true}`)
	if res.Count != 1 {
		t.Fatalf("expected 1 job, got %+v", res)
	}
	if res.Items[0].NextRuntime != "" {
		t.Fatalf("expected no next_runtime for completed job, got %q", res.Items[0].NextRuntime)
	}
	if res.Items[0].Status != string(models.AgentJobStatusComplete) {
		t.Fatalf("unexpected status: %+v", res.Items[0])
	}
}

// A job row carries enough to find the job to change (schedule, thread, the start of the prompt),
// and the note says where to read a prompt in full.
func TestListJobsShowsSchedulePromptPreviewAndThread(t *testing.T) {
	title := "check-in"
	thread := uuid.New()
	prompt := "  " + strings.Repeat("é", listJobPromptRunes+50) + "  "
	store := &fakeListStore{jobs: []*models.AgentJob{
		{ID: uuid.New(), Title: &title, Status: models.AgentJobStatusActive, ScheduleInput: "every day at 8am", Prompt: prompt, ChatID: &thread},
	}}
	res := runList(t, newTestListTool(store), `{"kind":"jobs"}`)
	if res.Count != 1 {
		t.Fatalf("expected 1 job, got %+v", res)
	}
	item := res.Items[0]
	if item.Schedule != "every day at 8am" || item.ThreadID != thread.String() {
		t.Fatalf("schedule/thread missing: %+v", item)
	}
	if !strings.HasPrefix(item.Description, "é") || utf8.RuneCountInString(item.Description) > listJobPromptRunes+1 {
		t.Fatalf("prompt preview should be trimmed and cut to %d runes, got %q", listJobPromptRunes, item.Description)
	}
	if !strings.Contains(res.Note, "job's id as filter") {
		t.Fatalf("note should say how to read a prompt in full: %q", res.Note)
	}
}

// A job id as the filter reads that one job in full, whatever its status: the whole prompt (rows
// only show its start), its model and skills.
func TestListJobsByIDReadsTheWholeJob(t *testing.T) {
	title := "check-in"
	model, skillA, skillB := uuid.New(), uuid.New(), uuid.New()
	prompt := strings.Repeat("Ask about sleep, dreams and the journal. ", 20)
	paused := &models.AgentJob{
		ID: uuid.New(), Title: &title, Status: models.AgentJobStatusPaused, ScheduleInput: "every day at 8am",
		Prompt: prompt, ModelID: &model, Rituals: []*models.Ritual{{ID: skillB}, {ID: skillA}},
	}
	store := &fakeListStore{jobs: []*models.AgentJob{paused, {ID: uuid.New(), Status: models.AgentJobStatusActive}}}

	res := runList(t, newTestListTool(store), fmt.Sprintf(`{"kind":"jobs","filter":" %s "}`, paused.ID))

	if res.Count != 1 {
		t.Fatalf("expected just the one job, got %+v", res)
	}
	item := res.Items[0]
	if item.Description != strings.TrimSpace(prompt) {
		t.Fatalf("expected the whole prompt, got %d runes", utf8.RuneCountInString(item.Description))
	}
	if item.Status != string(models.AgentJobStatusPaused) || item.ModelID != model.String() {
		t.Fatalf("a paused job is read too, with its model: %+v", item)
	}
	want := []string{skillA.String(), skillB.String()}
	sort.Strings(want)
	if strings.Join(item.SkillIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("skills: got %v want %v", item.SkillIDs, want)
	}
	if store.lastJobFilters.Query != nil {
		t.Fatal("an id is a lookup, not a text search")
	}

	res = runList(t, newTestListTool(store), fmt.Sprintf(`{"kind":"jobs","filter":%q}`, uuid.New()))
	if res.Count != 0 || !strings.Contains(res.Note, "No job has that id") || res.Error != "" {
		t.Fatalf("an unknown id is an empty result with a note: %+v", res)
	}
}

func TestListConversations(t *testing.T) {
	now := time.Now()
	archived := true
	store := &fakeListStore{chats: []*models.Chat{
		{ID: uuid.New(), Name: "empty shell"},                                          // no LastMessageTime → hidden
		{ID: uuid.New(), Name: "planning", LastMessageTime: &now, Archived: &archived}, // real conversation
	}}
	res := runList(t, newTestListTool(store), `{"kind":"conversations"}`)
	if store.lastChatFilters.HasMessages == nil || !*store.lastChatFilters.HasMessages {
		t.Fatalf("expected HasMessages=true filter, got %+v", store.lastChatFilters.HasMessages)
	}
	if !store.lastChatFilters.IncludeArchived {
		t.Fatal("expected conversations list to include archived threads")
	}
	if res.Items[0].Archived == nil || !*res.Items[0].Archived {
		t.Fatalf("expected archived state on the conversation item, got %+v", res.Items[0])
	}
	if res.Kind != listKindConversations || res.Count != 1 || res.Items[0].Name != "planning" {
		t.Fatalf("unexpected conversations result: %+v", res)
	}
	if res.Items[0].UpdatedAt == "" {
		t.Fatalf("expected updated_at from LastMessageTime")
	}
}

func TestListWhitespaceOnlyFilterIgnored(t *testing.T) {
	now := time.Now()
	title := "job"
	store := &fakeListStore{
		files: []*models.FileAttachment{{ID: uuid.New(), Name: "a.png", FileType: "image/png"}},
		chats: []*models.Chat{{ID: uuid.New(), Name: "planning", LastMessageTime: &now}},
		jobs:  []*models.AgentJob{{ID: uuid.New(), Title: &title, Status: models.AgentJobStatusActive}},
	}
	tool := newTestListTool(store)

	for _, args := range []string{
		`{"kind":"files","filter":"   "}`,
		`{"kind":"conversations","filter":"\t\n"}`,
		`{"kind":"jobs","filter":" "}`,
	} {
		if _, err := tool.List(context.Background(), listTestChat(), []byte(args)); err != nil {
			t.Fatalf("unexpected error for %s: %v", args, err)
		}
	}
	if store.lastFileFilters.Name != nil {
		t.Fatalf("whitespace filter must not set file Name, got %q", *store.lastFileFilters.Name)
	}
	if store.lastChatFilters.Query != nil {
		t.Fatalf("whitespace filter must not set chat Query, got %q", *store.lastChatFilters.Query)
	}
	if store.lastJobFilters.Query != nil {
		t.Fatalf("whitespace filter must not set job Query, got %q", *store.lastJobFilters.Query)
	}
}

func TestListMCPServersScopedToChat(t *testing.T) {
	chat := listTestChat()
	store := &fakeListStore{mcp: []*models.MCPServer{
		{ID: uuid.New(), Name: "github", ServerURL: "https://mcp.example", Status: models.MCPServerStatusInvalid, StatusReason: "401 upstream"},
	}}
	tool := newTestListTool(store)
	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.lastMCPChatID != chat.ID {
		t.Fatalf("expected MCP listing scoped to current chat %s, got %s", chat.ID, store.lastMCPChatID)
	}
	res := decodeList(t, out)
	if res.Items[0].Status != models.MCPServerStatusInvalid || res.Items[0].URL != "https://mcp.example" {
		t.Fatalf("unexpected mcp item: %+v", res.Items[0])
	}
	if res.Items[0].StatusDetail == "" {
		t.Fatalf("expected agent-friendly status detail, got %+v", res.Items[0])
	}
	if res.Error == "" {
		t.Fatalf("expected top-level tool error when all MCP discovery fails, got %+v", res)
	}
}

// A connector reached only through an active skill is not attached to the thread, so the plain
// store query would miss it; the agent's scope resolver supplies it instead.
func TestListMCPServers_UsesInScopeResolverWhenGiven(t *testing.T) {
	chat := listTestChat()
	attached := &models.MCPServer{ID: uuid.New(), Name: "attached", ServerURL: "https://a.example", Status: models.MCPServerStatusActive}
	skillOnly := &models.MCPServer{ID: uuid.New(), Name: "skill-only", ServerURL: "https://s.example", Status: models.MCPServerStatusActive}
	store := &fakeListStore{
		mcp:       []*models.MCPServer{attached},
		loadedMCP: map[uuid.UUID][]string{skillOnly.ID: {"mcp__skill__go"}},
	}
	tool := newTestListTool(store)
	tool.SetMCPDiscoverer(fakeMCPDiscoverer{out: mcpclient.DiscoveryResult{Tools: []mcpclient.ConnectorTool{
		{ConnectorID: skillOnly.ID, FullName: "mcp__skill__go"},
	}}})

	out, err := tool.ListInMCPScope(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`), func(context.Context) ([]*models.MCPServer, error) {
		return []*models.MCPServer{attached, skillOnly}, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.lastMCPChatID != uuid.Nil {
		t.Fatalf("expected the resolver, not the thread-attached store query, to supply servers")
	}
	res := decodeList(t, out)
	if res.Count != 2 {
		t.Fatalf("expected both the attached and skill-only connector, got %+v", res.Items)
	}
	var found bool
	for _, it := range res.Items {
		if it.ID == skillOnly.ID.String() {
			found = true
			if len(it.MCPTools) != 1 || len(it.LoadedTools) != 1 {
				t.Fatalf("expected the skill-only connector's tools and loaded state, got %+v", it)
			}
		}
	}
	if !found {
		t.Fatalf("skill-only connector missing from %+v", res.Items)
	}

	// Without a resolver the listing stays thread-attached only.
	out, err = tool.List(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res := decodeList(t, out); res.Count != 1 {
		t.Fatalf("expected only the attached connector without a resolver, got %+v", res.Items)
	}
}

func TestListMCPServers_PartialDiscoveryFailureAddsNoteNotError(t *testing.T) {
	chat := listTestChat()
	store := &fakeListStore{mcp: []*models.MCPServer{
		{ID: uuid.New(), Name: "healthy", ServerURL: "https://ok.example", Status: models.MCPServerStatusActive},
		{ID: uuid.New(), Name: "broken", ServerURL: "https://bad.example", Status: models.MCPServerStatusInvalid},
	}}
	tool := newTestListTool(store)
	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	if res.Error != "" {
		t.Fatalf("expected no top-level error when at least one MCP is healthy, got %+v", res)
	}
	if !strings.Contains(res.Note, "unavailable for MCP tool discovery") {
		t.Fatalf("expected partial-failure note, got %q", res.Note)
	}
}

func TestListMCPServers_IncludesDiscoverableAndLoadedTools(t *testing.T) {
	chat := listTestChat()
	serverID := uuid.New()
	store := &fakeListStore{
		mcp: []*models.MCPServer{
			{ID: serverID, Name: "jira", ServerURL: "https://jira.example/mcp", Status: models.MCPServerStatusActive},
		},
		loadedMCP: map[uuid.UUID][]string{
			serverID: {"mcp__jira__get_issue"},
		},
	}
	tool := newTestListTool(store)
	tool.SetMCPDiscoverer(fakeMCPDiscoverer{
		out: mcpclient.DiscoveryResult{
			Tools: []mcpclient.ConnectorTool{
				{ConnectorID: serverID, FullName: "mcp__jira__get_issue"},
				{ConnectorID: serverID, FullName: "mcp__jira__search_issues"},
			},
		},
	})
	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	requireContains := func(items []string, want string) {
		t.Helper()
		for _, item := range items {
			if item == want {
				return
			}
		}
		t.Fatalf("expected %q in %+v", want, items)
	}
	requireContains(res.Items[0].MCPTools, "mcp__jira__search_issues")
	requireContains(res.Items[0].LoadedTools, "mcp__jira__get_issue")
}

func TestListMCPServers_DiscoveryErrorWithPartialToolsStillReturnsInventory(t *testing.T) {
	chat := listTestChat()
	serverID := uuid.New()
	store := &fakeListStore{
		mcp: []*models.MCPServer{
			{ID: serverID, Name: "jira", ServerURL: "https://jira.example/mcp", Status: models.MCPServerStatusActive},
		},
	}
	tool := newTestListTool(store)
	tool.SetMCPDiscoverer(fakeMCPDiscoverer{
		out: mcpclient.DiscoveryResult{
			Tools: []mcpclient.ConnectorTool{
				{ConnectorID: serverID, FullName: "mcp__jira__search_issues"},
			},
			Errors: map[uuid.UUID]string{serverID: "temporary timeout"},
		},
		err: errors.New("mcp tool discovery failed for all eligible connectors"),
	})
	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	if len(res.Items) != 1 || len(res.Items[0].MCPTools) != 1 {
		t.Fatalf("expected one discoverable tool despite discovery error, got %+v", res)
	}
	if !strings.Contains(res.Note, "load_tools") {
		t.Fatalf("expected MCP lifecycle guidance note, got %q", res.Note)
	}
}

func TestListPersonalities(t *testing.T) {
	now := time.Now()
	store := &fakeListStore{pers: []*models.Personality{
		{ID: uuid.New(), Name: "Ada", UpdatedAt: now},
	}}
	res := runList(t, newTestListTool(store), `{"kind":"personalities"}`)
	if res.Kind != listKindPersonalities || res.Count != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Items[0].Name != "Ada" || res.Items[0].UpdatedAt == "" {
		t.Fatalf("unexpected personality item: %+v", res.Items[0])
	}
	if store.lastPageNum != 1 {
		t.Fatalf("expected default page 1, got %d", store.lastPageNum)
	}
}

func TestListPersonalitiesStoreError(t *testing.T) {
	store := &erroringListStore{}
	res := runList(t, newTestListTool(store), `{"kind":"personalities"}`)
	if res.Error == "" {
		t.Fatalf("expected error from store failure, got %+v", res)
	}
}

func TestListSkills(t *testing.T) {
	store := &fakeListStore{rituals: []*models.Ritual{
		{ID: uuid.New(), Name: "Standup", Description: "daily sync"},
	}}
	res := runList(t, newTestListTool(store), `{"kind":"skills"}`)
	if res.Kind != listKindSkills || res.Count != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Items[0].Name != "Standup" || res.Items[0].Description != "daily sync" {
		t.Fatalf("unexpected skill item: %+v", res.Items[0])
	}
}

func TestListSkillsStoreError(t *testing.T) {
	store := &erroringListStore{}
	res := runList(t, newTestListTool(store), `{"kind":"skills"}`)
	if res.Error == "" {
		t.Fatalf("expected error from store failure, got %+v", res)
	}
}

// erroringListStore fails every call, for exercising the fail() paths of each listX helper.
type erroringListStore struct{}

var errListStoreBoom = errors.New("boom")

func (e *erroringListStore) GetAgentJob(_ context.Context, _, _ uuid.UUID) (*models.AgentJob, error) {
	return nil, errListStoreBoom
}

func (e *erroringListStore) ListFileAttachmentsInChatScope(_ context.Context, _, _ uuid.UUID, _ *uuid.UUID, _ int) ([]*models.FileAttachment, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListModels(_ context.Context) ([]*models.Model, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListPersonalities(_ context.Context, _ uuid.UUID, _, _ int, _ models.PersonalityFilters) (*models.PaginatedResponse, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListRituals(_ context.Context, _ uuid.UUID, _, _ int, _ models.RitualFilters) (*models.PaginatedResponse, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) CountSkillFiles(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]int, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListFileAttachments(_ context.Context, _ uuid.UUID, _, _ int, _ models.FileAttachmentFilters) (*models.PaginatedResponse, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListChats(_ context.Context, _ uuid.UUID, _, _ int, _ models.ChatFilters) (*models.PaginatedResponse, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListAgentJobs(_ context.Context, _ uuid.UUID, _, _ int, _ models.AgentJobFilters) (*models.PaginatedResponse, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListChatMCPServers(_ context.Context, _, _ uuid.UUID) ([]*models.MCPServer, error) {
	return nil, errListStoreBoom
}
func (e *erroringListStore) ListChatMCPLoadedTools(_ context.Context, _, _ uuid.UUID) (map[uuid.UUID][]string, error) {
	return nil, errListStoreBoom
}

func TestListFilesPersonalityScopeWithoutPersonality(t *testing.T) {
	store := &fakeListStore{}
	tool := newTestListTool(store)
	// Chat with no personality -> personality scope yields a note, not a bogus filter.
	chat := &models.Chat{ID: uuid.New(), UserID: uuid.New()} // PersonalityID zero
	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"files","scope":"personality"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	if res.Count != 0 || res.Note == "" {
		t.Fatalf("expected empty result + note when no active personality, got %+v", res)
	}
}

func TestListFilesByFolderPrefixShowsEachFilesFolder(t *testing.T) {
	store := &fakeListStore{files: []*models.FileAttachment{
		{ID: uuid.New(), Name: "hrv.png", FileType: "image/png", Folder: "charts/oura"},
		{ID: uuid.New(), Name: "loose.png", FileType: "image/png"},
	}}
	tool := newTestListTool(store)

	out, err := tool.List(context.Background(), listTestChat(), []byte(`{"kind":"files","file_type":"image","folder":" Charts / "}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)

	if store.lastFileFilters.FolderPrefix == nil || *store.lastFileFilters.FolderPrefix != "charts" {
		t.Fatalf("expected a normalized folder prefix 'charts', got %+v", store.lastFileFilters.FolderPrefix)
	}
	if store.lastFileFilters.Folder != nil {
		t.Fatalf("the agent filter is a prefix, not an exact folder: %+v", store.lastFileFilters.Folder)
	}
	if res.Items[0].Folder != "charts/oura" || res.Items[1].Folder != "" {
		t.Fatalf("expected each row to show its folder, got %+v", res.Items)
	}
}

func TestListFilesWithoutAFolderOrWithTheTopLevelHasNoFolderFilter(t *testing.T) {
	for _, args := range []string{`{"kind":"files"}`, `{"kind":"files","folder":""}`, `{"kind":"files","folder":"/"}`, `{"kind":"files","folder":"  "}`} {
		store := &fakeListStore{}
		tool := newTestListTool(store)
		if _, err := tool.List(context.Background(), listTestChat(), []byte(args)); err != nil {
			t.Fatalf("%s: unexpected error: %v", args, err)
		}
		if store.lastFileFilters.FolderPrefix != nil || store.lastFileFilters.Folder != nil {
			t.Fatalf("%s: expected no folder filter, got %+v / %+v", args, store.lastFileFilters.FolderPrefix, store.lastFileFilters.Folder)
		}
	}
}

func TestListFilesRejectsAnInvalidFolderWithoutQuerying(t *testing.T) {
	store := &fakeListStore{}
	tool := newTestListTool(store)

	out, err := tool.List(context.Background(), listTestChat(), []byte(`{"kind":"files","folder":"../etc"}`))
	if err != nil {
		t.Fatalf("a bad argument is reported to the model, not returned as an error: %v", err)
	}
	res := decodeList(t, out)
	if res.Error == "" || store.lastPageNum != 0 {
		t.Fatalf("expected an error result and no query, got %+v (page %d)", res, store.lastPageNum)
	}
}

func TestListFilesOriginAndTreeView(t *testing.T) {
	chat := listTestChat()
	store := &fakeListStore{files: []*models.FileAttachment{
		{ID: uuid.New(), Name: "journal.md", FileType: "text/markdown", Folder: "notes", Origin: models.FileOriginAgent},
		{ID: uuid.New(), Name: "Ideas.md", FileType: "text/markdown", Folder: "notes/later", Origin: models.FileOriginAgent},
		{ID: uuid.New(), Name: "brief.pdf", FileType: "application/pdf"},
		{ID: uuid.New(), Name: "a.md", FileType: "text/markdown", Folder: "notes"},
	}}
	tool := newTestListTool(store)

	out, err := tool.List(context.Background(), chat, []byte(`{"kind":"files","origin":"agent"}`))
	require.NoError(t, err)
	res := decodeList(t, out)
	require.Equal(t, models.FileOriginAgent, store.lastFileFilters.Origin)
	require.Equal(t, "agent", res.Items[0].Origin)
	require.Empty(t, res.Items[2].Origin)

	out, err = tool.List(context.Background(), chat, []byte(`{"kind":"files","view":"tree"}`))
	require.NoError(t, err)
	res = decodeList(t, out)
	require.Empty(t, res.Items)
	require.Equal(t, 4, res.Count)
	require.Equal(t, listMaxLimit, store.lastPageSize, "a tree defaults to the largest page")
	require.Equal(t, strings.Join([]string{
		".",
		"├── notes/",
		"│   ├── later/",
		"│   │   └── Ideas.md (agent)",
		"│   ├── a.md",
		"│   └── journal.md (agent)",
		"└── brief.pdf",
	}, "\n"), res.Tree)

	out, err = tool.List(context.Background(), chat, []byte(`{"kind":"files","origin":"robots"}`))
	require.NoError(t, err)
	require.Contains(t, decodeList(t, out).Error, "unknown origin")
}

func TestListMCPServers_ListsOtherInstalledWhenEnableConnectorsIsOffered(t *testing.T) {
	chat := listTestChat()
	attached := &models.MCPServer{ID: uuid.New(), Name: "attached", Status: models.MCPServerStatusActive}
	other := &models.MCPServer{ID: uuid.New(), Name: "Calendar", Description: "Your calendar.", Status: models.MCPServerStatusActive, AgentCanEnable: true}
	tool := newTestListTool(&fakeListStore{mcp: []*models.MCPServer{attached}})
	scope := func(context.Context) ([]*models.MCPServer, error) { return []*models.MCPServer{attached}, nil }

	out, err := tool.ListWithScope(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`), ListScope{
		MCPServers:      scope,
		OtherConnectors: func(context.Context) []*models.MCPServer { return []*models.MCPServer{other} },
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res := decodeList(t, out)
	if res.Count != 1 || len(res.OtherInstalled) != 1 {
		t.Fatalf("expected one in-scope connector and one other_installed, got %+v / %+v", res.Items, res.OtherInstalled)
	}
	got := res.OtherInstalled[0]
	if got.ID != other.ID.String() || got.Name != "Calendar" || got.TurnsOnWithoutAsking == nil || !*got.TurnsOnWithoutAsking || len(got.MCPTools) != 0 {
		t.Fatalf("unexpected other_installed entry %+v", got)
	}
	if !strings.Contains(res.Note, EnableConnectorsToolSpec.Name) {
		t.Fatalf("expected the note to point at enable_connectors, got %q", res.Note)
	}

	// Without the source (enable_connectors not offered) nothing else is listed.
	out, err = tool.ListWithScope(context.Background(), chat, []byte(`{"kind":"mcp_servers"}`), ListScope{MCPServers: scope})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res := decodeList(t, out); len(res.OtherInstalled) != 0 {
		t.Fatalf("expected no other_installed without enable_connectors, got %+v", res.OtherInstalled)
	}
}

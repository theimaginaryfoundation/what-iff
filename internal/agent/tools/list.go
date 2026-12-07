package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"go.uber.org/zap"
)

// List kinds — the verbs the agent selects between.
const (
	listKindModels        = "models"
	listKindPersonalities = "personalities"
	listKindSkills        = "skills"
	listKindFiles         = "files"
	listKindConversations = "conversations"
	listKindJobs          = "jobs"
	listKindMCPServers    = "mcp_servers"
)

// File view values (files kind).
const (
	listFileViewList = "list"
	listFileViewTree = "tree"
)

// File scope values (files kind).
const (
	listFileScopeAll          = "all"
	listFileScopePersonality  = "personality"
	listFileScopeConversation = "conversation"
	// listFileScopeThreadAlias remains accepted on input for callers that used the first
	// unreleased list-tool revision; the schema intentionally advertises only "conversation".
	listFileScopeThreadAlias = "thread"
)

const (
	listDefaultLimit   = 50
	listMaxLimit       = 200
	listDiscoveryLimit = 100 // personalities / skills (small, stable sets)
	listToolName       = "list"
	listJobPromptRunes = 200 // a job's prompt is shown cut to this, enough to tell jobs apart
	listJobPromptNote  = "Each description is the start of the job's prompt; pass a job's id as filter to read it in full."
)

// ListDescription is the agent-facing description. One tool, one `kind` verb, so the model stops
// juggling a separate list_* tool per resource (and the tool surface stays small).
const ListDescription = `List your available resources. Pick a kind:

- models — chat models you can run (id, name, provider, tool support).
- personalities — personalities you can switch to or run as a subagent.
- skills — skills you can attach to a subagent or scheduled job (id, name, description).
- files — your uploaded files, most-recent first. Filter with file_type (e.g. "image", "pdf"), scope ("personality" docs, "conversation" attachments, or "all"), folder, and origin ("agent" for files agents wrote, "user" for the rest). view="tree" draws one page of them (up to 200 by default) as a folder tree; with folder set, that is the folder's tree. Images dominate most libraries, so pass file_type to cut through them. Files, images and documents alike, can be filed in gallery folders (e.g. "charts/oura"); folder lists that folder and everything beneath it, and each row shows its folder.
- conversations — your past conversations, including archived imports, that have messages, most-recent first (id, name). Pass an id to find_context (mode="conversation"/"origin") to read one.
- jobs — your scheduled jobs (id, name, status, schedule, thread_id, next_runtime for still-active ones, and the start of each prompt as description). Active by default; set include_completed=true to also see paused jobs, jobs waiting for parameter values (needs_values) and finished/failed one-offs. Pass a job's id as filter to read that job in full: its whole prompt, model_id, skill_ids and parameters.
- mcp_servers — MCP servers available to the current conversation (attached to it, or linked to a skill that is active now), with discoverable MCP tools and currently loaded tools for this chat.

Use filter for a free-text name/content match (files, conversations, jobs). Use limit to cap page size and page (1-based) to walk further results when has_more is true.`

// ListToolSpec is the shared function-tool shape for the unified list tool. Co-located with the
// implementation (like recall) since it's a self-contained feature.
var ListToolSpec = FunctionToolSpec{
	Name:        listToolName,
	Description: ListDescription,
	Properties: map[string]interface{}{
		"kind": map[string]interface{}{
			"type":        "string",
			"enum":        []string{listKindModels, listKindPersonalities, listKindSkills, listKindFiles, listKindConversations, listKindJobs, listKindMCPServers},
			"description": "Which resource to list. Required.",
		},
		"filter": map[string]interface{}{
			"type":        "string",
			"description": "Free-text name/content match. Applies to files, conversations, and jobs; for jobs, a job id reads that one job in full.",
		},
		"file_type": map[string]interface{}{
			"type":        "string",
			"description": "files only: substring match on MIME type, e.g. 'image', 'pdf', 'text'. Use to include or skip image-heavy libraries.",
		},
		"folder": map[string]interface{}{
			"type":        "string",
			"description": "files only: list only files in this gallery folder or any folder beneath it, e.g. 'charts' also finds 'charts/oura' but not 'charts-old'. Case-insensitive; '/' separates folders. Omit to list every folder.",
		},
		"scope": map[string]interface{}{
			"type":        "string",
			"enum":        []string{listFileScopeAll, listFileScopePersonality, listFileScopeConversation},
			"description": "files only: 'personality' (this personality's docs), 'conversation' (conversation uploads), or 'all' (default).",
		},
		"origin": map[string]interface{}{
			"type":        "string",
			"enum":        []string{string(models.FileOriginAgent), string(models.FileOriginUser), string(models.FileOriginSkill)},
			"description": "files only: 'agent' for files agents wrote with agent_file_write, 'skill' for skill bundle files (under skills/<slug>/), 'user' for everything else. Omit for the user's and agents' files.",
		},
		"view": map[string]interface{}{
			"type":        "string",
			"enum":        []string{listFileViewList, listFileViewTree},
			"description": "files only: 'list' (default) returns rows with ids; 'tree' draws this page's files (default limit 200) as a folder tree of paths, like the tree command; pass folder to draw one folder, and page for the rest.",
		},
		"include_completed": map[string]interface{}{
			"type":        "boolean",
			"description": "jobs only: when true, also include finished/failed jobs. Default false (active scheduled jobs only).",
		},
		"limit": map[string]interface{}{
			"type":        "integer",
			"description": "Page size for files/conversations/jobs (also personalities/skills). Default 50.",
			"minimum":     1,
			"maximum":     listMaxLimit,
			"default":     listDefaultLimit,
		},
		"page": map[string]interface{}{
			"type":        "integer",
			"description": "1-based page for files/conversations/jobs (also personalities/skills). Default 1. When has_more is true, call again with page+1.",
			"minimum":     1,
			"default":     1,
		},
	},
	// `kind` has no sensible default, so it is genuinely required (validated in List too).
	Required: []string{"kind"},
}

// listStore is the narrow datastore surface the list tool needs. *datastore.Datastore satisfies it.
type listStore interface {
	ListModels(ctx context.Context) ([]*models.Model, error)
	ListPersonalities(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.PersonalityFilters) (*models.PaginatedResponse, error)
	ListRituals(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.RitualFilters) (*models.PaginatedResponse, error)
	// CountSkillFiles backs kind="skills"' has_files (ADR 0x035 §3).
	CountSkillFiles(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) (map[uuid.UUID]int, error)
	ListFileAttachments(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.FileAttachmentFilters) (*models.PaginatedResponse, error)
	// ListFileAttachmentsInChatScope backs a sandboxed chat's file listing (its own uploads).
	ListFileAttachmentsInChatScope(ctx context.Context, userID, chatID uuid.UUID, personalityID *uuid.UUID, limit int) ([]*models.FileAttachment, error)
	ListChats(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.ChatFilters) (*models.PaginatedResponse, error)
	ListAgentJobs(ctx context.Context, userID uuid.UUID, pageNum, pageSize int, filters models.AgentJobFilters) (*models.PaginatedResponse, error)
	GetAgentJob(ctx context.Context, userID, id uuid.UUID) (*models.AgentJob, error)
	ListChatMCPServers(ctx context.Context, userID, chatID uuid.UUID) ([]*models.MCPServer, error)
	ListChatMCPLoadedTools(ctx context.Context, userID, chatID uuid.UUID) (map[uuid.UUID][]string, error)
}

type listMCPDiscoverer interface {
	DiscoverTools(ctx context.Context, userID uuid.UUID, servers []*models.MCPServer) (mcpclient.DiscoveryResult, error)
}

// ListTool implements the unified `list` agent tool.
type ListTool struct {
	store         listStore
	logger        *zap.Logger
	mcpDiscoverer listMCPDiscoverer
}

// NewListTool constructs a ListTool backed by the datastore.
func NewListTool(ds *datastore.Datastore, logger *zap.Logger) *ListTool {
	return &ListTool{store: ds, logger: logger}
}

// SetMCPDiscoverer enables MCP tool inventory output for kind="mcp_servers".
func (t *ListTool) SetMCPDiscoverer(discoverer listMCPDiscoverer) {
	t.mcpDiscoverer = discoverer
}

// --- argument + result types ---------------------------------------------

type listArgs struct {
	Kind             string `json:"kind"`
	Filter           string `json:"filter,omitempty"`
	FileType         string `json:"file_type,omitempty"`
	Scope            string `json:"scope,omitempty"`
	Folder           string `json:"folder,omitempty"`
	Origin           string `json:"origin,omitempty"`
	View             string `json:"view,omitempty"`
	IncludeCompleted bool   `json:"include_completed,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Page             int    `json:"page,omitempty"`
}

// listItem is a single uniform row. Fields are populated per kind and omitted when empty, so every
// kind reads through one shape while only carrying what's relevant.
type listItem struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	Slug         string   `json:"slug,omitempty"`      // skills: the name load_skill takes
	Loaded       *bool    `json:"loaded,omitempty"`    // skills: loaded in this chat with load_skill
	HasFiles     *bool    `json:"has_files,omitempty"` // skills: the bundle has reference files or scripts
	Description  string   `json:"description,omitempty"`
	Provider     string   `json:"provider,omitempty"`      // models
	ToolSupport  *bool    `json:"tool_support,omitempty"`  // models
	FileType     string   `json:"file_type,omitempty"`     // files
	Folder       string   `json:"folder,omitempty"`        // files (gallery files that are filed in a folder)
	Origin       string   `json:"origin,omitempty"`        // files: the origin when not "user", e.g. "agent" (ADR 0x034)
	Status       string   `json:"status,omitempty"`        // jobs, mcp_servers
	StatusDetail string   `json:"status_detail,omitempty"` // mcp_servers
	MCPTools     []string `json:"tools,omitempty"`         // mcp_servers
	LoadedTools  []string `json:"loaded_tools,omitempty"`  // mcp_servers
	NextRuntime  string   `json:"next_runtime,omitempty"`  // jobs (omitted when complete/failed)
	Schedule     string   `json:"schedule,omitempty"`      // jobs: the schedule as it was asked for
	ThreadID     string   `json:"thread_id,omitempty"`     // jobs that run in a set conversation
	ModelID      string   `json:"model_id,omitempty"`      // a job read in full, when it overrides the model
	SkillIDs     []string `json:"skill_ids,omitempty"`     // a job read in full
	// Jobs (ADR 0x044): definitions and values when read in full; missing names on every row.
	Parameters        []modeltypes.JobParameter     `json:"parameters,omitempty"`
	ParameterValues   modeltypes.JobParameterValues `json:"parameter_values,omitempty"`
	MissingParameters []string                      `json:"missing_parameters,omitempty"`
	UpdatedAt         string                        `json:"updated_at,omitempty"` // personalities, conversations
	URL               string                        `json:"url,omitempty"`        // mcp_servers
	// TurnsOnWithoutAsking marks an other_installed connector enable_connectors can turn on
	// without asking the user (mcp_servers).
	TurnsOnWithoutAsking *bool `json:"turns_on_without_asking,omitempty"`
	Archived             *bool `json:"archived,omitempty"` // conversations
	// FollowsUserTimezone is set (true) on jobs whose schedule follows the user's current timezone.
	FollowsUserTimezone *bool `json:"follows_user_timezone,omitempty"`
	// RepeatRuns is set on repeated jobs (ADR 0x060): runs made out of the total, e.g. "3 of 5".
	RepeatRuns string `json:"repeat_runs,omitempty"`
}

type listResult struct {
	Kind       string     `json:"kind"`
	Count      int        `json:"count"`
	Page       int        `json:"page,omitempty"`
	TotalCount int        `json:"total_count,omitempty"`
	HasMore    bool       `json:"has_more,omitempty"`
	Items      []listItem `json:"items"`
	Tree       string     `json:"tree,omitempty"` // files with view="tree", in place of items
	// OtherInstalled are the user's connectors that are not on in this thread (mcp_servers, when
	// enable_connectors is offered).
	OtherInstalled []listItem `json:"other_installed,omitempty"`
	Note           string     `json:"note,omitempty"`
	Error          string     `json:"error,omitempty"`
}

// listPageMeta is set for kinds that page through the datastore.
type listPageMeta struct {
	Page       int
	Limit      int
	TotalCount int
}

// --- dispatch -------------------------------------------------------------

// MCPScopeFunc resolves the MCP connectors in scope for the current turn (attached to the
// thread plus those of the skills active now). The agent supplies it so kind="mcp_servers"
// agrees with what load_tools can load and what the turn registers.
type MCPScopeFunc func(ctx context.Context) ([]*models.MCPServer, error)

// ListScope is what the agent knows about the turn that a listing reflects: the connectors in
// scope (kind="mcp_servers") and the skills loaded in the chat (kind="skills").
type ListScope struct {
	MCPServers     MCPScopeFunc
	LoadedSkillIDs []uuid.UUID
	// OtherConnectors, when set, returns the user's connectors that are not in scope, which
	// kind="mcp_servers" lists under other_installed for enable_connectors. Nil when the turn
	// doesn't offer enable_connectors.
	OtherConnectors func(ctx context.Context) []*models.MCPServer
}

// List executes a list tool call, routing on `kind`. kind="mcp_servers" lists only the
// connectors attached to the thread; use ListWithScope to include the active skills' connectors.
func (t *ListTool) List(ctx context.Context, chat *models.Chat, args []byte) (string, error) {
	return t.ListWithScope(ctx, chat, args, ListScope{})
}

// ListInMCPScope is List with an explicit resolver for the connectors in scope this turn
// (kind="mcp_servers" only). A nil resolver falls back to the thread-attached connectors.
func (t *ListTool) ListInMCPScope(ctx context.Context, chat *models.Chat, args []byte, mcpScope MCPScopeFunc) (string, error) {
	return t.ListWithScope(ctx, chat, args, ListScope{MCPServers: mcpScope})
}

// ListWithScope is List with the turn's scope (see ListScope).
func (t *ListTool) ListWithScope(ctx context.Context, chat *models.Chat, args []byte, scope ListScope) (string, error) {
	mcpScope := scope.MCPServers
	var a listArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return t.fail("", fmt.Sprintf("invalid arguments: %v", err))
	}

	kind := strings.ToLower(strings.TrimSpace(a.Kind))
	if what, blocked := sandboxedListKind(chat, kind); blocked {
		return t.fail(kind, sandboxedNote(what))
	}
	switch kind {
	case listKindModels:
		return t.listModels(ctx)
	case listKindPersonalities:
		return t.listPersonalities(ctx, chat, a)
	case listKindSkills:
		return t.listSkills(ctx, chat, a, scope.LoadedSkillIDs)
	case listKindFiles:
		return t.listFiles(ctx, chat, a)
	case listKindConversations:
		return t.listConversations(ctx, chat, a)
	case listKindJobs:
		return t.listJobs(ctx, chat, a)
	case listKindMCPServers:
		return t.listMCPServers(ctx, chat, mcpScope, scope.OtherConnectors)
	case "":
		return t.fail("", "kind is required; one of: models, personalities, skills, files, conversations, jobs, mcp_servers")
	default:
		return t.fail(kind, fmt.Sprintf("unknown kind %q; expected one of: models, personalities, skills, files, conversations, jobs, mcp_servers", a.Kind))
	}
}

// sandboxedListKind reports whether a sandboxed chat may not list this kind, and what to call it
// in the refusal. Jobs, skills and personalities are account content outside the sandbox.
// Conversations lists just this one (listConversations), so the model can reach its own id for
// find_context. Files are listed (listSandboxFiles shows only this conversation's own uploads).
// Models and MCP servers are not account content.
func sandboxedListKind(chat *models.Chat, kind string) (what string, blocked bool) {
	if !chat.IsSandboxed() {
		return "", false
	}
	switch kind {
	case listKindJobs:
		return "Listing scheduled jobs", true
	case listKindSkills:
		return "Listing your skills", true
	case listKindPersonalities:
		return "Listing your other personalities", true
	}
	return "", false
}

func (t *ListTool) fail(kind, msg string) (string, error) {
	return marshalToolResult(listResult{Kind: kind, Error: msg}, listToolName)
}

func (t *ListTool) ok(kind string, items []listItem, note string) (string, error) {
	return t.okPaged(kind, items, note, listPageMeta{})
}

func (t *ListTool) okPaged(kind string, items []listItem, note string, meta listPageMeta) (string, error) {
	return marshalToolResult(pagedListResult(kind, items, note, meta), listToolName)
}

func pagedListResult(kind string, items []listItem, note string, meta listPageMeta) listResult {
	if items == nil {
		items = []listItem{}
	}
	res := listResult{Kind: kind, Count: len(items), Items: items, Note: note}
	if meta.Page > 0 {
		res.Page = meta.Page
		res.TotalCount = meta.TotalCount
		shownThrough := (meta.Page-1)*meta.Limit + len(items)
		res.HasMore = shownThrough < meta.TotalCount
	}
	return res
}

// clampLimit resolves a requested limit against a default and hard maximum.
func clampLimit(requested, def int) int {
	n := requested
	if n <= 0 {
		n = def
	}
	if n > listMaxLimit {
		n = listMaxLimit
	}
	return n
}

// clampPage resolves a 1-based page number (default 1).
func clampPage(requested int) int {
	if requested < 1 {
		return 1
	}
	return requested
}

// listTruncationNote tells the agent how to continue when results are capped.
func listTruncationNote(resource string, meta listPageMeta, shown int) string {
	if meta.TotalCount <= 0 || (meta.Page == 1 && shown >= meta.TotalCount) {
		return ""
	}
	base := fmt.Sprintf("Showing %d of %d %s (page %d)", shown, meta.TotalCount, resource, meta.Page)
	shownThrough := (meta.Page-1)*meta.Limit + shown
	if shownThrough < meta.TotalCount {
		return base + fmt.Sprintf("; pass page=%d for more.", meta.Page+1)
	}
	return base + "."
}

func joinNotes(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " ")
}

func boolPtr(b bool) *bool { return &b }

func rfc3339Ptr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

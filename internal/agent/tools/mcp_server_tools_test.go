package tools

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func mcpTool(t *testing.T, name string) MCPServerTool {
	t.Helper()
	for _, tool := range MCPServerTools() {
		if tool.Spec.Name == name {
			return tool
		}
	}
	t.Fatalf("%s is not served", name)
	return MCPServerTool{}
}

// TestMCPServerToolsAreTheReviewedSet pins what outside agents can reach. Adding a tool here is a
// decision about access (ADR 0x065 §2), not a formality.
func TestMCPServerToolsAreTheReviewedSet(t *testing.T) {
	got := map[string]models.WebhookScope{}
	for _, tool := range MCPServerTools() {
		got[tool.Spec.Name] = tool.Scope
	}
	require.Equal(t, map[string]models.WebhookScope{
		"find_context":      models.WebhookScopeMCPRead,
		"list":              models.WebhookScopeMCPRead,
		"entity_get":        models.WebhookScopeMCPRead,
		"agent_file_read":   models.WebhookScopeMCPRead,
		"get_personality":   models.WebhookScopeMCPRead,
		"create_memory":     models.WebhookScopeMCPWrite,
		"archive_memory":    models.WebhookScopeMCPWrite,
		"entity_write":      models.WebhookScopeMCPWrite,
		"move_files":        models.WebhookScopeMCPWrite,
		"update_scratchpad": models.WebhookScopeMCPWrite,
		"agent_file_write":  models.WebhookScopeMCPWrite,
		"create_agent_job":  models.WebhookScopeMCPJobs,
		"update_agent_job":  models.WebhookScopeMCPJobs,
	}, got)
}

func TestMCPServerToolsAreWellFormed(t *testing.T) {
	for _, tool := range MCPServerTools() {
		t.Run(tool.Spec.Name, func(t *testing.T) {
			assert.NotEmpty(t, tool.Title)
			assert.NotEmpty(t, tool.Spec.Description)
			assert.Equal(t, tool.ReadOnly, tool.Scope == models.WebhookScopeMCPRead, "a read tool is read-only and nothing else is")
			assert.False(t, ToolRequiresApproval(tool.Spec.Name), "an approval-gated tool has nobody to approve it")
			assert.NotNil(t, tool.Spec.Properties)
			for _, name := range tool.Spec.Required {
				assert.Contains(t, tool.Spec.Properties, name)
			}
			_, err := json.Marshal(tool.Spec.Properties)
			assert.NoError(t, err)
		})
	}
}

// The served specs are derived from the agent's, which must keep everything they had.
func TestMCPServerSpecsLeaveTheAgentsAlone(t *testing.T) {
	assert.Contains(t, CreateMemoryToolSpec.Properties, "scope")
	assert.Contains(t, CreateMemoryToolSpec.Required, "scope")
	mode := RecallToolSpec.Properties["mode"].(map[string]interface{})
	assert.Contains(t, mode["enum"], recallModeInvestigate)
	kind := ListToolSpec.Properties["kind"].(map[string]interface{})
	assert.Contains(t, kind["enum"], listKindMCPServers)
}

func TestMCPServerToolPrepareArguments(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct {
		name, tool, args string
		want             string // JSON, when accepted
		wantErr          string
	}{
		{"search is the default", "find_context", `{"query":"tea"}`, `{"query":"tea","mode":"search"}`, ""},
		{"investigate runs a model and is refused", "find_context", `{"mode":"investigate","query":"tea"}`, "", "mode must be one of"},
		{"its spelling does not matter", "find_context", `{"mode":" Investigate","query":"tea"}`, "", "mode must be one of"},
		{"there is no current conversation", "find_context", `{"query":"tea","current_conversation":true}`, `{"query":"tea","mode":"search"}`, ""},
		{"conversation needs a target", "find_context", `{"mode":"conversation"}`, "", "needs target"},
		{"which is not the current one", "find_context", `{"mode":"bookmarks","target":"current_conversation"}`, "", "needs target"},
		{"or the empty one", "find_context", `{"mode":"conversation","target":"` + uuid.Nil.String() + `"}`, "", "needs target"},
		{"conversation by id", "find_context", `{"mode":"conversation","target":"` + id + `"}`, `{"mode":"conversation","target":"` + id + `"}`, ""},
		{"memories are always the user's", "create_memory", `{"content":"x","scope":"Chat","speaker":"eve"}`, `{"content":"x","scope":"User"}`, ""},
		{"required", "create_memory", `{}`, "", "content is required"},
		{"null is missing", "create_memory", `{"content":null}`, "", "content is required"},
		{"connectors are not listed", "list", `{"kind":"mcp_servers"}`, "", "kind must be one of"},
		{"an enum value of another type", "list", `{"kind":["files"]}`, "", "kind must be one of"},
		{"a job cannot use this thread", "create_agent_job", `{"schedule_input":"tomorrow","prompt":"hi","thread_id":"current"}`, "", "thread_id must be"},
		{"by its old name either", "create_agent_job", `{"schedule_input":"tomorrow","prompt":"hi","use_current_thread":true}`, `{"schedule_input":"tomorrow","prompt":"hi"}`, ""},
		{"nor by the empty id", "update_agent_job", `{"job_id":"` + id + `","thread_id":"` + uuid.Nil.String() + `"}`, "", "thread_id must be"},
		{"a job's new thread", "create_agent_job", `{"schedule_input":"tomorrow","prompt":"hi","thread_id":"new"}`, `{"schedule_input":"tomorrow","prompt":"hi","thread_id":"new"}`, ""},
		{"no arguments at all", "get_personality", ``, `{}`, ""},
		{"null arguments", "get_personality", `null`, `{}`, ""},
		{"not an object", "list", `["files"]`, "", "must be a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mcpTool(t, tc.tool).PrepareArguments(json.RawMessage(tc.args))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.JSONEq(t, tc.want, string(got))
		})
	}
}

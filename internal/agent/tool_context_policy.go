package agent

import (
	"strings"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
)

// toolContextPolicy governs whether — and for how long — a tool call's result is
// re-injected into model context on subsequent turns. See the "Tool Result & File
// Context Persistence" design: tool outputs used to vanish after the turn that
// produced them, forcing redundant re-fetches and losing continuity. A policy is
// resolved per tool name at context-build time.
type toolContextPolicy struct {
	// persist controls whether the result is carried into later turns at all.
	persist bool
	// ttlTurns evicts the result after this many assistant turns have elapsed since
	// it was produced. Zero means no turn-based expiry (persist until compaction).
	ttlTurns int
	// staleWarning flags results whose freshness decays quickly (live-ish MCP data
	// like tickets/messages) so the model is told how old the snapshot is.
	staleWarning bool
}

// Default TTLs by tool category (in assistant turns). Named so tests and future
// tuning have a single source of truth.
const (
	webSearchTTLTurns   = 5
	mcpFileReadTTLTurns = 10
	// agentStoreReadTTLTurns keeps agent_file_read and entity_get results (ADR 0x034).
	agentStoreReadTTLTurns = 10
	mcpMessagesTTLTurns    = 3
	browserTTLTurns        = 3
	noTTL                  = 0
)

// MCP tool-name prefixes. Provider-side MCP tool calls are not currently persisted
// as models.ToolCall rows, but classifying them here keeps the policy layer complete
// and ready for when they are (and covers any locally-dispatched MCP shims).
const (
	mcpToolNamePrefix = "mcp__"
)

// toolContextPolicyFor resolves the persistence policy for a tool by name. Unknown
// tools default to persist-with-no-expiry: keeping context is the safer bias, and the
// per-result and total budgets in the context builder bound the cost. Live/metrics-style
// tools are the only category that opts out of persistence entirely.
func toolContextPolicyFor(toolName string) toolContextPolicy {
	name := strings.TrimSpace(toolName)

	switch name {
	case memoryEnrichmentToolCallName, contextEnrichmentToolCallName:
		// "Load Memory" (or "Load Context" on an extended turn) is a display-only pseudo tool call recording the automatic
		// per-turn memory enrichment. That same context is re-fetched and injected fresh
		// every turn (SegmentKindMemoryContext), so persisting the historical dump would
		// only duplicate it. Never carry it over.
		return toolContextPolicy{persist: false}
	case tools.GenerateImageToolSpec.Name:
		// Generated images: keep for visual continuity, no expiry.
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case tools.GenerateExpressionsToolSpec.Name:
		// Which expressions were generated, so the agent can talk about them on later turns (the
		// user keeps them on the chat card). Small (at most nine ids and names), so no expiry.
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case tools.RunSubagentToolSpec.Name:
		// Subagent output is expensive to reproduce and often needed exactly when it
		// would otherwise have scrolled off — persist indefinitely.
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case tools.ListToolSpec.Name,
		tools.ListMoodsToolSpec.Name:
		// Retrieval / listing results: stable enough to persist without expiry.
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case tools.CreateMemoryToolSpec.Name,
		tools.ArchiveMemoryToolSpec.Name,
		tools.MoveFilesToolSpec.Name,
		tools.UpdateScratchpadToolSpec.Name,
		tools.ChangeMoodToolSpec.Name,
		tools.CreateModeToolSpec.Name,
		tools.UpdateModeToolSpec.Name,
		tools.CreateSkillToolSpec.Name,
		tools.UpdateSkillToolSpec.Name,
		tools.CreateAgentJobToolSpec.Name,
		tools.UpdateAgentJobToolSpec.Name,
		tools.EntityWriteToolSpec.Name,
		tools.CreatePersonalityToolSpec.Name,
		tools.UpdatePersonalityToolSpec.Name:
		// Write/side-effect confirmations: small acknowledgements. Persisting them adds
		// little value and their effect is captured elsewhere (scratchpad, memories,
		// mood, jobs). Drop from cross-turn context.
		return toolContextPolicy{persist: false}
	case tools.AgentFileWriteToolSpec.Name:
		// Unlike the scratchpad or memories, an agent file's effect is visible to the model only
		// through list, so keep the ack (action, id, path and size; never the content) for the
		// rest of the conversation. Otherwise a recurring job "create"s the same file again next
		// run and loses a turn to the refusal.
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case tools.AgentFileReadToolSpec.Name, tools.EntityGetToolSpec.Name:
		// File reads can be long (up to ~24k chars) and both go stale once the agent writes again;
		// keep them for a while, then re-read.
		return toolContextPolicy{persist: true, ttlTurns: agentStoreReadTTLTurns}
	case tools.DiagramToolSpec.Name:
		// A diagram list can be long and goes stale with the next change, like a file read; a
		// change's ack is small but names elements a later list shows anyway.
		return toolContextPolicy{persist: true, ttlTurns: agentStoreReadTTLTurns}
	case tools.LoadSkillToolSpec.Name:
		// A load_skill result carries the skill's instructions for the rest of its own turn. From
		// the next turn the skills segment carries them for as long as the skill stays loaded, so
		// replaying the result would send the body twice (ADR 0x035 §2). The connector inventory
		// it also held is a list(kind="mcp_servers") call away, and the tools it loaded stay loaded.
		return toolContextPolicy{persist: false}
	case tools.UnloadSkillToolSpec.Name:
		return toolContextPolicy{persist: false}
	case discordPostToolName, slackPostToolName, buzzPostToolName:
		// Relay post acks: kept so the model knows which earlier replies it posted (and does not
		// post one twice), but replayed in the past tense (relayPostReplay), because the result
		// as returned speaks of "the reply you are writing now" and a later turn read it as
		// applying to its own reply (#389).
		return toolContextPolicy{persist: true, ttlTurns: noTTL}
	case browserToolName:
		// What a page said a few turns ago: long, and stale once anybody clicks.
		return toolContextPolicy{persist: true, ttlTurns: browserTTLTurns, staleWarning: true}
	case tools.ToolNameWebSearch, tools.ToolNameFetchPage:
		// Web search snapshots and fetched pages go stale; keep for a handful of turns. Pages can
		// be long (up to ~20k chars), so they must not fall through to the no-expiry default.
		return toolContextPolicy{persist: true, ttlTurns: webSearchTTLTurns}
	}

	// MCP categories (prefix-matched). We can only coarsely classify by name substring
	// since MCP tool names are server-defined.
	if strings.HasPrefix(name, mcpToolNamePrefix) {
		return mcpToolContextPolicy(name)
	}

	return toolContextPolicy{persist: true, ttlTurns: noTTL}
}

// mcpToolContextPolicy classifies an MCP tool by coarse keyword matching on its name.
// tickets/messages → short TTL + stale warning; live metrics → no persistence;
// everything else (file/repo reads and general reads) → longer TTL.
// "live" is looked for with "deliver" taken out, so a delivery or order tool is not taken for a
// live feed, while names that run words together (getlivescore) still are.
func mcpToolContextPolicy(name string) toolContextPolicy {
	lower := strings.ToLower(name)
	switch {
	case containsAny(lower, "metric", "metrics", "status", "health", "usage"),
		strings.Contains(strings.ReplaceAll(lower, "deliver", ""), "live"):
		return toolContextPolicy{persist: false}
	case containsAny(lower, "ticket", "issue", "message", "comment", "thread", "jira", "slack"):
		return toolContextPolicy{persist: true, ttlTurns: mcpMessagesTTLTurns, staleWarning: true}
	default:
		return toolContextPolicy{persist: true, ttlTurns: mcpFileReadTTLTurns}
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

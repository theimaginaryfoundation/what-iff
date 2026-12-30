package accountexport

import (
	"sort"
	"testing"

	"entgo.io/ent/dialect/sql/schema"
	"github.com/stretchr/testify/require"

	"github.com/theimaginaryfoundation/what-iff/ent/migrate"
)

// This file is the decision about every column of the schema: does an account export followed by an
// import give it back? A new column or table fails TestEveryColumnHasAnExportDecision until it is
// added here, and one marked copied or linked fails TestAccountExportRoundTrip until it really
// comes back. Any other text is the reason the column is left out.
const (
	copied = "copied" // comes back with the same value
	linked = "linked" // comes back pointing at the target account's copy of the row
)

// Reasons used for more than one column.
const (
	ownID        = "set by the import: the target account's own id"
	ownOwner     = "set by the import: the target account"
	importDate   = "set by the import: when the row was added to this account"
	providerID   = "a provider's id, meaningless elsewhere"
	runState     = "state of work in progress, not something the person has"
	deprecated   = "deprecated, ignored by the server"
	retired      = "belongs to a retired row, and those are not exported"
	filesExport  = "images and files are in the files export, which has no import"
	secret       = "connection to an outside service: credentials never leave the account"
	serverLog    = "server record of what happened, not content"
	accountOwn   = "the target account keeps its own: an import adds, it does not change settings"
	recordOfTurn = "technical record of how a reply was made; the reply's text is what is kept"
)

// exportDecisions decides each column of the tables that are exported.
var exportDecisions = map[string]map[string]string{
	"agent_entities": {
		"id": ownID, "user_agent_entities": ownOwner,
		"key": copied, "title": copied, "body": copied, "archived_at": copied,
		"created_at": copied, "updated_at": copied, "pinned_personality_id": linked,
		"last_personality_id": "who wrote it last, shown as provenance; the writer may not be imported",
		"last_chat_id":        "who wrote it last, shown as provenance; the thread may not be imported",
	},
	"agent_jobs": {
		"id": ownID, "user_agent_jobs": ownOwner,
		"title": copied, "prompt": copied, "schedule_input": copied, "schedule_type": copied, "schedule": copied,
		"run_at": copied, "timezone": copied, "follow_user_timezone": copied,
		"repeat_interval_minutes": copied, "repeat_max_runs": copied, "repeat_run_count": copied,
		"parameters": copied, "parameter_values": copied, "reasoning_effort": copied, "agent_loop": copied,
		"created_at": copied, "updated_at": copied,
		"personality_id": linked, "model_id": linked, "chat_agent_jobs": linked,
		"status":            "a job that could run comes in paused, so an import never starts anything",
		"next_run_at":       "worked out again when the job is resumed",
		"last_run_at":       "run history of the source account",
		"last_run_timezone": "run history of the source account",
		"last_error":        "run history of the source account",
		"run_count":         "run history of the source account",
		"run_claim_id":      runState, "run_claimed_until": runState,
	},
	"agent_job_rituals": {"agent_job_id": linked, "ritual_id": linked},
	"chats": {
		"id": ownID, "user_chats": ownOwner,
		"name": copied, "created_at": copied, "last_message_time": copied,
		"checkpoint_summary": copied, "checkpoint_user_message_count": copied, "last_checkpoint_at": copied,
		"disabled_tools": copied, "tags": copied, "voice_autoplay": copied, "is_favorite": copied,
		"is_auto_mood": copied, "archived": copied, "context_scope": copied, "context_depth": copied,
		"reasoning_effort": copied, "agent_loop": copied,
		"chat_model": linked, "chat_personality": linked, "chat_active_mood": linked, "group_id": linked,
		"updated_at": importDate, "response_id": providerID, "checkpoint_started_at": runState,
		"source":                 "set by the import: marks the thread as imported",
		"import_hash":            "set by the import: finds the thread again on a second import",
		"rehydration_state":      "set by the import: whether a summary is still to be made",
		"forked_from_chat_id":    "a branch comes back as a thread of its own: the message it left from has no id in the archive",
		"forked_from_message_id": "a branch comes back as a thread of its own: the message it left from has no id in the archive",
	},
	"chat_groups": {
		"id": ownID, "user_id": ownOwner, "created_at": importDate, "updated_at": importDate,
		"name": copied, "context_scope": copied, "hidden": copied,
		"import_hash": "set by the import: finds the folder again for the next thread in it, and on a second import",
	},
	"chat_group_scratchpads": {
		"id": ownID, "user_id": ownOwner, "created_at": importDate, "updated_at": importDate,
		"content": copied, "group_id": linked, "personality_id": linked,
	},
	"chat_messages": {
		"id": ownID, "message": copied, "origin": copied, "sent_at": copied,
		"generation_model": copied, "generation_personality": copied, "final_round_offset": copied,
		"preamble_commentary": copied, "bookmarked": copied, "exclude_from_memory": copied,
		"chat_messages": linked, "chat_message_generation_mood": linked,
		"read_status": "imported messages are read", "response_id": providerID,
		"tokens": recordOfTurn, "model_reasoning": recordOfTurn, "agent_run": recordOfTurn, "job_run": recordOfTurn,
		"context_breakdown": recordOfTurn, "checkpoint_completed_at": recordOfTurn,
		"generation_expression_reasoning": recordOfTurn, "chat_message_generation_expression": filesExport,
		"last_error_message": "an old delivery failure", "last_error_code": "an old delivery failure",
		"comment_refs":  "points at comments on files, which are not exported",
		"superseded_at": retired, "superseded_by": retired,
	},
	"memories": {
		"id": ownID, "user_memories": ownOwner,
		"content": copied, "scope": copied, "confidence": copied, "provenance": copied, "source_speaker": copied,
		"source_platform": copied, "starred": copied, "created_at": copied,
		"chat_memories": linked, "pinned_personality_id": linked,
		"type": "has one value", "status": "only active memories are exported", "updated_at": importDate,
		"chain_metadata": "history of merges between rows that are not exported",
		"link_group_id":  "cross-reference between memories, rebuilt by the memory manager",
		"archived_at":    retired, "archived_by_personality_id": retired, "archived_by_chat_id": retired,
	},
	"moods": {
		"id": ownID, "user_moods": ownOwner,
		"name": copied, "description": copied, "prompt_snippet": copied, "recommended_model": linked,
		"reasoning_effort": copied, "agent_loop": copied, "created_at": copied, "updated_at": copied,
		"thumbnail_data": filesExport,
	},
	"mood_rituals":      {"mood_id": linked, "ritual_id": linked},
	"personality_moods": {"personality_id": linked, "mood_id": linked},
	"personalities": {
		"id": ownID, "user_personalities": ownOwner, "created_at": importDate, "updated_at": importDate,
		"name": copied, "system_prompt": copied, "scratchpad": copied, "scratchpad_history": deprecated,
		"scratchpad_update_prompt": copied, "auto_pin_memories": copied, "accent_color": copied,
		"thumbnail_circle": copied, "expressions_enabled": copied, "image_style": copied,
		"voice_model_id": linked, "voice": copied, "voice_style": copied, "voice_autoplay": copied,
		"background_model_id": linked,
		"context_depth":       copied, "reasoning_effort": copied, "agent_loop": copied,
		"archival_model": deprecated, "memory_search_prompt": deprecated, "memory_write_prompt": deprecated,
		"personality_cover_image": filesExport,
	},
	"personality_cards": {
		"id": ownID, "created_at": importDate, "updated_at": importDate,
		"data": copied, "omitted_fields": copied, "personality_card": linked,
	},
	"rituals": {
		"id": ownID, "user_rituals": ownOwner,
		"name": copied, "description": copied, "content": copied, "hotkeys": copied, "slug": copied,
		"license": copied, "compatibility": copied, "metadata": copied, "allowed_tools": copied,
		"disable_model_invocation": copied, "user_invocable": copied, "created_at": copied, "updated_at": copied,
		"ritual_personality": linked,
	},
	"sandbox_scratchpads": {
		"id": ownID, "user_id": ownOwner, "created_at": importDate, "updated_at": importDate,
		"content": copied, "chat_id": linked, "personality_id": linked,
	},
}

// tablesNotExported are the tables left out whole.
var tablesNotExported = map[string]string{
	"users":                      "the login itself; the manifest names the source account",
	"user_roles":                 "what an administrator granted",
	"roles":                      "not a person's data",
	"models":                     "the deployment's catalogue, and models of a provider connection",
	"user_preferences":           accountOwn,
	"utility_model_settings":     accountOwn,
	"lesson_completions":         "progress in the learning center, which the target account keeps of its own",
	"account_deletions":          serverLog,
	"account_provider_keys":      secret,
	"provider_connections":       secret,
	"mcp_servers":                secret,
	"mcpo_auth_sessions":         secret,
	"chat_mcp_servers":           "connectors are not exported",
	"chat_mcp_tool_states":       "connectors are not exported",
	"ritual_mcp_servers":         "connectors are not exported",
	"webhook_tokens":             secret,
	"remote_syncs":               secret,
	"remote_sync_chats":          "bookkeeping of a remote sync",
	"remote_sync_messages":       "bookkeeping of a remote sync",
	"buzz_agents":                secret,
	"buzz_bindings":              "relay settings, such as posting without asking, are set up again by hand",
	"buzz_communities":           secret,
	"buzz_message_links":         "bookkeeping of a relay",
	"buzz_pending_posts":         "bookkeeping of a relay",
	"discord_bindings":           "relay settings, such as posting without asking, are set up again by hand",
	"discord_bots":               secret,
	"discord_message_links":      "bookkeeping of a relay",
	"discord_pending_posts":      "bookkeeping of a relay",
	"slack_apps":                 secret,
	"slack_bindings":             "relay settings, such as posting without asking, are set up again by hand",
	"slack_message_links":        "bookkeeping of a relay",
	"slack_pending_posts":        "bookkeeping of a relay",
	"share_links":                "opens the account's content to others; made again by hand",
	"share_bans":                 "belongs to share links",
	"share_unlock_attempts":      "belongs to share links",
	"agent_prompts":              "questions and approvals: an answer given in one account doesn't count in another",
	"file_edit_grants":           "a permission given to agents; given again by hand",
	"file_attachments":           filesExport,
	"file_chunks":                "search index of files",
	"file_comment_sets":          "comments on files, which are not imported",
	"personality_expressions":    "portraits are in the files export; without one a slot would cost a model call per reply and show nothing",
	"personality_gen_flows":      runState,
	"personality_prompt_changes": serverLog,
	"agent_job_runs":             serverLog,
	"jobs":                       runState,
	"background_notices":         serverLog,
	"audit_logs":                 serverLog,
	"safety_violation_events":    serverLog,
	"checkpoint_snapshots":       serverLog,
	"compaction_events":          serverLog,
	"memory_merge_events":        serverLog,
	"markers":                    serverLog,
	"embeddings":                 "search index of memories, made again by the import",
	"tool_calls":                 recordOfTurn,
	"chat_message_context_items": recordOfTurn,
	"chat_message_rituals":       recordOfTurn,
	"chat_skill_states":          "what a thread has loaded right now",
	"speech_tracks":              "audio, made again on demand",
	"speech_segments":            "audio, made again on demand",
}

func TestEveryColumnHasAnExportDecision(t *testing.T) {
	var undecided []string
	known := map[string]bool{}
	extra := privateTablesNotExported()
	for _, table := range migrate.Tables {
		known[table.Name] = true
		columns, exported := exportDecisions[table.Name]
		if !exported {
			if tablesNotExported[table.Name] == "" && extra[table.Name] == "" {
				undecided = append(undecided, table.Name)
			}
			continue
		}
		has := map[string]bool{}
		for _, c := range table.Columns {
			has[c.Name] = true
			if columns[c.Name] == "" {
				undecided = append(undecided, table.Name+"."+c.Name)
			}
		}
		for name := range columns {
			require.True(t, has[name], "%s.%s is decided but no longer in the schema", table.Name, name)
		}
	}
	sort.Strings(undecided)
	require.Empty(t, undecided, "new in the schema: does an account export carry it? Decide in inventory_test.go")
	for name := range exportDecisions {
		require.True(t, known[name], "%s is decided but no longer in the schema", name)
	}
	for name := range tablesNotExported {
		require.True(t, known[name], "%s is decided but no longer in the schema", name)
	}
}

// decidedColumns lists the columns of a table with the given decision, by name.
func decidedColumns(table *schema.Table, decision string) []*schema.Column {
	var out []*schema.Column
	for _, c := range table.Columns {
		if exportDecisions[table.Name][c.Name] == decision {
			out = append(out, c)
		}
	}
	return out
}

package models

import (
	"time"

	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

const AccountBackupFormatVersion = 1

type AccountBackupManifest struct {
	FormatVersion int `json:"format_version"`
}

type AccountBackupPersonality struct {
	ID                     uuid.UUID `json:"id"`
	Name                   string    `json:"name"`
	SystemPrompt           string    `json:"system_prompt"`
	Scratchpad             string    `json:"scratchpad"`
	ScratchpadHistory      []string  `json:"scratchpad_history"`
	ArchivalModel          string    `json:"archival_model"`
	ScratchpadUpdatePrompt string    `json:"scratchpad_update_prompt"`
	MemorySearchPrompt     string    `json:"memory_search_prompt"`
	MemoryWritePrompt      string    `json:"memory_write_prompt"`
	AutoPinMemories        bool      `json:"auto_pin_memories"`
	// TurnSettingValues are the personality's reasoning effort and agent loop (ADR 0x026);
	// absent in older backups (= not set).
	TurnSettingValues
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AccountBackupMood struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	PromptSnippet    string    `json:"prompt_snippet"`
	RecommendedModel string    `json:"recommended_model,omitempty"`
	TurnSettingValues
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AccountBackupPersonalityMood struct {
	PersonalityID uuid.UUID `json:"personality_id"`
	MoodID        uuid.UUID `json:"mood_id"`
}

type AccountBackupChat struct {
	ID                         uuid.UUID  `json:"id"`
	Name                       string     `json:"name"`
	ModelName                  string     `json:"model_name,omitempty"`
	PersonalityID              *uuid.UUID `json:"personality_id,omitempty"`
	ActiveMoodID               *uuid.UUID `json:"active_mood_id,omitempty"`
	LastMessageTime            *time.Time `json:"last_message_time,omitempty"`
	CheckpointSummary          string     `json:"checkpoint_summary"`
	CheckpointUserMessageCount int        `json:"checkpoint_user_message_count"`
	LastCheckpointAt           *time.Time `json:"last_checkpoint_at,omitempty"`
	DisabledTools              []string   `json:"disabled_tools,omitempty"`
	IsAutoMood                 bool       `json:"is_auto_mood"`
	// ContextScope round-trips the chat's context scope; absent in older backups (= account).
	ContextScope ContextScope `json:"context_scope,omitempty"`
	// TurnSettingValues are the thread's own reasoning effort and agent loop (ADR 0x026).
	TurnSettingValues
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AccountBackupChatMessage struct {
	ID                    uuid.UUID     `json:"id"`
	ChatID                uuid.UUID     `json:"chat_id"`
	Message               string        `json:"message"`
	Origin                MessageOrigin `json:"origin"`
	ReadStatus            string        `json:"read_status"`
	GenerationModel       string        `json:"generation_model,omitempty"`
	GenerationPersonality string        `json:"generation_personality,omitempty"`
	GenerationMoodID      *uuid.UUID    `json:"generation_mood_id,omitempty"`
	SentAt                time.Time     `json:"sent_at"`
	Tokens                int64         `json:"tokens,omitempty"`
	// AgentRun is an Advanced reply's run record (ADR 0x026).
	AgentRun *AgentRun `json:"agent_run,omitempty"`
	// JobRun is the agent job a scheduled run's reply was written for (ADR 0x040).
	JobRun *JobRun `json:"job_run,omitempty"`
	// ExcludeFromMemory marks a message of a turn sent with memory saving off
	// (ChatMessage.ExcludeFromMemory); absent in older backups (= not flagged).
	ExcludeFromMemory bool `json:"exclude_from_memory,omitempty"`
	// FinalRoundOffset is where a reply's final round starts, the part read aloud
	// (ChatMessage.FinalRoundOffset); absent in older backups (= all of it).
	FinalRoundOffset int `json:"final_round_offset,omitempty"`
	// PreambleCommentary marks a reply whose text before FinalRoundOffset was vendor
	// commentary (ChatMessage.PreambleCommentary); absent in older backups (= not).
	PreambleCommentary bool `json:"preamble_commentary,omitempty"`
}

type AccountBackupChatMessageContextItem struct {
	ID            uuid.UUID `json:"id"`
	ChatMessageID uuid.UUID `json:"chat_message_id"`
	Type          string    `json:"type"`
	Content       string    `json:"content"`
}

type AccountBackupToolCall struct {
	ID            uuid.UUID `json:"id"`
	ChatMessageID uuid.UUID `json:"chat_message_id"`
	ToolName      string    `json:"tool_name"`
	ToolInput     string    `json:"tool_input,omitempty"`
	ToolOutput    string    `json:"tool_output,omitempty"`
	ToolError     string    `json:"tool_error,omitempty"`
	// Step is the Advanced step the call ran in (ADR 0x026); 0 for Standard turns.
	Step      int       `json:"step,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AccountBackupAgentJob struct {
	ID            uuid.UUID            `json:"id"`
	ChatID        *uuid.UUID           `json:"chat_id,omitempty"`
	PersonalityID *uuid.UUID           `json:"personality_id,omitempty"`
	ModelName     string               `json:"model_name,omitempty"`
	Title         *string              `json:"title,omitempty"`
	Prompt        string               `json:"prompt"`
	ScheduleInput string               `json:"schedule_input"`
	ScheduleType  AgentJobScheduleType `json:"schedule_type"`
	Schedule      *string              `json:"schedule,omitempty"`
	RunAt         *time.Time           `json:"run_at,omitempty"`
	Timezone      string               `json:"timezone"`
	// FollowUserTimezone is omitted by packets written before the field existed (false).
	FollowUserTimezone bool           `json:"follow_user_timezone,omitempty"`
	Status             AgentJobStatus `json:"status"`
	NextRunAt          *time.Time     `json:"next_run_at,omitempty"`
	LastRunAt          *time.Time     `json:"last_run_at,omitempty"`
	LastError          string         `json:"last_error,omitempty"`
	RunCount           int            `json:"run_count"`
	// RepeatIntervalMinutes, RepeatMaxRuns and RepeatRunCount describe a repeat series (ADR
	// 0x060); absent in packets written before repeat schedules.
	RepeatIntervalMinutes *int `json:"repeat_interval_minutes,omitempty"`
	RepeatMaxRuns         *int `json:"repeat_max_runs,omitempty"`
	RepeatRunCount        int  `json:"repeat_run_count,omitempty"`
	// Parameters and ParameterValues are the job's parameters (ADR 0x044); a backup is the
	// owner's own data, so it keeps the values too.
	Parameters      []modeltypes.JobParameter     `json:"parameters,omitempty"`
	ParameterValues modeltypes.JobParameterValues `json:"parameter_values,omitempty"`
	// TurnSettingValues are the job's reasoning effort and agent loop (ADR 0x026).
	TurnSettingValues
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AccountBackupRitual is a user-owned ritual (skill). Chat-message and MCP
// attachments are not exported in this pass; they can be re-linked in the UI.
type AccountBackupRitual struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Content       string     `json:"content"`
	Hotkeys       string     `json:"hotkeys"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	// Agent Skills fields (ADR 0x035). Absent in backups made before them: Slug is then derived
	// from Name and UserInvocable defaults to true.
	Slug                   string            `json:"slug,omitempty"`
	License                string            `json:"license,omitempty"`
	Compatibility          string            `json:"compatibility,omitempty"`
	Metadata               map[string]string `json:"metadata,omitempty"`
	AllowedTools           []string          `json:"allowed_tools,omitempty"`
	DisableModelInvocation bool              `json:"disable_model_invocation,omitempty"`
	UserInvocable          *bool             `json:"user_invocable,omitempty"`
	CreatedAt              time.Time         `json:"created_at"`
	UpdatedAt              time.Time         `json:"updated_at"`
}

type AccountBackupImportResult struct {
	FormatVersion int                                   `json:"format_version"`
	Sections      map[string]AccountBackupSectionResult `json:"sections"`
	Memories      MemoryImportResult                    `json:"memories"`
}

type AccountBackupSectionResult struct {
	Created    int `json:"created"`
	Duplicate  int `json:"duplicate"`
	Conflict   int `json:"conflict"`
	Skipped    int `json:"skipped"`
	Invalid    int `json:"invalid"`
	MissingRef int `json:"missing_ref"`
}

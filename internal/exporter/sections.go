package exporter

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
)

// Archive entries added after the first export format: each is a JSON array of the matching type
// below. They are optional on both sides. A server that predates them ignores entries it doesn't
// know, and an archive without them has nothing to restore from them, so SchemaVersion stays 1.
//
// Like PersonalityInput, the types are allowlists: a new column is left out until it is added here.
// Ids are the source account's own; the importer rewrites every one of them.
const (
	EntitiesFile = "entities.json"
	SkillsFile   = "skills.json"
	ModesFile    = "modes.json"
	JobsFile     = "jobs.json"
)

// Entity is one page of the agent-written entity wiki. PersonalityID is the personality it is
// pinned to; nil is a global page. ArchivedAt is set for a page an agent deleted.
type Entity struct {
	ID            uuid.UUID  `json:"id"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	PersonalityID *uuid.UUID `json:"personality_id,omitempty"`
	ArchivedAt    *time.Time `json:"archived_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// Skill is one skill (a ritual in the schema). Its connectors and bundle files are not carried.
type Skill struct {
	ID                     uuid.UUID         `json:"id"`
	Name                   string            `json:"name"`
	Slug                   string            `json:"slug"`
	Description            string            `json:"description"`
	Content                string            `json:"content"`
	Hotkeys                string            `json:"hotkeys,omitempty"`
	License                string            `json:"license,omitempty"`
	Compatibility          string            `json:"compatibility,omitempty"`
	Metadata               map[string]string `json:"metadata,omitempty"`
	AllowedTools           []string          `json:"allowed_tools,omitempty"`
	DisableModelInvocation bool              `json:"disable_model_invocation,omitempty"`
	UserInvocable          bool              `json:"user_invocable"`
	PersonalityID          *uuid.UUID        `json:"personality_id,omitempty"`
	CreatedAt              time.Time         `json:"created_at"`
	UpdatedAt              time.Time         `json:"updated_at"`
}

// Mode is one mode (a mood in the schema) with the personalities and skills it is attached to.
// RecommendedModel is a model's name.
type Mode struct {
	ID               uuid.UUID   `json:"id"`
	Name             string      `json:"name"`
	Description      string      `json:"description,omitempty"`
	PromptSnippet    string      `json:"prompt_snippet,omitempty"`
	RecommendedModel string      `json:"recommended_model,omitempty"`
	ReasoningEffort  string      `json:"reasoning_effort,omitempty"`
	AgentLoop        string      `json:"agent_loop,omitempty"`
	PersonalityIDs   []uuid.UUID `json:"personality_ids,omitempty"`
	SkillIDs         []uuid.UUID `json:"skill_ids,omitempty"`
	CreatedAt        time.Time   `json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

// Job is one scheduled job's definition. Its run history is not carried. Status is the source's;
// an import never makes a job active.
type Job struct {
	ID                    uuid.UUID                     `json:"id"`
	Title                 string                        `json:"title,omitempty"`
	Prompt                string                        `json:"prompt"`
	ScheduleInput         string                        `json:"schedule_input"`
	ScheduleType          string                        `json:"schedule_type"`
	Schedule              string                        `json:"schedule,omitempty"`
	RunAt                 *time.Time                    `json:"run_at,omitempty"`
	Timezone              string                        `json:"timezone"`
	FollowUserTimezone    bool                          `json:"follow_user_timezone,omitempty"`
	RepeatIntervalMinutes *int                          `json:"repeat_interval_minutes,omitempty"`
	RepeatMaxRuns         *int                          `json:"repeat_max_runs,omitempty"`
	RepeatRunCount        int                           `json:"repeat_run_count,omitempty"`
	Status                string                        `json:"status"`
	Model                 string                        `json:"model,omitempty"`
	ReasoningEffort       string                        `json:"reasoning_effort,omitempty"`
	AgentLoop             string                        `json:"agent_loop,omitempty"`
	Parameters            []modeltypes.JobParameter     `json:"parameters,omitempty"`
	ParameterValues       modeltypes.JobParameterValues `json:"parameter_values,omitempty"`
	PersonalityID         *uuid.UUID                    `json:"personality_id,omitempty"`
	ConversationID        *uuid.UUID                    `json:"conversation_id,omitempty"`
	SkillIDs              []uuid.UUID                   `json:"skill_ids,omitempty"`
	CreatedAt             time.Time                     `json:"created_at"`
	UpdatedAt             time.Time                     `json:"updated_at"`
}

// WriteSection writes rows as the JSON array at name (one of the section files above).
func WriteSection[T any](tree Tree, name string, rows []T) error {
	if rows == nil {
		rows = []T{}
	}
	b, err := marshalIndent(rows)
	if err != nil {
		return err
	}
	return tree.Write(name, b)
}

// ParseSection decodes a section file written by WriteSection.
func ParseSection[T any](data []byte) ([]T, error) {
	var rows []T
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

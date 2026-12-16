// Configuration authoring patches are intentionally narrower than ordinary API DTOs.
// Do not embed full mode or skill models or add metered, permission, or scope fields.
// TestAgentConfigurationPatchFieldAllowlist guards this security boundary; any change
// to these DTOs requires a security review of the tool and datastore allowlists (ADR 0x042).
package models

import "github.com/google/uuid"

// AgentModePatch deliberately excludes image and personality associations and the turn settings
// (agent loop, reasoning effort). RecommendedModel is set only by an approved update_mode.
//
// The Expected fields are compare-and-swap guards, not writable fields: each is the value the
// change was planned against, and the write is refused (ErrAgentConfigurationConflict) when the
// stored value differs, so a manual edit made meanwhile is never overwritten.
type AgentModePatch struct {
	Name                     *string
	ExpectedName             *string
	Description              *string
	ExpectedDescription      *string
	PromptSnippet            *string
	ExpectedPromptSnippet    *string
	RecommendedModel         *string
	ExpectedRecommendedModel *string
	RitualIDs                *[]uuid.UUID
	ExpectedRitualIDs        *[]uuid.UUID // compared as a set
}

// AgentSkillPatch deliberately excludes permission, scope, slug and file changes. The Expected
// fields are compare-and-swap guards, as in AgentModePatch.
type AgentSkillPatch struct {
	Name                *string
	ExpectedName        *string
	Description         *string
	ExpectedDescription *string
	Content             *string
	ExpectedContent     *string
	License             *string
	Compatibility       *string
}

type AgentConfigurationKind string

const (
	AgentConfigurationMode  AgentConfigurationKind = "mode"
	AgentConfigurationSkill AgentConfigurationKind = "skill"
)

// MaxAgentModeSkillIDs bounds agent attachment writes at both input and storage boundaries.
// It is a hard safety cap on the total resulting attachment list, not a tunable UX limit.
// Exceeding it rejects the whole agent write before storage work, rather than truncating skills.
// Revisit both the tool and datastore checks if this cap changes. Manual editing retains its
// existing limits.
const MaxAgentModeSkillIDs = 100

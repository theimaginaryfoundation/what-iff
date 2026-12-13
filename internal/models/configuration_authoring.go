// Configuration authoring patches are intentionally narrower than ordinary API DTOs.
// Do not embed full mode or skill models or add metered, permission, or scope fields.
// TestAgentConfigurationPatchFieldAllowlist guards this security boundary; any change
// to these DTOs requires a security review of the tool and datastore allowlists.
package models

import "github.com/google/uuid"

// AgentModePatch deliberately excludes image and personality associations and the turn settings
// (agent loop, reasoning effort). RecommendedModel is set only by an approved update_mode.
type AgentModePatch struct {
	Name                  *string
	Description           *string
	PromptSnippet         *string
	ExpectedPromptSnippet *string // Compare-and-swap guard for a text write, not a writable field.
	RecommendedModel      *string
	RitualIDs             *[]uuid.UUID
}

// AgentSkillPatch deliberately excludes permission, scope, slug and file changes.
type AgentSkillPatch struct {
	Name            *string
	Description     *string
	Content         *string
	ExpectedContent *string // Compare-and-swap guard for a text write, not a writable field.
	License         *string
	Compatibility   *string
}

type AgentConfigurationKind string

const (
	AgentConfigurationMode  AgentConfigurationKind = "mode"
	AgentConfigurationSkill AgentConfigurationKind = "skill"
)

// MaxAgentModeSkillIDs bounds agent attachment writes at both input and storage boundaries.
// Manual mode editing retains its existing limits.
const MaxAgentModeSkillIDs = 100

// Configuration authoring patches are intentionally narrower than ordinary API DTOs.
// Do not embed full mode or skill models or add metered, permission, or scope fields.
// TestAgentConfigurationPatchFieldAllowlist guards this security boundary.
package models

import "github.com/google/uuid"

// AgentModePatch deliberately excludes metered settings, image and personality associations.
type AgentModePatch struct {
	Name          *string
	Description   *string
	PromptSnippet *string
	RitualIDs     *[]uuid.UUID
}

// AgentSkillPatch deliberately excludes permission, scope, slug and file changes.
type AgentSkillPatch struct {
	Name          *string
	Description   *string
	Content       *string
	License       *string
	Compatibility *string
}

type AgentConfigurationKind string

const (
	AgentConfigurationMode  AgentConfigurationKind = "mode"
	AgentConfigurationSkill AgentConfigurationKind = "skill"
)

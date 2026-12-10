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

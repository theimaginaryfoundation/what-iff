package agent

import (
	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// FormatSkills renders skills for a prompt that has no skills segment of its own (a sub-agent's
// task): each skill's instructions in a <skill name="slug"> block, preceded by a blank line.
// Empty when no skill has instructions.
func FormatSkills(skills []*models.Ritual) string {
	blocks := formatSkillBlocks(skills)
	if blocks == "" {
		return ""
	}
	return "\n\n" + blocks
}

// SkillIDs returns the ids of skills, in order.
func SkillIDs(skills []*models.Ritual) []uuid.UUID {
	ids := make([]uuid.UUID, len(skills))
	for i, skill := range skills {
		ids[i] = skill.ID
	}
	return ids
}

package agent_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func TestSkillIDs(t *testing.T) {
	t.Run("no skills", func(t *testing.T) {
		skills := []*models.Ritual{}
		ids := agent.SkillIDs(skills)
		assert.Empty(t, ids)
	})

	t.Run("single skill", func(t *testing.T) {
		exampleID := uuid.New()
		skills := []*models.Ritual{{ID: exampleID}}
		ids := agent.SkillIDs(skills)
		assert.Len(t, ids, 1)
		assert.Equal(t, exampleID, ids[0])
	})

	t.Run("multiple skills", func(t *testing.T) {
		id1 := uuid.New()
		id2 := uuid.New()
		skills := []*models.Ritual{{ID: id1}, {ID: id2}}
		ids := agent.SkillIDs(skills)
		assert.Len(t, ids, 2)
		assert.Equal(t, []uuid.UUID{id1, id2}, ids)
	})
}

func TestFormatSkills(t *testing.T) {
	t.Run("no skills", func(t *testing.T) {
		skills := []*models.Ritual{}
		result := agent.FormatSkills(skills)
		assert.Equal(t, "", result)
	})

	t.Run("single skill", func(t *testing.T) {
		content := "First skill"
		skills := []*models.Ritual{{Slug: "first", Content: content}}
		result := agent.FormatSkills(skills)
		expected := fmt.Sprintf("\n\n<skill name=\"first\">\n%s\n</skill>", content)
		assert.Equal(t, expected, result)
	})

	t.Run("multiple skills", func(t *testing.T) {
		contents := []string{"First skill", "Second skill"}
		skills := []*models.Ritual{{Name: "First Skill", Content: contents[0]}, {Slug: "second", Content: contents[1]}}
		result := agent.FormatSkills(skills)
		// A skill with no slug yet is named from its display name.
		expected := fmt.Sprintf("\n\n<skill name=\"first-skill\">\n%s\n</skill>\n\n<skill name=\"second\">\n%s\n</skill>", contents[0], contents[1])
		assert.Equal(t, expected, result)
	})
}

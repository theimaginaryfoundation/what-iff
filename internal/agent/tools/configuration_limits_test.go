package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfigurationOnlyAddsApprovalContract(t *testing.T) {
	value := "test"
	for _, tc := range []struct {
		name string
		args UpdateModeArgs
		want bool
	}{
		{"context_append", UpdateModeArgs{ContextAppend: &value}, true},
		{"add_skills", UpdateModeArgs{AddSkills: []string{value}}, true},
		{"both additions", UpdateModeArgs{ContextAppend: &value, AddSkills: []string{value}}, true},
		{"name", UpdateModeArgs{Name: &value}, false},
		{"description", UpdateModeArgs{Description: &value}, false},
		{"model", UpdateModeArgs{Model: &value}, false},
		{"context", UpdateModeArgs{Context: &value}, false},
		{"context_edits", UpdateModeArgs{ContextEdits: []PromptEdit{{Find: value}}}, false},
		{"remove_skills", UpdateModeArgs{RemoveSkills: []string{value}}, false},
		{"mixed", UpdateModeArgs{ContextAppend: &value, Name: &value}, false},
	} {
		t.Run("mode/"+tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.args.OnlyAdds())
		})
	}
	for _, tc := range []struct {
		name string
		args UpdateSkillArgs
		want bool
	}{
		{"content_append", UpdateSkillArgs{ContentAppend: &value}, true},
		{"name", UpdateSkillArgs{Name: &value}, false},
		{"description", UpdateSkillArgs{Description: &value}, false},
		{"content", UpdateSkillArgs{Content: &value}, false},
		{"content_edits", UpdateSkillArgs{ContentEdits: []PromptEdit{{Find: value}}}, false},
		{"mixed", UpdateSkillArgs{ContentAppend: &value, Name: &value}, false},
	} {
		t.Run("skill/"+tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, tc.args.OnlyAdds())
		})
	}
	require.Contains(t, UpdateModeToolDescription, "context_append")
	require.Contains(t, UpdateModeToolDescription, "add_skills")
	require.Contains(t, UpdateSkillToolDescription, "content_append")
}

func TestConfigurationCleanRefs(t *testing.T) {
	got, err := cleanRefs("skills", []string{"  First ", "", "first", "SECOND", "second"})
	require.NoError(t, err)
	require.Equal(t, []string{"First", "SECOND"}, got)
	_, err = cleanRefs("skills", make([]string, maxAuthoringRefs))
	require.NoError(t, err)
	_, err = cleanRefs("skills", make([]string, maxAuthoringRefs+1))
	require.ErrorContains(t, err, "at most")
}

func TestConfigurationCleanEdits(t *testing.T) {
	got, err := cleanEdits("edits", []rawTextEdit{{Find: " old ", Replace: " "}})
	require.NoError(t, err)
	require.Equal(t, []PromptEdit{{Find: "old", Replace: ""}}, got)
	_, err = cleanEdits("edits", []rawTextEdit{{Find: " "}})
	require.ErrorContains(t, err, "edits[0] has an empty find")
	raw := make([]rawTextEdit, maxAuthoringEdits)
	for i := range raw {
		raw[i].Find = "text"
	}
	_, err = cleanEdits("edits", raw)
	require.NoError(t, err)
	_, err = cleanEdits("edits", append(raw, rawTextEdit{Find: "text"}))
	require.ErrorContains(t, err, "at most")
}

func TestConfigurationAppendRuneLimit(t *testing.T) {
	require.NoError(t, checkAppend("append", nil))
	atLimit := strings.Repeat("界", MaxAppendRunes)
	require.NoError(t, checkAppend("append", &atLimit))
	over := atLimit + "界"
	require.ErrorContains(t, checkAppend("append", &over), "limited to")
}

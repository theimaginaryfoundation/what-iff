package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCreatePersonalityArgs(t *testing.T) {
	t.Run("a prompt the model wrote", func(t *testing.T) {
		got, err := ParseCreatePersonalityArgs([]byte(`{"name":" Bo ","system_prompt":" You are Bo. ","answers":[],"accent_color":"#123456"}`))
		require.NoError(t, err)
		assert.Equal(t, CreatePersonalityArgs{Name: "Bo", SystemPrompt: "You are Bo."}, got)
		assert.False(t, got.Generate())
	})

	t.Run("answers for the generator, empty items dropped, name optional", func(t *testing.T) {
		got, err := ParseCreatePersonalityArgs([]byte(`{"name":"","system_prompt":"","answers":[
			{"question":" Tone? ","answer":" dry "},
			{"question":"","answer":""},
			{"question":"Unanswered?","answer":"  "}
		]}`))
		require.NoError(t, err)
		assert.True(t, got.Generate())
		assert.Equal(t, []PersonalityAnswer{{Question: "Tone?", Answer: "dry"}}, got.Answers)
		assert.Empty(t, got.Name)
	})

	t.Run("long answers are clipped", func(t *testing.T) {
		long := strings.Repeat("a", maxPersonalityAnswerChars+50)
		got, err := ParseCreatePersonalityArgs([]byte(`{"answers":[{"question":"Q?","answer":"` + long + `"}]}`))
		require.NoError(t, err)
		assert.Len(t, []rune(got.Answers[0].Answer), maxPersonalityAnswerChars+1, "clipped, with an ellipsis")
		assert.True(t, strings.HasSuffix(got.Answers[0].Answer, "…"))
	})

	refusals := []struct {
		name, input, want string
	}{
		{"neither", `{"name":"Bo"}`, "ask the user first"},
		{"both", `{"system_prompt":"You are Bo.","answers":[{"question":"Q?","answer":"A"}]}`, "not both"},
		{"answer without question", `{"answers":[{"question":"","answer":"A"}]}`, "answers[0] has an answer but no question"},
		{"too many", `{"answers":[` + strings.TrimSuffix(strings.Repeat(`{"question":"Q?","answer":"A"},`, MaxPersonalityAnswers+1), ",") + `]}`, "at most 20 answers"},
		{"too long overall", `{"answers":[` + strings.TrimSuffix(strings.Repeat(`{"question":"Q?","answer":"`+strings.Repeat("x", 1900)+`"},`, 7), ",") + `]}`, "too long"},
		{"not json", `{`, "invalid create_personality arguments"},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseCreatePersonalityArgs([]byte(tt.input))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

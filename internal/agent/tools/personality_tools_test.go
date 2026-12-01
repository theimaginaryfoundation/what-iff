package tools

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseUpdatePersonalityArgs_PromptEdits(t *testing.T) {
	args, err := ParseUpdatePersonalityArgs([]byte(`{"prompt_edits":[{"find":"  You are terse.\n","replace":" You are warm. "}],"prompt_append":" Puns. ","system_prompt":""}`))
	require.NoError(t, err)
	assert.Equal(t, []PromptEdit{{Find: "You are terse.", Replace: "You are warm."}}, args.PromptEdits)
	require.NotNil(t, args.PromptAppend)
	assert.Equal(t, "Puns.", *args.PromptAppend)
	assert.Nil(t, args.SystemPrompt)
	assert.True(t, args.ChangesPrompt())

	for raw, want := range map[string]string{
		`{"prompt_edits":[{"find":"  ","replace":"x"}]}`:                              "empty find",
		`{"system_prompt":"You are Bo.","prompt_append":"Hi."}`:                       "not both",
		`{"system_prompt":"You are Bo.","prompt_edits":[{"find":"a","replace":"b"}]}`: "not both",
		`{"prompt_edits":[],"prompt_append":""}`:                                      "nothing to change",
	} {
		_, err := ParseUpdatePersonalityArgs([]byte(raw))
		require.Error(t, err, raw)
		assert.Contains(t, err.Error(), want, raw)
	}
}

func TestApplyPromptEdits(t *testing.T) {
	appendText := "You love puns."
	got, err := ApplyPromptEdits("You are Ada.\nYou are terse.\n", []PromptEdit{
		{Find: "terse", Replace: "warm"},
		{Find: "You are warm.", Replace: "You are warm and kind."}, // sees the first edit
	}, &appendText)
	require.NoError(t, err)
	assert.Equal(t, "You are Ada.\nYou are warm and kind.\n\nYou love puns.", got)

	got, err = ApplyPromptEdits("You are Ada.\nYou are terse.", []PromptEdit{{Find: "\nYou are terse.", Replace: ""}}, nil)
	require.NoError(t, err)
	assert.Equal(t, "You are Ada.", got, "an empty replace deletes")

	_, err = ApplyPromptEdits("You are Ada.", []PromptEdit{{Find: "Bo", Replace: "x"}}, nil)
	assert.True(t, errors.Is(err, ErrPromptEditNoMatch))
	assert.Contains(t, err.Error(), "prompt_edits[0]")

	_, err = ApplyPromptEdits("a a", []PromptEdit{{Find: "a", Replace: "b"}}, nil)
	assert.ErrorContains(t, err, "occurs 2 times")
}

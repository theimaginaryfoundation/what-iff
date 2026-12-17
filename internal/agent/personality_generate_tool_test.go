package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// fakeGenerator records the generator's input and returns result (or err).
func fakeGenerator(input *string, result *GeneratePersonalityResult, err error) func(context.Context, string) (*GeneratePersonalityResult, error) {
	return func(_ context.Context, in string) (*GeneratePersonalityResult, error) {
		*input = in
		return result, err
	}
}

var wrenAnswers = []map[string]any{
	{"question": "Who is it for?", "answer": "Me, when I can't sleep"},
	{"question": "What should it help with?", "answer": "Winding down; small talk about the sea"},
	{"question": "", "answer": ""}, // models fill in empty items: dropped
}

func TestCreatePersonality_FromAnswersShowsTheGeneratedPrompt(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	var input string
	h.a.testHooks.GeneratePersonality = fakeGenerator(&input, &GeneratePersonalityResult{
		SystemPrompt: "  You are Wren, who keeps the lighthouse.  ",
		AboutMe:      "A quiet keeper of lights.",
		Names:        []string{"Wren", "Keeper", "", "wren", "Tide"},
	}, nil)

	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": "", "answers": wrenAnswers, "system_prompt": ""})
	p := nextPrompt(t, h.prompts)

	// The answers reach the generator in order, as question and answer.
	assert.Contains(t, input, "**Who is it for?**: Me, when I can't sleep\n**What should it help with?**: Winding down; small talk about the sea\n")
	// The card shows what will be saved: the generated prompt, and the first name idea.
	assert.Equal(t, []models.AgentPromptChange{
		{Field: "name", Label: "Name", After: "Wren"},
		{Field: "system_prompt", Label: "Prompt", After: "You are Wren, who keeps the lighthouse.", Long: true},
	}, p.Payload.Changes)
	assert.Contains(t, p.Payload.Message, "personality generator")
	assert.Contains(t, p.Payload.Message, "Other name ideas: Keeper, Tide")
	assert.Equal(t, 0, h.people.creates)

	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.NoError(t, o.err)
	res := decode(t, o.out)
	assert.Equal(t, "created", res["status"])
	assert.Equal(t, true, res["generated"])
	assert.Equal(t, "A quiet keeper of lights.", res["about"])
	assert.Equal(t, "Wren", res["name"])
	assert.Equal(t, 1, h.people.creates)
}

func TestCreatePersonality_FromAnswersKeepsTheGivenName(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	var input string
	h.a.testHooks.GeneratePersonality = fakeGenerator(&input, &GeneratePersonalityResult{SystemPrompt: "You are Wren.", Names: []string{"Wren", "Tide"}}, nil)

	done := h.call(t, context.Background(), "create_personality", map[string]any{"name": "Old Tom", "answers": wrenAnswers})
	p := nextPrompt(t, h.prompts)
	assert.Equal(t, "Old Tom", p.Payload.Changes[0].After)
	assert.Contains(t, p.Payload.Message, "Other name ideas: Wren, Tide")
	h.answer(t, p, models.AgentPromptResponse{Action: models.AgentPromptDecline})
	o := wait(t, done)
	require.NoError(t, o.err)
	assert.Equal(t, 0, h.people.creates)
}

func TestCreatePersonality_GeneratorProblemsAskNobody(t *testing.T) {
	tests := []struct {
		name   string
		result *GeneratePersonalityResult
		err    error
		want   string
	}{
		{name: "unavailable (mock/local backend)", err: errPersonalityGenerationUnavailable, want: "write the system_prompt yourself"},
		{name: "model call failed", err: errors.New("upstream 500"), want: "the personality generator failed (upstream 500)"},
		{name: "empty prompt", result: &GeneratePersonalityResult{SystemPrompt: "  "}, want: "returned no prompt"},
		{name: "no name anywhere", result: &GeneratePersonalityResult{SystemPrompt: "You are someone."}, want: "Personality name is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newApprovalHarness(t, time.Minute)
			var input string
			h.a.testHooks.GeneratePersonality = fakeGenerator(&input, tt.result, tt.err)
			o := wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"answers": wrenAnswers}))
			require.Error(t, o.err)
			assert.Contains(t, o.err.Error(), tt.want)
			select {
			case <-h.prompts.created:
				t.Fatal("no card when there is nothing to approve")
			default:
			}
		})
	}
}

func TestCreatePersonality_NeedsAnswersOrAPrompt(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	o := wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo"}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "ask the user first")
	o = wait(t, h.call(t, context.Background(), "create_personality", map[string]any{"name": "Bo", "system_prompt": "You are Bo.", "answers": wrenAnswers}))
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), "not both")
}

func TestUpdatePersonality_PartialLabelFailureAuditsWhatWasSaved(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.people.failLabelKey = "thinking"
	done := h.call(t, context.Background(), "update_personality", map[string]any{
		"name":              "Ada Lovelace",
		"expression_labels": []map[string]any{{"key": "happy", "label": "Beaming"}, {"key": "thinking", "label": "Mulling"}},
	})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.Error(t, o.err)
	assert.Contains(t, o.err.Error(), `saved name, expression_label:happy, but not the label of "thinking"`)
	require.Len(t, h.people.audits, 1, "what was saved is audited even though the call failed")
	assert.Equal(t, []string{"name", "expression_label:happy"}, h.people.audits[0].Fields)
	assert.Equal(t, "Ada Lovelace", h.people.audits[0].PersonalityName)
}

func TestUpdatePersonality_FirstLabelFailureSavesAndAuditsNothing(t *testing.T) {
	h := newApprovalHarness(t, time.Minute)
	h.people.failLabelKey = "happy"
	done := h.call(t, context.Background(), "update_personality", map[string]any{
		"expression_labels": []map[string]any{{"key": "happy", "label": "Beaming"}},
	})
	h.answer(t, nextPrompt(t, h.prompts), models.AgentPromptResponse{Action: models.AgentPromptAccept})
	o := wait(t, done)
	require.Error(t, o.err)
	assert.True(t, strings.Contains(o.err.Error(), "nothing was changed"), o.err.Error())
	assert.Empty(t, h.people.audits)
}

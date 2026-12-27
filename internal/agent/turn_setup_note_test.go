package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

func setupNoteChat(model string, p models.ModelProvider) *chatContext {
	c := makeChatContext(model)
	c.modelProvider = string(p)
	c.modelVisionSupport = true
	c.chat.ToolsEnabled = true
	return c
}

func TestTurnSetupNote(t *testing.T) {
	tests := []struct {
		name    string
		chatCtx func() *chatContext
		want    []string
		notWant []string
	}{
		{
			name: "names the model, its provider, and where each setting came from",
			chatCtx: func() *chatContext {
				c := setupNoteChat("gpt-5.1", models.ModelProviderOpenAI)
				c.modelReasoningSupport = models.ReasoningSupportOptional
				c.reasoningEffort = models.ReasoningEffortHigh
				c.turnSettings = models.TurnSettings{
					ReasoningEffort: models.ReasoningEffortHigh, ReasoningEffortSource: models.SettingSourceThread,
					AgentLoop: models.AgentLoopAdvanced, AgentLoopSource: models.SettingSourceMode,
				}
				return c
			},
			want: []string{
				"- Model: gpt-5.1 from OpenAI\n",
				"- Reasoning effort: high, set on this thread.\n",
				"- Agent loop: Advanced, set by the active mode.\n",
			},
			notWant: []string{"Images:", "Tools:"},
		},
		{
			name: "names the model by its API name, with nothing for what it lacks",
			chatCtx: func() *chatContext {
				return setupNoteChat("claude-opus-5-5", models.ModelProviderAnthropic)
			},
			want: []string{
				"- Model: claude-opus-5-5 from Anthropic\n",
				"- Reasoning effort: not set (model default).\n",
				"- Agent loop: Standard.\n",
			},
		},
		{
			name: "reports the effort the model runs at, not the one picked",
			chatCtx: func() *chatContext {
				c := setupNoteChat("glm-5", models.ModelProviderZAI)
				c.modelReasoningSupport = models.ReasoningSupportAlways
				c.turnSettings = models.TurnSettings{ReasoningEffort: models.ReasoningEffortOff, ReasoningEffortSource: models.SettingSourceAccount}
				c.reasoningEffort = models.EffectiveReasoningEffort(models.ReasoningSupportAlways, models.ReasoningEffortOff)
				return c
			},
			want: []string{"- Reasoning effort: low (this model always reasons; off is the user's account default).\n"},
		},
		{
			name: "an effort an always-reasoning model takes as picked has no clamp note",
			chatCtx: func() *chatContext {
				c := setupNoteChat("glm-5", models.ModelProviderZAI)
				c.modelReasoningSupport = models.ReasoningSupportAlways
				c.turnSettings = models.TurnSettings{ReasoningEffort: models.ReasoningEffortHigh, ReasoningEffortSource: models.SettingSourceThread}
				c.reasoningEffort = models.EffectiveReasoningEffort(models.ReasoningSupportAlways, models.ReasoningEffortHigh)
				return c
			},
			want: []string{"- Reasoning effort: high, set on this thread.\n"},
		},
		{
			name: "a chosen Standard loop says who chose it",
			chatCtx: func() *chatContext {
				c := setupNoteChat("gpt-5.1", models.ModelProviderOpenAI)
				c.turnSettings = models.TurnSettings{AgentLoop: models.AgentLoopStandard, AgentLoopSource: models.SettingSourceThread}
				return c
			},
			want: []string{"- Agent loop: Standard, set on this thread.\n"},
		},
		{
			name: "an on/off model says on",
			chatCtx: func() *chatContext {
				c := setupNoteChat("mimo-x", models.ModelProviderXiaomi)
				c.modelReasoningSupport = models.ReasoningSupportToggle
				c.turnSettings = models.TurnSettings{ReasoningEffort: models.ReasoningEffortHigh, ReasoningEffortSource: models.SettingSourceJob}
				c.reasoningEffort = models.EffectiveReasoningEffort(models.ReasoningSupportToggle, models.ReasoningEffortHigh)
				return c
			},
			want: []string{"- Reasoning effort: on, set on this job.\n"},
		},
		{
			name: "says what the turn lacks",
			chatCtx: func() *chatContext {
				c := setupNoteChat("plain", models.ModelProviderOpenAI)
				c.modelReasoningSupport = models.ReasoningSupportNone
				c.modelVisionSupport = false
				c.chat.ToolsEnabled = false
				return c
			},
			want: []string{
				"- Reasoning effort: this model has no reasoning setting.\n",
				"- Images: this model can't see images.\n",
				"- Tools: this model can't use tools.\n",
			},
		},
		{
			name: "a connection's address and key stay out",
			chatCtx: func() *chatContext {
				c := setupNoteChat("llama", "custom")
				c.connection = &ConnectionEndpoint{Preset: "custom", BaseURL: "http://10.0.0.5:8080/v1", Key: "sk-secret"}
				return c
			},
			want:    []string{"- Model: llama through the user's own provider connection\n"},
			notWant: []string{"10.0.0.5", "sk-secret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := turnSetupNote(tt.chatCtx(), "")
			for _, w := range tt.want {
				require.Contains(t, got, w)
			}
			for _, w := range tt.notWant {
				require.NotContains(t, got, w)
			}
		})
	}
	require.Empty(t, turnSetupNote(makeChatContext(" "), ""), "a turn with no model says nothing")
}

func TestTurnSetupNote_ModelChange(t *testing.T) {
	c := setupNoteChat("gemini-2.5-pro", models.ModelProviderGoogle)
	require.Contains(t, turnSetupNote(c, "gpt-5.6-luna"),
		"- Model: gemini-2.5-pro from Google Gemini (new; the last reply was from gpt-5.6-luna)\n")
	require.Contains(t, turnSetupNote(c, "gemini-2.5-pro"), "- Model: gemini-2.5-pro from Google Gemini\n", "the same model is not news")
	require.Contains(t, turnSetupNote(c, ""), "- Model: gemini-2.5-pro from Google Gemini\n", "a thread with no earlier reply has nothing to compare")
}

func TestPriorGenerationModel(t *testing.T) {
	reply := func(model string) *models.ChatMessage {
		return &models.ChatMessage{Origin: models.MessageOriginAssistant, GenerationModel: model}
	}
	user := &models.ChatMessage{Origin: models.MessageOriginUser, GenerationModel: "ignored"}
	require.Equal(t, "gpt-5.1", priorGenerationModel([]*models.ChatMessage{reply("gpt-4.1"), reply("gpt-5.1"), user}, nil))
	require.Equal(t, "gpt-4.1", priorGenerationModel([]*models.ChatMessage{reply("gpt-4.1"), reply("none"), reply("")}, nil),
		"a reply no model wrote is skipped")
	require.Equal(t, "claude-opus-5-5", priorGenerationModel(nil, [][2]*models.ChatMessage{{user, reply("claude-opus-5-5")}}),
		"falls back to the carry-over before the checkpoint")
	require.Empty(t, priorGenerationModel(nil, nil))
}

// buildSetupNoteTurn is the turn's context through the real call site.
func buildSetupNoteTurn(t *testing.T, chatCtx *chatContext) *provider.ModelContext {
	t.Helper()
	a := testAgentWithHistoryOverride(makeHistory())
	current := &models.ChatMessage{ID: uuid.New(), ChatID: chatCtx.chat.ID, Message: "hi", Origin: models.MessageOriginUser}
	mc, err := a.buildModelContextForChatMessage(context.Background(), chatCtx.chat.UserID, current, chatCtx, nil)
	require.NoError(t, err)
	return mc
}

const setupNoteOpening = "Your setup for this reply"

// Switching model or effort must leave everything before the note, the part a provider caches,
// byte for byte the same.
func TestBuildModelContext_SetupNoteStaysAfterTheCachedPart(t *testing.T) {
	first := setupNoteChat("gpt-5.1", models.ModelProviderOpenAI)
	second := setupNoteChat("gpt-5.2", models.ModelProviderOpenAI)
	second.chat = first.chat
	second.modelReasoningSupport = models.ReasoningSupportOptional
	second.reasoningEffort = models.ReasoningEffortHigh

	one, two := buildSetupNoteTurn(t, first), buildSetupNoteTurn(t, second)
	require.Equal(t, len(one.Segments), len(two.Segments))
	noteAt := -1
	for i, seg := range one.Segments {
		if strings.Contains(seg.Content, setupNoteOpening) {
			require.Equal(t, -1, noteAt, "the note appears once")
			noteAt = i
			require.False(t, seg.Cacheable)
		}
	}
	require.Equal(t, len(one.Segments)-2, noteAt, "the note is the last thing before the user message")
	require.Equal(t, one.Segments[:noteAt], two.Segments[:noteAt])
	require.Contains(t, two.Segments[noteAt].Content, "gpt-5.2")
	require.Contains(t, two.Segments[noteAt].Content, "Reasoning effort: high")
}

func hasSetupNote(mc *provider.ModelContext) bool {
	for _, seg := range mc.Segments {
		if strings.Contains(seg.Content, setupNoteOpening) {
			return true
		}
	}
	return false
}

func TestBuildModelContext_SetupNoteSeam(t *testing.T) {
	chatCtx := setupNoteChat("gpt-5.1", models.ModelProviderOpenAI)
	require.True(t, hasSetupNote(buildSetupNoteTurn(t, chatCtx)))

	setPromptSeam(t, &baseSystemPromptNormsForChat, answer("Tenant norms."))
	require.False(t, hasSetupNote(buildSetupNoteTurn(t, chatCtx)), "a deployment's own base prompt leaves the model unnamed")

	prev := turnSetupNoteForChat
	t.Cleanup(func() { turnSetupNoteForChat = prev })
	turnSetupNoteForChat = func(context.Context, *Agent, *models.Chat) bool { return true }
	require.True(t, hasSetupNote(buildSetupNoteTurn(t, chatCtx)), "the seam decides when it is set")
	turnSetupNoteForChat = func(context.Context, *Agent, *models.Chat) bool { return false }
	require.False(t, hasSetupNote(buildSetupNoteTurn(t, chatCtx)))
}

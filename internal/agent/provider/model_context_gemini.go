package provider

import (
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"
)

// renderGeminiMessages maps ModelContext segments into Chat Completions messages.
//
// Gemini's OpenAI-compatible endpoint has no "developer" role and does not support
// the Responses API's input-item shapes, so this renderer is intentionally simpler
// than the OpenAI Responses renderer: system-ish segments become system messages and
// everything conversational becomes user/assistant turns.
//
// History is replayed as plain text: no assistant turn carries tool_calls, and tool
// results arrive as user text. That is what keeps MiMo's thinking-mode rule out of
// play across turns (every historical assistant tool-call message must echo its
// reasoning_content, else a 400). If history ever starts replaying real tool calls
// here, attach each turn's stored model_reasoning as reasoning_content, as
// chatCompletionAssistantReplay does within a turn.
func renderGeminiMessages(ctx *ModelContext) []openai.ChatCompletionMessageParamUnion {
	if ctx == nil {
		return nil
	}
	messages := make([]openai.ChatCompletionMessageParamUnion, 0, len(ctx.Segments))
	for _, seg := range ctx.Segments {
		switch seg.Kind {
		case SegmentKindSystemPrompt:
			messages = append(messages, openai.SystemMessage(seg.Content))
		case SegmentKindScratchpad:
			messages = append(messages, openai.SystemMessage("Current Scratchpad contents:\n"+seg.Content))
		case SegmentKindCheckpointSummary:
			messages = append(messages, openai.SystemMessage("Conversation checkpoint summary:\n"+seg.Content))
		case SegmentKindPreContext:
			// With the other system material, after the scratchpad and summary.
			messages = append(messages, openai.SystemMessage(seg.Content))
		case SegmentKindPostContext:
			// No developer role here: a user message just before the new turn, as for the other
			// developer context.
			messages = append(messages, openai.UserMessage(seg.Content))
		case SegmentKindHistoryTurn:
			appendGeminiHistoryTurn(&messages, seg)
		case SegmentKindHistoryToolCalls:
			// No developer role here, and a system message mid-conversation is not accepted
			// everywhere: a user message after the assistant turn, like the other developer context.
			messages = append(messages, openai.UserMessage(seg.Content))
		case SegmentKindMemoryContext:
			messages = append(messages,
				openai.UserMessage(fmt.Sprintf("[CONTEXT] Here are potentially relevant memories:\n\n%s", seg.Content)),
				openai.AssistantMessage("Understood. I have the memories in context."),
			)
		case SegmentKindUserMessage, SegmentKindExpressionPortrait:
			appendGeminiUserTurn(&messages, seg.Content, seg.UserImages)
		case SegmentKindDeveloperContext, SegmentKindRetrievedContext, SegmentKindMood, SegmentKindSkills, SegmentKindSkillsIndex, SegmentKindAttachmentContext, SegmentKindToolResult:
			if strings.TrimSpace(seg.Content) == "" {
				break
			}
			messages = append(messages, openai.UserMessage(seg.Content))
		}
	}
	return messages
}

// appendGeminiHistoryTurn maps a prior turn. An assistant message cannot carry images here, so
// the ones a reply had follow it in a captioned user message, as on the other providers.
func appendGeminiHistoryTurn(messages *[]openai.ChatCompletionMessageParamUnion, seg ModelContextSegment) {
	hasImages := toolResultHasImageBytes(seg.UserImages)
	switch {
	case seg.Role == RoleAssistant:
		if !hasImages || strings.TrimSpace(seg.Content) != "" {
			*messages = append(*messages, openai.AssistantMessage(seg.Content))
		}
		if hasImages {
			appendGeminiUserTurn(messages, HistoryAssistantImageCaption, seg.UserImages)
		}
	case hasImages:
		appendGeminiUserTurn(messages, seg.Content, seg.UserImages)
	default:
		*messages = append(*messages, openai.UserMessage(seg.Content))
	}
}

// appendChatCompletionToolImages adds the images a round's tools produced as captioned user
// messages. It is called after the whole round's tool messages, which must stay together: these
// APIs take only text in a tool message.
func appendChatCompletionToolImages(messages *[]openai.ChatCompletionMessageParamUnion, results []ToolResult) {
	for _, r := range results {
		if toolResultHasImageBytes(r.Images) {
			appendGeminiUserTurn(messages, GeneratedToolImageCaption, r.Images)
		}
	}
}

// appendGeminiUserTurn maps a user-role segment (final user message or expression portrait)
// into Chat Completions user messages, including multimodal parts when RawBytes are set.
func appendGeminiUserTurn(messages *[]openai.ChatCompletionMessageParamUnion, text string, images []UserMessageImage) {
	parts := geminiUserMessageParts(text, images)
	if len(parts) == 0 {
		return
	}
	if len(parts) == 1 && parts[0].OfText != nil && !param.IsOmitted(parts[0].OfText) {
		*messages = append(*messages, openai.UserMessage(parts[0].OfText.Text))
		return
	}
	*messages = append(*messages, openai.UserMessage(parts))
}

// geminiUserMessageParts builds Chat Completions content parts for a user turn.
// Images are sent as base64 data URLs when RawBytes is populated (same prefetch path
// as Claude vision); otherwise the turn is text-only.
func geminiUserMessageParts(text string, images []UserMessageImage) []openai.ChatCompletionContentPartUnionParam {
	parts := make([]openai.ChatCompletionContentPartUnionParam, 0, len(images)+1)
	if strings.TrimSpace(text) != "" {
		parts = append(parts, openai.TextContentPart(text))
	}
	for _, im := range images {
		if len(im.RawBytes) == 0 {
			continue
		}
		mt := im.MediaType
		if strings.TrimSpace(mt) == "" {
			mt = "image/jpeg"
		}
		url := imageDataURL(mt, im.RawBytes)
		parts = append(parts, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{
			URL: url,
		}))
	}
	return parts
}

// BuildOpenAIChatCompletionParams builds Chat Completions params from the model context.
// Shared by Gemini and other OpenAI-compatible Chat Completions providers (Mistral, DeepSeek, Qwen, Xiaomi, Meta, Moonshot).
func (m *ModelContext) BuildOpenAIChatCompletionParams(model string) openai.ChatCompletionNewParams {
	return openai.ChatCompletionNewParams{
		Model:               shared.ChatModel(model),
		Messages:            renderGeminiMessages(m),
		MaxCompletionTokens: openai.Int(int64(DefaultMaxContentLength)),
	}
}

// BuildGeminiParams is an alias for BuildOpenAIChatCompletionParams kept for Gemini call sites.
func (m *ModelContext) BuildGeminiParams(model string) openai.ChatCompletionNewParams {
	return m.BuildOpenAIChatCompletionParams(model)
}

// OpenAIChatCompletionFunctionTool builds a Chat Completions function tool from a provider-neutral
// function spec. Reuses the Claude schema sanitizer to strip JSON-schema features that
// some providers reject, keeping shared agent tool specs portable.
func OpenAIChatCompletionFunctionTool(name, description string, properties map[string]interface{}, required []string) openai.ChatCompletionToolUnionParam {
	params := shared.FunctionParameters{
		"type":                 "object",
		"additionalProperties": false,
	}
	sanitized := sanitizeClaudeSchemaProperties(properties)
	if len(sanitized) > 0 {
		params["properties"] = sanitized
		if len(required) > 0 {
			params["required"] = required
		}
	}
	// Gemini rejects parameterless tools when parameters is an empty object; omit it.
	return openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
		Name:        name,
		Description: openai.String(description),
		Parameters:  params,
	})
}

// GeminiFunctionTool is an alias for OpenAIChatCompletionFunctionTool kept for Gemini call sites.
func GeminiFunctionTool(name, description string, properties map[string]interface{}, required []string) openai.ChatCompletionToolUnionParam {
	return OpenAIChatCompletionFunctionTool(name, description, properties, required)
}

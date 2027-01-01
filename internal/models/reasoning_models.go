package models

import "strings"

// Model-name rules for reasoning effort (ADR 0x026), in one place. Providers name their model
// families by prefix, and which reasoning controls a model takes depends on the family, not only
// the provider. ReasoningSupportFor (reasoning.go) and the provider request mappings
// (internal/agent/provider/reasoning_effort.go) both read these tables, so a new model family is
// a table edit here. Each table cites the provider doc it follows; models.reasoning_test.go pins
// the matrix.
//
// Each family also records the effort its models reason at when the request sends no control
// (NativeReasoningEffort), from the same docs. A default the docs do not state is taken as off.
//
// The tables fail closed: a model they do not list gets no reasoning control (nothing is sent,
// so the request is what it was before ADR 0x026). Sending a control a model rejects fails the
// turn, while leaving a new model out only hides the setting until it is added.

// --- Anthropic (platform.claude.com/docs/en/build-with-claude/extended-thinking, /effort) ---

// anthropicAlwaysThinking are models that reject a request disabling thinking: effort is their
// only control. Sonnet 5.5 can only switch thinking off with a "between_tools" mode the request
// layer does not model; treating it as always-on keeps off at low effort, which it accepts.
var anthropicAlwaysThinking = []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable", "claude-mythos"}

// anthropicSummarizesByDefault are models that return summarized thinking without a display
// setting (the 4.6 generation), so none is sent.
var anthropicSummarizesByDefault = []string{"claude-opus-4-6", "claude-sonnet-4-6"}

// anthropicAdaptive are the models that take adaptive thinking with an effort and can also
// disable thinking.
var anthropicAdaptive = []string{
	"claude-opus-4-6", "claude-sonnet-4-6", "claude-opus-4-7", "claude-opus-4-8",
	"claude-opus-5", "claude-sonnet-5",
}

// anthropicThinkingBudget are models that predate adaptive thinking and effort: they take a
// thinking budget instead. Dated and "-0" snapshot names of the 4.0 models are listed so the
// plain "claude-sonnet-4" prefix cannot catch the 4.6 generation.
var anthropicThinkingBudget = []string{
	"claude-haiku-4-5", "claude-sonnet-4-5", "claude-opus-4-5", "claude-opus-4-1",
	"claude-opus-4-0", "claude-opus-4-2025", "claude-sonnet-4-0", "claude-sonnet-4-2025",
	"claude-3-7-sonnet",
}

func anthropicReasoningSupport(n string) ReasoningSupport {
	switch {
	case IsAnthropicAlwaysThinkingModel(n):
		return ReasoningSupportAlways
	case hasPrefix(n, anthropicAdaptive), hasPrefix(n, anthropicThinkingBudget):
		return ReasoningSupportOptional
	}
	return ReasoningSupportNone
}

// IsAnthropicAlwaysThinkingModel reports whether a native Anthropic model cannot disable thinking.
func IsAnthropicAlwaysThinkingModel(name string) bool {
	return hasPrefix(name, anthropicAlwaysThinking)
}

// AnthropicSummarizesThinkingByDefault reports whether a model needs no thinking display setting.
func AnthropicSummarizesThinkingByDefault(name string) bool {
	return hasPrefix(name, anthropicSummarizesByDefault)
}

// AnthropicUsesThinkingBudget reports whether a model takes budget_tokens rather than effort.
func AnthropicUsesThinkingBudget(name string) bool { return hasPrefix(name, anthropicThinkingBudget) }

// anthropicNativeMedium default to medium effort; every other model that thinks without a
// thinking field (anthropicThinksByDefault, which includes the 5.5 generation) defaults to high.
// The 4.x models do not think unless asked (/thinking, "No thinking field").
var (
	anthropicNativeMedium    = []string{"claude-opus-5-5", "claude-haiku-5-5"}
	anthropicThinksByDefault = []string{"claude-opus-5", "claude-sonnet-5", "claude-haiku-5", "claude-fable", "claude-mythos"}
)

func anthropicNativeEffort(n string) ReasoningEffort {
	switch {
	case hasPrefix(n, anthropicNativeMedium):
		return ReasoningEffortMedium
	case hasPrefix(n, anthropicThinksByDefault):
		return ReasoningEffortHigh
	}
	return ReasoningEffortOff
}

// --- OpenAI (developers.openai.com/api/docs/guides/reasoning) ---

var (
	// openAIEffortModels take reasoning.effort including an off value ("none" or "minimal").
	openAIEffortModels = []string{"gpt-5"}
	// openAIAlwaysReasoning are the o-series: they take low/medium/high but cannot turn
	// reasoning off.
	openAIAlwaysReasoning = []string{"o1", "o3", "o4"}
	// openAINoEffort are names in those families without an effort control: chat-tuned aliases,
	// the pro models (fixed at high), and the first o1 previews.
	// o3-deep-research takes only medium, so no setting can be offered for it.
	openAINoEffort = []string{"-chat", "-pro", "o1-mini", "o1-preview", "deep-research"}
)

func openAIReasoningSupport(n string) ReasoningSupport {
	switch {
	case hasAny(n, openAINoEffort...):
		return ReasoningSupportNone
	case OpenAIRejectsNoneEffort(n), hasPrefix(n, openAIEffortModels) && strings.Contains(n, "-codex"):
		// No usable off: the original GPT-5 models' lowest effort, "minimal", rules out the
		// built-in tools (web_search, file_search), and the codex models take only
		// low/medium/high. Off runs as low.
		return ReasoningSupportAlways
	case hasPrefix(n, openAIEffortModels):
		return ReasoningSupportOptional
	case hasPrefix(n, openAIAlwaysReasoning):
		return ReasoningSupportAlways
	}
	return ReasoningSupportNone
}

// openAIMinimalOnly are the original GPT-5 models, which take "minimal" but not "none" (gpt-5.1
// and later take "none"). Dated snapshots of these names are covered by OpenAIRejectsNoneEffort.
var openAIMinimalOnly = []string{"gpt-5", "gpt-5-mini", "gpt-5-nano"}

// OpenAIRejectsNoneEffort reports whether a model's lowest effort is "minimal" rather than "none".
func OpenAIRejectsNoneEffort(name string) bool {
	n := normalizeModelName(name)
	for _, m := range openAIMinimalOnly {
		if n == m || strings.HasPrefix(n, m+"-20") {
			return true
		}
	}
	return false
}

// openAINoReasoningByDefault are the GPT-5 releases whose default effort is "none" (5.1, 5.2,
// 5.4). 5.3's default is not documented, so it is treated the same way and its selected effort
// is metered. The original GPT-5 models, the codex models (Codex docs), 5.5 and later, and the
// o-series default to medium.
var openAINoReasoningByDefault = []string{"gpt-5.1", "gpt-5.2", "gpt-5.3", "gpt-5.4"}

func openAINativeEffort(n string) ReasoningEffort {
	switch {
	case openAIReasoningSupport(n) == ReasoningSupportNone:
		return ReasoningEffortOff
	case hasPrefix(n, openAINoReasoningByDefault) && !strings.Contains(n, "-codex"):
		return ReasoningEffortOff
	}
	return ReasoningEffortMedium
}

// --- Gemini (ai.google.dev/gemini-api/docs/openai, /thinking) ---

// geminiNoReasoning marks media and non-chat model names; geminiThinkingOptional can disable
// thinking (budget 0 / effort "none"); geminiAlwaysThinking cannot.
var (
	geminiNoReasoning      = []string{"image", "tts", "live", "embedding", "nano-banana", "veo", "imagen"}
	geminiThinkingOptional = []string{"gemini-2.5-flash"}
	geminiAlwaysThinking   = []string{"gemini-2.5-pro", "gemini-3"}
)

func geminiReasoningSupport(n string) ReasoningSupport {
	switch {
	case hasAny(n, geminiNoReasoning...):
		return ReasoningSupportNone
	case hasPrefix(n, geminiThinkingOptional):
		return ReasoningSupportOptional
	case hasPrefix(n, geminiAlwaysThinking):
		return ReasoningSupportAlways
	}
	return ReasoningSupportNone
}

// geminiNativeMedium are the Gemini 3 releases whose default thinking level is medium; the rest
// of Gemini 3 defaults to high, and 2.5 thinks dynamically (no budget cap), counted as high.
var geminiNativeMedium = []string{"gemini-3.6-flash", "gemini-3.8-flash"}

func geminiNativeEffort(n string) ReasoningEffort {
	switch {
	case geminiReasoningSupport(n) == ReasoningSupportNone:
		return ReasoningEffortOff
	case hasPrefix(n, geminiNativeMedium):
		return ReasoningEffortMedium
	}
	return ReasoningEffortHigh
}

// --- Qwen (alibabacloud.com/help/en/model-studio/deep-thinking) ---

var (
	// qwenThinkingOnly cannot disable thinking (enable_thinking=false is rejected), including the
	// dated -thinking- releases of Qwen 3 (qwen3-235b-a22b-thinking-2507).
	qwenThinkingOnly    = []string{"qwen3.8-2.4t", "qwen3.7-max-preview", "qwen3.7-max-2026-05-17"}
	qwenThinkingMarkers = []string{"-thinking"}
	// qwenNoReasoning marks media, translation and embedding names, and the instruct and coder
	// releases, which do not think.
	qwenNoReasoning = []string{"image", "tts", "embedding", "-mt-", "-vl", "asr", "-instruct", "coder"}
	// qwenHybrid take enable_thinking (Qwen 3.x and the commercial qwen-plus / qwen-flash).
	qwenHybrid = []string{"qwen3", "qwen-plus", "qwen-flash"}
	// qwenEffort take reasoning_effort (low/medium/xhigh) instead of a thinking budget.
	qwenEffort = []string{"qwen3.8"}
)

func qwenReasoningSupport(n string) ReasoningSupport {
	switch {
	case hasPrefix(n, qwenThinkingOnly), hasPrefix(n, qwenHybrid) && hasAny(n, qwenThinkingMarkers...):
		return ReasoningSupportAlways
	case hasAny(n, qwenNoReasoning...):
		return ReasoningSupportNone
	case hasPrefix(n, qwenHybrid):
		return ReasoningSupportOptional
	}
	return ReasoningSupportNone
}

// QwenUsesReasoningEffort reports whether a Qwen model takes reasoning_effort rather than a
// thinking budget (DashScope rejects the two together).
func QwenUsesReasoningEffort(name string) bool { return hasPrefix(name, qwenEffort) }

// qwenThinksByDefault are the hybrid series that think unless told not to (Qwen 3.5 and later).
// Qwen 3 and the commercial qwen-plus / qwen-flash do not think by default.
var qwenThinksByDefault = []string{"qwen3.5", "qwen3.6", "qwen3.7", "qwen3.8"}

func qwenNativeEffort(n string) ReasoningEffort {
	switch qwenReasoningSupport(n) {
	case ReasoningSupportAlways:
		return ReasoningEffortHigh
	case ReasoningSupportOptional:
		if hasPrefix(n, qwenThinksByDefault) {
			return ReasoningEffortHigh
		}
	}
	return ReasoningEffortOff
}

// --- DeepSeek (api-docs.deepseek.com/guides/thinking_mode) ---

// deepSeekHybrid are the hybrid models (reasoning_effort none/low/high/max, thinking on by
// default). The legacy deepseek-chat / deepseek-reasoner aliases and the non-chat models are not
// listed.
var (
	deepSeekHybrid      = []string{"deepseek-flash", "deepseek-v4"}
	deepSeekNoReasoning = []string{"-vl", "ocr", "coder"}
)

func deepSeekReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, deepSeekHybrid) && !hasAny(n, deepSeekNoReasoning...) {
		return ReasoningSupportOptional
	}
	return ReasoningSupportNone
}

// deepSeekNativeEffort: the hybrid models think by default at high effort.
func deepSeekNativeEffort(n string) ReasoningEffort {
	if deepSeekReasoningSupport(n) == ReasoningSupportNone {
		return ReasoningEffortOff
	}
	return ReasoningEffortHigh
}

// --- Mistral (docs.mistral.ai/studio/conversations/reasoning) ---

// mistralReasoning are the hybrid models documented to take reasoning_effort ("none"/"high" only,
// hence a toggle). Aliases (mistral-small-latest, mistral-large-latest, ...) are left out: their
// target changes without notice.
var mistralReasoning = []string{"mistral-small-4", "mistral-medium-3-5", "mistral-medium-3.5", "mistral-large-4"}

func mistralReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, mistralReasoning) {
		return ReasoningSupportToggle
	}
	return ReasoningSupportNone
}

// --- z.ai (docs.z.ai/guides/capabilities/thinking) and Xiaomi MiMo ---

// zaiAlwaysThinking are the GLM families that always reason (effort is their only control).
var zaiAlwaysThinking = []string{"glm-4.5", "glm-4.6", "glm-4.7", "glm-5"}

func zaiReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, zaiAlwaysThinking) && !hasAny(n, "image", "embedding") {
		return ReasoningSupportAlways
	}
	return ReasoningSupportNone
}

// zaiNativeEffort: GLM thinks by default ("enabled" is the default thinking type), at its
// deepest level.
func zaiNativeEffort(n string) ReasoningEffort {
	if zaiReasoningSupport(n) == ReasoningSupportNone {
		return ReasoningEffortOff
	}
	return ReasoningEffortHigh
}

// xiaomiHybrid are the MiMo models that think by default and can switch it off (a toggle).
var xiaomiHybrid = []string{"mimo-v2"}

func xiaomiReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, xiaomiHybrid) {
		return ReasoningSupportToggle
	}
	return ReasoningSupportNone
}

// xiaomiNativeEffort: MiMo thinks by default, which is "on", reported as medium like any toggle
// model's on (EffectiveReasoningEffort).
func xiaomiNativeEffort(n string) ReasoningEffort {
	if xiaomiReasoningSupport(n) == ReasoningSupportNone {
		return ReasoningEffortOff
	}
	return ReasoningEffortMedium
}

// --- Meta (dev.meta.ai/docs/reasoning) ---

// metaAlwaysThinking are the Muse chat families, which take reasoning_effort (minimal to max) and
// reject "none". Meta's image, video and voice models are not listed.
var metaAlwaysThinking = []string{"muse-ember", "muse-spark", "muse-wonder"}

func metaReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, metaAlwaysThinking) {
		return ReasoningSupportAlways
	}
	return ReasoningSupportNone
}

// metaNativeEffort is the effort sent when none is selected (provider.ApplyMetaReasoning), rather
// than Meta's own default (max on Ember, high on Spark), which no request here ever runs at.
func metaNativeEffort(n string) ReasoningEffort {
	if metaReasoningSupport(n) == ReasoningSupportNone {
		return ReasoningEffortOff
	}
	return ReasoningEffortLow
}

// --- Moonshot Kimi (platform.kimi.ai/docs/guide/use-reasoning-effort) ---

// moonshotAlwaysThinking are the Kimi families that always reason and take reasoning_effort. The
// K2 models and moonshot-v1 take a different control (thinking) or none, and are being retired.
var moonshotAlwaysThinking = []string{"kimi-k3"}

// moonshotMediumEffort are the Kimi K3 models that take a medium effort; the rest take only low,
// high and max.
var moonshotMediumEffort = []string{"kimi-k3.2-flash"}

func moonshotReasoningSupport(n string) ReasoningSupport {
	if hasPrefix(n, moonshotAlwaysThinking) {
		return ReasoningSupportAlways
	}
	return ReasoningSupportNone
}

// moonshotNativeEffort is the effort sent when none is selected (provider.ApplyMoonshotReasoning),
// rather than Moonshot's own default (max), which no request here runs at unasked.
func moonshotNativeEffort(n string) ReasoningEffort {
	if moonshotReasoningSupport(n) == ReasoningSupportNone {
		return ReasoningEffortOff
	}
	return ReasoningEffortLow
}

// MoonshotAlwaysReasons reports whether a Moonshot model always reasons, so that a request with no
// effort would run at its default, max.
func MoonshotAlwaysReasons(name string) bool {
	return moonshotReasoningSupport(name) == ReasoningSupportAlways
}

// MoonshotTakesMediumEffort reports whether a Moonshot model takes reasoning_effort medium.
func MoonshotTakesMediumEffort(name string) bool { return hasPrefix(name, moonshotMediumEffort) }

// --- helpers ---

func normalizeModelName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

func hasPrefix(name string, prefixes []string) bool {
	n := normalizeModelName(name)
	for _, p := range prefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func hasAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

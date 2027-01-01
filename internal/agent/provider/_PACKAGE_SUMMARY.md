# Package: `internal/agent/provider`

## Role

Maps **`ModelContext`** (ordered prompt segments) to OpenAI Responses and Anthropic Messages APIs, plus shared tool JSON, adapters, and token counting.

## Responsibilities

- **`ModelContext` / `ModelContextSegment`:** Segment kinds (including dedicated mode prompt segment) and append/insert helpers (`InsertBeforeLastUserMessage` for optional developer lines immediately before the final user turn).
  **`StripUserMessageImages`** clears multimodal payloads when reusing a context for APIs that only accept text (e.g. expression picker + strict JSON schema on Responses API).
- **Speech (`speech*.go`, ADR 0x052 §3):** `SpeechClient` synthesises one piece of text (`Synthesize`, verbatim, in a voice, with an optional style) and transcribes one clip (`Transcribe`); `NewSpeechClient` picks the client for a model's `models.SpeechAdapter` at a `SpeechEndpoint` (base URL, an optional key for a connection's own, and the HTTP client).
  `openai_audio` is OpenAI's `/audio/speech` and multipart `/audio/transcriptions` (OpenAI, Mistral and Z.AI transcription, OpenRouter, Ollama, Custom); `mistral` is Mistral's `/audio/speech` (`voice_id`, base64 JSON answer); `gemini` is the native v1beta Interactions API (style as a `speech_metadata` annotation, WAV out) and, for transcription, a Files API upload that is deleted afterwards; `qwen` is DashScope's native `SpeechSynthesizer` (style as `instruction`, the answer's https link fetched through `publicDownloads`, a `netguard` client that reaches public addresses only and carries no credentials) and Qwen3 ASR over compatible-mode chat with an `input_audio` data URI.
  Synthesis retries 429 and 503 like image generation; an upload is never retried; failures name the provider; `GeminiSpeechCredentialPaths` are the native paths that need the `x-goog-api-key` rule.
- **Image edits (`image_edit.go`, ADR 0x047):** `ImageEditor` is an optional `ImageGenerator` interface for generations conditioned on input images, each with an `ImageRole`, plus an optional white-on-black mask for the base image.
  `editInstructions` tells the model what each input is (markup is instructions, never drawn).
  OpenAI sends every image to the edit endpoint with the mask turned into its alpha form (`alphaMaskPNG`); Gemini, which has no mask parameter, gets a guide image with the area tinted magenta (`maskGuidePNG`).
  A mask is refused for a base of more than 16 megapixels, because it is stretched to the base's size.
  `PrepareEdit` checks a request and builds that vendor's form of the mask once; `EditImage` takes the prepared request, so a request for several images decodes and encodes the mask once, and a bad mask is caught before the caller bills it.
  z.ai and Qwen do not edit yet.
- **Utility requests** (`utility.go`, `utility_params.go`): `UtilityRequest` describes a background call in provider-neutral terms: role, instructions, an optional conversation (`Context`, or a stored `PreviousResponseID`), `History` turns typed by `UtilityMessageRole` (user or developer), and last `Input`, the user turn that asks for the work, with an optional image; plus an optional JSON `UtilitySchema`, output cap, safety id and `UtilityServiceTier` (default, priority or flex; the type is `models.UtilityServiceTier`, and the agent sets it from the role's choice, not the call site).
  `Validate` holds a request to its rules (a known role, turn roles and tier; at most one of `Context` and `PreviousResponseID`; an ask, meaning `Input` with text or an image; a base64 `data:` image), returning `ErrInvalidUtilityRequest`, so no field is silently left out.
  `UtilityResponsesParams`, `UtilityClaudeParams` and `UtilityChatCompletionParams` render it for each API; the Responses rendering matches what each call site built by hand before, except that a lone user turn goes as plain string input, which the API treats the same as a one-message list, and a conversation sent as `Context` drops images the API rejects (`SanitizeImagesForOpenAIInput`), as the checkpoint summary already did; `OpenAIRejectedImages` counts those drops (no bytes to inline, or a rejected media type) so a caller can report them.
  APIs without a developer role get developer turns as system text: Anthropic as system blocks after the instructions, Chat Completions merged with the instructions and a conversation's own system messages (system prompt, scratchpad, summary) into one leading system message, since some of those APIs take a system message only first.
  An image-only turn sends no empty text part (Anthropic rejects one), and no rendering carries sampling settings.
- **OpenAI:** `RenderOpenAIInputItems`, `ModelContext.BuildOpenAIResponseParams`, `OpenAIProvider`, `OpenAIAdapter`, `ProcessResponseOutput` (assistant text extraction / dedup), `BuildOpenAITools`, image generation helpers, file-attachment upload helpers.
  **`SegmentKindUserMessage` with `RoleDeveloper` and images** (expression continuity portrait) is rendered as **two** input items—developer text plus a **user** message carrying `input_image`, because the Responses API allows images only under the user role for message parts.
- **Claude:** `BuildClaudeParams`, `ClaudeProvider`, `ClaudeAdapter`, `ClaudeFunctionTool`, `ExtractClaudeText`, `UnmarshalClaudeTextJSON`.
  `ClaudeFunctionTool` sets `additionalProperties: false` on every nested object schema only for strict tools, which Anthropic requires.
  Non-strict tools, MCP tools among them, keep nested schemas as declared, so a free-form map stays open.
- **Per-round tool scoping (`tool_scope.go`):** every agent adapter implements the optional `ToolScoper` (`ScopeTools(hidden)`).
  It keeps the full tool list it was built with and, before each call, sends only the function tools `hidden` does not exclude; non-function tools such as a vendor's native web search are always kept.
  The agent uses it to send only loaded MCP and loadable built-in tools (see `internal/agent` package summary).
  **`renderClaudeContext`** splits **developer continuity + portrait** like OpenAI: text turn includes `ExpressionPortraitContinuityPointerNote`; the next user message carries caption + image blocks.
  **Prompt caching:** the last block of the leading **contiguous `Cacheable` segment prefix** gets Anthropic **`cache_control` `ephemeral`** with **5m TTL** (see `model_context_claude.go`).
- **z.ai GLM (Anthropic-compatible):** GLM models (`provider = "zai"`) reuse the **entire Claude path** via `NewClaudeProviderWithBaseURL` pointed at z.ai's Anthropic-compatible endpoint (`DefaultZAIBaseURL`).
  Routing uses `models.UsesAnthropicMessagesAPI` (true for anthropic + zai).
  Anthropic-native features (native web search) are gated off for z.ai via `models.IsNativeAnthropicModel`; prompt caching (`cache_control`) is left on (z.ai supports it).
  **Reasoning effort:** GLM always thinks (disabling is rejected) and **ignores `thinking.budget_tokens`** (verified live 2026-09-22), so unbounded reasoning could consume the whole output cap and truncate the turn before any answer.
  `ApplyZAIReasoningEffort` (called on the zai path in `internal/agent`) raises `MaxTokens` to `ReasoningMaxOutputTokens` (2× `DefaultMaxContentLength`) and sets **`output_config.effort`** — the one lever z.ai honors.
  Unset behaves like `max`; `ZAIReasoningEffort` = `"high"` cut reasoning ~5× in testing (z.ai accepts only `low`/`high`/`max`; `medium` is rejected).
  `ClaudeAdapter.SetTruncationFallback` installs a one-shot retry: a call cut off at `max_tokens` with no reply text is discarded and re-issued once after the fallback mutates params (the zai path drops to `ZAIFallbackReasoningEffort` = `"low"`).
  A tool call that `max_tokens` cuts off never runs: streaming replaces its broken input with `{}` (`emptyCutToolInput`) so usage and stop reason still arrive, and `ClaudeAdapter.Call` drops the unfinished call (`dropCutToolCall`).
  The turn then fails with a length-limit error that names the tool, even when the reply has text, unless the same reply also finished other tool calls: those run and the model continues.
  Native Anthropic sets no thinking/effort param, so reasoning stays off there.
- **Gemini (OpenAI Chat Completions compatible):** Gemini models (`provider = "google"`) use a **separate** `GeminiProvider` + `GeminiAdapter` + `BuildGeminiParams`/`renderGeminiMessages` built on the openai-go **Chat Completions** API (not the Responses API), pointed at `DefaultGeminiBaseURL`.
  **`BuildOpenAIChatCompletionParams`** / `renderGeminiMessages` are also shared by Mistral, DeepSeek, Qwen, Xiaomi, Meta, and Moonshot.
  The agent renders from a **`PrepareForTextOnly`** clone on every provider path when the model row's **`vision_support`** is false (see `visionRenderContext` in `internal/agent`).
  `renderGeminiMessages` maps developer-ish segments (`SegmentKindToolResult`, `SegmentKindAttachmentContext`, mood, skills, skills index and developer context) to **user** messages; expression portrait, final user turns and history turns support multimodal `RawBytes` when vision is enabled.
  Images a reply had, and images a tool produced (`appendChatCompletionToolImages`, after all of the round's tool messages), go in a captioned user message, because assistant and tool messages take only text here.
  `UtilityChatCompletionParams` leaves history images out, since a background call does not know whether its model takes images, and `LocalAdapter` ignores tool images because a local turn is always text-only.
- **Every segment kind must have a case in all three renderer switches** (`renderClaudeContext`, `RenderOpenAIInputItems`, `renderGeminiMessages`); a missing case drops the segment silently while the Context X-ray still counts it.
  `model_context_render_kinds_test.go` reads every `ModelContextSegmentKind` constant from `model_context.go` and fails when a renderer leaves one out.
- **Per-turn context** (`SegmentKindPreContext`, `SegmentKindPostContext`; `models.TurnOptions` in `internal/agent`): pre is the last system block on Claude, a developer message on the Responses API and a system message on Chat Completions, after the summary and scratchpad so it shares the cached prefix.
  Post is a developer message on the Responses API and a user message on Claude and Chat Completions (no developer role there), immediately before the user message.
  `InsertBeforeLastUserMessage` inserts above a post-context segment, so post context stays adjacent to the user message whatever is inserted later.
  `WithoutTurnContext` returns the context without both kinds (the same pointer when it has neither), for post-turn work that stores what it derives.
  `model_context_turn_test.go` pins the placement per renderer.
  When a text-delta handler is attached, Gemini and the other Chat Completions providers stream via `streamChatCompletion`, which accumulates content, tool calls, and final usage; function tools use `OpenAIChatCompletionFunctionTool` / `GeminiFunctionTool`.
  **Streamed tool calls carry no raw JSON** (the accumulator rebuilds them from deltas), so `geminiToolCallToParam` reconstructs the request param from the decoded fields (`geminiToolCallParamFromFields`) rather than the SDK's `ToParam()`, whose empty raw-JSON override otherwise fails to marshal ("unexpected end of JSON input") on the next round — the failure image-gen turns reliably hit, since every Gemini turn streams and image-gen is a guaranteed single tool call.
  The accumulator also drops Google's non-standard `extra_content.google.thought_signature`, which Google **requires** echoed back on the assistant tool-call turn (else a 400 "Function call is missing a thought_signature").
  `GeminiProvider.CallStreaming` recovers it per tool-call slot from the raw deltas (via `streamChatCompletionCapturing`'s `onToolCallDelta` hook) and the adapter re-attaches it in `geminiAssistantToolCallMessage`.
  **Parallel tool calls without an index:** Google's endpoint sends each parallel call complete, in its own chunk, with an `id` and no `index`.
  The accumulator reads a missing index as 0 and would append every call onto the first (names like `fetch_pageweb_search`, arguments `{…}{…}`, then a 400 on replay).
  So `streamChatCompletionCapturing` gives each call its own slot before accumulating (`toolCallSlotter`): a new `id` starts a call, otherwise an `index` names one, otherwise the delta continues the previous call.
  Contiguous 0-based indices (OpenAI's shape) map to themselves.
  Non-streaming responses keep it in their own raw JSON, so the raw path preserves it there.
  **Tool-call placeholder echo (#142):** Gemini rejects an assistant tool-call turn with empty content, so `geminiAssistantToolCallMessage` fills it with the internal `geminiToolCallContentPlaceholder` (`"[tool call]"`).
  That placeholder lives only in the in-turn outbound `params.Messages` (never persisted), but the model sees it as its own prior output and can imitate it, streaming it back as response text — which `runGeneration` would concatenate into the draft stream and saved message.
  Whenever an outbound **assistant** turn carries the placeholder (`geminiMessagesCarryToolCallPlaceholder`), the adapter wraps the text-delta handler in `geminiToolCallEchoFilter` and strips the final `Text` via `stripGeminiToolCallEcho`; both remove only **leading** echoes of the placeholder.
  User-authored text never arms the filter and is never rewritten.
- **User-attached images (chat):** `ModelContextSegment.UserImages` + `AppendUserMessage`.
  Every renderer sends **`UserMessageImage.RawBytes`** inline: OpenAI Responses as an `input_image` data URL, Claude as a base64 block, the Chat Completions vendors as a data URL (the chat path fills the bytes via **`loadImageBytesForVision`**).
  All of them encode through **`encodeImageBase64`** / **`imageDataURL`** (`image_encoding.go`), which allocate the encoded string once instead of `EncodeToString` plus a `Sprintf` copy (what-iff#419).
  An image without bytes is left out; **`renderClaudeContext`** keeps that turn text-only.
- **Xiaomi MiMo (Chat Completions):** `XiaomiAdapter` always reasons, streams it as the non-standard `reasoning_content`, and honors **neither** `budget_tokens` nor `reasoning_effort` — only `thinking: {"type":"disabled"}`.
  The adapter raises `MaxCompletionTokens` to `ReasoningMaxOutputTokens`, and when a call finishes with `finish_reason: "length"` and no reply text it is discarded and re-issued once with thinking disabled (which then stays off for the rest of the turn).
  `GenerateResponse.StopReason` carries `finish_reason`.
- **Model reasoning capture:** `GenerateResponse.Reasoning` carries the turn's reasoning text for display — joined across **every** tool round via the embedded `reasoningLog`, not just the final call.
  Sources: GLM `thinking` blocks (`ExtractClaudeThinking`) and MiMo `reasoning_content` (non-streamed via `ChatCompletionReasoning`; streamed via the `onReasoningDelta` hook on `streamChatCompletionCapturing`, since `ChatCompletionAccumulator` drops non-standard fields).
  With a selected reasoning effort (ADR 0x026), native Anthropic thinking (the same `ExtractClaudeThinking` path) and OpenAI reasoning summaries (`ExtractOpenAIReasoningSummary`; streamed from `response.reasoning_summary_text.delta` by `CallWithRetryStreamingReasoning`) are captured the same way; without one nothing is requested, so nothing is captured.
  A truncated-and-retried attempt's reasoning is dropped.
  Other providers leave it empty.
  Reasoning is never replayed into model context.
  **Live streaming:** `ClaudeAdapter`, `OpenAIAdapter` and `XiaomiAdapter` implement the optional `ReasoningStreamer` (`SetReasoningStream(ReasoningStream{OnDelta, OnReset})`) on streaming calls; `reasoningRelay` keeps the live draft identical to the saved text (round separators) and, on reset, clears it and re-sends the kept rounds.
  Resets fire on the truncation fallback and — Claude and OpenAI paths, via `retryAwareThinking` in `CallWithRetryStreamingReasoning` — on a transport retry after thinking streamed (the retry loop only refuses once *text* has streamed).
  A consumer that keeps its own record of earlier calls (the Advanced loop's transcript) sets `ReasoningStream.OnDiscardCall` instead: the relay then discards only the current call and re-sends nothing.
  Chat Completions streams are never replayed by the SDK, so MiMo needs no transport reset.
  Observed live: z.ai streams thinking incrementally at `max` but at `high` it is short enough to arrive in one burst right before text.
- **Unified iteration:** `AgentAdapter` + `ToolUse` / `ToolResult` for the multi-round agent loop.
- **Reasoning effort (ADR 0x026, `reasoning_effort.go`):** maps a selected effort onto each request: `ApplyOpenAIReasoning` (`reasoning.effort`, `none`/`minimal` for off, summaries otherwise), `ApplyClaudeReasoning` (adaptive thinking with summarized display and `output_config.effort`; a thinking budget on Haiku 4.5; disabled for off; it reports whether thinking blocks must be replayed, which `ClaudeAdapter.SetReplayThinking` does) and `ZAIReasoningEffortFor` (low/high/max; no selection keeps `ZAIReasoningEffort`).
  With an effort on, the output cap is raised to `ReasoningMaxOutputTokens`.
  Chat Completions providers: `ApplyGeminiReasoning`, `ApplyQwenReasoning`, `ApplyDeepSeekReasoning`, `ApplyMistralReasoning`, `ApplyMetaReasoning`, `ApplyMoonshotReasoning`; provider-specific fields go through `mergeChatExtraFields` so settings never overwrite each other.
  Meta and Moonshot are the exceptions to "nothing selected, nothing sent": Muse and Kimi K3 models always get an effort (`low` when none is selected) and the raised cap, since Muse Ember and Kimi K3 left alone reason at `max`.
- **`reasoningChatAdapter` (`reasoning_chat_adapter.go`):** the shared adapter core for DeepSeek, Qwen, Mistral, Meta and Moonshot.
  `MoonshotAdapter` also marks its tools `strict: false`, since Moonshot is strict unless told otherwise and connector schemas may fall outside its JSON Schema subset; `DropLongMoonshotStops` leaves out stop sequences over its 32-byte limit.
  It captures reasoning (`reasoning_content`, streamed through the `onReasoningDelta` hook), streams it live, and replays it on the assistant turn it belongs to through an `assistantReasoningReplay` (`reasoning_content` for DeepSeek/Qwen; DeepSeek returns 400 on a tool round without it).
  Meta returns `reasoning_content` empty, so Muse turns show no thinking.
  Mistral's reasoning models send content as typed chunks: `mistral_content.go` parses them (`chatCompletionStreamHooks.parseContent`, which rebuilds the final content from parsed text) and replays thinking as a chunk (`mistralChunkReplay`).
  Mistral refuses a user message directly after a tool message, so `mistralMessageOrder` puts a short assistant message between them on every request.
- **OpenAI reasoning summaries** need a verified organization: `OPENAI_REASONING_SUMMARIES=off` stops requesting them, and an OpenAI refusal for that reason turns them off for the process and resends (`OpenAIAdapter.send`).
- **Context overflow:** `IsContextOverflowError` (`context_overflow.go`) recognises each provider's "input does not fit the window" refusal, which the Advanced loop recovers from by compacting.
- **Advanced-loop adapter interfaces (ADR 0x026):** every adapter `runGeneration` drives embeds `usageLog` (optional `UsageReporter.CallUsage`, each call's input/cached/cache-write/output/reasoning tokens, including a call discarded by a truncation retry) and implements `Continuer.ContinueWith`, which records the last final reply in the adapter's history (OpenAI: already server-side via `previous_response_id`) and appends a user turn.
  The local adapter does neither.
- **`UserNoteAppender` (`user_note.go`, ADR 0x042):** every built-in adapter can add a user turn right after the tool results it just appended (`AppendUserNote`); a follow-up the person sends mid-turn (steering) goes in that way.
  Claude adds a user message (merged with the tool-result turn), OpenAI Responses a user item after the function outputs, the Chat Completions adapters a user message after the tool messages (the shape `ForceFinalResponse` already sends).
- **`GenerateResponse`:** Normalized completion type from either provider.
  Carries **`StopReason`** — the provider's own verbatim account of why generation ended (`end_turn`, `max_tokens`, `refusal`, `incomplete`, …), sourced from `Message.StopReason` on Anthropic and from `IncompleteDetails.Reason` (falling back to `Status`) on the Responses API, and from `finish_reason` on every Chat Completions adapter (`length` = truncated).
  The agent's empty-turn guard reads it to surface a clearer truncation message.
  **`CreatedAt`** is the provider's Unix timestamp (the Chat Completions adapters copy `created`; Claude uses now).
  The agent writes the chat's `last_message_time` from it through `CreatedTime()`, which falls back to now when it is zero.
  A zero there once stamped threads 1970-01-01 and sank them to the bottom of every thread list (#367).
  Also carries **`Reasoning`** (see "Model reasoning capture").
- **`TokenCounter` + carry-over selection:** Token budget and `SelectCarryOverTurns` for history trimming.
  `SelectCarryOverTurnsCapped` adds a per-turn cap (extended context depth): newest turns first, a long turn trimmed in the middle so older turns keep their share.
  A trimmed message is a copy of the stored one with only its text changed.
- **Inference metrics (`genai_metrics.go`):** every vendor call goes through one wrapper, and each wrapper records through a `genAICall` (`startGenAICall`, then `end(err)`) on `tel.Metrics`.
  Wrappers: `responsesNew`/`responsesNewStreaming` (timed once per logical call in `callWithRetry`), `messagesNew`, the Claude streaming calls (timed in `retryLLMCall`), `chatCompletionsNew`/`chatCompletionsStream` for every Chat Completions provider, the Images API calls and the Files/Containers calls.
  `gen_ai.client.operation.duration` has provider, model, operation (`chat`, `generate_image`, `edit_image`, `file`), `call_path` and, on failure, `error.type`; the duration includes app-level retries and their waits, and a stream is timed to its terminal event.
  `whatiff.gen_ai.time_to_first_token` is the first text or reasoning delta of the attempt that succeeded (each retry attempt calls `beginAttempt`).
  Tokens go to `gen_ai.client.token.usage` (no model label) and `whatiff.gen_ai.tokens` (with model) as `input`, `output`, `cached_input` and `reasoning`, recorded only when positive.
  Anthropic `input` keeps the full total (uncached + cache reads + cache writes); `cached_input` is cache reads only, because cache writes are not hits.
  DeepSeek's `prompt_cache_hit_tokens` counts as `cached_input`; returned usage values (used for metering) are unchanged.
  `whatiff.gen_ai.retries` counts `retryLLMCall` retries (`rate_limited`, `server_error`, `network`), the Claude truncation fallback (`truncated`) and the Xiaomi thinking-off retry (`length`).
  `whatiff.gen_ai.safety_blocks` counts calls that failed with a safety violation, or finished with a `content_filter` / `refusal` stop reason.
  The provider name is a `telemetry.Dependency*` constant; `ClaudeProvider` reports `zai` when built with a custom base URL (only z.ai uses one).
  An `init` registers `*openai.Error` and `*anthropic.Error` with `telemetry.RegisterStatusCodeFunc`, so `error.type` is status based wherever those errors are classified.
  `ModelContext.EstimatedTokensBySegment` supports segment-level token estimates for telemetry.
  Providers take `*telemetry.Telemetry`; `OpenAIProvider.zapLog()` uses `tel.Logger` for attachment/image helpers (falls back to zap Nop when nil).
- **`GenerateSchema`:** JSON-schema helper for structured model outputs.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| `ModelContext` | Segment list driving both providers; cacheable **contiguous prefix** convention (esp. Claude). |
| `ModelContext.SegmentBreakdown` | Rolls segments up by kind (tokens summed, segment/image counts, cacheable OR-ed) in **first-appearance order** for the per-turn "Context X-ray"; provider-neutral `SegmentKindStat` so `internal/agent` can map it to a DTO without this package importing `internal/models`. Sibling of `EstimatedTokensBySegment` (which the telemetry histograms use). |
| `RenderOpenAIInputItems` / `BuildOpenAIResponseParams` | OpenAI Responses API input + params. |
| `BuildClaudeParams` | Anthropic `MessageNewParams`. |
| `OpenAIAdapter` / `ClaudeAdapter` | Implements `AgentAdapter` for `agentloop`. |
| `ClaudeFunctionTool` | Converts provider-neutral function specs into Anthropic tool params; selection stays in `internal/agent`. |
| `ImageGenerator` / `GeneratedImage` | Vendor-neutral text-to-image: `GenerateImage(ctx, prompt, quality, aspect)` returns base64 plus the image's real MIME type (Gemini answers JPEG). |
| `OpenAIProvider.ImageGenerator` / `GeminiImageGenerator` / `ZAIImageGenerator` / `QwenImageGenerator` / `MetaImageGenerator` | One adapter per vendor in `ImageGenerationProviders` (OpenAI first, the default).
  OpenAI wraps the Images API path; Gemini calls native `generateContent` (`GeminiNativeBaseURL`); z.ai (`ZAIPaaSBaseURL`) and Qwen (`QwenNativeBaseURL`, DashScope sync) answer with a URL that is downloaded at once (https only) because it expires.
  Meta calls `images/generations` on the Meta Model API (Muse Image 2 is not on Chat Completions) and gets base64 PNG back.
  Each maps quality/aspect to its own sizes, retries 429/503 with a short backoff (`defaultImageRetryDelays`; a `Retry-After` is honoured up to 15 seconds, or a minute for Meta), and turns its vendor's content refusal into a `SafetyViolationError`. |
| `BuildOpenAITools` | Merges function tools; image tool when model supports it. |
| `NewOpenAIProvider` / `NewClaudeProvider` | SDK clients; optional `*telemetry.Telemetry` (metrics + logger). All provider constructors take an optional `*http.Client` (nil = SDK default) so mock mode can inject the deny transport. |
| `MockAdapter` / `NewMockAdapter` | In-process `AgentAdapter` fake for `LLM_BACKEND=mock` (echo/fixed/scripted modes, whitespace-preserving word-delta streaming, ctx cancellation). Built per request. |
| `LocalProvider` / `LocalAdapter` | Real `AgentAdapter` for `LLM_BACKEND=local`: an OpenAI-compatible Chat Completions client pointed at a local server (Ollama default via `DefaultLocalBaseURL`; any compatible server via `LOCAL_LLM_BASE_URL`). Placeholder API key; non-streaming, mirrors the Mistral/DeepSeek adapter shape. |
| `WithCallTimeouts` / `CallTimeouts` / `CallTimeoutError` | Wraps an `http.Client` so every provider HTTP attempt is bounded: `Request` until headers (and a non-streamed body), then `Stream` total and `StreamIdle` between bytes once a `text/event-stream` response starts. A fired limit surfaces as `CallTimeoutError`, which matches `context.DeadlineExceeded` (error.type `timeout`, not retried by `retryLLMCall` or, with `StopFutileRetries`, by the SDKs) and never `context.Canceled`, which the streaming paths read as a user stop. Defaults and their rationale are on `DefaultCallTimeouts`. |
| `CredentialHTTPClient` / `CredentialRule` | Wraps an `http.Client` so each request carries its provider's credential, chosen by request host (from the base URL each client is built with) and set as `Authorization: Bearer`, `x-api-key` or `x-goog-api-key` (`GoogleAPIKey`); a `PathScoped` rule claims only requests under its base URL's path (whole segments, longest first) and the host's unscoped rule covers the rest, which is how Gemini's native image API and its OpenAI-compatible chat API share a host; the credential comes from a resolver function per request, it removes any `Authorization`, `x-api-key` or `x-goog-api-key` already on the request before setting its own, and with no credential the request is not sent and fails with `*providerkeys.NotConfiguredError` naming the rule's provider; unknown hosts pass through untouched, and the base transport is preserved. |
| `DenyNetworkHTTPClient` / `ErrNetworkDenied` | `http.Client` whose transport fails every request before egress; injected into all provider clients under mock mode ("no provider egress" guarantee). |

## Dependencies

- **Inbound:** `internal/agent` (message handling, loops), `internal/agentjobs/schedule` (schedule parsing via `UtilityCaller`).
- **Outbound:** `internal/datastore` (OpenAI provider for some ops), OpenAI and Anthropic SDKs, `internal/openaierr`, `internal/netguard` (the public-only client for provider audio links), `internal/utils` (short error texts), `go.uber.org/zap`.

## Mock directives

- In echo mode the mock reads `/mock-tool <name> <json>` and `/mock-wait <duration>` lines from the user message (`mock_directives.go`): one tool call per round, then it answers with the rest of the message and a summary of the results.
  Used to drive tools (ask_user, MCP tools) locally and in e2e without a real model (ADR 0x042).

## Non-obvious decisions

- **User images are always inline.**
  No provider keeps a copy of an uploaded file (uploads are no longer mirrored to OpenAI's Files API), so each `UserMessageImage` needs **`RawBytes`**; the chat path fills them via **`loadImageBytesForVision`** before **`buildModelContextForChatMessage`**.
  Without bytes the image is dropped, and `renderClaudeContext` keeps the user message text-only for that attachment.
- **Claude rendering:** Developer/system vs user ordering is covered in tests (`RenderClaudeContext_DeveloperBeforeUser`).
- **Consecutive same-role Claude turns are normal.**
  Segments render independently and nothing merges adjacent messages that share a role, so a request routinely carries several `user` messages in a row (history turn, `[CONTEXT]` memory turn, developer context, then the current user message).
  Anthropic accepts this.
  Do not "fix" it by collapsing adjacent roles without re-deriving the cache anchor: `lastContiguousCacheableSegmentIndex` marks `cache_control` on a specific segment's block, and the render tests pin the resulting message count.
- **Claude output cap is per-call.**
  `BuildClaudeParams` delegates to **`BuildClaudeParamsWithMaxTokens`**, which treats `<= 0` as `DefaultMaxContentLength`.
  This matches `OpenAIResponseParamsOptions.MaxOutputTokens` on the Responses path.
  A response truncated at the cap is otherwise indistinguishable from a complete one — `GenerateResponse.StopReason` (`max_tokens`) is the only signal.
- **Tool JSON:** `ClaudeFunctionTool` strips unsupported JSON-schema keywords (never a parameter that has a keyword's name) so shared function specs work on Anthropic; provider tests use local schema fixtures to avoid importing the agent tool catalog.
- **Claude input-token totals include cached tokens:** Anthropic's `Usage.InputTokens` is the **uncached** portion only; the cached prompt prefix is reported separately in `CacheReadInputTokens` / `CacheCreationInputTokens`.
  `claudeTotalInputTokens` sums all three so `GenerateResponse.InputTokens` and the recorded usage metrics (`genAICall.recordUsage`) match the true prompt size (OpenAI already reports a single combined `InputTokens`).
  Skipping this under-reports cached chats by the whole prefix (was ~3k constant) and starves the checkpoint token heuristics.
- **OpenAI tool continuations:** After an OpenAI Responses call, `OpenAIAdapter` sends only the newly produced function-call outputs with `previous_response_id`; re-sending the initial `ModelContext` would duplicate system/history/scratchpad content on every tool round.
  Instructions and the configured tool list remain on each request because the provider does not inherit them through the response chain.
  **`Call` sets `previous_response_id` at request entry and advances `previousResponseID` only *after* the call returns, so `params.PreviousResponseID` lags one round behind — it stays aligned with the outputs `AppendToolResults` staged.**
  `ForceFinalResponse` must therefore re-thread `previous_response_id` to the latest `previousResponseID` before it fires: it sends the *last* round's function-call outputs, and pairing them against the stale (prior-round) id makes OpenAI reject the whole turn with `400 No tool output found for function call <id>`.
  Pinned by `TestOpenAIAdapter_ForceFinalResponse_ThreadsLatestResponseID`.
- **Claude native web-search replay:** Intermediate text blocks are replayed without their provider-owned citations because Anthropic can return a citation with an empty `web_search_result_location.url`, then reject that same citation on the next request.
  The native `web_search_tool_result` block is still replayed unchanged, preserving its encrypted content and server-side search continuity.
- **Vendor-native web search is the no-key fallback (ADR 0x021):** its helpers live in `claude_native_web_search.go` and `openai_native_web_search.go`, not in the adapters.
  With first-party web search configured the agent never sends the native tool, so none of that code sees a block.
  `AgentAdapter.WebSearchCompletedCount` stays on every adapter because metering reads it in native mode.
- **MCP tools** reach the adapters as ordinary function tools: the server calls connectors itself, and loads their tools on demand (`load_tools`) without any vendor's own MCP client, deferred loading or tool search.
- **Cross-cutting model-context rules** live in the root [architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — do not duplicate long prose here; link to it.
- **Call path:** Before `CallWithRetry` / `ClaudeProvider.Call`, attach a path on `context` (`telemetry.WithCallPath`, or `Agent.withCallPath` from agent entry points).
  New inference call sites must do this or metrics show `call_path=unknown` (see architecture doc).
- **OpenAI Responses streaming has four terminal events, not one.**
  `responsesNewStreaming` captures the final `Response` from both `response.completed` and `response.incomplete` (an incomplete response — e.g. reasoning models like Sol spending the output cap on reasoning, or a content filter — is a real, truncated response; the non-streaming path already surfaces `IncompleteDetails.Reason` through `GenerateResponse.StopReason`, so failing the turn was wrong).
  `response.failed` and `error` return descriptive errors carrying the provider's code/message/response-id.
  Only a stream that ends with `stream.Err()==nil` and none of those events is treated as a truncated/dropped stream.
  Capturing only `response.completed` was the root cause of the opaque "stream finished without response.completed event" (issue #132).
- **openai-go must be v3.51 or later.**
  Earlier `ssestream` decoders dispatched a frame with no `data:` line (an SSE `: keepalive` comment sent during a long reasoning silence, or a bare `event:` line) as an empty event, so `json.Unmarshal` failed the turn with "unexpected end of JSON input".
  Pinned by `TestResponsesNewStreaming_DataLessFramesAreIgnored`.
- **Provider error text comes from `internal/openaierr`.**
  From v3.51, openai-go's `Error()` is a bare status ("OpenAI API error: 400 Bad Request"), without the body.
  The matchers that read provider wording (`parseSafetyViolation`, `IsContextOverflowError`, `isOpenAISummaryVerificationError`) read `openaierr.Text(err)`, and `retryLLMCall`, the Chat Completions calls and the image calls return `openaierr.WithDetail(err)`, so logs and stored errors still say what the provider said.
  `openai_error_text_test.go` uses errors the SDK builds from a real response; a hand-made error would hide a regression.
  `ResponseInputItemParamOfFunctionCallOutput` no longer takes the call ID either, so `AppendToolResults` sets `CallID` itself.
- **One retry layer per call (`retry.go`).**
  OpenAI Responses (`callWithRetry`, streaming and not) and Claude streaming retry in `retryLLMCall`: at most `llmMaxAttempts` (3) attempts, 65s/100s waits after a 429 and 5s/30s after a 5xx or connection error, shortened by a smaller `Retry-After`/`Retry-After-Ms`.
  Every request inside the loop passes `option.WithMaxRetries(0)`, so the SDK doesn't retry underneath it (before, one call could make about 9 HTTP attempts).
  Everything else (Claude non-streaming `Call`, the Chat Completions providers, images, files, embeddings) has no app loop and keeps the SDK's own retries.
  Those clients are built with the `StopFutileRetries` middleware, so the SDK does not send a call again after it hit a `CallTimeouts` limit or found no credential; a new client needs it too.
  Retryability comes from `telemetry.ClassifyError`, i.e. the SDK error's status code (429, any 5xx including Anthropic's 529) or a network error, never from message text.
  Failures reported inside a 200 stream get the equivalent status via `streamStatusError`: OpenAI `response.failed`/`error` codes `server_error` and `rate_limit_exceeded`, and Anthropic `error` events (`overloaded_error`, `api_error`, `rate_limit_error`, parsed from the SDK's `received error while streaming:` text by `classifyAnthropicStreamError`).
- **Only two of the three streaming paths need a mid-stream retry guard, and that asymmetry is deliberate.**
  Claude streaming and OpenAI Responses wrap their calls in `retryLLMCall`, so both carry a "delta already emitted" flag and refuse to re-issue a call whose output the user has already seen.
  `streamChatCompletion` has no such loop — its only retries come from openai-go's `WithMaxRetries`, which decides from the response status and headers before any SSE body is read, and `ssestream` has no reconnect logic.
  Once a chunk is delivered nothing can re-issue, so no guard is needed.
  Pinned by `TestStreamChatCompletion_DoesNotRetryAfterDeltasDelivered` plus a control that proves a pre-body failure *is* retried, so an SDK bump breaking the invariant fails the suite rather than passing quietly.
  Verified against openai-go v3.29.0.
  Full reasoning is on `streamChatCompletion`.
- **Chat Completions streaming usage is last-chunk, not summed.**
  `openai.ChatCompletionAccumulator` sums `chunk.Usage` across every chunk (`cc.Usage.X += chunk.Usage.X`), which is correct for OpenAI (usage only in the final chunk) but wrong for Gemini's OpenAI-compat streaming, which repeats a full **cumulative** usage block on **every** SSE chunk — summing multiplies prompt tokens by the chunk count (an 80k prompt reported as ~300k once the reply is long).
  `streamChatCompletion` therefore captures the usage from the **last chunk that carries any** (`chunkCarriesUsage`) and overwrites `acc.ChatCompletion.Usage` with it before returning, so `chatCompletionTokenUsage` (telemetry + `GenerateResponse.InputTokens`) reports the true totals for every OpenAI-compatible provider (Gemini, Mistral, DeepSeek, Qwen, Xiaomi, Meta, Moonshot).
  Pinned by `TestStreamChatCompletion_DoesNotSumRepeatedUsage`.
- **Subagent call path:** Delegated `run_subagent` calls are labeled `call_path=subagent` so telemetry can separate orchestrator traffic from normal chat turns and scheduled jobs.
- **No sampling knobs:** requests never set `temperature`/`top_p`/`top_k` (see the architecture summary), and there is no temperature constant to reach for.

## Testing

- `mock_adapter_test.go` — echo/fixed/scripted modes, delta concatenation (unicode, no-space, newline-heavy), mid-stream cancellation.
- `reasoning_effort_test.go` — the effort mappings per provider, OpenAI summary extraction, and streamed summary deltas.
- `continuation_test.go`, `chat_completions_replay_test.go` — `ContinueWith` on the Claude (with and without thinking replay), OpenAI and Chat Completions adapters, and DeepSeek/Qwen reasoning replay on tool rounds.
- `mistral_content_test.go` — Mistral thinking chunks in streamed and non-streamed content, chunk replay on tool rounds, and the assistant message between tool results and a user message.
  `call_timeouts_test.go` — each limit against `httptest` servers (slow response, stalled and endless streams), a healthy stream outliving `Request`, caller cancel staying a cancel, and a stalled Claude stream timing out after one attempt.
  `deny_transport_test.go` — proves an `httptest` server is never reached, including through a real openai-go client built on the deny client.
- `utility_params_test.go` — each request shape's Responses rendering against the hand-built params it replaced, a conversation continued from a `ModelContext`, the Messages and Chat Completions renderings (developer turns, images, structured output), no sampling settings on any API, and data URL splitting.
- `model_context_test.go`, `model_context_openai_test.go` — segment assembly, hydration helpers, OpenAI/Claude rendering (including Claude text fallback when image bytes absent).
- `model_context_breakdown_test.go` — `SegmentBreakdown` aggregation, first-appearance ordering, cacheable-any / image counting, and nil-receiver/nil-counter guards.
- `openai_test.go`, `openai_tools_test.go`, `claude_test.go`, `claude_adapter_test.go`, `claude_adapter_more_test.go` — output shape and tool compatibility.
- `no_sampling_params_test.go` — source scan failing on any `Temperature`/`TopP`/`TopK` set in non-test `internal/` code.
- `token_counter_test.go` — counting and carry-over selection.
- `genai_metrics_test.go` — LLM call metrics, including nil-safe recording.
- `fileattachment_test.go`, `images_test.go` — helpers.
- `image_generator_test.go` — each image adapter against a fake vendor (request shape, MIME, download, refusals), base-URL derivation, and the 429 retry.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — **Model context and providers**, **When to build `ResponseNewParams` by hand**.

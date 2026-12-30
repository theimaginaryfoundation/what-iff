# Package: `internal/models`

## Role

**Shared API and domain DTOs** used by HTTP handlers, the agent, and datastore adapters — JSON tags and field shapes aligned with `openapi.yaml` and Ent-backed persistence where applicable.

## Responsibilities

- Request/response structs for chats, messages, memories, personalities, rituals, models, jobs, agent jobs (including schedule types), billing-related payloads, file attachments, MCP servers, users, quotas, etc.
- **Defaults and validation helpers** where present (e.g. `model_defaults.go` for model configuration).
- **Personality validation (`personality_validate.go`):** `NormalizeAndValidatePersonality` is the one set of create/save rules (name, prompt within `TextLimitHardMax` UTF-16 units, accent colour, thumbnail framing, turn settings) that the REST handlers and the agent's personality tools share; `TextLimitHardMax` / `UTF16CodeUnitCount` live here and `handlerutils` re-exports them.
- **Provider keys** (`provider_key.go`): `ModelProviders` lists every provider, `ModelProvider.Known` checks one, `ModelProvider.DisplayName` names one the way a person would know it, `ProviderKeySummary` describes a stored key without it, and `ProviderAccess` reports where an account's keys come from (`KeysFromDeployment`/`KeysFromAccount`) and which providers it has a key for.
- **Gallery folder paths (`folder.go`):** `NormalizeFolder` is the one definition of a valid folder path, used by the gallery API and the agent tools (trimmed, lower-cased, `/` or `\` separate, no `.` or `..`, at most 8 levels and 255 characters), plus `FolderIsWithin` and `FolderCount`.
- **Web pages (`htmlpage.go`):** `IsHTMLFile` says whether a file is an HTML page (`.html`, `.htm`, `text/html`, `application/xhtml+xml`), the one test for the page previews and element comments of ADR 0x050.
- **Share links (`sharelink.go`, ADR 0x051):** `ShareLink` (the owner's view, with the passcode), `SharedItem` (what a key opens), `ErrShareLinkNotFound`, `ErrShareNotShareable`, and `SharesAsWebApp` (a web page in a gallery folder is shared with its folder).
  `GalleryKind` (`images`, `files`, `all`) narrows the gallery and its folder counts; `ParseGalleryKind` reads an empty value as `images`, so clients that do not ask keep the image-only list.
  `ExpressionFolder` gives the folder a personality's generated expression images are filed under (`expressions/<name>`, always one level, always valid), so they do not crowd the top level of the gallery.
  `ReservedSkillsFolder` (`skills`) holds skill bundles (ADR 0x035 §3); `IsReservedFolder` matches it and anything beneath, ignoring case, and `ErrReservedFolder` is what the datastore and tools return for any other write there.
- Keeps handler payloads decoupled from Ent generated types (handlers map to/from Ent in datastore or thin adapters).

## Key types and entry points

- Split across files by domain: `chat.go`, `chatmessage.go`, `memory.go`, `personality.go`, `ritual.go`, `agentjob.go`, `agentjob_schedule.go`, `fileattachment.go`, `user.go`, `mcpserver.go`, etc.
- **Conversation import (`chat_import.go`):** `ImportConversation` (parsed thread incl.
  `Source`) carries optional account-export continuation fields (checkpoint state, remapped personality, and per-chat UI/tool state) while regular OpenAI/Anthropic imports retain the archived/lazy-rehydration defaults; `ImportResult` and `ImportProgress` report `chat_import` work (the JSON written to `Job.progress`: phase/source/total/imported/skipped/failed).
  Source constants (`ChatSourceOpenAI`/`ChatSourceAnthropic`) and rehydration-state constants (`RehydrationState*`) also live here; `Chat.RehydrationState` and `Job.Progress` surface them.
  Two title helpers sit alongside them and are easy to confuse: `TruncateImportTitle` shortens a title to `MaxImportTitleLen` **runes** purely so it can be quoted inside a warning string, while `NormalizeImportedTitle` prepares a title for **persistence** — trimming blank and zero-width characters, substituting a caller-supplied fallback, and fitting `MaxChatNameRunes`, the limit `Chat.name` validates and the chat handlers check.
- **`model_defaults_test.go`** — documents expected defaults for model DTOs.
- **Context X-ray (`contextbreakdown.go`):** `ContextBreakdown` + `ContextSegmentStat` describe the per-turn model-context composition surfaced on `ChatMessage.ContextBreakdown` (assistant rows).
  `BudgetTokens` is the thread's checkpoint ceiling as the agent resolves it for the chat (`resolveContextBudget`), and `CheckpointInputTokens` is the input it is compared to (an Advanced turn's first call, otherwise the total).
  An Advanced turn also carries `AgentLoop`, `RunBudgetTokens` (the run's own compaction ceiling, which its total is read against) and `RunCompactions` (#397).
  The total uses vendor-reported input usage when available; named context/tool estimates are cl100k and `vendor_prompt_other` reconciles vendor framing, image input, and other un-attributable usage.
- **Webhook surface (`webhook_token.go`, `webhook_message.go`):** `WebhookScope` (`messages:write`, `chat:read`) with `NormalizeWebhookScopes` (validates a request; empty means the write-only default) and `EffectiveWebhookScopes` (a token stored with no scopes, i.e. created before scopes existed, is write-only).
  `WebhookMessage` and `WebhookPersonality` are the allow-listed shapes the webhook read routes return, built by `NewWebhookMessage` and `NewWebhookPersonality`; they deliberately omit tool calls, model reasoning, thumbnails, storage keys and a persona's prompt and scratchpad.
- **Speech models (`speech.go`, ADR 0x052):** `ModelKind` (`chat`, `speech`, `transcription`) says what a model does; `Model.EffectiveKind` reads an empty one as chat.
  The known speech models table (`KnownSpeechModels`, `LookupKnownSpeechModel`) gives what a provider's listing doesn't: each model's kind, `SpeechAdapter`, voices, style support, input limits and audio formats.
  It is kept by hand and has no OpenAI synthesis model, since those shut down 2027-01-06.
  `ResolveSpeechModel` decides a new model's kind and voices (the table's for a model it knows), and `NormalizeSpeechVoices` checks a voice list; both connection and catalog models go through them.
- **Per-turn options (`turn_options.go`):** `TurnOptions` (pre/post context, a one-turn model id, an output cap) rides on `ChatMessage.TurnOptions`, which is request-only (`json:"-"`, no column) like `ChatMessage.Steer`.
- **Moderation refusals (`moderation.go`, ADR 0x055):** `ContentBlockedError` (stage, categories, strikes, limit, suspended; `errors.Is` `ErrContentBlocked`) and `ErrModerationUnavailable` are what the agent's moderation seam returns; `ContentBlockedDetails` is the `content_blocked` error's `details`, and `ChatMessage.ModerationChecked` is request-only like `TurnOptions`.
  Pre context is trusted as system instruction and post context as developer/user text, so an extension passes only text it vouches for; `HasContext` reports either, and `MinTurnMaxOutputTokens` is the cap's floor.
  Nil on every ordinary message; the nil-safe accessors (`TurnPreContext` and the rest) let callers read it without a check.
  `MemoryRecall` / `MemorySave` (`*bool`, nil = usual) switch memory recall and saving off for one turn; `RecallsMemory` / `SavesMemory` read them.
  `ChatMessage.ExcludeFromMemory` is the one stored trace of a turn: set on both messages of a save-off turn (`chat_message.exclude_from_memory`, nullable), never in the API (`json:"-"`).
- **Superseded messages:** `ChatMessage.SupersededAt` / `SupersededBy` (`json:"-"`) mark a message taken back and the reply that replaced it (agent `SupersedeTurn` / `RegenerateTurn`).
  `ChatMessageFilters.IncludeSuperseded` (`json:"-"`) lists them too; off by default, so they are hidden wherever messages are listed.
- **Utility roles (`utility.go`):** `UtilityRole` (`memory`, `memory_merge`, `simple`, `personality`) groups background work that runs on the same model (ADR 0x027 section 6).
  `UtilityRoleUnavailableError` is work that didn't run because its role is off (`ErrUtilityRoleOff`), has no model (`ErrUtilityRoleNotSet`) or has only models that can't be used (`ErrUtilityModelUnavailable`, wrapping the cause); the error codes `utility_model_not_set`, `utility_role_off` and `utility_model_unavailable` name them to clients.
  A `BackgroundStep` knows its role (`Role`), so notices can be shown by role.
  A `UtilityModelSetting` chooses a model, with an optional reasoning effort and `UtilityServiceTier`, or switches its role off (`Off`, no `ModelID`); `UtilityChoice` is how the API reports one scope's.
  `UsesOpenAIResponsesAPI` (`model_defaults.go`) reports a catalog model on OpenAI's own Responses API, the only one that takes a service tier or continues a stored conversation.
  `PersonalityUtilityRoles` are the roles a personality's `BackgroundModelID` covers (`FollowsPersonality`): memory, memory merging and simple.
  `UtilityRoles` lists them in display order and `Valid` checks one.
  They live here, not in `agent/provider`, so code that can't import the agent, such as the datastore, can name a role.
  `transcription` (dictation, ADR 0x052) is a role too, listed apart in `SpeechUtilityRoles` since it is optional and nothing asks for it; `UtilityRole.ModelKind` is the model kind each role runs on.
- **Error envelope (`error.go`):** `ErrorResponse` plus the error-code registry — `ErrCode*` constants and `GenericErrorCode(status)`.
  This is the single source of truth for the taxonomy; the `ErrorCode` enum in `openapi.yaml` mirrors it and must be updated alongside.
  Adding a provider connection that fails answers with `provider_unreachable`, `provider_key_rejected`, `provider_incompatible`, `provider_unavailable` or `provider_address_not_public`, `custom_address_not_allowed` when the deployment does not let accounts choose an address, `provider_connection_exists` for a second connection to a built-in provider, and `default_model_in_use` when a change would take away the account's default model (ADR 0x027).

## Dependencies

- **Inbound:** All handlers, `internal/agent`, `internal/datastore`, tests.
- **Outbound:** Standard library only in most files; no Ent import in typical DTO files.

## Non-obvious decisions

- When adding fields, update **OpenAPI** and any **frontend** contracts in sync; this package is the backend source of truth for JSON shapes.
- **Error codes have two tiers with different guarantees.**
  Specific codes are a published contract and are never renamed or repurposed.
  Generic codes are status-derived defaults and explicitly *not* stable branch targets, so a call site may narrow from a generic to a specific code freely.
  `ErrorResponse.Code` deliberately omits `omitempty`, so a missing code shows up as `""` rather than disappearing.
- **`ErrorResponse.Error` is deprecated** and duplicates `Message`. It exists only until the frontend reads `Message`/`Code`; it should not gain new meaning.
- **Context scope:** `context_scope.go` defines `ContextScope` (`account`, the default, or `sandbox`), a string rather than a flag so later scopes need no schema or API change; `Chat.ContextScope` carries it and `Chat.IsSandboxed()` is the one accessor every sandbox rule asks.
  `Chat.SetContextScope` marks it as an explicit change on `UpdateChat`, so internal writers that save a stale copy of the chat cannot write the scope back.
  `chat_group.go` defines `ChatGroup`, a folder or a shared sandbox by its own `ContextScope` (ADR 0x069), and `Chat.SharesSandbox()` says whether a chat keeps its scratchpad with others; `Chat.SetGroup` marks an explicit change of `GroupID` as `SetContextScope` does for the scope.
  `sandbox_tools.go` is the registry of tools a new sandbox starts with switched off (`RegisterSandboxDefaultDisabledTool`, `SandboxDefaultDisabledTools`); the tool catalog and other builds fill it from `init()`, and `datastore.CreateChat` reads it.
  `AdditionalContextTypeUserName` tags the first-message line naming the user, so a sandboxed chat can drop it when it replays persisted context.
  `MemoryMergeEventFilters.OnlyChatID` limits merge history to folds of memories created in one chat.
- **Agent memory archive (ADR 0x036):** `MemoryMergeTypeArchive` is the merge-event type for an `archive_memory` archive, and `MemoryArchival` (personality, conversation, reason; `MaxMemoryArchiveReasonRunes`) is carried on the event as `Archival`.
  `Memory.ArchivedAt` / `ArchivedByPersonalityID` / `ArchivedByChatID` are set while an agent's archive stands (the memory is then inactive).
- **Memory provenance:** `provenance.go` defines `MemoryProvenance` (`user`, the default, or `external`: learned from people outside the account in a relay thread, unverified) and `MemoryOrigin` (provenance plus the speaker and the relay platform).
  `Memory.Provenance` / `Memory.SourceSpeaker` / `Memory.SourcePlatform` carry it; an empty provenance reads as `user`, an unknown non-empty one as `external`.
  `MergeOrigins` combines folded members: external when any member is, a speaker only when every member names the same one, and a platform the same way on its own.
  `CleanSpeakerName` makes an untrusted display name safe to store and render inside a memory's metadata block, and `CleanRelayPlatform` keeps a platform to the known names (`RelayPlatforms`: Discord, Buzz, Slack).
  `ExtractedRelayMemory` is the relay-thread extraction schema variant with a `speaker` per memory; `ExtractedMemory.Speaker` carries it without being part of the default schema.
  `ExtractedCheckpointMemory` is the variant for a checkpoint whose facts go on entity pages, with the subjects each is `about` (`ExtractedMemory.About`).
- **Context depth (ADR 0x056, `context_depth.go`):** `ContextDepth` (`standard`/`extended`), nullable on the personality (the default) and the chat (an override); `Chat.EffectiveContextDepth` resolves it (a sandboxed chat uses only its own value; unset is standard).
  `ParseContextDepthUpdate` reads an update field (`""` clears), `ValidateContextDepth` / `NormalizedContextDepth` check a stored value, and `ContextDepthSent` lets the personality PUT keep a value its body omitted.
  `RetrievalPlan` (`extractmemory.go`) is the extended mode's planning call's output; `FindEntityMentions` (`agententity_mentions.go`) finds known entity keys in text (whole word, case-folded, longest match wins, keys under 3 runes skipped), shared by any caller that matches names without a model call.
  `AdditionalContextItem.Ref` is a retrieved item's handle (`entity:<key>`, `summary:<id>`, `file:<id>`); `IsRetrievedContextType` names the ENTITY / SUMMARY / FILE_POINTER types.
- **Turn settings (ADR 0x026, `reasoning.go`):** `ReasoningEffort` (`off`/`low`/`medium`/`high`) and `AgentLoop` (`standard`/`advanced`), where the zero value means "not set" (the model's default; Standard).
  `TurnSettingValues` is the nullable pair embedded in the preference, personality, mood, chat and agent-job DTOs; on update routes `""` clears (`Normalized`, `Validate`, `ParseReasoningEffortUpdate`).
  `ResolveTurnSettings(TurnSettingLevels)` applies job → thread → mode → personality → account per setting and reports each value's source; a `Sandboxed` turn uses only job and thread.
  `TurnSettingKeys` / `KeepOmittedTurnSettings` let a PUT route keep a setting its body omitted.
  The per-provider model-family tables (which models always think, take a budget, reject `none`, take Qwen's `reasoning_effort`, and so on) live in `reasoning_models.go`, read by both `ReasoningSupportFor` and the provider mappings.
  `ReasoningSupportFor(provider, name)` derives a model's effort support from code (none/optional/toggle/always), so admin-added models are covered; an admin's `Model.ReasoningSupportOverride` wins over it (`ReasoningSupportWithOverride`); `EffectiveReasoningEffort` maps a selection onto it.
  `NativeReasoningEffort` is the level a model reasons at when nothing is sent (from the same tables; off where the docs state none; low for Meta's Muse models, which are always sent an effort), and `ReasoningEffortAboveNative` keeps an effort only above it, for metering.
  `WithJobTurnSettings` / `CopyJobTurnSettings` carry an agent job's values on the run's context.
  `WithJobRun` / `JobRunFromContext` / `CopyJobRun` (`job_run.go`) carry the agent job a scheduled run is for (`JobRun`, an alias of `modeltypes.JobRun`), which its ticket and reply record as `job_run` (ADR 0x040).
  `Chat.SetReasoningEffort` / `SetAgentLoop` mark explicit changes on `UpdateChat`, like `SetContextScope`.
  `ChatTurnProgress` carries an Advanced run's `Step` and `Plan` (`PlanItem`).
  `agent_run.go` aliases the saved run types from `modeltypes` (`AgentRun`, versioned, with per-step ordered `AgentRunEvent`s; `AgentRunEnd`; `AgentRunDraft`), which `ChatMessage.AgentRun` and the job's draft use.
  `compaction_event.go` also defines `CompactionLoadedContext`: one non-memory item (entity, summary, file or thread) a checkpoint's segment loaded, with its ref, name, how it was loaded and an excerpt, on `CompactionEvent.LoadedContext`.
  `extraction_log.go` aliases `modeltypes.ExtractionLog` and its entries: what a checkpoint's memory extraction did (tool calls, memories touched, skips and why, entity pages changed), stored on `CompactionEvent.ExtractionLog` (ADR 0x058).
  The model tables fail closed: a model they do not list gets no reasoning control.
  `ContextWindowFor` (`context_window.go`) gives a model's context window by name prefix (`DefaultContextWindow` when unknown; a family's smallest member), for Advanced compaction.
  `model_tables_test.go` fails when a model in `AvailableModels` is in neither the reasoning tables nor the window table, unless the test names it with a reason.
- **Discord relay:** `discord.go` holds the relay's models (`DiscordBot`, `DiscordBinding` with its `DiscordBindingKind` of channel or dm, `DiscordMessageLink`, and the server-only `DiscordBotCredentials`, which carries the decrypted token and never leaves the server).
- **Remote sync:** `remote_sync.go` holds the settings, run results and apply inputs and outcomes (ADR 0x033); `RemoteSyncAccount` carries the decrypted token and never leaves the server.
  `ConversationImportHash` (`chat_import.go`) is the import dedup key shared by chat import, account import and remote sync.

## Testing

- `model_defaults_test.go` — default model configuration.
- `reasoning_test.go` — turn-setting precedence, reasoning support per model, effective effort, JSON/validation, and the job-settings context.
- `provider_key_test.go` — `ModelProviders` matches the `ModelProvider` enum in `openapi.yaml`, `Known`, and that every provider has a display name.
- `error_test.go` — status-to-code mapping, class fallbacks, and generic-code uniqueness.
- `mcpserver_test.go` — MCP server model validation or serialization.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — **Models and Shared Types**; repo root `openapi.yaml`.

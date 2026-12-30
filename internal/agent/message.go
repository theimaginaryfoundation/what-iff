package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/filechunker"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/websearch"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/filecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/filesave"
	"github.com/theimaginaryfoundation/what-iff/internal/imageutil"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/modeltypes"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/pushnotify"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"go.uber.org/zap"
)

// defaultModel our custom fine-tuned model
var defaultModel = func() string {
	if value := os.Getenv(defaultModelNameKey); value != "" {
		return value
	}
	return models.DefaultModelName
}()

// JobTypeChatMessage is the job type for chat message processing
const (
	JobTypeChatMessage  = "chat_message"
	JobTypeAgentJobRun  = "agent_job_run"
	defaultModelNameKey = "DEFAULT_MODEL_NAME"

	// defaultChatName is the placeholder name clients give a freshly created thread; the first
	// reply replaces it with a generated name. legacyDefaultChatName is what older clients sent
	// ("chat" before the app standardised on "thread") and is still auto-renamed.
	defaultChatName       = "New thread"
	legacyDefaultChatName = "New Chat"

	checkpointMaxAssistantMessagesSinceStart   = 5
	checkpointMaxAssistantMessagesSinceSummary = 20
	checkpointMaxLastInputTokens               = 30_000
	checkpointMaxEstimatedContextTokens        = 32_000
	// checkpointMinTurnsBetweenCheckpoints throttles token-triggered compaction so a
	// burst of tool-heavy turns (e.g. agent job runs with large web-search results)
	// cannot force a checkpoint every turn. Scheduled turn-count checkpointing is
	// unaffected.
	checkpointMinTurnsBetweenCheckpoints = 5

	MAX_PERSONALITY_FILES       = 40
	maxToolCallRounds           = 10
	jobDraftDeltaFlushMinChars  = 96
	jobDraftDeltaFlushMaxWait   = 250 * time.Millisecond
	jobDraftDeltaPersistTimeout = 2 * time.Second
	// Allow a short detached write window when the generation context is cancelled
	// but we still need to persist terminal job state.
	jobTerminalPersistTimeout = 5 * time.Second

	safetyViolationAssistantMessage = "⚠️ This message has triggered a safety/ethics violation and cannot be processed"
)

// Retry eligibility errors for chat message retry HTTP API.
var (
	ErrRetryChatMismatch  = errors.New("chat message does not belong to this chat")
	ErrRetryNotUserOrigin = errors.New("only user messages can be retried")
)

// Agent wraps the OpenAI client and provides methods for model evaluation
type Agent struct {
	ds             *datastore.Datastore
	logger         *zap.Logger
	telemetry      *telemetry.Telemetry
	OpenAIProvider *provider.OpenAIProvider
	// ClaudeProvider is non-nil when ANTHROPIC_API_KEY is configured.
	ClaudeProvider *provider.ClaudeProvider
	// ZAIProvider is non-nil when ZAI_API_KEY is configured. It speaks the
	// Anthropic Messages API against z.ai's compatible endpoint (GLM models).
	ZAIProvider *provider.ClaudeProvider
	// GeminiProvider is non-nil when GEMINI_API_KEY is configured. It speaks
	// Google's OpenAI-compatible Chat Completions API (Gemini models).
	GeminiProvider *provider.GeminiProvider
	// MistralProvider is non-nil when MISTRAL_API_KEY is configured.
	MistralProvider *provider.MistralProvider
	// DeepSeekProvider is non-nil when DEEPSEEK_API_KEY is configured.
	DeepSeekProvider *provider.DeepSeekProvider
	// QwenProvider is non-nil when QWEN_API_KEY is configured.
	QwenProvider *provider.QwenProvider
	// XiaomiProvider is non-nil when XIAOMI_API_KEY is configured.
	XiaomiProvider *provider.XiaomiProvider
	// MetaProvider is non-nil when META_API_KEY is configured.
	MetaProvider *provider.MetaProvider
	// LocalProvider is non-nil when LLMBackend == "local"; talks to a real
	// local OpenAI-compatible server (e.g. Ollama, LM Studio).
	LocalProvider  *provider.LocalProvider
	memoryTool     *tools.VectorStoreMemoryTool
	scratchpadTool *tools.ScratchpadTool
	recallTool     *tools.RecallTool
	listTool       *tools.ListTool
	moveFilesTool  *tools.MoveFilesTool
	entityTool     *tools.EntityTool
	agentFileTool  *tools.AgentFileTool
	// archiveMemoryTool is archive_memory (ADR 0x036).
	archiveMemoryTool *tools.ArchiveMemoryTool
	// fileCommentsTool reads and writes comments on the user's files (ADR 0x046).
	fileCommentsTool *tools.FileCommentsTool
	// diagramTool changes draw.io diagrams by element (ADR 0x049), through agentFileTool.
	diagramTool   *tools.DiagramTool
	chunkPipeline *filechunker.FileChunkPipeline
	fileStore     storage.FileStore
	// expressionPortraitThumbCache caches thumbnails loaded for expression continuity in message context (bounded).
	expressionPortraitThumbCache *expressionPortraitThumbCache
	// tokenCounter is shared for segment token estimates and is safe for concurrent use (stateless tokenizer).
	tokenCounter *provider.TokenCounter

	// meter gates and records metered turns. It is the only metering dependency in
	// the agent: the concrete implementation (a real meter vs. metering.NoopMeter)
	// is chosen at construction and swapped via server wiring, so no implementation
	// detail reaches this package.
	meter metering.Meter
	// pushNotifier delivers a push on autonomous/webhook reply completion. Like
	// meter, the concrete implementation (a real sender vs. pushnotify.NoopNotifier)
	// is chosen at construction and swapped via server wiring, so no push detail
	// reaches this package.
	pushNotifier pushnotify.Notifier
	// webSearch backs the first-party web search tools; nil when not configured (ADR 0x021).
	webSearch *websearch.Service
	// imageGenerators are the image vendors this deployment can call, keyed by
	// vendor; the user's preference picks one (imageGeneratorForUser).
	imageGenerators map[models.ModelProvider]provider.ImageGenerator
	// speechEndpoints are where each built-in provider's speech calls go (ADR 0x052),
	// through the credentialed client; a connection model's go to its connection.
	speechEndpoints map[models.ModelProvider]provider.SpeechEndpoint
	// keyResolver answers which vendors the caller holds a key for; nil (an Agent
	// built without NewAgent) treats every registered image generator as usable.
	keyResolver providerkeys.Resolver
	// connections finds the provider connection behind a model from OpenRouter,
	// a local server or a Custom server, and connectionClient is the HTTP client
	// its calls go through (ADR 0x027). Nil connections makes such a model
	// unusable rather than misrouted.
	connections      ConnectionResolver
	connectionClient *http.Client
	// pushEnabled is true when a real push implementation was wired (a non-nil
	// PushNotifier). It lets the completion hook skip spawning a detached
	// goroutine when push is off (the open-source default).
	pushEnabled bool
	// lifecycleCtx is cancelled on server/process shutdown. Use for detached writes
	// that should outlive request cancellation but still stop on app shutdown.
	lifecycleCtx context.Context

	// mockLLM routes all assistant generation through an in-process MockAdapter
	// and serves image rituals from an embedded fixture. localLLM routes
	// assistant generation through a real local model server instead, while
	// still serving every other LLM consumer (memory enrichment, chat naming,
	// checkpoint summarization, ...) the same deliberate mock behavior as
	// mockLLM. Both are only enabled under an explicitly-set local/test ENV
	// (enforced fatally in cmd/api-server); at most one is true.
	mockLLM            bool
	mockLLMMode        provider.MockMode
	mockFixedResponses []string
	mockStreamDelay    time.Duration
	localLLM           bool
	localLLMModel      string
	mcpClient          *mcpclient.Client

	// testHooks holds optional test-only seams (memory/history overrides, image ritual fakes).
	// Must be zero in production; see assertNoTestHooksInProduction.
	testHooks agentTestHooks

	runningJobCancelsMu sync.Mutex
	runningJobCancels   map[uuid.UUID]runningJobCancel

	// turns tracks this process's live chat turns for the per-chat turn gate (chat_turn_gate.go).
	turns chatTurnTracker
	// rehydrations tracks this process's running thread summaries, for shutdown (thread_rehydration.go).
	rehydrations chatTurnTracker
	// prompts wakes turns waiting on an agent prompt this instance answered (ADR 0x042).
	prompts promptWaiters
}

// nonVendorLLM reports whether assistant generation is served by anything
// other than a real vendor provider (mock or local). Every LLM consumer
// besides assistant generation itself (memory enrichment, chat naming,
// checkpoint summarization, expression classification, personality/
// expression-grid generation, thread rehydration, ...) keys off this rather
// than mockLLM alone, so LLM_BACKEND=local gets the same deliberate
// skip/fake behavior mock mode has for everything it doesn't itself drive.
func (a *Agent) nonVendorLLM() bool {
	return a.mockLLM || a.localLLM
}

type runningJobCancel struct {
	userID uuid.UUID
	cancel context.CancelFunc
}

// AgentConfig holds immutable configuration set at construction time.
// All fields are read-only after NewAgent returns; setting them here instead
// of via post-construction setters eliminates concurrent-access hazards.
type AgentConfig struct {
	// Meter gates and records billable turns. When nil, NewAgent falls back to
	// metering.NoopMeter (allow-all, no tracking) — the open-source default.
	Meter metering.Meter
	// PushNotifier delivers a push on autonomous/webhook reply completion. When
	// nil, NewAgent falls back to pushnotify.NoopNotifier (sends nothing) — the
	// open-source default.
	PushNotifier pushnotify.Notifier
	// WebSearch backs the first-party web_search / fetch_page tools (ADR 0x021). Nil leaves them
	// off and vendor-native web search in place. NewAgent ignores it under non-vendor backends.
	WebSearch *websearch.Service
	// LifecycleContext is cancelled on app shutdown and used for detached work.
	// Nil defaults to context.Background().
	LifecycleContext context.Context

	// KeyResolver answers which provider credential each request carries. It
	// is the only place that question is decided; provider clients are built
	// without a credential and receive one at the transport.
	KeyResolver providerkeys.Resolver

	// HTTPClient, when non-nil, replaces the default HTTP client in every
	// provider SDK client built by NewAgent. Mock mode passes
	// provider.DenyNetworkHTTPClient() so no provider call can leave the
	// process. All provider clients MUST be constructed through NewAgent (or
	// receive this client) — a one-off openai.NewClient(...) elsewhere would be
	// an accidental escape hatch from the no-egress guarantee.
	HTTPClient *http.Client
	// Connections finds the provider connection behind a model that has one
	// (ADR 0x027), and ConnectionHTTPClient is the client for those calls: like
	// HTTPClient (the network block, timeouts, instrumentation) but without the
	// credential transport, since a connection carries its own key.
	Connections          ConnectionResolver
	ConnectionHTTPClient *http.Client
	// MCPHTTPClient carries MCP connector calls. Nil means public addresses only
	// (see mcpclient.New); the server passes one that also allows loopback when
	// MCP_ALLOW_LOCALHOST_CONNECTIONS is set.
	MCPHTTPClient *http.Client
	// MCPTokenRenewer replaces a connector's access token that stops working during a turn. Nil
	// leaves the connector out until something else renews its sign-in.
	MCPTokenRenewer mcpclient.TokenRenewer
	// LLMBackend selects assistant generation: "vendor" (default, real
	// providers), "mock" (in-process MockAdapter), or "local" (a real local
	// OpenAI-compatible server).
	LLMBackend string
	// MockLLMMode selects the mock response mode ("echo" default, "fixed").
	MockLLMMode string
	// MockLLMFixedResponses is the cycling response list for "fixed" mode.
	MockLLMFixedResponses []string
	// MockLLMStreamDelay is the optional inter-chunk delay for simulated streaming.
	MockLLMStreamDelay time.Duration
	// LocalLLMBaseURL is the local OpenAI-compatible server endpoint used when
	// LLMBackend == "local". Empty uses provider.DefaultLocalBaseURL.
	LocalLLMBaseURL string
	// LocalLLMModel is the model requested from the local server. Required
	// when LLMBackend == "local".
	LocalLLMModel string
	// LLMCallTimeouts bounds each HTTP attempt of the local LLM client, which is built here
	// rather than from HTTPClient (the server applies the same limits to HTTPClient). The
	// zero value sets no limits.
	LLMCallTimeouts provider.CallTimeouts

	// ZAIBaseURL overrides z.ai's Anthropic-compatible base URL. Empty uses the
	// provider default (see server config).
	ZAIBaseURL string
	// GeminiBaseURL overrides Google's OpenAI-compatible base URL. Empty uses
	// provider.DefaultGeminiBaseURL.
	GeminiBaseURL string
	// MistralBaseURL overrides Mistral's OpenAI-compatible base URL; optional.
	MistralBaseURL string
	// DeepSeekBaseURL overrides DeepSeek's OpenAI-compatible base URL; optional.
	DeepSeekBaseURL string
	// QwenBaseURL overrides Qwen's OpenAI-compatible base URL; optional.
	QwenBaseURL string
	// XiaomiBaseURL overrides Xiaomi MiMo's OpenAI-compatible base URL; optional.
	XiaomiBaseURL string
	// MetaBaseURL overrides Meta's OpenAI-compatible base URL; optional.
	MetaBaseURL string
}

// NewAgent creates a new agent wired to every provider this deployment can
// reach. Which those are is answered by cfg.KeyResolver, not by keys passed
// here: a client is built without a credential and given one per request.
//
// cfg carries immutable agent configuration; the zero value is safe, and
// resolves to a deployment with no credentials at all.
func NewAgent(ds *datastore.Datastore, logger *zap.Logger, tel *telemetry.Telemetry, fileStore storage.FileStore, cfg AgentConfig) *Agent {
	if cfg.KeyResolver == nil {
		// Nothing configured: every provider reports unconfigured rather than
		// leaving a nil waiting for the first request.
		cfg.KeyResolver = providerkeys.NewDeploymentResolver(nil)
	}
	// Clients are built without a credential; cfg.HTTPClient supplies one per
	// request. A client built outside this constructor would bypass that.
	oaiOpts := []option.RequestOption{option.WithMiddleware(provider.StopFutileRetries)}
	if cfg.HTTPClient != nil {
		oaiOpts = append(oaiOpts, option.WithHTTPClient(cfg.HTTPClient))
	}
	oaiClient := openai.NewClient(oaiOpts...)

	a := &Agent{
		ds:                           ds,
		logger:                       logger,
		telemetry:                    tel,
		tokenCounter:                 provider.NewTokenCounter(),
		expressionPortraitThumbCache: newExpressionPortraitThumbCache(384),
		OpenAIProvider:               provider.NewOpenAIProvider(ds, &oaiClient, fileStore, tel),
		memoryTool:                   tools.NewVectorStoreMemoryTool(ds, &oaiClient, logger),
		scratchpadTool:               tools.NewScratchpadTool(ds, logger),
		listTool:                     tools.NewListTool(ds, logger),
		moveFilesTool:                tools.NewMoveFilesTool(ds, logger),
		entityTool:                   tools.NewEntityTool(ds, logger),
		agentFileTool:                tools.NewAgentFileTool(ds, fileStore, logger),
		archiveMemoryTool:            tools.NewArchiveMemoryTool(ds, logger),
		fileCommentsTool:             tools.NewFileCommentsTool(ds, fileStore, logger),
		mcpClient:                    mcpclient.New(cfg.MCPHTTPClient, logger).WithTokenRenewer(cfg.MCPTokenRenewer),
		chunkPipeline:                newChunkPipelineForMode(cfg.LLMBackend != "vendor", &oaiClient, ds, logger),
		fileStore:                    fileStore,
		meter:                        cfg.Meter,
		pushNotifier:                 cfg.PushNotifier,
		webSearch:                    vendorOnlyWebSearch(cfg),
		pushEnabled:                  cfg.PushNotifier != nil,
		runningJobCancels:            make(map[uuid.UUID]runningJobCancel),
		lifecycleCtx:                 cfg.LifecycleContext,
		mockLLM:                      cfg.LLMBackend == "mock",
		mockLLMMode:                  provider.MockMode(cfg.MockLLMMode),
		mockFixedResponses:           cfg.MockLLMFixedResponses,
		mockStreamDelay:              cfg.MockLLMStreamDelay,
		localLLM:                     cfg.LLMBackend == "local",
		localLLMModel:                cfg.LocalLLMModel,
	}
	// The agent changes a user's file it was granted, and the comments inside Office files, the way
	// the file workspace saves a file (ADR 0x046).
	fileSaver := filesave.New(ds, fileStore, a.chunkPipeline, logger)
	a.agentFileTool.WithUserFileSaver(fileSaver)
	a.diagramTool = tools.NewDiagramTool(a.agentFileTool)
	a.fileCommentsTool.WithOffice(filecomments.NewOffice(ds, fileStore, fileSaver, officeCommentFormats()))
	a.listTool.SetMCPDiscoverer(a.mcpClient)
	if a.lifecycleCtx == nil {
		a.lifecycleCtx = context.Background()
	}
	if a.meter == nil {
		// No metering implementation supplied (e.g. open-source build): every turn
		// is allowed and untracked.
		a.meter = metering.NoopMeter{Logger: logger}
	}
	if a.pushNotifier == nil {
		// No push implementation supplied (e.g. open-source build): completed
		// replies notify nothing.
		a.pushNotifier = pushnotify.NoopNotifier{}
	}

	// recallTool is constructed after `a` so its investigate distiller can reuse the agent's
	// OpenAIProvider (set in the struct literal above).
	a.recallTool = tools.NewRecallTool(ds, &oaiClient, newRecallDistiller(a), a.fileStore, logger)

	// Every provider client is built the same way: constructed when this
	// deployment can reach the provider at all, and given a credential per
	// request by the shared HTTP client rather than at construction. Whether a
	// particular caller can use it is a question for the request.
	if cfg.KeyResolver.Configured(models.ModelProviderAnthropic) {
		a.ClaudeProvider = provider.NewClaudeProvider("", tel, cfg.HTTPClient)
	} else {
		logger.Info("no Anthropic credential configured; Claude models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderZAI) {
		zaiBaseURL := cfg.ZAIBaseURL
		if zaiBaseURL == "" {
			zaiBaseURL = provider.DefaultZAIBaseURL
		}
		a.ZAIProvider = provider.NewClaudeProviderWithBaseURL("", zaiBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no z.ai credential configured; GLM models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderGoogle) {
		a.GeminiProvider = provider.NewGeminiProvider("", cfg.GeminiBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Gemini credential configured; Gemini models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderMistral) {
		a.MistralProvider = provider.NewMistralProvider("", cfg.MistralBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Mistral credential configured; Mistral models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderDeepSeek) {
		a.DeepSeekProvider = provider.NewDeepSeekProvider("", cfg.DeepSeekBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no DeepSeek credential configured; DeepSeek models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderQwen) {
		a.QwenProvider = provider.NewQwenProvider("", cfg.QwenBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Qwen credential configured; Qwen models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderXiaomi) {
		a.XiaomiProvider = provider.NewXiaomiProvider("", cfg.XiaomiBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Xiaomi MiMo credential configured; MiMo models will be unavailable")
	}

	if cfg.KeyResolver.Configured(models.ModelProviderMeta) {
		a.MetaProvider = provider.NewMetaProvider("", cfg.MetaBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Meta credential configured; Muse models will be unavailable")
	}

	a.imageGenerators = buildImageGenerators(cfg, a)
	a.speechEndpoints = buildSpeechEndpoints(cfg)
	a.keyResolver = cfg.KeyResolver
	a.connections = cfg.Connections
	a.connectionClient = cfg.ConnectionHTTPClient

	if a.localLLM {
		// LocalProvider deliberately does NOT use cfg.HTTPClient: under
		// LLMBackend=local, cfg.HTTPClient is the deny-network transport (every
		// other consumer stays egress-denied), but the local adapter itself
		// must reach the local server over a real client.
		a.LocalProvider = provider.NewLocalProvider(cfg.LocalLLMBaseURL, tel,
			telemetry.InstrumentHTTPClient(provider.WithCallTimeouts(nil, cfg.LLMCallTimeouts),
				telemetry.WithDependencyHost(cfg.LocalLLMBaseURL, telemetry.DependencyLocalLLM)))
	}

	if a.mockLLM {
		logger.Warn("LLM_BACKEND=mock: assistant generation uses the in-process mock adapter",
			zap.String("mock_mode", string(a.mockLLMMode)),
			zap.Bool("provider_egress_denied", cfg.HTTPClient != nil),
		)
	}
	if a.localLLM {
		logger.Warn("LLM_BACKEND=local: assistant generation uses a real local model server",
			zap.String("local_llm_model", a.localLLMModel),
		)
	}

	assertNoTestHooksInProduction(a)
	return a
}

// newChunkPipelineForMode returns the mock (no-embeddings) pipeline under a
// non-vendor LLMBackend (mock or local), else the real one bound to the
// shared (possibly deny-injected) OpenAI client.
func newChunkPipelineForMode(nonVendorBackend bool, oaiClient *openai.Client, ds *datastore.Datastore, logger *zap.Logger) *filechunker.FileChunkPipeline {
	if nonVendorBackend {
		return filechunker.NewMockFileChunkPipeline(ds, logger)
	}
	return filechunker.NewFileChunkPipeline(oaiClient, ds, logger)
}

// withCallPath attaches telemetry.CallPath to ctx so provider inference metrics are labeled.
// Use this on the outermost Agent entry point for each user- or system-triggered flow; packages
// that call providers without an Agent (e.g. gate, schedule) should call telemetry.WithCallPath directly.
func (a *Agent) withCallPath(ctx context.Context, path telemetry.CallPath) context.Context {
	return telemetry.WithCallPath(ctx, path)
}

func (a *Agent) registerRunningJobCancel(jobID, userID uuid.UUID, cancel context.CancelFunc) {
	if jobID == uuid.Nil || userID == uuid.Nil || cancel == nil {
		return
	}
	a.runningJobCancelsMu.Lock()
	if a.runningJobCancels == nil { // an Agent built without New (tests)
		a.runningJobCancels = make(map[uuid.UUID]runningJobCancel)
	}
	a.runningJobCancels[jobID] = runningJobCancel{userID: userID, cancel: cancel}
	a.runningJobCancelsMu.Unlock()
}

func (a *Agent) unregisterRunningJobCancel(jobID uuid.UUID) {
	if jobID == uuid.Nil {
		return
	}
	a.runningJobCancelsMu.Lock()
	delete(a.runningJobCancels, jobID)
	a.runningJobCancelsMu.Unlock()
}

// CancelJob stops an in-flight job owned by userID.
//
// For a chat_message job this is the thread's Stop button, so it stops every non-terminal chat
// job in the same thread, not just jobID: a thread should never be left showing a reply in
// progress after Stop. Each job running in this process is cancelled directly (its worker saves
// any partial reply as it winds down). Any other job is marked cancelled in the database — the
// API runs more than one instance, so the job may be running on another one (whose worker polls
// its status via watchChatJobCancel and stops), or its worker may have died in a restart and left
// it orphaned, which nothing else would ever finish.
//
// Other job types (scheduled agent jobs, media jobs) keep the in-process-only behaviour: a
// missing entry is a no-op.
func (a *Agent) CancelJob(ctx context.Context, userID, jobID uuid.UUID) error {
	if userID == uuid.Nil || jobID == uuid.Nil {
		return datastore.ErrUnauthorized
	}
	if a.ds == nil {
		return a.cancelRunningJob(userID, jobID)
	}
	chatID, err := a.ds.ChatIDForChatJob(ctx, userID, jobID)
	if errors.Is(err, datastore.ErrJobNotFound) {
		return a.cancelRunningJob(userID, jobID)
	}
	if err != nil {
		// The thread-wide lookup failed (a DB hiccup); still stop what this process is running,
		// as Stop did before it reached across the thread.
		return errors.Join(err, a.cancelRunningJob(userID, jobID))
	}
	ids, err := a.ds.ListActiveChatJobIDsForChat(ctx, userID, chatID)
	if err != nil {
		return errors.Join(err, a.cancelRunningJob(userID, jobID))
	}
	if !slices.Contains(ids, jobID) {
		ids = append(ids, jobID)
	}
	// Best effort: one job failing to cancel (a DB hiccup) must not leave the rest of the
	// thread running, so every job is attempted and the failures are returned together.
	var errs []error
	for _, id := range ids {
		if err := a.cancelChatJob(ctx, userID, id); err != nil {
			a.logger.Warn("failed to cancel chat job during thread stop",
				zap.String("job_id", id.String()), zap.Error(err))
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// cancelChatJob cancels one chat job: directly when its worker is in this process, otherwise by
// marking it cancelled in the database.
func (a *Agent) cancelChatJob(ctx context.Context, userID, jobID uuid.UUID) error {
	if a.hasRunningJob(jobID) {
		return a.cancelRunningJob(userID, jobID)
	}
	changed, err := a.ds.MarkChatJobCancelled(ctx, userID, jobID)
	if err != nil {
		return err
	}
	if changed {
		a.logger.Info("chat job cancelled with no local worker (orphaned, or running on another instance)",
			zap.String("job_id", jobID.String()))
	}
	return nil
}

func (a *Agent) hasRunningJob(jobID uuid.UUID) bool {
	a.runningJobCancelsMu.Lock()
	defer a.runningJobCancelsMu.Unlock()
	_, ok := a.runningJobCancels[jobID]
	return ok
}

// cancelRunningJob cancels a job whose worker runs in this process. A missing entry is a no-op.
func (a *Agent) cancelRunningJob(userID, jobID uuid.UUID) error {
	a.runningJobCancelsMu.Lock()
	entry, ok := a.runningJobCancels[jobID]
	a.runningJobCancelsMu.Unlock()
	if !ok {
		return nil
	}
	if entry.userID != userID {
		return datastore.ErrUnauthorized
	}
	entry.cancel()
	return nil
}

// chatJobCancelPollInterval is how often a running chat job checks the database for a cancel
// requested on another API instance. It bounds how long Stop can take to reach such a job.
var chatJobCancelPollInterval = 2 * time.Second

// watchChatJobCancel cancels a running chat job when its status turns cancelled in the database,
// which is how a Stop handled by another API instance reaches this worker (see CancelJob). It
// returns when runCtx ends, or when the job row is gone (nothing left to watch; the worker is left
// to finish on its own). Other read errors are tolerated — the next tick retries — but logged on
// the first failure and then every chatJobCancelErrLogEvery consecutive ones, so a datastore
// problem is visible without flooding the log. Without a datastore there is nothing to watch
// (CancelJob is then in-process only), so it returns immediately.
func (a *Agent) watchChatJobCancel(runCtx context.Context, userID, jobID uuid.UUID, cancel context.CancelFunc) {
	if a.ds == nil {
		return
	}
	ticker := time.NewTicker(chatJobCancelPollInterval)
	defer ticker.Stop()
	consecutiveErrs := 0
	for {
		select {
		case <-runCtx.Done():
			return
		case <-ticker.C:
			status, err := a.ds.JobStatus(runCtx, userID, jobID)
			switch {
			case errors.Is(err, datastore.ErrJobNotFound):
				a.logger.Warn("chat job row vanished while running; no longer watching for cancel",
					zap.String("job_id", jobID.String()))
				return
			case err != nil:
				if runCtx.Err() != nil {
					return
				}
				if consecutiveErrs%chatJobCancelErrLogEvery == 0 {
					a.logger.Warn("failed to read chat job status while watching for cancel",
						zap.String("job_id", jobID.String()),
						zap.Int("consecutive_failures", consecutiveErrs+1),
						zap.Error(err))
				}
				consecutiveErrs++
			case status == models.JobStatusCancelled:
				a.logger.Info("chat job cancelled from another instance; stopping",
					zap.String("job_id", jobID.String()))
				cancel()
				return
			default:
				consecutiveErrs = 0
			}
		}
	}
}

// chatJobCancelErrLogEvery throttles watchChatJobCancel's read-error log: the first failure and
// then one per this many consecutive failures (~1/minute at the 2s poll interval).
const chatJobCancelErrLogEvery = 30

// ChunkPipeline returns the file chunk pipeline for asynchronous file processing.
func (a *Agent) ChunkPipeline() *filechunker.FileChunkPipeline { return a.chunkPipeline }

// FileStore returns the file store for S3 archival.
func (a *Agent) FileStore() storage.FileStore { return a.fileStore }

// DataStore returns the agent datastore for extension seams.
func (a *Agent) DataStore() *datastore.Datastore { return a.ds }

// Logger returns the agent logger for extension seams.
func (a *Agent) Logger() *zap.Logger { return a.logger }

// messageContextBuilder returns a context builder wired to this agent's datastore,
// telemetry, and test-only history override (when set).
func (a *Agent) messageContextBuilder() (*messageContextBuilder, error) {
	return newMessageContextBuilder(a.ds, a.telemetry, a.fileStore, a.testHooks.LoadHistoryOverride, a.expressionPortraitThumbCache)
}

// buildModelContextForChatMessage runs prepareUserMessage (timestamp, rituals) then builds
// the ModelContext for this turn: history, memories, attachment labels, and the final user segment.
// Use this for normal chat and job/ritual paths that should match production user-message handling.
// imageBytes maps attachment ID → raw bytes for Claude vision; pass nil on the OpenAI path.
func (a *Agent) buildModelContextForChatMessage(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, chatCtx *chatContext, imageBytes map[uuid.UUID][]byte) (*provider.ModelContext, error) {
	userPrompt, err := a.prepareUserMessage(ctx, userID, chatMessage)
	if err != nil {
		return nil, fmt.Errorf("prepare user message: %w", err)
	}
	b, err := a.messageContextBuilder()
	if err != nil {
		return nil, err
	}
	// Attachment labels are only injected when tools are enabled, matching the
	// previous behavior for OpenAI chat turns.
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	additionalDevContext := ""
	// The lifecycle note and the loadable-tools note tell the model to load tools; a build's
	// allowlist without load_tools leaves nothing loadable.
	canLoad := policy.toolAllowed(tools.LoadToolsToolSpec.Name)
	if canLoad {
		additionalDevContext = mcpLifecycleDeveloperContext()
	}
	if policy.offersEnableConnectors() {
		note := enableConnectorsDeveloperNote(chatCtx.promptJob != nil)
		additionalDevContext = strings.TrimSpace(additionalDevContext + "\n\n" + note)
	}
	if note := configurationDeveloperNote(policy, chatCtx); note != "" {
		additionalDevContext = strings.TrimSpace(additionalDevContext + "\n\n" + note)
	}
	if policy.toolsEnabled {
		if loadable := loadableToolsDeveloperContext(policy.offeredAgentToolNames(), a.loadedBuiltinToolSet(ctx, userID, chatCtx), canLoad); loadable != "" {
			if additionalDevContext != "" {
				additionalDevContext += "\n\n"
			}
			additionalDevContext += loadable
		}
	}
	if additionalDeveloperContextForChat != nil {
		additionalDevContext = strings.TrimSpace(strings.Join([]string{
			additionalDevContext,
			additionalDeveloperContextForChat(a, chatCtx.chat),
		}, "\n\n"))
	}
	// The builder adds the setup note last, after everything a provider caches: it changes with the model.
	baseNormsOverride := a.chatPromptOverride(ctx, baseSystemPromptNormsForChat, chatCtx.chat)
	// The skills index tells the model to call load_skill, and the mode hint to call list_modes and
	// change_mode; neither is sent when a build's allowlist leaves those tools out.
	skillsIndex := ""
	if policy.toolAllowed(tools.LoadSkillToolSpec.Name) {
		skillsIndex = a.skillsIndexDeveloperContext(chatCtx)
	}
	moodToolsAvailable := policy.toolAllowed(tools.ListMoodsToolSpec.Name) && policy.toolAllowed(tools.ChangeMoodToolSpec.Name) &&
		a.shouldExposeMoodTools(ctx, userID, chatCtx.chat)
	turnBudget := resolveTurnContextBudget(chatCtx)
	modelCtx, built, err := b.buildTurn(ctx, messageContextBuildRequest{
		UserID:                     userID,
		Chat:                       chatCtx.chat,
		UserPrompt:                 userPrompt,
		CurrentMessage:             chatMessage,
		Memories:                   chatCtx.memories,
		UserNameLine:               chatCtx.userNameLine,
		LiveMemories:               chatCtx.liveMemories,
		ActiveMood:                 chatCtx.activeMood,
		ActiveMoodRituals:          chatCtx.activeMoodRituals,
		ActiveSkills:               chatCtx.activeSkills(),
		SkillsIndex:                skillsIndex,
		IsAutoMood:                 chatCtx.chat.IsAutoMood,
		MoodToolsAvailable:         moodToolsAvailable,
		ModeAuthoringAvailable:     policy.offersTool(tools.UpdateModeToolSpec.Name),
		Attachments:                chatMessage.Attachments,
		WithoutElapsedNotes:        !a.elapsedNotesFor(ctx, chatCtx.chat),
		ImageBytes:                 imageBytes,
		ExpressionsEnabled:         chatCtx.expressionsEnabled,
		IncludeAttachmentContext:   chatCtx.chat.ToolsEnabled,
		AdditionalDeveloperContext: additionalDevContext,
		LoadHistoryImageBytes:      chatCtx.modelVisionSupport,
		SetupNote:                  a.turnSetupNoteFor(ctx, chatCtx, baseNormsOverride),
		PreContext:                 chatCtx.turnOptions.TurnPreContext(),
		PostContext:                chatCtx.turnOptions.TurnPostContext(),
		BaseSystemPrompt:           composeBaseSystemPrompt(baseNormsOverride),
		WithoutMemoryRecall:        !chatCtx.turnOptions.RecallsMemory(),
		Budget:                     &turnBudget,
		Retrieved:                  chatCtx.retrievedItems,
	})
	if err != nil {
		return nil, err
	}
	chatCtx.historyExcludedFromMemory = built.replaysExcludedTurn
	chatCtx.historyUnread = built.historyUnread
	return modelCtx, nil
}

func mcpLifecycleDeveloperContext() string {
	return "Tool lifecycle: MCP tools and the loadable built-in tools are NOT auto-loaded, and their definitions are only sent once loaded. For MCP tools, first call list(kind=\"mcp_servers\") to inspect connectors and discoverable tool names, then call load_tools with mcp_server_id + tools to activate only the tools you need. Loaded tools remain active across future turns in this chat until you call unload_tools; when the conversation is checkpointed, tools it did not use since the last checkpoint are unloaded, so load them again if you need them. Use unload_tools with tools [\"all\"] or [\"*\"] (optionally with mcp_server_id) to clear loaded tools."
}

// loadImageBytesForVision downloads raw image bytes for each image attachment on the current
// user message so any vision-capable provider can receive them inline. Missing bytes are logged as
// warnings; an image that cannot be resolved is left out of the user turn rather than sent empty.
func (a *Agent) loadImageBytesForVision(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage) map[uuid.UUID][]byte {
	return loadImageBytesForAttachments(ctx, a.logger, a.fileStore, userID, chatMessage.ChatID, chatMessage.Attachments)
}

// HandleUserMessage handles a user message and initiates the agent processing flow
func (a *Agent) HandleUserMessage(ctx context.Context, request models.ChatMessage) (*models.ChatMessageResponse, error) {
	// The turn runs on its own context (it outlives the request); carry over where the turn was
	// started from, so the meter can tell the owner's own traffic from a plugin's or a webhook's.
	turnSource := metering.TurnSourceFromContext(ctx)
	ctx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, errors.New("user ID not found in context")
	}
	ctx = metering.WithTurnSource(ctx, turnSource)
	// Extract user ID from context
	userID, _ := middleware.GetUserIDFromContext(ctx)
	if err := a.refuseLockedAccount(ctx, userID); err != nil {
		return nil, err
	}
	// A turn that names a model the sender cannot use fails here, before anything is stored
	// (ErrTurnModelUnavailable), rather than as a failed job or on the chat's model.
	if id := request.TurnOptions.TurnModelID(); id != nil {
		if _, err := a.turnModel(ctx, userID, *id); err != nil {
			return nil, err
		}
	}

	// The build's moderation check (if any) runs before anything is stored: a blocked message is
	// not saved and starts nothing (ContentBlockedError).
	if err := a.moderate(ctx, ModerationCheck{
		Stage:  ModerationStageInput,
		Path:   ModerationPathSend,
		UserID: userID,
		ChatID: request.ChatID,
		Text:   request.Message,
	}); err != nil {
		return nil, err
	}

	// A client may still send a retired system ritual; it has no row to link to.
	request.Rituals = dropRetiredRituals(request.Rituals)
	// A turn sent with memory saving off is flagged on its message, so a later checkpoint knows,
	// and a message with turn options always runs as a turn of its own, never as a steer.
	turnSendRequest(&request)

	// Create a new chat message in the database
	chatMessage, err := a.ds.CreateChatMessage(ctx, userID, request)
	if err != nil {
		return nil, fmt.Errorf("failed to create chat message: %w", err)
	}
	// Request-only, never stored: carried to the turn in memory (nil on an ordinary send).
	chatMessage.TurnOptions = request.TurnOptions
	chatMessage.ModerationChecked = moderateTurnText != nil

	// Create a job for asynchronous processing
	newJob, err := a.ds.CreateJob(ctx, userID, models.Job{
		JobType:     JobTypeChatMessage,
		Reference:   chatMessage.ID.String(),
		Status:      models.JobStatusPending,
		DraftDeltas: []string{},
		Steer:       request.Steer,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create job: %w", err)
	}

	// Start the background processing with a cancellable runtime context. The run owns newJob
	// from here on (updateJobStatus rewrites it), so the response uses the id read before.
	jobID := newJob.ID
	runCtx, cancel := context.WithCancel(ctx)
	a.registerRunningJobCancel(jobID, userID, cancel)
	go a.watchChatJobCancel(runCtx, userID, jobID, cancel)
	go a.runAsyncChatMessageJob(runCtx, cancel, newJob, chatMessage.ID, "processing", func() error {
		_, err := a.handleUserMessage(runCtx, newJob, chatMessage)
		return err
	})

	// Return response with job details
	return &models.ChatMessageResponse{
		ID:    chatMessage.ID,
		JobID: jobID.String(),
		Type:  JobTypeChatMessage,
	}, nil
}

// runAsyncChatMessageJob is the background goroutine body shared by a new send
// (HandleUserMessage) and a retry (RetryUserChatMessage): it runs turn under job telemetry and
// logs how it ended, where action ("processing", "retry") names the path in the log messages.
// An unrecovered panic in any goroutine takes down the whole process (and so the pod), so it
// recovers here and ends just that job instead — e.g. a post-inference checkpoint summary that
// a provider rejects must not crash every other in-flight chat.
func (a *Agent) runAsyncChatMessageJob(runCtx context.Context, cancel context.CancelFunc, job *models.Job, chatMessageID uuid.UUID, action string, turn func() error) {
	defer cancel()
	defer a.unregisterRunningJobCancel(job.ID)
	defer a.recoverAsyncMessageJob(runCtx, job.UserID, job.ID, chatMessageID)
	err := a.runTrackedJob(runCtx, job, turn)
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) {
		a.logger.Info("async agent message "+action+" cancelled",
			zap.String("job_id", job.ID.String()),
			zap.String("chat_message_id", chatMessageID.String()),
		)
		return
	}
	a.logger.Error("async agent message "+action+" failed",
		zap.String("job_id", job.ID.String()),
		zap.String("chat_message_id", chatMessageID.String()),
		zap.Error(err),
	)
}

// recoverAsyncMessageJob is the deferred panic guard for async chat-message processing.
// A panic in the background goroutine would otherwise crash the whole process (the pod);
// here it is contained to the single job, ended by endPanickedTurn, and logged with its stack.
// Failing to end the job is itself logged and swallowed — recovery must never re-panic.
func (a *Agent) recoverAsyncMessageJob(runCtx context.Context, userID, jobID, chatMessageID uuid.UUID) {
	recovered := recover()
	if recovered == nil {
		return
	}
	a.logger.Error("panic recovered in async agent message processing",
		zap.String("job_id", jobID.String()),
		zap.String("chat_message_id", chatMessageID.String()),
		zap.Any("panic", recovered),
		zap.ByteString("stack_trace", debug.Stack()),
	)
	if err := a.endPanickedTurn(runCtx, userID, jobID, chatMessageID); err != nil {
		a.logger.Error("failed to end async agent message job after panic",
			zap.String("job_id", jobID.String()),
			zap.Error(err),
		)
	}
}

// endPanickedTurn ends the job of a chat turn that panicked. A turn whose reply was already saved is
// complete: the panic was in the work after it. Any other is failed like an ordinary failure: what
// it streamed is kept as a partial reply, and the user message is flagged so the thread offers a
// retry. The turn may have ended the job on its way out (finishAbandonedTurnJob), so the row decides.
func (a *Agent) endPanickedTurn(ctx context.Context, userID, jobID, chatMessageID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancel()
	if _, err := a.ds.FinishTurnJobIfActive(ctx, userID, jobID, false, turnBrokeOffMessage); err != nil {
		return err
	}
	job, err := a.ds.GetJob(ctx, userID, jobID)
	if err != nil {
		return err
	}
	if job.Status != models.JobStatusFailed || job.ResultID != nil || job.Error != turnBrokeOffMessage {
		return nil
	}
	msg, err := a.ds.GetChatMessage(ctx, userID, chatMessageID)
	if err != nil {
		return err
	}
	a.setJobStatusFailedWithPartial(ctx, job, msg, nil, errors.New(turnBrokeOffMessage))
	return nil
}

// RetryUserChatMessage enqueues another chat_message job for an existing user turn.
// When a non-terminal job already exists for that message, returns its job id without creating a duplicate.
func (a *Agent) RetryUserChatMessage(ctx context.Context, chatID, messageID uuid.UUID) (*models.ChatMessageResponse, error) {
	detachedCtx, userID, err := detachTurnContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.ds.CheckAccountAccess(detachedCtx, userID); err != nil {
		return nil, err
	}

	msg, err := a.ds.GetChatMessage(detachedCtx, userID, messageID)
	if err != nil {
		return nil, err
	}
	if msg.ChatID != chatID {
		return nil, ErrRetryChatMismatch
	}
	if msg.Origin != models.MessageOriginUser {
		return nil, ErrRetryNotUserOrigin
	}
	if msg.SupersededAt != nil {
		// Taken back (SupersedeTurn): hidden like a message that is not there, and its reply
		// would be superseded as it was saved.
		return nil, datastore.ErrChatMessageNotFound
	}

	active, err := a.ds.FindLatestActiveChatMessageJob(detachedCtx, userID, messageID)
	if err != nil {
		return nil, err
	}
	if active != nil {
		return &models.ChatMessageResponse{
			ID:    messageID,
			JobID: active.ID.String(),
			Type:  JobTypeChatMessage,
		}, nil
	}

	if err := a.moderateSavedUserMessage(detachedCtx, userID, msg, ModerationPathRetry); err != nil {
		return nil, err
	}
	// Checked again as the run is created: another retry may have started one since.
	run, created, err := a.ds.RetryTurn(detachedCtx, userID, messageID, time.Now())
	if err != nil {
		return nil, fmt.Errorf("failed to create job: %w", err)
	}
	if !created {
		return &models.ChatMessageResponse{ID: messageID, JobID: run.ID.String(), Type: JobTypeChatMessage}, nil
	}
	return a.startUserMessageRun(detachedCtx, userID, run, msg, "retry"), nil
}

// detachTurnContext detaches a turn started from a request from the request's cancellation: the
// user id and timezone are copied into a fresh Background context (see
// middleware.CopyUserToIDContext), and so is the turn source, as in HandleUserMessage.
func detachTurnContext(ctx context.Context) (context.Context, uuid.UUID, error) {
	turnSource := metering.TurnSourceFromContext(ctx)
	detachedCtx, ok := middleware.CopyUserToIDContext(ctx, context.Background())
	if !ok {
		return nil, uuid.Nil, errors.New("user ID not found in context")
	}
	detachedCtx = metering.WithTurnSource(detachedCtx, turnSource)
	userID, _ := middleware.GetUserIDFromContext(detachedCtx)
	return detachedCtx, userID, nil
}

// startUserMessageRun starts newJob, a chat_message job just created for the saved user message
// msg (a retry, or a regenerate with msg.TurnOptions set), in the background on detachedCtx.
func (a *Agent) startUserMessageRun(detachedCtx context.Context, userID uuid.UUID, newJob *models.Job, msg *models.ChatMessage, action string) *models.ChatMessageResponse {
	// The run owns newJob once it starts (updateJobStatus rewrites it): read its id first.
	jobID := newJob.ID
	runCtx, cancel := context.WithCancel(detachedCtx)
	a.registerRunningJobCancel(jobID, userID, cancel)
	// Like a new send, the run stops when it is cancelled from another API instance (a Stop, or
	// the turn taken back there: SupersedeTurn).
	go a.watchChatJobCancel(runCtx, userID, jobID, cancel)
	go a.runAsyncChatMessageJob(runCtx, cancel, newJob, msg.ID, action, func() error {
		_, err := a.handleUserMessage(runCtx, newJob, msg)
		return err
	})

	return &models.ChatMessageResponse{
		ID:    msg.ID,
		JobID: jobID.String(),
		Type:  JobTypeChatMessage,
	}
}

// chatContext holds the context needed for processing a chat message
type chatContext struct {
	userID       uuid.UUID
	chat         *models.Chat
	memories     []string
	liveMemories []*models.Memory
	// retrievedItems are this turn's retrieved items besides memories (ADR 0x056,
	// turn_retrieval.go): persisted on the user message and rendered with the memories.
	retrievedItems []models.AdditionalContextItem
	// extendedRecall is set when the turn's retrieval ran the extended plan (turnRecall.extended).
	// It only names the display row "Load Context" instead of "Load Memory".
	extendedRecall         bool
	prefetchedMemoryCount  int // leading liveMemories from enrichment; the rest came from tools
	memoryEnrichmentFailed bool
	// userNameLine is this turn's profile line naming the user (the first line of memories on a
	// chat's first message), recorded explicitly so it can be persisted as its own context item
	// type instead of being recognised by its text. Empty when the turn has no such line.
	userNameLine string
	// memoryProvenance is what memories written from this turn are stored with: external in a
	// relay thread (Discord, Buzz or Slack), user otherwise (memoryProvenanceForChat).
	memoryProvenance models.MemoryProvenance
	// relayPlatform names the service an external thread is relayed from ("Discord", "Buzz", "Slack"),
	// for the extraction note; "" elsewhere. memoryPlatform is the one its memories record: the
	// same, unless the thread is bound on several platforms, when it is "" (relayPlatformsForChat).
	relayPlatform  string
	memoryPlatform string
	// triggerMessageID is the user message this turn answers; for a scheduled job or webhook run it
	// is the id of a prompt that is never saved. create_memory attributes an external memory to its
	// relay author by default, and find_context's digest starts at the user's message before it.
	triggerMessageID uuid.UUID
	// triggerText is that message's text, and toolReads the latest tool results of the turn (kept
	// only for watchToolApproval and decideToolApproval).
	triggerText string
	toolReads   []toolRead
	// offeredTools is the set of function-tool names given to the model for this turn (or this
	// sub-agent loop); dispatchToolUse refuses any other. See setOfferedTools.
	offeredTools map[string]struct{}
	// withheldMCPTools maps the MCP tools a turn nobody watches was not offered, because their
	// connector's unattended_writes setting excludes them, to the refusal naming that setting
	// (ADR 0x061 §2). Dispatch and load_tools answer with it instead of a generic refusal.
	// Turn-scoped like offeredTools: a chatContext is built per turn, and prepareTurnMCPToolSpecs
	// replaces the map whenever it builds the turn's tools.
	withheldMCPTools map[string]string
	// resolvedModelID is a stored model row snapshot for authoring only. It may diverge
	// from model, the inference route name, if the thread selection changes mid-turn.
	resolvedModelID uuid.UUID
	model           string
	modelProvider   string
	// connection is the provider connection the model is reached through, for a
	// model from OpenRouter, a local server or a Custom server (ADR 0x027); nil
	// for a model on a built-in provider's own path.
	connection *ConnectionEndpoint
	// modelSubscriptionTier is the model's raw SubscriptionTier string
	// ("low"/"medium"/"high"/"ultra"), passed to the meter, which may use it to
	// decide access. Empty means unknown. NoopMeter ignores it.
	modelSubscriptionTier string
	// modelVisionSupport is the model's vision_support flag; when false, images are
	// stripped from the context before any provider sees it.
	modelVisionSupport bool
	activeMood         *models.Mood
	activeMoodRituals  []*models.Ritual
	// turnSettings are the turn's resolved reasoning effort and agent loop with their sources
	// (job → thread → mode; ADR 0x026). See resolveTurnSettings.
	turnSettings models.TurnSettings
	// reasoningEffort is what the provider request carries for this model: turnSettings'
	// effort mapped through the model's reasoning support. "" sends nothing (today's request).
	reasoningEffort models.ReasoningEffort
	// calls are the token usage of every model call the turn has made so far (metering.Usage.Calls);
	// recordedCalls is how many of them have already been metered (an Advanced run meters each
	// step as it ends, so the turn's final record covers only the rest).
	calls         []provider.CallUsage
	recordedCalls int
	// callsReported says calls is the complete per-call usage of the turn so far (the adapter
	// reports it); metering.Usage.CallsReported.
	callsReported bool
	// callInFlight is set while a model call is running or was cut short, so a Stop's usage record
	// estimates that one call and nothing when Stop lands between calls.
	callInFlight bool
	// compactedAt is how many calls an Advanced run had made when it last replaced its context with a
	// work log (0 when it has not); see minNextCallInput.
	compactedAt int
	// textBeforeCall is the text a stopped or failed Standard turn streamed in the calls that
	// finished: what is left of its partial reply is what the call cut short wrote.
	textBeforeCall string
	// modelReasoningSupport is the model row's reasoning support (models.Model.ReasoningSupport,
	// which honours an admin override); "" derives it from the provider and name.
	modelReasoningSupport models.ReasoningSupport
	// draftJob is the job an Advanced run keeps its draft on when the generation has no turn job
	// of its own (a scheduled agent-job run's queue ticket). Nil means the turn job.
	draftJob *models.Job
	// agentRun is an Advanced turn's structured record, saved on the reply (nil on Standard turns).
	agentRun *models.AgentRun
	// advancedContext is how an Advanced run bounded its own context, for the Context X-ray
	// (zero on Standard turns).
	advancedContext advancedContextUsage
	// meterDecision is the turn's Meter.Check result, passed back with every Record of the turn;
	// skipUsageRecording turns recording off (the welcome message); turnID is the turn's job, which
	// ties its step records and final record together.
	meterDecision      metering.Decision
	skipUsageRecording bool
	turnID             string
	// actionType is the turn's metered action (chat message or job run).
	actionType string
	// plan is an Advanced run's checklist (update_plan); planVersion counts its changes, so the
	// loop can tell whether a step made progress.
	plan        []models.PlanItem
	planVersion int
	// expressionsEnabled mirrors personality.ExpressionsEnabled; when false,
	// expression picking is skipped for this turn.
	expressionsEnabled bool
	// webSearchCount is the turn's billable web searches (see turnWebSearchCount).
	webSearchCount int
	// toolProgress records the live tool timeline into the chat job's Progress. Nil when the
	// turn has no job to report to; its methods are nil-safe.
	toolProgress *jobToolProgress
	// memoryProgress is the memory-load row already shown in that timeline; the tool recorder
	// starts from it so its snapshots keep the row. Nil when retrieval showed nothing.
	memoryProgress *memoryLoadProgress
	// mcpServers caches the connectors in scope for this turn (thread-attached plus the active
	// skills' connectors) for the list/load/unload tools and dynamic mcp__ tool dispatch.
	mcpServers []*models.MCPServer
	// connectorSetupScope freezes the permitted MCP IDs before a setup card is shown.
	// Non-nil (even empty) is the canonical frozen indicator used by
	// connectorsDeferredThisTurn; only nil means unfrozen on a fresh turn.
	connectorSetupScope map[uuid.UUID]struct{}
	// mcpRitualIDs are the skill/ritual IDs whose connectors are in scope this turn, so a late
	// resolve (cache miss) reaches the same connectors prepareTurnMCPToolSpecs registered.
	mcpRitualIDs []uuid.UUID
	// loadedMCPTools tracks the per-connector set of loaded MCP full tool names for this chat.
	loadedMCPTools map[uuid.UUID]map[string]struct{}
	// subagent marks a sub-agent's loop: it is sent every tool of its skills' connectors at once and
	// has no load_tools, so none of them counts as not loaded.
	subagent bool
	// otherConnectors are the user's connectors not in this turn's scope, read once per turn by
	// otherInstalledConnectors (otherConnectorsRead) for enable_connectors and its note.
	otherConnectors     []*models.MCPServer
	otherConnectorsRead bool
	// addLateTools adds function tools to the turn's running provider adapter, so a connector
	// enable_connectors attached mid-turn can be loaded and called in the same turn. The agent
	// loop sets it for its adapter (lateToolAdder); nil, or false from it, means the adapter
	// can't take new tools and they wait for the next turn.
	addLateTools func(specs []tools.FunctionToolSpec) bool
	// toolsLoadGated is set for a chat turn (not a sub-agent loop): the agent loop then sends the
	// model only loaded MCP tools and loaded loadable built-in tools each round (see
	// loadedToolFilter).
	toolsLoadGated bool
	// loadableTools are the built-in tools this turn offers only once loaded: the catalog's
	// Loadable tools that the turn's policy offers.
	loadableTools map[string]struct{}
	// loadedTools are the built-in tools loaded in this chat.
	loadedTools map[string]struct{}
	// skills are the turn's skills: scope, loaded set, active set (ADR 0x035; see prepareTurnSkills).
	skills *turnSkills
	// promptJob is the job a person can answer prompts on (ask_user, MCP elicitation; ADR 0x042):
	// set only on an interactive web turn, nil wherever nobody is there to answer (relays,
	// scheduled runs, webhooks, sub-agents).
	// It is the single source of truth for attendance (chatContext.attended, mcp_elicitation.go).
	promptJob *models.Job
	// promptWaited is the time the turn spent waiting on the person, which the Advanced run's
	// duration limit leaves out.
	promptWaited time.Duration
	// awaitingUser is set when a prompt went unanswered: the turn should end and ask in its reply.
	awaitingUser bool
	// toolAllowlist is the build's allowlist resolved for this turn (toolAllowlistForChat), nil for
	// none. buildTurnToolPolicy sets it; the connector scope, run_subagent and the developer
	// context read it, since they run without the turn's policy.
	toolAllowlist map[string]bool
	// mcpApps are the MCP Apps of this turn's MCP tool calls, by provider tool-call id (ADR 0x042),
	// until executeToolUses puts them on the saved calls.
	mcpApps map[string]*models.ToolCallApp
	// elicitations counts the MCP elicitation requests shown this turn (maxElicitationsPerTurn).
	elicitations int
	// toolFailures counts each tool's failed calls in a row and switches a tool off for the rest
	// of the turn once it keeps failing (tool_failure_guard.go, what-iff#763).
	toolFailures toolFailureGuard
	// steerNotes are the follow-ups the person sent while the turn ran and it took in (ADR 0x042),
	// kept for an Advanced run's compacted work log.
	steerNotes []string
	// mcpSessions stores MCP session ids for this single conversation turn.
	mcpSessions map[string]string
	// turnFiles are the files tools made earlier in this turn (generate_image, MCP tool output),
	// which are not saved until the reply is, so a later call can use them: generate_image's
	// images as reference images (ADR 0x047), and any of them through find_context's fetch mode
	// (what-iff#547). See rememberTurnFiles.
	turnFilesMu sync.Mutex
	turnFiles   []*models.FileAttachment
	// turnOptions are the caller's per-turn settings (pre/post context, output cap; see
	// models.TurnOptions and turn_options.go). Nil on every ordinary turn.
	turnOptions *models.TurnOptions
	// memorySaveOff: the turn is kept out of long-term memory (models.TurnOptions.MemorySave false,
	// or a retry of a message flagged ExcludeFromMemory). Its reply is flagged too, create_memory is
	// not offered, and a checkpoint at its end extracts no memories (turn_memory.go).
	memorySaveOff bool
	// historyExcludedFromMemory: the conversation the turn replayed includes a message flagged
	// ExcludeFromMemory, so a checkpoint at its end extracts no memories either.
	historyExcludedFromMemory bool
	// historyUnread: the turn answered without some of the conversation, because reading it failed.
	// No checkpoint runs at its end: the summary would leave those messages out and move the window
	// past them.
	historyUnread bool
}

func (c *chatContext) setMCPServerCache(servers []*models.MCPServer, loadedByServer map[uuid.UUID][]string) {
	c.mcpServers = servers
	c.loadedMCPTools = make(map[uuid.UUID]map[string]struct{}, len(loadedByServer))
	for serverID, names := range loadedByServer {
		if serverID == uuid.Nil || len(names) == 0 {
			continue
		}
		set := make(map[string]struct{}, len(names))
		for _, name := range names {
			n := strings.TrimSpace(name)
			if n == "" {
				continue
			}
			set[n] = struct{}{}
		}
		if len(set) > 0 {
			c.loadedMCPTools[serverID] = set
		}
	}
}

// handleUserMessage handles the agent processing flow for a user message
func (a *Agent) handleUserMessage(ctx context.Context, chatJob *models.Job, chatMessage *models.ChatMessage) (*models.ChatMessage, error) {
	assertNoTestHooksInProduction(a)
	// The sync webhook path runs agent_job_run jobs through here too; label those as jobs.
	callPath := userTurnCallPath(chatJob)
	ctx = a.withCallPath(ctx, callPath)

	started, err := a.ds.StartTurnJob(ctx, chatJob.UserID, chatJob.ID)
	if err != nil {
		a.logger.Error("failed to update job status", zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, fmt.Errorf("failed to update job status: %w", err))
	}
	if !started {
		// The running turn took this follow-up in, or it was stopped, before this worker started.
		return nil, a.endTurnBeforeReply(ctx, chatJob, errQueuedTurnCancelled)
	}
	chatJob.Status = models.JobStatusProcessing
	// Defensive reset: guarantee each turn starts from a clean streaming buffer,
	// even if any previous run left residual draft chunks.
	if err := a.ds.ClearJobDraftDeltas(ctx, chatJob.UserID, chatJob.ID); err != nil {
		a.logger.Warn("failed to clear job draft deltas before generation",
			zap.String("job_id", chatJob.ID.String()),
			zap.Error(err),
		)
	}
	a.logger.Info("starting job for user message",
		zap.String("user_id", chatJob.UserID.String()),
		zap.String("chat_message_id", chatMessage.ID.String()))

	// A run whose start did not check its message (a scheduled or synchronous run) checks it here.
	if err := a.moderateRunInput(ctx, chatJob, chatMessage); err != nil {
		a.logger.Info("moderation refused the run's message",
			zap.String("job_id", chatJob.ID.String()), zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}

	// Turn gate: wait until earlier turns in this chat have finished, so this one builds its context
	// on their replies and never races their writes to shared chat/personality state (#254).
	releaseTurn, err := a.awaitUserChatTurn(ctx, chatJob, chatMessage.ChatID)
	if err != nil {
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	defer releaseTurn()

	// Rehydration gate: if this thread was just restored from import and its summary is still being
	// generated, stall here until it settles so the turn runs against the checkpoint summary + recent
	// window rather than the full (possibly huge) history. No-op for native/ready threads.
	a.WaitForThreadRehydration(ctx, chatJob.UserID, chatMessage.ChatID)

	// Prepare chat context (chat, memories, model). A turn whose options name a model runs on it.
	chatCtx, err := a.prepareUserTurnContext(ctx, chatJob.UserID, chatMessage, a.newMemoryLoadProgress(chatJob))
	if err != nil {
		a.logger.Error("failed to prepare chat context", zap.Error(err))
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	// The rest of the turn's background work, its checkpoint included, runs on the personality's
	// own model where it has one.
	ctx = withPersonalityModel(ctx, chatCtx.chat.PersonalityBackgroundModelID)
	chatCtx.promptJob = interactivePromptJob(ctx, chatJob, chatCtx)
	// Resolve active mood and load mood-driven rituals before determining action type
	// (a mood may inject image-generation rituals). Mode skills are injected into the
	// mode context segment, not the user message.
	doneMood := a.timeTurnStage(ctx, turnStageMood)
	chatCtx.activeMood = a.resolveActiveMood(ctx, chatJob.UserID, chatCtx, chatMessage.Message, chatMessage.ID)
	a.resolveTurnSettings(ctx, chatCtx, chatCtx.activeMood)
	ctx = withTurnAgentLoop(ctx, chatCtx)
	moodRituals := a.loadMoodRituals(ctx, chatJob.UserID, chatCtx.activeMood)
	if chatCtx.chat != nil && chatCtx.chat.IsSandboxed() {
		// A mood's rituals carry skill text and linked MCP servers from the owner's account; a
		// sandboxed conversation keeps the mood's own prompt but none of that.
		moodRituals = nil
	}
	chatCtx.activeMoodRituals = moodRituals
	// Skills in scope, loaded in the chat and active this turn (ADR 0x035); needs the mode's skills.
	a.prepareTurnSkills(ctx, chatJob.UserID, chatCtx, chatMessage)
	doneMood()

	turnActionType := models.ActionTypeChatMessage

	// Quota gate — checked after prepareChatContext so we know the model tier.
	// The check is fuzzy by design (see metering.Meter.Check); the meter's atomic
	// quota consumption at Record time is the precise enforcer.
	qd := a.meter.Check(ctx, chatJob.UserID, chatCtx.modelSubscriptionTier, turnActionType)
	if err := ctx.Err(); err != nil {
		// Stopped while the context was being prepared: a meter that could not read is no refusal.
		return nil, a.endTurnBeforeReply(ctx, chatJob, err)
	}
	if !qd.Allowed {
		quotaErr := a.quotaExceeded(ctx, chatJob.UserID)
		a.logger.Warn("quota check failed, rejecting message", zap.String("user_id", chatJob.UserID.String()))
		a.recordQuotaRejection(ctx)
		return nil, a.endTurnBeforeReply(ctx, chatJob, quotaErr)
	}
	chatCtx.meterDecision = qd
	chatCtx.turnID = chatJob.ID.String()
	chatCtx.actionType = turnActionType
	doneBuildContext := a.timeTurnStage(ctx, turnStageBuildContext)
	var imageBytes map[uuid.UUID][]byte
	// Every provider takes images inline (base64 bytes read from the object store); no provider
	// holds a copy of the file for us to reference.
	if chatCtx.modelVisionSupport {
		imageBytes = a.loadImageBytesForVision(ctx, chatJob.UserID, chatMessage)
	}
	modelContext, err := a.buildModelContextForChatMessage(ctx, chatJob.UserID, chatMessage, chatCtx, imageBytes)
	doneBuildContext()
	if err != nil {
		a.logger.Error("failed to build model context", zap.Error(err))
		return nil, fmt.Errorf("failed to build model context: %w", a.endTurnBeforeReply(ctx, chatJob, err))
	}

	agentMessage, result, err := a.generateAssistantForMessage(ctx, chatJob.UserID, chatJob, chatMessage, chatCtx, modelContext)
	if err != nil {
		if violation, ok := provider.IsSafetyViolationError(err); ok {
			// Recovery only succeeds when handleSafetyViolation returns nil error.
			// If it returns an error, we intentionally fail the job below.
			agentMessage, result, err = a.handleSafetyViolation(ctx, chatJob.UserID, chatMessage, chatCtx, violation)
		}
	}
	if err != nil {
		// The turn's own context may have ended with it; its values (the turn's source) still apply.
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
		defer cancel()
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			a.noteTurnFilesInDraft(persistCtx, chatJob, chatCtx)
			resultID, cerr := a.setJobStatusCancelledWithPartial(persistCtx, chatJob, chatMessage, chatCtx)
			if cerr != nil {
				a.logger.Error("failed to persist cancelled chat job state", zap.Error(cerr))
				a.setJobStatusFailed(persistCtx, chatJob, cerr)
				return nil, cerr
			}
			a.recordCancelledChatUsage(persistCtx, chatJob, chatMessage, chatCtx, modelContext, qd, err, resultID)
			a.savePartialTurnFiles(ctx, chatJob.UserID, chatMessage.ChatID, resultID, chatCtx)
			return nil, context.Canceled
		}
		if failsWithoutPartial(err) {
			// A reply moderation refused is not kept, not even the part that streamed.
			a.logger.Info("moderation refused the reply", zap.String("job_id", chatJob.ID.String()), zap.Error(err))
			a.setJobStatusFailed(persistCtx, chatJob, err)
			return nil, err
		}
		a.logger.Error("failed to generate assistant response", zap.Error(err))
		a.noteTurnFilesInDraft(persistCtx, chatJob, chatCtx)
		resultID := a.setJobStatusFailedWithPartial(persistCtx, chatJob, chatMessage, chatCtx, err)
		a.savePartialTurnFiles(ctx, chatJob.UserID, chatMessage.ChatID, resultID, chatCtx)
		return nil, err
	}
	// The reply is saved, so what records it (the job, the user turn, the chat) is written even when
	// a Stop lands now. The later phases keep ctx: a Stop still ends them.
	saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
	defer cancelSave()
	// Persist inference milestone (job → inference_complete, tokens, chat metadata); expression/compaction follow only on success.
	if err := a.persistInferencePhase(saveCtx, chatJob, chatMessage, chatCtx.chat, chatCtx, result, agentMessage, true); err != nil {
		a.logger.Error("failed to persist inference phase", zap.Error(err))
		if agentMessage != nil {
			if ierr := a.advanceJobInferenceComplete(saveCtx, chatJob, agentMessage.ID); ierr != nil {
				a.logger.Error("failed to recover job after inference persist failure", zap.Error(ierr))
				a.setJobStatusFailed(saveCtx, chatJob, err)
				return nil, err
			}
			a.persistUserTurnAndChatAfterInference(saveCtx, chatJob.UserID, chatMessage, chatCtx.chat, chatCtx, result, true)
			if cerr := a.ds.SetChatMessageLastError(saveCtx, chatJob.UserID, chatMessage.ID, nil, ""); cerr != nil {
				a.logger.Warn("failed to clear user message last_error_message after inference recovery", zap.Error(cerr))
			}
			a.runUserChatPostInferencePhases(ctx, chatJob, chatMessage, agentMessage, chatCtx, modelContext, qd)
			return agentMessage, nil
		}
		a.setJobStatusFailed(saveCtx, chatJob, err)
		return nil, err
	}

	a.runUserChatPostInferencePhases(ctx, chatJob, chatMessage, agentMessage, chatCtx, modelContext, qd)
	return agentMessage, nil
}

// runUserChatPostInferencePhases tells the reply hooks about the saved reply and records the turn's usage, then runs
// expression picking, finalizeChat (checkpoints, memories) and job completion advances. Call only after
// persistInferencePhase succeeds; do not call when the job is failed.
func (a *Agent) runUserChatPostInferencePhases(
	ctx context.Context,
	chatJob *models.Job,
	chatMessage, agentMessage *models.ChatMessage,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	qd metering.Decision,
) {
	if chatJob == nil {
		return
	}
	if chatJob.Status == models.JobStatusFailed || chatJob.Status == models.JobStatusCancelled {
		a.logger.Warn("skipping post-inference phases for terminal non-success job",
			zap.String("job_id", chatJob.ID.String()),
			zap.String("user_id", chatJob.UserID.String()),
			zap.String("status", string(chatJob.Status)),
		)
		return
	}

	a.fireReplyHook(chatJob.UserID, agentMessage, chatMessage, chatJob, userTurnCallPath(chatJob))
	a.recordTurnUsage(ctx, chatJob.UserID, chatMessage, agentMessage, chatCtx, models.ActionTypeChatMessage, qd)
	// The caller's per-turn context applied to this turn's reply only: the expression pick and
	// the checkpoint (scratchpad, memories, summary) never see it, so none of it gets stored.
	modelContext = modelContext.WithoutTurnContext()

	if err := a.applyExpressionPhase(ctx, chatJob.UserID, chatJob, chatCtx, modelContext, chatMessage.Message, agentMessage); err != nil {
		a.logger.Error("expression phase failed", zap.Error(err))
	}

	a.finalizeChat(ctx, chatJob.UserID, chatMessage, agentMessage, chatCtx, modelContext)

	if err := a.advanceChatJobStatus(ctx, chatJob, models.JobStatusCompactionComplete); err != nil {
		a.logger.Error("failed to advance job to compaction_complete", zap.Error(err))
	}
	if err := a.advanceChatJobStatus(ctx, chatJob, models.JobStatusComplete); err != nil {
		a.logger.Error("failed to finalize job", zap.Error(err))
	}
}

// generateAssistantForMessage runs the provider dispatch and, on success, captures the
// per-turn Context X-ray (segment/token breakdown) onto the assistant message. The
// dispatch itself lives in dispatchAssistantGeneration so this wrapper is the single place
// every provider path funnels through for that capture.
func (a *Agent) generateAssistantForMessage(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	start := time.Now()
	defer func() {
		a.recordTurnStage(ctx, turnStageInference, time.Since(start))
	}()

	if chatCtx.turnSettings.Advanced() && modelContext != nil {
		// Advanced turns are told how the loop works (ADR 0x026). Added to the turn's own context so
		// the Context X-ray shows it.
		modelContext.InsertBeforeLastUserMessage(provider.SegmentKindDeveloperContext, provider.RoleDeveloper, advancedLoopInstructions(chatCtx.toolAllowedThisTurn(tools.UpdatePlanToolSpec.Name)), false)
		if open, reason := a.previousRunOpenPlan(ctx, userID, chatMessage.ChatID); len(open) > 0 {
			modelContext.InsertBeforeLastUserMessage(provider.SegmentKindHistoryTurn, provider.RoleUser, openPlanContext(open, reason), false)
		}
	}
	a.recordModelContextSegmentEstimates(ctx, modelContext)

	// A chat that reads replies aloud as they arrive gets the reply's track now, so the
	// client watching the turn can claim it and hear the reply as it streams (ADR 0x052 §8).
	live := a.beginTurnSpeech(ctx, userID, chatJob, chatCtx)
	ctx = withLiveSpeech(ctx, live)
	if live != nil {
		defer func() {
			// A panic is recovered further up; the speaker still has to hear the turn is over,
			// or it waits for it as long as the process lives.
			if r := recover(); r != nil {
				live.end(context.WithoutCancel(ctx), nil)
				panic(r)
			}
		}()
	}

	agentMessage, result, err := a.dispatchAssistantGeneration(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	if err == nil && agentMessage != nil {
		a.persistContextBreakdown(ctx, userID, agentMessage, chatCtx, modelContext, result)
	}
	if err != nil {
		live.end(ctx, nil)
	} else {
		live.end(ctx, agentMessage)
	}
	return agentMessage, result, err
}

// dispatchAssistantGeneration routes a turn to the correct provider path (mock, local,
// image ritual, or a real vendor). See generateAssistantForMessage for the surrounding
// telemetry and context-breakdown capture.
func (a *Agent) dispatchAssistantGeneration(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	// Branch: mock mode serves every turn in-process, so it never makes a
	// provider network call.
	if a.mockLLM {
		return a.generateAssistantForMessageMock(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	// Branch: local mode routes every turn to the real local model server
	// (ignoring the chat's chosen vendor model, since only one local model is
	// configured), same placement rationale as mock mode above.
	if a.localLLM {
		return a.generateAssistantForMessageLocal(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	// A provider connection's model goes by the API its connection speaks, never by
	// its provider name (ADR 0x027).
	if chatCtx.connection != nil {
		if chatCtx.connection.Flavor == ConnectionFlavorAnthropic {
			return a.generateAssistantForMessageClaude(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
		}
		return a.generateAssistantForMessageOpenAIChatCompletions(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.IsGeminiModel(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageGemini(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.UsesOpenAIChatCompletionsAPI(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageOpenAIChatCompletions(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	if models.UsesAnthropicMessagesAPI(chatCtx.modelProvider, chatCtx.model) {
		return a.generateAssistantForMessageClaude(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
	}
	return a.generateAssistantForMessageOpenAI(ctx, userID, chatJob, chatMessage, chatCtx, modelContext)
}

// generationOptions parameterizes runGeneration over the small ways the five
// generateAssistantForMessage* paths differ: the label used in error/save
// messages, an optional provider-specific tool-call merge (vendor-native web search
// results; unset when first-party web search is configured), and an optional post-save step (OpenAI's attachment persistence).
type generationOptions struct {
	provider       string
	mergeToolCalls func(toolCalls []*models.ToolCall) []*models.ToolCall
	// vendorWebSearches, when set, counts the turn's provider-native web searches across every
	// adapter it built (an Advanced run's compaction replaces the adapter); nil reads the final
	// adapter's count.
	vendorWebSearches func() int
	afterSave         func(ctx context.Context, agentMessage *models.ChatMessage)
	// rebuild builds a fresh adapter for the turn from a ModelContext, and modelContext is the
	// turn's original one: the Advanced loop compacts a long run by starting again from it
	// (ADR 0x026). Nil rebuild disables compaction.
	rebuild      func(mc *provider.ModelContext) (provider.AgentAdapter, error)
	modelContext *provider.ModelContext
}

// runGeneration drives an already-configured AgentAdapter through the shared
// draft-buffer → handleAgentLoop → tool-call merge → saveAgentResponse
// pipeline used by every assistant-generation path — OpenAI, Claude, Gemini,
// the OpenAI-compatible Chat Completions providers, and the mock adapter.
// Centralizing it here means the real and mock paths cannot drift on the
// invariants that matter (final text equals concatenated deltas, tool-call
// persistence, draft/final reconciliation, save shape): callers differ only
// in how their AgentAdapter and generationOptions are constructed.
func (a *Agent) runGeneration(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, adapter provider.AgentAdapter, opts generationOptions) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if chatCtx.turnSettings.Advanced() {
		if _, ok := adapter.(provider.Continuer); ok {
			return a.runAdvancedGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, opts)
		}
		a.logger.Warn("adapter cannot run the Advanced loop; running the Standard loop",
			zap.String("provider", opts.provider), zap.String("model", chatCtx.model))
	}
	draftBuffer := newJobDraftDeltaBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
	liveSpeechFrom(ctx).attach(draftBuffer)
	adapter.SetTextDeltaHandler(draftBuffer.HandleDelta)
	defer draftBuffer.Flush()
	// Stream reasoning live too, so always-on reasoning models (GLM, MiMo) show
	// something while they think instead of a bare typing indicator.
	flushReasoning := func() {}
	if streamer, ok := adapter.(provider.ReasoningStreamer); ok {
		reasoningBuffer := newJobDraftReasoningBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
		streamer.SetReasoningStream(provider.ReasoningStream{
			OnDelta: reasoningBuffer.HandleDelta,
			OnReset: reasoningBuffer.ResetReasoning,
		})
		defer reasoningBuffer.Flush()
		flushReasoning = reasoningBuffer.Flush
		// Buffers flush on the next delta, not on a timer, so the reasoning tail would
		// otherwise sit unpersisted once the model switches to its reply. Flushing it on
		// each text delta is free when nothing is pending.
		adapter.SetTextDeltaHandler(func(delta string) {
			reasoningBuffer.Flush()
			draftBuffer.HandleDelta(delta)
		})
	}
	// Before each tool runs, persist whatever reasoning and reply text is still buffered so it
	// reaches the client ahead of the tool row, and start the next round's text on a new paragraph.
	chatCtx.toolProgress = a.newChatToolProgress(chatJob, func() {
		flushReasoning()
		draftBuffer.Flush()
		draftBuffer.MarkRoundBoundary()
	})
	chatCtx.toolProgress.Seed(chatCtx.memoryProgress.Entries())
	if progress := chatCtx.toolProgress; progress != nil {
		defer progress.Close()
	}

	result, toolCalls, generatedAttachments, err := a.handleAgentLoop(ctx, chatCtx, adapter)
	// Every call the loop made, for metering (cached and output tokens included), also when the
	// turn then fails: the calls were made.
	if rep, ok := adapter.(provider.UsageReporter); ok {
		chatCtx.setCalls(rep.CallUsage())
	}
	if err != nil {
		a.countTurnWebSearches(chatCtx, adapter, opts, toolCalls)
		text, roundStart, _ := draftBuffer.liveText()
		chatCtx.textBeforeCall = text[:roundStart]
		return nil, nil, fmt.Errorf("%s agent loop failed: %w", opts.provider, err)
	}
	if result == nil {
		return nil, nil, fmt.Errorf("%s agent loop returned nil response with no error", opts.provider)
	}
	if streamed, finalStart := draftBuffer.streamed(); streamed != "" {
		result.Text = streamed
		result.FinalRoundStart = finalStart
	}
	result.PreambleCommentary = result.PreambleCommentary && result.FinalRoundStart > 0
	return a.finishGeneration(ctx, userID, chatMessage, chatCtx, adapter, opts, result, toolCalls, generatedAttachments)
}

// finishGeneration is runGeneration after the loop, shared with the Advanced loop: web-search
// accounting, tool-call merge and metrics, the empty-turn guard, and the save.
func (a *Agent) finishGeneration(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, chatCtx *chatContext, adapter provider.AgentAdapter, opts generationOptions, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment) (*models.ChatMessage, *provider.GenerateResponse, error) {
	a.countTurnWebSearches(chatCtx, adapter, opts, toolCalls)

	if opts.mergeToolCalls != nil {
		toolCalls = opts.mergeToolCalls(toolCalls)
	}
	toolCalls = append(memoryToolCallsForChatContext(chatCtx), toolCalls...)
	a.recordToolCalls(ctx, toolCalls)

	// Checked after tool-call metrics and the web-search count: the work in this turn
	// really happened and the provider will bill for it, so it stays counted even though
	// the turn is about to fail. Only the blank assistant row is prevented.
	if err := a.assertTurnAnswered(opts.provider, chatCtx, result, toolCalls, generatedAttachments); err != nil {
		return nil, nil, err
	}

	if err := a.moderateReply(ctx, userID, chatMessage, chatCtx, result.Text); err != nil {
		return nil, nil, err
	}

	personalityName := a.resolvePersonalityName(ctx, userID, chatCtx.chat.PersonalityID)
	moodID := activeMoodID(chatCtx.activeMood)
	agentMessage, err := a.saveAgentResponse(ctx, userID, chatMessage.ChatID, result, toolCalls, generatedAttachments, chatCtx.model, personalityName, moodID, chatCtx.agentRun, chatCtx.memorySaveOff)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to save %s agent response: %w", opts.provider, err)
	}
	a.settleTurnReply(ctx, userID, chatCtx, chatMessage, agentMessage.ID)

	if opts.afterSave != nil {
		// The reply is in the thread: a Stop from here on must not cost it its files (saveTurnFiles).
		filesCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnFilesTimeout)
		defer cancel()
		opts.afterSave(filesCtx, agentMessage)
	}

	return agentMessage, result, nil
}

// generateAssistantForMessageMock mirrors the real provider paths but drives a
// per-request MockAdapter through the same shared runGeneration pipeline, so
// mock mode exercises the code real chat runs (streamed-text reconciliation,
// tool-call recording, personality/mood, save).
func (a *Agent) generateAssistantForMessageMock(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	a.prepareMockTurnTools(ctx, chatCtx, userID, chatMessage)

	build := func(*provider.ModelContext) (provider.AgentAdapter, error) {
		return provider.NewMockAdapter(provider.MockAdapterConfig{
			Mode:           a.mockLLMMode,
			EchoText:       chatMessage.Message,
			FixedResponses: a.mockFixedResponses,
			ChunkDelay:     a.mockStreamDelay,
		}), nil
	}
	adapter, _ := build(modelContext)
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: "mock", rebuild: build, modelContext: modelContext})
}

// prepareMockTurnTools records the mock turn's offered tools. The mock adapter offers no tools to a
// model, but it records the same tool set the real paths do, so a scripted tool call is gated
// exactly like a real model's. That set includes the turn-only tools and the chat's MCP connectors
// (see below); a chat with none attached discovers nothing, so mock e2e stays hermetic.
func (a *Agent) prepareMockTurnTools(ctx context.Context, chatCtx *chatContext, userID uuid.UUID, chatMessage *models.ChatMessage) {
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	offered := policy.offeredAgentToolNames()
	// Turn-only tools (update_plan, ask_user) and MCP tools are offered too, so the mock's echo
	// directives can drive them locally (provider/mock_directives.go).
	for _, spec := range policy.restrictToAllowlist(turnOnlyToolSpecs(chatCtx)) {
		offered[spec.Name] = struct{}{}
	}
	if policy.offersMCP() {
		for _, spec := range policy.restrictToAllowlist(a.prepareTurnMCPToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy.ritualIDs)) {
			offered[spec.Name] = struct{}{}
		}
	}
	chatCtx.setOfferedTools(offered)
	a.prepareTurnLoadableTools(ctx, chatCtx, offered)
}

func mergedRitualIDsForTools(chatMessage *models.ChatMessage, activeMood *models.Mood) []uuid.UUID {
	if chatMessage == nil {
		return moodRitualIDs(activeMood)
	}
	ritualIDs := SkillIDs(dropRetiredRituals(chatMessage.Rituals))
	ritualIDs = append(ritualIDs, moodRitualIDs(activeMood)...)
	return ritualIDs
}

func (a *Agent) loadMoodRituals(ctx context.Context, userID uuid.UUID, activeMood *models.Mood) []*models.Ritual {
	if activeMood == nil || len(activeMood.RitualIDs) == 0 {
		return nil
	}
	rituals, err := a.ds.GetRitualsByIDs(ctx, userID, activeMood.RitualIDs)
	if err != nil {
		a.logger.Warn("failed to load mood rituals", zap.String("mood_id", activeMood.ID.String()), zap.Error(err))
		return nil
	}
	return rituals
}

func (a *Agent) shouldExposeMoodTools(ctx context.Context, userID uuid.UUID, chat *models.Chat) bool {
	if chat == nil || chat.PersonalityID == uuid.Nil {
		return false
	}
	if !chat.IsAutoMood {
		return false
	}
	moods, err := a.ds.GetMoodsForPersonality(ctx, userID, chat.PersonalityID)
	if err != nil {
		a.logger.Warn("failed to load moods for tool visibility",
			zap.String("chat_id", chat.ID.String()),
			zap.Error(err))
		return false
	}
	return len(moods) > 0
}

// openAIResponseParamsForChat assembles tools (when enabled) and delegates to ModelContext.BuildOpenAIResponseParams.
func (a *Agent) openAIResponseParamsForChat(ctx context.Context, chatCtx *chatContext, userID uuid.UUID, chatMessage *models.ChatMessage, modelCtx *provider.ModelContext) responses.ResponseNewParams {
	var toolParams []responses.ToolUnionParam
	parallel := false
	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	if policy.toolsEnabled {
		parallel = true
		chatTools := getChatTools(ToolConfig{
			DisabledTools:   policy.disabledTools,
			NativeWebSearch: policy.nativeWebSearch,
		})
		agentTools := getAgentToolsList(policy.disabledTools, policy.showMoodTools)
		turnSpecs := policy.restrictToAllowlist(turnOnlyToolSpecs(chatCtx))
		agentTools = append(agentTools, tools.OpenAIFunctionTools(turnSpecs)...)
		var mcpSpecs []tools.FunctionToolSpec
		if policy.offersMCP() {
			mcpSpecs = policy.restrictToAllowlist(a.prepareTurnMCPToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy.ritualIDs))
		}
		mcpTools := tools.OpenAIFunctionTools(mcpSpecs)
		toolParams = provider.BuildOpenAITools(chatCtx.model, chatTools, agentTools, mcpTools)
		offered := offeredToolNames(append(append(tools.AgentFunctionToolSpecs(policy.showMoodTools), turnSpecs...), mcpSpecs...), policy.disabledTools)
		chatCtx.setOfferedTools(offered)
		a.prepareTurnLoadableTools(ctx, chatCtx, offered)
	} else {
		chatCtx.setOfferedTools(nil) // no tools are offered, so none may run
	}
	a.recordToolDefinitionEstimate(modelCtx, visibleResponsesTools(toolParams, chatCtx.loadedToolFilter()))
	var include []responses.ResponseIncludable
	if policy.nativeWebSearch {
		include = []responses.ResponseIncludable{
			responses.ResponseIncludableWebSearchCallResults,
			responses.ResponseIncludableWebSearchCallActionSources,
		}
	}
	return visionRenderContext(chatCtx, modelCtx).BuildOpenAIResponseParams(provider.OpenAIResponseParamsOptions{
		Model:             chatCtx.model,
		SafetyUserID:      userID.String(),
		MaxOutputTokens:   provider.DefaultMaxContentLength,
		ParallelToolCalls: parallel,
		Tools:             toolParams,
		Instructions:      "",
		Include:           include,
	})
}

func (a *Agent) generateAssistantForMessageOpenAI(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	// adapter is the turn's current adapter: the Advanced loop may replace it (rebuild), and the
	// hooks below read whichever is current.
	// built keeps every adapter, so provider-native web searches made before a compaction are
	// still saved and counted.
	var adapter *provider.OpenAIAdapter
	var built []*provider.OpenAIAdapter
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		params := a.openAIResponseParamsForChat(ctx, chatCtx, userID, chatMessage, mc)
		// A selected reasoning effort (ADR 0x026); none leaves the request as it was.
		provider.ApplyOpenAIReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapResponses(&params, chatCtx)
		adapter = provider.NewOpenAIAdapter(a.OpenAIProvider, params)
		built = append(built, adapter)
		return adapter, nil
	}
	first, _ := build(modelContext)

	opts := generationOptions{
		provider:     "OpenAI",
		rebuild:      build,
		modelContext: modelContext,
		// Persist any image/code-interpreter attachments (OpenAI-specific). The
		// unified loop returns a provider-agnostic GenerateResponse, so we
		// retrieve the raw response from the adapter to pass provider-specific
		// metadata to SaveMessageAttachments.
		afterSave: func(ctx context.Context, agentMessage *models.ChatMessage) {
			if rawResp := adapter.LastRawResponse(); rawResp != nil {
				unsaved := a.OpenAIProvider.SaveMessageAttachments(ctx, userID, agentMessage.ID, rawResp)
				a.noteUnsavedFiles(ctx, userID, agentMessage.ID, unsaved)
			}
		},
	}
	if !a.FirstPartyWebSearch() {
		opts.mergeToolCalls = func(toolCalls []*models.ToolCall) []*models.ToolCall {
			for _, ad := range built {
				toolCalls = mergeWebSearchToolCalls(toolCalls, webSearchToolCallsFromOpenAIResponses(ad.AllRawResponses()...))
			}
			return toolCalls
		}
		opts.vendorWebSearches = func() int { return sumWebSearches(built) }
	}
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, first, opts)
}

// providerNotConfiguredError is a model whose provider has no client on this deployment, which
// adding the provider's key fixes; any other failure to pick a client is a routing bug.
type providerNotConfiguredError struct{ msg string }

func (e *providerNotConfiguredError) Error() string { return e.msg }

// providerNotConfigured formats a providerNotConfiguredError.
func providerNotConfigured(format string, args ...any) error {
	return &providerNotConfiguredError{msg: fmt.Sprintf(format, args...)}
}

// claudeProviderForModel selects the Anthropic-Messages-API provider for the model
// and reports whether it is native Anthropic. z.ai GLM models share the wire format
// but use a different client (a.ZAIProvider) and do not support Anthropic-native tool
// features (web search).
func (a *Agent) claudeProviderForModel(chatCtx *chatContext) (prov *provider.ClaudeProvider, nativeAnthropic bool, err error) {
	if chatCtx.connection != nil {
		return a.connectionClaudeProvider(chatCtx.connection), false, nil
	}
	if models.IsZAIModel(chatCtx.modelProvider, chatCtx.model) {
		if a.ZAIProvider == nil {
			return nil, false, providerNotConfigured("z.ai model %q requested but ZAI_API_KEY is not configured", chatCtx.model)
		}
		return a.ZAIProvider, false, nil
	}
	if a.ClaudeProvider == nil {
		return nil, false, providerNotConfigured("Claude model %q requested but ANTHROPIC_API_KEY is not configured", chatCtx.model)
	}
	return a.ClaudeProvider, true, nil
}

func (a *Agent) generateAssistantForMessageClaude(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {

	claudeProvider, nativeAnthropic, err := a.claudeProviderForModel(chatCtx)
	if err != nil {
		return nil, nil, err
	}

	// adapter is the turn's current adapter: the Advanced loop may replace it (rebuild), and the
	// hooks below read whichever is current.
	zai := models.IsZAIModel(chatCtx.modelProvider, chatCtx.model)
	var adapter *provider.ClaudeAdapter
	var built []*provider.ClaudeAdapter // every adapter, as on the OpenAI path
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		// Build the full message list from DB history + context injections.
		// User images use base64 blocks when `UserMessageImage.RawBytes` is populated
		// (see `loadImageBytesForVision`); otherwise the user turn falls back to text-only.
		claudeParams := visionRenderContext(chatCtx, mc).BuildClaudeParams(chatCtx.model)

		// GLM/z.ai models always think and ignore a thinking budget; left alone, reasoning
		// can eat the whole output cap and the turn truncates before any answer. Bound it
		// with output_config.effort and a raised cap (see provider.ZAIReasoningEffort).
		// A selected reasoning effort maps onto it (ADR 0x026); with none, GLM keeps its fixed effort.
		replayThinking := false
		if zai {
			provider.ApplyZAIReasoningEffort(&claudeParams, provider.ZAIReasoningEffortFor(chatCtx.reasoningEffort))
		} else {
			replayThinking = provider.ApplyClaudeReasoning(&claudeParams, chatCtx.reasoningEffort)
			// The turn streams, so high effort can have the larger cap a non-streamed call cannot.
			provider.RaiseClaudeStreamingOutputCap(&claudeParams, chatCtx.reasoningEffort)
		}
		applyTurnOutputCapClaude(&claudeParams, chatCtx)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		a.recordToolDefinitionEstimate(mc, claudeFunctionTools(chatCtx.visibleToolSpecs(specs)))
		webSearchEnabled := nativeAnthropic && policy.nativeWebSearch
		adapter = provider.NewClaudeAdapter(claudeProvider, claudeParams, claudeFunctionTools(specs), webSearchEnabled, policy.disabledTools)
		built = append(built, adapter)
		adapter.SetReplayThinking(replayThinking)
		if zai {
			adapter.SetTruncationFallback(a.zaiTruncationFallback(chatCtx, chatMessage.ChatID))
		}
		return adapter, nil
	}
	first, _ := build(modelContext)

	opts := generationOptions{provider: "Claude", rebuild: build, modelContext: modelContext}
	if !a.FirstPartyWebSearch() {
		opts.mergeToolCalls = func(toolCalls []*models.ToolCall) []*models.ToolCall {
			for _, ad := range built {
				toolCalls = mergeWebSearchToolCalls(toolCalls, webSearchToolCallsFromClaudeMessages(ad.AllRawMessages()...))
			}
			return toolCalls
		}
		opts.vendorWebSearches = func() int { return sumWebSearches(built) }
	}
	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, first, opts)
}

// zaiTruncationFallback is the z.ai adapter's retry for a reply truncated before any text: lower
// reasoning effort, with the turn's own output cap kept (the effort resets the cap).
func (a *Agent) zaiTruncationFallback(chatCtx *chatContext, chatID uuid.UUID) func(params *anthropic.MessageNewParams) {
	return func(params *anthropic.MessageNewParams) {
		a.logger.Warn("z.ai response truncated before any reply text; retrying at lower reasoning effort",
			zap.String("model", chatCtx.model),
			zap.String("chat_id", chatID.String()),
			zap.String("effort", provider.ZAIFallbackReasoningEffort),
		)
		provider.ApplyZAIReasoningEffort(params, provider.ZAIFallbackReasoningEffort)
		applyTurnOutputCapClaude(params, chatCtx)
	}
}

// generateAssistantForMessageGemini drives a chat turn through Google's
// OpenAI-compatible Chat Completions API. It mirrors the Claude path but omits
// Anthropic-native features (web search, MCP).
func (a *Agent) generateAssistantForMessageGemini(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if a.GeminiProvider == nil {
		return nil, nil, fmt.Errorf("Gemini model %q requested but GEMINI_API_KEY is not configured", chatCtx.model)
	}

	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		geminiParams := visionRenderContext(chatCtx, mc).BuildGeminiParams(chatCtx.model)
		provider.ApplyGeminiReasoning(&geminiParams, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&geminiParams, chatCtx)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		a.recordToolDefinitionEstimate(mc, geminiFunctionTools(chatCtx.visibleToolSpecs(specs)))
		geminiFunctionTools := geminiFunctionTools(specs)
		toolNames := make([]string, 0, len(geminiFunctionTools))
		for _, t := range geminiFunctionTools {
			if t.OfFunction != nil {
				toolNames = append(toolNames, t.OfFunction.Function.Name)
			}
		}
		a.logger.Info("gemini turn starting",
			zap.String("model", chatCtx.model),
			zap.String("chat_id", chatMessage.ChatID.String()),
			zap.Strings("tools", toolNames),
		)
		return provider.NewGeminiAdapter(a.GeminiProvider, geminiParams, geminiFunctionTools, policy.disabledTools, a.logger), nil
	}
	adapter, _ := build(modelContext)

	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: "Gemini", rebuild: build, modelContext: modelContext})
}

// generateAssistantForMessageLocal drives a chat turn through a real local
// OpenAI-compatible Chat Completions server (LLM_BACKEND=local), following
// the same draft-buffer → handleAgentLoop → saveAgentResponse pipeline as
// every other provider path. Unlike vendor paths, it always targets
// a.localLLMModel rather than chatCtx.model — only one local model is
// configured, so there is no per-chat model routing to honor.
func (a *Agent) generateAssistantForMessageLocal(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	if a.LocalProvider == nil {
		return nil, nil, fmt.Errorf("LLM_BACKEND=local but no local model server is configured")
	}

	renderCtx := modelContext.Clone()
	renderCtx.PrepareForTextOnly()
	params := renderCtx.BuildOpenAIChatCompletionParams(a.localLLMModel)
	applyTurnOutputCapChat(&params, chatCtx)

	policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
	specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
	functionTools := openAIChatCompletionFunctionTools(specs)
	a.recordToolDefinitionEstimate(modelContext, openAIChatCompletionFunctionTools(chatCtx.visibleToolSpecs(specs)))

	adapter := provider.NewLocalAdapter(a.LocalProvider, params, functionTools, policy.disabledTools)
	draftBuffer := newJobDraftDeltaBuffer(a.lifecycleCtx, a.ds, a.logger, chatJob, jobDraftDeltaFlushMinChars, jobDraftDeltaFlushMaxWait)
	liveSpeechFrom(ctx).attach(draftBuffer)
	adapter.SetTextDeltaHandler(draftBuffer.HandleDelta)
	defer draftBuffer.Flush()
	chatCtx.toolProgress = a.newChatToolProgress(chatJob, func() {
		draftBuffer.Flush()
		draftBuffer.MarkRoundBoundary()
	})
	chatCtx.toolProgress.Seed(chatCtx.memoryProgress.Entries())
	if progress := chatCtx.toolProgress; progress != nil {
		defer progress.Close()
	}

	result, toolCalls, generatedAttachments, err := a.handleAgentLoop(ctx, chatCtx, adapter)
	if err != nil {
		a.countTurnWebSearches(chatCtx, adapter, generationOptions{}, toolCalls)
		return nil, nil, fmt.Errorf("local model agent loop failed: %w", err)
	}
	if result == nil {
		return nil, nil, fmt.Errorf("local model agent loop returned nil response with no error")
	}
	if streamed, finalStart := draftBuffer.streamed(); streamed != "" {
		result.Text = streamed
		result.FinalRoundStart = finalStart
	}
	chatCtx.webSearchCount = a.turnWebSearchCount(adapter, toolCalls)

	toolCalls = append(memoryToolCallsForChatContext(chatCtx), toolCalls...)
	a.recordToolCalls(ctx, toolCalls)

	// See runGeneration: guard after metrics so a failed turn still counts its work.
	if err := a.assertTurnAnswered("local model", chatCtx, result, toolCalls, generatedAttachments); err != nil {
		return nil, nil, err
	}

	if err := a.moderateReply(ctx, userID, chatMessage, chatCtx, result.Text); err != nil {
		return nil, nil, err
	}

	personalityName := a.resolvePersonalityName(ctx, userID, chatCtx.chat.PersonalityID)
	moodID := activeMoodID(chatCtx.activeMood)
	agentMessage, err := a.saveAgentResponse(ctx, userID, chatMessage.ChatID, result, toolCalls, generatedAttachments, chatCtx.model, personalityName, moodID, nil, chatCtx.memorySaveOff)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to save local model agent response: %w", err)
	}
	a.settleTurnReply(ctx, userID, chatCtx, chatMessage, agentMessage.ID)

	return agentMessage, result, nil
}

// generateAssistantForMessageOpenAIChatCompletions drives a chat turn through an
// OpenAI-compatible Chat Completions API (Mistral, DeepSeek, Qwen, Xiaomi MiMo, Meta).
// Gemini uses a separate path for tool-call compatibility.
func (a *Agent) generateAssistantForMessageOpenAIChatCompletions(ctx context.Context, userID uuid.UUID, chatJob *models.Job, chatMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) (*models.ChatMessage, *provider.GenerateResponse, error) {
	build := func(mc *provider.ModelContext) (provider.AgentAdapter, error) {
		params := buildOpenAIChatCompletionsParams(chatCtx, mc)

		policy := a.buildTurnToolPolicy(ctx, chatCtx, userID, chatMessage)
		specs := a.turnFunctionToolSpecs(ctx, chatCtx, userID, chatMessage.ChatID, policy)
		functionTools := openAIChatCompletionFunctionTools(specs)
		a.recordToolDefinitionEstimate(mc, openAIChatCompletionFunctionTools(chatCtx.visibleToolSpecs(specs)))

		return a.openAIChatCompletionsAdapter(chatCtx, params, functionTools, policy.disabledTools)
	}
	adapter, err := build(modelContext)
	if err != nil {
		return nil, nil, err
	}

	return a.runGeneration(ctx, userID, chatJob, chatMessage, chatCtx, adapter, generationOptions{provider: string(chatCtx.modelProvider), rebuild: build, modelContext: modelContext})
}

func buildOpenAIChatCompletionsParams(chatCtx *chatContext, modelContext *provider.ModelContext) openai.ChatCompletionNewParams {
	return visionRenderContext(chatCtx, modelContext).BuildOpenAIChatCompletionParams(chatCtx.model)
}

// visionRenderContext returns the context to render a provider request from: the
// context itself for vision models, or a text-only clone so a model without
// vision_support never receives image parts. The source is never mutated because
// post-turn phases and the context breakdown still read it.
func visionRenderContext(chatCtx *chatContext, modelContext *provider.ModelContext) *provider.ModelContext {
	if chatCtx.modelVisionSupport {
		return modelContext
	}
	renderCtx := modelContext.Clone()
	renderCtx.PrepareForTextOnly()
	return renderCtx
}

func (a *Agent) openAIChatCompletionsAdapter(chatCtx *chatContext, params openai.ChatCompletionNewParams, functionTools []openai.ChatCompletionToolUnionParam, disabledTools map[string]bool) (provider.AgentAdapter, error) {
	// The turn's output cap goes on last, after any reasoning effort raised the cap.
	if chatCtx.connection != nil {
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewConnectionChatAdapter(a.connectionChatProvider(chatCtx.connection), params, functionTools, disabledTools), nil
	}
	switch models.ProviderForModel(chatCtx.modelProvider, chatCtx.model) {
	case models.ModelProviderMistral:
		if a.MistralProvider == nil {
			return nil, providerNotConfigured("Mistral model %q requested but MISTRAL_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyMistralReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewMistralAdapter(a.MistralProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderDeepSeek:
		if a.DeepSeekProvider == nil {
			return nil, providerNotConfigured("DeepSeek model %q requested but DEEPSEEK_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyDeepSeekReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewDeepSeekAdapter(a.DeepSeekProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderQwen:
		if a.QwenProvider == nil {
			return nil, providerNotConfigured("Qwen model %q requested but QWEN_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyQwenReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewQwenAdapter(a.QwenProvider, params, functionTools, disabledTools), nil
	case models.ModelProviderXiaomi:
		if a.XiaomiProvider == nil {
			return nil, providerNotConfigured("Xiaomi model %q requested but XIAOMI_API_KEY is not configured", chatCtx.model)
		}
		// MiMo's adapter raises only the default cap (DefaultMaxContentLength) to its reasoning
		// cap; any other cap, a turn's included, is kept.
		applyTurnOutputCapChat(&params, chatCtx)
		adapter := provider.NewXiaomiAdapter(a.XiaomiProvider, params, functionTools, disabledTools)
		// MiMo's only reasoning control: an effort of off turns thinking off (ADR 0x026).
		if chatCtx.reasoningEffort == models.ReasoningEffortOff {
			adapter.DisableThinking()
		}
		return adapter, nil
	case models.ModelProviderMeta:
		if a.MetaProvider == nil {
			return nil, providerNotConfigured("Meta model %q requested but META_API_KEY is not configured", chatCtx.model)
		}
		provider.ApplyMetaReasoning(&params, chatCtx.reasoningEffort)
		applyTurnOutputCapChat(&params, chatCtx)
		return provider.NewMetaAdapter(a.MetaProvider, params, functionTools, disabledTools), nil
	default:
		return nil, fmt.Errorf("unsupported OpenAI Chat Completions provider %q for model %q", chatCtx.modelProvider, chatCtx.model)
	}
}

func (a *Agent) recordToolCalls(ctx context.Context, toolCalls []*models.ToolCall) {
	a.metrics().Record(ctx, telemetry.ToolCallsPerTurn, float64(len(toolCalls)), a.callPathAttr(ctx))
}

// metrics returns the agent's metrics recorder. It may be nil (no telemetry, or a Telemetry
// without Metrics); every *telemetry.Metrics method is a no-op on a nil receiver, so callers
// don't check.
func (a *Agent) metrics() *telemetry.Metrics {
	if a.telemetry == nil {
		return nil
	}
	return a.telemetry.Metrics
}

func (a *Agent) callPathAttr(ctx context.Context) attribute.KeyValue {
	return telemetry.AttrCallPath.String(string(telemetry.CallPathFromContext(ctx)))
}

// Chat turn stages for telemetry.ChatTurnStageDuration: a fixed set, in turn order. Stages
// can nest: prepare_context includes memory_enrichment, and post_process includes chat_name
// and the checkpoint_* stages.
const (
	turnStageRehydrationWait      = "rehydration_wait"
	turnStagePrepareContext       = "prepare_context"
	turnStageMemoryEnrichment     = "memory_enrichment"
	turnStageMood                 = "mood"
	turnStageBuildContext         = "build_context"
	turnStageInference            = "inference"
	turnStageExpression           = "expression"
	turnStagePostProcess          = "post_process"
	turnStageChatName             = "chat_name"
	turnStageCheckpointScratchpad = "checkpoint_scratchpad"
	turnStageCheckpointMemory     = "checkpoint_memory"
	turnStageCheckpointSummary    = "checkpoint_summary"
	turnStageCheckpointPersist    = "checkpoint_persist"
)

func (a *Agent) recordTurnStage(ctx context.Context, stage string, d time.Duration) {
	a.metrics().RecordDuration(ctx, telemetry.ChatTurnStageDuration, d, telemetry.AttrStage.String(stage), a.callPathAttr(ctx))
}

func (a *Agent) recordModelContextSegmentEstimates(ctx context.Context, modelContext *provider.ModelContext) {
	if a.metrics() == nil || modelContext == nil {
		return
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	estimates := modelContext.EstimatedTokensBySegment(counter)
	if len(estimates) == 0 {
		return
	}
	callPath := a.callPathAttr(ctx)
	for segment, n := range estimates {
		if n > 0 {
			a.metrics().Record(ctx, telemetry.GenAIContextTokens, float64(n), telemetry.AttrSegment.String(string(segment)), callPath)
		}
	}
}

// recordToolDefinitionEstimate records the cl100k estimate for schemas passed out-of-band
// from ModelContext. Vendor usage remains authoritative; the X-ray's remainder absorbs
// provider framing, image input, and any tokenization differences.
func (a *Agent) recordToolDefinitionEstimate(modelContext *provider.ModelContext, definitions any) {
	if modelContext == nil || definitions == nil {
		return
	}
	encoded, err := json.Marshal(definitions)
	encodedText := string(encoded)
	if err != nil || len(encoded) == 0 || encodedText == "null" || encodedText == "[]" {
		return
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	if tokens, err := counter.CountTokens(encodedText); err == nil {
		modelContext.SetAdditionalTokenEstimate(provider.SegmentKindToolDefinitions, tokens)
	}
}

// buildContextBreakdown snapshots the model context into a per-turn, per-segment token
// breakdown (the "Context X-ray"). Context segments and tool definitions are best-effort
// cl100k estimates; when vendor input usage is available, the total is authoritative and
// an explicit remainder captures provider framing, image input, and other un-attributable cost.
func (a *Agent) buildContextBreakdown(chatCtx *chatContext, modelContext *provider.ModelContext, inputTokens int64, toolCalls []*models.ToolCall) *modeltypes.ContextBreakdown {
	if modelContext == nil {
		return nil
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	stats := modelContext.SegmentBreakdown(counter)
	if len(stats) == 0 {
		return nil
	}
	segments := make([]modeltypes.ContextSegmentStat, 0, len(stats))
	total := 0
	for _, s := range stats {
		segments = append(segments, modeltypes.ContextSegmentStat{
			Kind:      string(s.Kind),
			Segments:  s.Segments,
			Tokens:    s.Tokens,
			Cacheable: s.Cacheable,
			Images:    s.Images,
		})
		total += s.Tokens
	}
	currentToolTokens, currentToolSegments := a.countCurrentToolCallTokens(toolCalls)
	if currentToolTokens > 0 {
		merged := false
		for i := range segments {
			if segments[i].Kind != string(provider.SegmentKindToolResult) {
				continue
			}
			segments[i].Tokens += currentToolTokens
			segments[i].Segments += currentToolSegments
			merged = true
			break
		}
		if !merged {
			segments = append(segments, modeltypes.ContextSegmentStat{
				Kind:     string(provider.SegmentKindToolResult),
				Segments: currentToolSegments,
				Tokens:   currentToolTokens,
			})
		}
		total += currentToolTokens
	}
	if inputTokens > 0 {
		// ContextBreakdown uses ints for JSON/UI compatibility. Clamp only an
		// implausibly large provider report rather than allowing a narrow-int
		// overflow to turn billed usage negative.
		billed := clampTokensToInt(inputTokens)
		if remainder := billed - total; remainder > 0 {
			segments = append(segments, modeltypes.ContextSegmentStat{
				Kind:     "vendor_prompt_other",
				Segments: 1,
				Tokens:   remainder,
			})
		}
		total = billed
	}
	breakdown := &modeltypes.ContextBreakdown{
		Version:     modeltypes.ContextBreakdownVersion,
		Segments:    segments,
		TotalTokens: total,
		CapturedAt:  time.Now().UTC(),
		Inputs:      contextInputs(chatCtx, modelContext),
	}
	applyContextBudgets(breakdown, chatCtx, inputTokens)
	if chatCtx != nil {
		breakdown.Model = chatCtx.model
		breakdown.Provider = chatCtx.modelProvider
	}
	return breakdown
}

// applyContextBudgets sets the X-ray's budgets from what enforces them, so the gauge cannot drift
// from the turn's real limits (#397): the checkpoint ceiling the chat's context budget resolves
// to (resolveContextBudget, as postMessageProcessing uses) with the input it is compared to
// (turnContextTokensFrom), and on an Advanced turn the run's own compaction ceiling. An Advanced
// run's final call carries its steps' work, so its total is read against the run ceiling, not
// the checkpoint one.
func applyContextBudgets(breakdown *modeltypes.ContextBreakdown, chatCtx *chatContext, finalInputTokens int64) {
	breakdown.BudgetTokens = resolveTurnContextBudget(chatCtx).MaxLastInputTokens
	breakdown.AgentLoop = string(models.AgentLoopStandard)
	if finalInputTokens > 0 {
		breakdown.CheckpointInputTokens = clampTokensToInt(turnContextTokensFrom(chatCtx, finalInputTokens))
	}
	if chatCtx == nil || chatCtx.agentRun == nil {
		// agentRun is set only once the Advanced loop actually ran (an adapter that cannot
		// continue falls back to the Standard loop).
		return
	}
	breakdown.AgentLoop = string(models.AgentLoopAdvanced)
	breakdown.RunBudgetTokens = clampTokensToInt(chatCtx.advancedContext.ceilingTokens)
	breakdown.RunCompactions = chatCtx.advancedContext.compactions
}

// clampTokensToInt narrows a token count for the int-typed ContextBreakdown fields.
func clampTokensToInt(tokens int64) int {
	maxInt := int64(^uint(0) >> 1)
	if tokens > maxInt {
		return int(maxInt)
	}
	return int(tokens)
}

// countCurrentToolCallTokens estimates the dynamic tool-call material replayed during
// this turn. Tool calls are persisted on the assistant message only after generation;
// counting them here keeps the X-ray faithful without changing the model context used
// for inference. Provider-specific wrappers remain in vendor_prompt_other.
func (a *Agent) countCurrentToolCallTokens(toolCalls []*models.ToolCall) (tokens, segments int) {
	if len(toolCalls) == 0 {
		return 0, 0
	}
	counter := a.tokenCounter
	if counter == nil {
		counter = provider.NewTokenCounter()
	}
	for _, toolCall := range toolCalls {
		if toolCall == nil {
			continue
		}
		segments++
		for _, content := range []string{toolCall.ToolInput, toolCall.ToolOutput, toolCall.ToolError} {
			if content == "" {
				continue
			}
			if n, err := counter.CountTokens(content); err == nil {
				tokens += n
			}
		}
	}
	return tokens, segments
}

// persistContextBreakdown captures and stores the model-context X-ray for an assistant
// message. Best-effort: failures are logged and never surfaced to the turn, and the value
// is also set on the in-memory message so callers that keep using it stay consistent.
func (a *Agent) persistContextBreakdown(ctx context.Context, userID uuid.UUID, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext, result *provider.GenerateResponse) {
	if agentMessage == nil {
		return
	}
	inputTokens := int64(0)
	if result != nil {
		inputTokens = result.InputTokens
	}
	breakdown := a.buildContextBreakdown(chatCtx, modelContext, inputTokens, agentMessage.ToolCalls)
	if breakdown == nil {
		return
	}
	agentMessage.ContextBreakdown = breakdown
	if err := a.ds.SetChatMessageContextBreakdown(ctx, userID, agentMessage.ID, breakdown); err != nil {
		a.logger.Warn("failed to persist context breakdown",
			zap.String("chat_message_id", agentMessage.ID.String()),
			zap.Error(err),
		)
	}
}

// updateJobStatus updates the job status in the database
func (a *Agent) updateJobStatus(ctx context.Context, job *models.Job, status models.JobStatus) error {
	job.Status = status
	updatedJob, err := a.ds.UpdateJob(ctx, job.UserID, *job)
	if err != nil {
		return fmt.Errorf("failed to update job status: %w", err)
	}
	*job = *updatedJob
	return nil
}

type jobDraftDeltaBuffer struct {
	persistParent context.Context
	ds            *datastore.Datastore
	logger        *zap.Logger
	userID        uuid.UUID
	jobID         uuid.UUID
	minChunkChars int
	maxWait       time.Duration
	// appendChunks persists a flushed chunk; defaults to AppendJobDraftDeltas (reply
	// text). The reasoning buffer targets AppendJobDraftReasoning instead.
	appendChunks func(ctx context.Context, userID, jobID uuid.UUID, chunks []string) error
	field        string

	mu        sync.Mutex
	pending   string
	allText   string
	lastFlush time.Time
	// breakBeforeNext is set at a tool-round boundary so the next round's text starts a new
	// paragraph instead of running on from the previous round's ("…anything.Tool report").
	breakBeforeNext bool
	// finalRoundStart is where the latest round's text starts in allText, in bytes: the end of
	// the text so far at each boundary, past the paragraph break once the next round writes.
	// The reply's final round is read aloud from here (ADR 0x052 §6).
	finalRoundStart int
	// rounds counts the tool-round boundaries so far, so a reader can tell a round that
	// turned out not to be the last.
	rounds int
}

func newJobDraftDeltaBuffer(
	persistParent context.Context,
	ds *datastore.Datastore,
	logger *zap.Logger,
	job *models.Job,
	minChunkChars int,
	maxWait time.Duration,
) *jobDraftDeltaBuffer {
	if job == nil || ds == nil || job.ID == uuid.Nil || job.UserID == uuid.Nil {
		return &jobDraftDeltaBuffer{}
	}
	if persistParent == nil {
		persistParent = context.Background()
	}
	if minChunkChars <= 0 {
		minChunkChars = 1
	}
	if maxWait <= 0 {
		maxWait = 250 * time.Millisecond
	}
	return &jobDraftDeltaBuffer{
		persistParent: persistParent,
		ds:            ds,
		logger:        logger,
		userID:        job.UserID,
		jobID:         job.ID,
		minChunkChars: minChunkChars,
		maxWait:       maxWait,
		appendChunks:  ds.AppendJobDraftDeltas,
		field:         "draft_deltas",
		lastFlush:     time.Now(),
	}
}

// newJobDraftReasoningBuffer is newJobDraftDeltaBuffer targeting the job's
// draft_reasoning, so live model reasoning reaches the polling client the same way
// reply text does.
func newJobDraftReasoningBuffer(
	persistParent context.Context,
	ds *datastore.Datastore,
	logger *zap.Logger,
	job *models.Job,
	minChunkChars int,
	maxWait time.Duration,
) *jobDraftDeltaBuffer {
	b := newJobDraftDeltaBuffer(persistParent, ds, logger, job, minChunkChars, maxWait)
	if b.ds != nil {
		b.appendChunks = ds.AppendJobDraftReasoning
		b.field = "draft_reasoning"
	}
	return b
}

// ResetReasoning discards everything buffered and persisted so far and empties the
// job's draft_reasoning. Only meaningful on a reasoning buffer: it is the
// ReasoningStream.OnReset hook, fired when a streamed attempt is discarded.
func (b *jobDraftDeltaBuffer) ResetReasoning() {
	if b == nil || b.ds == nil {
		return
	}
	b.mu.Lock()
	b.pending = ""
	b.allText = ""
	b.lastFlush = time.Now()
	b.mu.Unlock()
	writeCtx, cancel := context.WithTimeout(b.persistParent, jobDraftDeltaPersistTimeout)
	defer cancel()
	if err := b.ds.ResetJobDraftReasoning(writeCtx, b.userID, b.jobID); err != nil && b.logger != nil {
		b.logger.Warn("failed to reset job draft reasoning",
			zap.String("job_id", b.jobID.String()),
			zap.Error(err))
	}
}

func (b *jobDraftDeltaBuffer) HandleDelta(delta string) {
	if b == nil || b.ds == nil || delta == "" {
		return
	}
	var flushChunk string
	now := time.Now()
	b.mu.Lock()
	if b.breakBeforeNext {
		b.breakBeforeNext = false
		brk := paragraphBreakBefore(b.allText, delta)
		b.finalRoundStart = len(b.allText) + len(brk)
		delta = brk + delta
	}
	b.pending += delta
	b.allText += delta
	shouldFlush := len(b.pending) >= b.minChunkChars || now.Sub(b.lastFlush) >= b.maxWait
	if shouldFlush {
		flushChunk = b.pending
		b.pending = ""
		b.lastFlush = now
	}
	b.mu.Unlock()

	if flushChunk != "" {
		b.persist(flushChunk)
	}
}

func (b *jobDraftDeltaBuffer) Flush() {
	if b == nil || b.ds == nil {
		return
	}
	b.mu.Lock()
	flushChunk := b.pending
	b.pending = ""
	b.lastFlush = time.Now()
	b.mu.Unlock()
	if flushChunk != "" {
		b.persist(flushChunk)
	}
}

// MarkRoundBoundary records that a tool round ran; the next text delta is prefixed with a
// paragraph break when earlier text exists. The break goes through HandleDelta like any other
// text, so persisted deltas and the final message still match exactly.
func (b *jobDraftDeltaBuffer) MarkRoundBoundary() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.breakBeforeNext = b.allText != ""
	b.finalRoundStart = len(b.allText)
	b.rounds++
	b.mu.Unlock()
}

// liveText is the text streamed so far, where the latest round starts in it, and how
// many round boundaries there have been: what a reply read aloud as it streams follows.
func (b *jobDraftDeltaBuffer) liveText() (text string, roundStart, rounds int) {
	if b == nil {
		return "", 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.allText, b.finalRoundStart, b.rounds
}

// streamed is the reply's text as streamed, trimmed as it is saved, and where its final
// round starts in that text; "" when nothing streamed.
func (b *jobDraftDeltaBuffer) streamed() (string, int) {
	if b == nil {
		return "", 0
	}
	b.mu.Lock()
	all, start := b.allText, b.finalRoundStart
	b.mu.Unlock()
	return trimWithOffset(all, start)
}

// trimWithOffset trims text as strings.TrimSpace does and moves offset with it, kept
// within the trimmed text.
func trimWithOffset(text string, offset int) (string, int) {
	lead := len(text) - len(strings.TrimLeftFunc(text, unicode.IsSpace))
	trimmed := strings.TrimSpace(text)
	offset -= lead
	if offset < 0 {
		offset = 0
	}
	if offset > len(trimmed) {
		offset = len(trimmed)
	}
	return trimmed, offset
}

// paragraphBreakBefore is the separator needed between prior text and next so they read as
// separate paragraphs, reusing any newlines either side already has.
func paragraphBreakBefore(prior, next string) string {
	trailing := len(prior) - len(strings.TrimRight(prior, "\n"))
	leading := len(next) - len(strings.TrimLeft(next, "\n"))
	if missing := 2 - trailing - leading; missing > 0 {
		return strings.Repeat("\n", missing)
	}
	return ""
}

func (b *jobDraftDeltaBuffer) persist(chunk string) {
	if chunk == "" || b.ds == nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(b.persistParent, jobDraftDeltaPersistTimeout)
	defer cancel()
	if err := b.appendChunks(writeCtx, b.userID, b.jobID, []string{chunk}); err != nil && b.logger != nil {
		b.logger.Warn("failed to append job draft chunk",
			zap.String("field", b.field),
			zap.String("job_id", b.jobID.String()),
			zap.Int("chunk_chars", len(chunk)),
			zap.Error(err))
	}
}

// memoryEnrichmentToolCallName is the display-only pseudo tool-call name used to surface
// the automatic per-turn memory enrichment in the chat UI. It is not a real dispatched
// tool; toolContextPolicyFor excludes it from cross-turn persistence since the same
// memories are re-fetched fresh each turn.
const memoryEnrichmentToolCallName = "Load Memory"

// contextEnrichmentToolCallName is that same row on a turn whose retrieval ran the extended plan
// (ADR 0x056): it loads entities, other conversations' summaries and file pointers as well as
// memories, so "Load Memory" understated it. Rows saved before the rename keep the old name.
const contextEnrichmentToolCallName = "Load Context"

// enrichmentToolCallName is the row's name for a turn: "Load Context" when its retrieval ran
// extended, "Load Memory" otherwise.
func enrichmentToolCallName(extended bool) string {
	if extended {
		return contextEnrichmentToolCallName
	}
	return memoryEnrichmentToolCallName
}

func memoryToolCall(memories []string) *models.ToolCall {
	return enrichmentToolCall(false, memories)
}

func enrichmentToolCall(extended bool, memories []string) *models.ToolCall {
	header := "Retrieved memories:"
	// Retrieved context alone (no memories) gets its own header rather than an empty memory list.
	if len(memories) > 0 && memories[0] == retrievedDisplayHeader {
		header, memories = "Retrieved context:", memories[1:]
	}
	output := fmt.Sprintf("%s\n\n %s", header, strings.Join(memories, "\n\n"))
	return &models.ToolCall{
		ToolName:   enrichmentToolCallName(extended),
		ToolOutput: output,
	}
}

const memoryEnrichmentFailureMessage = "Failed to retrieve memories"

func failedMemoryEnrichmentToolCall(extended bool) *models.ToolCall {
	return &models.ToolCall{
		ToolName:  enrichmentToolCallName(extended),
		ToolError: memoryEnrichmentFailureMessage,
	}
}

func additionalContextItemsFromChatContext(chatCtx *chatContext) []models.AdditionalContextItem {
	if chatCtx == nil || (len(chatCtx.memories) == 0 && len(chatCtx.retrievedItems) == 0) {
		return nil
	}

	out := make([]models.AdditionalContextItem, 0, len(chatCtx.memories)+len(chatCtx.retrievedItems))
	for _, formatted := range chatCtx.memories {
		if strings.TrimSpace(formatted) == "" {
			continue
		}
		if strings.HasPrefix(formatted, "Note on recalled memories:") {
			continue
		}
		item := models.AdditionalContextItem{Type: models.AdditionalContextTypeMemory, Content: formatted}
		if chatCtx.isUserNameLine(formatted) {
			item.Type = models.AdditionalContextTypeUserName
			out = append(out, item)
			continue
		}
		if mem := matchLiveMemoryByFormattedContent(formatted, chatCtx.liveMemories); mem != nil {
			id := mem.ID
			item.MemoryID = &id
			item.Scope = normalizeMemoryScope(mem.Scope)
		}
		out = append(out, item)
	}
	// Retrieved items (ADR 0x056) persist alongside, so later turns replay them like memories.
	out = append(out, chatCtx.retrievedItems...)
	if len(out) == 0 {
		return nil
	}
	return out
}

func memoryToolCallsForChatContext(chatCtx *chatContext) []*models.ToolCall {
	if chatCtx == nil {
		return nil
	}
	if chatCtx.memoryEnrichmentFailed {
		return []*models.ToolCall{failedMemoryEnrichmentToolCall(chatCtx.extendedRecall)}
	}
	// A recall-off turn retrieved nothing: its user-name line alone is no "Load Memory" call.
	if len(chatCtx.memories) > 0 && !chatCtx.recallOffWithoutMemories() {
		return []*models.ToolCall{enrichmentToolCall(chatCtx.extendedRecall, append(append([]string{}, chatCtx.memories...), retrievedDisplayLines(chatCtx.retrievedItems)...))}
	}
	// Retrieved items alone (no memories, such as an entity hint) still show what was loaded.
	if len(chatCtx.retrievedItems) > 0 {
		return []*models.ToolCall{enrichmentToolCall(chatCtx.extendedRecall, retrievedDisplayLines(chatCtx.retrievedItems))}
	}
	return nil
}

// prepareChatContext prepares the chat context including chat, memories, and model selection
// memoryProgress (nil-safe) shows memory retrieval in the chat job's live tool timeline; pass nil
// when the turn has no job to report to.
func (a *Agent) prepareChatContext(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, memoryProgress *memoryLoadProgress) (*chatContext, error) {
	return a.prepareChatContextOn(ctx, userID, chatMessage, memoryProgress, nil, nil)
}

// prepareChatContextOn is prepareChatContext on model instead of the chat's own,
// when it is given: a job that names a model runs on it, so the thread's model,
// turned off or gone, is never checked for it. personality is the one the turn speaks as, when it is
// not the chat's: it is set on the turn's copy of the chat before recall, so its own memories are the
// ones recalled, and recall's background calls run on its model.
func (a *Agent) prepareChatContextOn(ctx context.Context, userID uuid.UUID, chatMessage *models.ChatMessage, memoryProgress *memoryLoadProgress, model *models.Model, personality *models.Personality) (*chatContext, error) {
	defer a.timeTurnStage(ctx, turnStagePrepareContext)()
	// Get parent chat
	parentChat, err := a.ds.GetChat(ctx, userID, chatMessage.ChatID)
	if err != nil {
		return nil, fmt.Errorf("failed to get chat: %w", err)
	}
	if personality != nil {
		parentChat.PersonalityID = personality.ID
		parentChat.PersonalityName = personality.Name
		parentChat.SystemPrompt = personality.SystemPrompt
		parentChat.PersonalityExpressionsEnabled = personality.ExpressionsEnabled
		parentChat.PersonalityBackgroundModelID = personality.BackgroundModelID
		parentChat.Scratchpad = personality.Scratchpad
		if parentChat.IsSandboxed() {
			// A sandboxed chat reads its own scratchpad for the personality, never the personality's.
			parentChat.Scratchpad, err = a.ds.GetSandboxScratchpad(ctx, userID, parentChat.ID, personality.ID)
			if err != nil {
				a.logger.Warn("failed to load sandbox scratchpad for the turn's personality", zap.Error(err))
				parentChat.Scratchpad = ""
			}
		}
	}
	ctx = withPersonalityModel(ctx, parentChat.PersonalityBackgroundModelID)

	// Get relevant memories (only the user-name line when the turn's options turn recall off).
	// Retrieved items besides memories follow the chat's context depth (ADR 0x056).
	recall := a.loadTurnRecall(ctx, memoryProgress, userID, chatMessage, parentChat)
	memories, liveMemories, userNameLine, memoryEnrichmentFailed := recall.memories, recall.liveMemories, recall.userNameLine, recall.failed
	// Resolve model from the chat's model_id (authoritative). Do not trust model_name
	// alone — it can be stale, and a missing edge used to fall through to defaultModel
	// (gpt-5.1) even when the user selected a different provider.
	var resolved resolvedChatModel
	if model != nil {
		resolved = resolvedFromRow(model)
	} else {
		resolved = a.resolveModelForChat(ctx, parentChat)
	}
	if resolved.name == "" {
		return nil, ErrNoModelSelected
	}
	if err := a.assertUserCanRunChatModel(ctx, userID, parentChat, resolved.provider); err != nil {
		return nil, err
	}
	// Every turn passes here: chat, scheduled jobs, webhooks and relays (ADR 0x062).
	if err := planlimits.CheckModel(ctx, userID, resolved.row); err != nil {
		return nil, err
	}
	connection, err := a.connectionFor(ctx, userID, resolved.row)
	if err != nil {
		return nil, err
	}
	// A connection model's provider is its connection's preset, as on the
	// sub-agent path, never one guessed from its name: a Custom model named
	// "claude-…" is not Anthropic's.
	if connection != nil {
		resolved.provider = connection.Preset
	}
	// A connection model's tool support is what its provider reported or the
	// account confirmed; offering tools to a model without it only fails the turn.
	if connection != nil && !resolved.row.ToolSupport {
		parentChat.ToolsEnabled = false
	}

	// ExpressionsEnabled comes from the personality edge already eager-loaded by GetChat.
	expressionsEnabled := parentChat.PersonalityExpressionsEnabled

	// Snapshot for configuration authoring only; inference still uses the resolved route.
	// A fallback name without a persisted row is valid for inference but not mode creation.
	var resolvedModelID uuid.UUID
	if resolved.row != nil {
		resolvedModelID = resolved.row.ID
	}
	relayPlatform, memoryPlatform := a.relayPlatformsForChat(ctx, userID, parentChat)
	return &chatContext{
		resolvedModelID:        resolvedModelID,
		userID:                 userID,
		chat:                   parentChat,
		memories:               memories,
		userNameLine:           userNameLine,
		liveMemories:           liveMemories,
		retrievedItems:         recall.retrieved,
		extendedRecall:         recall.extended,
		prefetchedMemoryCount:  len(liveMemories),
		memoryEnrichmentFailed: memoryEnrichmentFailed,
		model:                  resolved.name,
		modelProvider:          resolved.provider,
		connection:             connection,
		modelSubscriptionTier:  resolved.subscriptionTier,
		modelVisionSupport:     resolved.visionSupport,
		modelReasoningSupport:  resolved.reasoningSupport,
		expressionsEnabled:     expressionsEnabled,
		memoryProgress:         memoryProgress,
		mcpSessions:            make(map[string]string),
		memoryProvenance:       a.memoryProvenanceForChat(ctx, userID, parentChat),
		relayPlatform:          relayPlatform,
		memoryPlatform:         memoryPlatform,
		triggerMessageID:       chatMessage.ID,
		triggerText:            chatMessage.Message,
	}, nil
}

// resolvedChatModel is the effective model for a chat turn.
type resolvedChatModel struct {
	name     string
	provider string
	// subscriptionTier is the model's raw SubscriptionTier string ("" when unknown);
	// the meter classifies it for gating.
	subscriptionTier string
	visionSupport    bool
	// reasoningSupport is the model row's reasoning support (its admin override, or derived);
	// "" when there is no row, and derived from the name.
	reasoningSupport models.ReasoningSupport
	// row is the model's row, nil when there is none.
	row *models.Model
}

// resolvedFromRow is the model a turn runs on, from its row.
func resolvedFromRow(dbModel *models.Model) resolvedChatModel {
	provider := string(models.ProviderForModel(dbModel.Provider, dbModel.Name))
	if provider == "" && dbModel.ConnectionID != nil {
		// A provider connection's model (ADR 0x027): keep its preset, so it is
		// reached through its connection and never falls through to another path.
		provider = dbModel.Provider
	}
	return resolvedChatModel{
		name:             dbModel.Name,
		provider:         provider,
		subscriptionTier: dbModel.SubscriptionTier,
		visionSupport:    dbModel.VisionSupport,
		reasoningSupport: dbModel.ReasoningSupport,
		row:              dbModel,
	}
}

// resolveModelForChat loads the effective model for a chat turn. model_id on the
// chat row is authoritative; model_name is a fallback only when the ID lookup fails.
func (a *Agent) resolveModelForChat(ctx context.Context, parentChat *models.Chat) resolvedChatModel {
	fallback := func(name string) resolvedChatModel {
		// No DB row: default provider/tier. Do not infer provider from the name —
		// stale or orphan names must not route to experimental providers without a
		// catalog row. Vision comes from the seed catalog so the default model keeps images.
		r := resolvedChatModel{name: name, provider: string(models.ModelProviderOpenAI)}
		if cfg := models.CatalogModel(name); cfg != nil {
			r.visionSupport = cfg.VisionSupport
		}
		return r
	}

	if parentChat == nil {
		return a.fallbackModel(ctx, uuid.Nil, fallback)
	}

	var dbModel *models.Model
	if a.ds != nil && parentChat.ModelID != uuid.Nil {
		if m, err := a.ds.GetModel(ctx, parentChat.ModelID); err == nil {
			dbModel = m
		} else if !errors.Is(err, datastore.ErrModelNotFound) {
			a.logger.Warn("chat model_id lookup failed; falling back to model_name or default",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_id", parentChat.ModelID.String()),
				zap.Error(err),
			)
		} else if disabled, derr := a.ds.GetDisabledConnectionModel(ctx, parentChat.ModelID); derr == nil {
			// A connection model the account turned off: the turn fails clearly
			// (connectionFor) instead of being sent somewhere by its name.
			return resolvedChatModel{name: disabled.Name, provider: disabled.Provider, row: disabled}
		} else {
			a.logger.Warn("chat model_id lookup failed; falling back to model_name or default",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_id", parentChat.ModelID.String()),
				zap.Error(err),
			)
		}
	}
	if dbModel == nil && a.ds != nil {
		if name := strings.TrimSpace(parentChat.ModelName); name != "" {
			if m, err := a.ds.GetModelByName(ctx, name); err == nil {
				dbModel = m
			} else if !errors.Is(err, datastore.ErrModelNotFound) {
				a.logger.Warn("chat model_name lookup failed",
					zap.String("chat_id", parentChat.ID.String()),
					zap.String("model_name", name),
					zap.Error(err),
				)
			}
		}
	}
	if dbModel != nil {
		return resolvedFromRow(dbModel)
	}

	if name := strings.TrimSpace(parentChat.ModelName); name != "" {
		// A chat whose model row went away (a provider connection's, deleted with its
		// connection) keeps only the name, which no catalog knows: use the default
		// model rather than send that name to a provider it never belonged to.
		if parentChat.ModelID == uuid.Nil && models.CatalogModel(name) == nil {
			a.logger.Info("chat's model is gone; using the default model",
				zap.String("chat_id", parentChat.ID.String()),
				zap.String("model_name", name))
			return a.fallbackModel(ctx, parentChat.UserID, fallback)
		}
		return fallback(name)
	}

	if parentChat.ModelID != uuid.Nil {
		a.logger.Warn("chat has model_id but model row is missing; using default model",
			zap.String("chat_id", parentChat.ID.String()),
			zap.String("model_id", parentChat.ModelID.String()),
		)
	}
	return a.fallbackModel(ctx, parentChat.UserID, fallback)
}

// fallbackModel is what a turn runs on when its chat names no model it can
// use: the account's default model, then the deployment's. It is empty when
// there is neither, as for an account on a self-hosted install that has not
// enabled a model yet (ADR 0x027); prepareChatContext then fails the turn with
// ErrNoModelSelected. Without a datastore it is the built-in default name.
func (a *Agent) fallbackModel(ctx context.Context, userID uuid.UUID, byName func(string) resolvedChatModel) resolvedChatModel {
	if a.ds == nil {
		return byName(defaultModel)
	}
	// A missing model or preference is an answer ("no model"); anything else is
	// the datastore failing, logged so it isn't mistaken for an account with no model.
	logUnexpected := func(what string, err error) {
		if err != nil && !errors.Is(err, datastore.ErrModelNotFound) {
			a.logger.Warn("default model lookup failed", zap.String("lookup", what), zap.String("user_id", userID.String()), zap.Error(err))
		}
	}
	if userID != uuid.Nil {
		prefs, err := a.ds.GetUserPreferences(ctx, userID)
		logUnexpected("preferences", err)
		if err == nil && prefs.DefaultModelID != uuid.Nil {
			m, err := a.ds.GetModel(ctx, prefs.DefaultModelID)
			logUnexpected("account default", err)
			if err == nil {
				return resolvedFromRow(m)
			}
		}
	}
	m, err := a.ds.GetModelByName(ctx, a.ds.ResolveDefaultModelName(ctx))
	logUnexpected("deployment default", err)
	if err == nil {
		return resolvedFromRow(m)
	}
	return resolvedChatModel{}
}

func (a *Agent) assertUserCanRunChatModel(ctx context.Context, userID uuid.UUID, parentChat *models.Chat, modelProvider string) error {
	if a.ds == nil || parentChat == nil || !models.IsExperimentalProvider(modelProvider) {
		return nil
	}
	if parentChat.ModelID == uuid.Nil {
		return nil
	}
	u, err := a.ds.GetUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to load user for experimental model check: %w", err)
	}
	if u.EnableExperimentalModels {
		return nil
	}
	a.logger.Info("experimental model not allowed for user",
		zap.String("user_id", userID.String()),
		zap.String("chat_id", parentChat.ID.String()),
		zap.String("model_provider", modelProvider),
	)
	return fmt.Errorf("experimental model provider %q: %w", modelProvider, datastore.ErrExperimentalModelNotAllowed)
}

// getMemoriesForEnrichment is getMemories, or the test override (which adds no user-name line),
// or nothing in mock/local mode.
func (a *Agent) getMemoriesForEnrichment(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, err error) {
	if a.testHooks.GetMemoriesOverride != nil {
		formatted, err := a.testHooks.GetMemoriesOverride(ctx, userID, chatID, personalityID, userMessage)
		return formatted, nil, "", err
	}
	if !a.memoryEnrichmentRuns() {
		a.logger.Debug("mock/local mode: skipping memory enrichment", zap.String("chat_id", chatID.String()))
		return nil, nil, "", nil
	}
	return a.getMemories(ctx, userID, chatID, personalityID, userMessage, sandboxed)
}

// memoryEnrichmentRuns reports whether getMemoriesForEnrichment will actually retrieve memories.
// Mock/local mode: memory enrichment needs a provider call (query inference + embeddings), so it
// is a deliberate no-op rather than a surprise deny-transport failure mid-flow. A test override
// always counts as running.
func (a *Agent) memoryEnrichmentRuns() bool {
	return a.testHooks.GetMemoriesOverride != nil || !a.nonVendorLLM()
}

// loadTurnMemories runs best-effort memory enrichment for a turn, shown in the job's live tool
// timeline as a "Load Memory" row: running during retrieval, then complete with the memories (or
// an error). The row is only added when retrieval really runs, so mock/local turns (which skip
// it) never show one. userNameLine is the user-name line getMemories put first in memories ("" when
// none, or when retrieval failed and memories is empty).
func (a *Agent) loadTurnMemories(ctx context.Context, progress *memoryLoadProgress, userID, chatID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, failed bool) {
	if progress != nil && a.memoryEnrichmentRuns() {
		progress.Started(ctx)
	}
	memories, liveMemories, userNameLine, failed = a.getMemoriesBestEffort(ctx, userID, chatID, personalityID, userMessage, sandboxed)
	if progress != nil {
		progress.Finished(ctx, memories, failed)
	}
	return memories, liveMemories, userNameLine, failed
}

// getMemoriesBestEffort attempts memory enrichment and degrades gracefully on any failure.
// When it fails, it logs the error and returns an empty memory list (and no user-name line) along
// with a failure flag.
func (a *Agent) getMemoriesBestEffort(ctx context.Context, userID uuid.UUID, chatID uuid.UUID, personalityID uuid.UUID, userMessage string, sandboxed bool) (memories []string, liveMemories []*models.Memory, userNameLine string, failed bool) {
	defer a.timeTurnStage(ctx, turnStageMemoryEnrichment)()
	memories, liveMemories, userNameLine, err := a.getMemoriesForEnrichment(ctx, userID, chatID, personalityID, userMessage, sandboxed)
	if err != nil {
		// Note: the underlying memory retrieval path logs errors at the failure site(s).
		// Keep this at Debug to avoid duplicate error logs while still attaching user/chat context.
		a.logger.Info("memory enrichment failed; proceeding without memories",
			zap.String("user_id", userID.String()),
			zap.String("chat_id", chatID.String()),
			zap.Error(err),
		)
		// Lines the turn built before the failure (the user's name on a first message) still go.
		if memories == nil {
			memories = []string{}
		}
		return memories, nil, userNameLine, true
	}
	return memories, liveMemories, userNameLine, false
}

// appendMemoryMessages adds memory messages to the input message list
func appendMemoryMessages(messages []responses.ResponseInputItemUnionParam, memories []string) []responses.ResponseInputItemUnionParam {
	if len(memories) > 0 {
		memoryText := fmt.Sprintf("Here are potentially relevant memories:\n\n %s", strings.Join(memories, "\n\n"))
		messages = append(messages, responses.ResponseInputItemParamOfMessage(memoryText, provider.RoleDeveloper))
	}
	return messages
}

// prepareUserMessage prepares the user message. The message is prefixed with a [sys:…] timestamp
// derived from chatMessage.SentAt (see agentMessageTimestampLayout). Falls back to time.Now() only
// when SentAt is zero (e.g. ephemeral/job-constructed messages). The message's skills are not
// appended here: their instructions go into the skills segment (ADR 0x035, prepareTurnSkills).
func (a *Agent) prepareUserMessage(ctx context.Context, _ uuid.UUID, chatMessage *models.ChatMessage) (string, error) {
	tz, _ := middleware.GetClientTimezoneFromContext(ctx)
	normalizedTZ := normalizeTimezoneName(tz)

	sentAt := chatMessage.SentAt
	if sentAt.IsZero() {
		sentAt = time.Now()
	}
	return withFileCommentContext(formatUserMessageWithTime(sentAt, normalizedTZ, chatMessage.Message), chatMessage), nil
}

var tzLocationCache sync.Map // map[string]*time.Location

// agentMessageTimestampLayout is the stable human-readable stamp injected on
// user messages as [sys:…]. Weekday short name + local date/time + numeric
// offset so agents can reason about day-of-week without parsing ISO-8601.
// Example: "Sun 2026-09-13 08:46:51 -04:00". This is intentionally not
// RFC3339; treat layout changes as a prompt/protocol change (update
// baseSystemPromptMechanics + docs together).
const agentMessageTimestampLayout = "Mon 2006-01-02 15:04:05 -07:00"

// formatUserMessageWithTime prefixes body with a [sys:…] timestamp tag using
// agentMessageTimestampLayout in the client's timezone.
// If t is zero the body is returned unchanged (no prefix injected for unknown times).
func formatUserMessageWithTime(t time.Time, tz string, body string) string {
	if t.IsZero() {
		return body
	}
	loc := resolveTimezoneLocation(tz)
	return fmt.Sprintf("[sys:%s] %s", t.In(loc).Format(agentMessageTimestampLayout), body)
}

func normalizeTimezoneName(tz string) string {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return "UTC"
	}
	return tz
}

func resolveTimezoneLocation(tz string) *time.Location {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.UTC
	}

	if cached, ok := tzLocationCache.Load(tz); ok {
		if loc, ok := cached.(*time.Location); ok && loc != nil {
			return loc
		}
	}

	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		// If tz is invalid or not available in the runtime, fall back to UTC.
		loc = time.UTC
	}
	tzLocationCache.Store(tz, loc)
	return loc
}

// assertTurnAnswered is the check every provider path runs before saving a reply: it must have
// produced output (assertGenerationProducedOutput), unless it opened an MCP App view (ADR 0x042).
// A server that shows the person a form tells the model to wait silently, and failing that turn
// would throw the form away. No response at all is a failure either way.
func (a *Agent) assertTurnAnswered(providerName string, chatCtx *chatContext, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment) error {
	if result != nil && openedMCPApp(toolCalls) {
		return nil
	}
	return a.assertGenerationProducedOutput(providerName, chatCtx, result, generatedAttachments)
}

// assertGenerationProducedOutput rejects a turn that completed without producing
// anything to show the user.
//
// A model call can return cleanly — no transport error, no API error, a well-formed
// response object — and still carry no assistant text: a stream that closes after
// message_start without emitting content blocks, a response truncated before any text
// was written, or content in a block shape the provider extractor does not recognise.
// Persisting that as an ordinary assistant message produces a turn that *looks* answered
// while being empty, which is strictly worse than a visible failure: the user sees
// nothing and no error, retry state is never offered, and the blank row is then dropped
// from history reconstruction on the next turn (AppendHistoryTurn skips empty content),
// so the fault leaves no trace in the rebuilt context either.
//
// Returning an error here routes the turn through the normal failure path, which marks
// the job failed and sets last_error_message on the user's message.
//
// Attachment-only turns are legitimate: an image ritual can answer with a generated
// image and no prose, so a turn with attachments is never treated as empty. A file the model
// only fetched to look at (ContextOnly) is not something it produced, so it does not count.
func (a *Agent) assertGenerationProducedOutput(providerName string, chatCtx *chatContext, result *provider.GenerateResponse, generatedAttachments []*models.FileAttachment) error {
	if result == nil {
		return fmt.Errorf("%s generation returned no response", providerName)
	}
	if strings.TrimSpace(result.Text) != "" {
		return nil
	}
	for _, att := range generatedAttachments {
		if att != nil && !att.ContextOnly {
			return nil
		}
	}

	stopReason := strings.TrimSpace(result.StopReason)
	if stopReason == "" {
		stopReason = "unreported"
	}

	fields := []zap.Field{
		zap.String("provider", providerName),
		zap.String("stop_reason", stopReason),
		zap.String("response_id", result.ID),
		zap.Int64("input_tokens", result.InputTokens),
		zap.Int64("output_tokens", result.OutputTokens),
	}
	if chatCtx != nil {
		fields = append(fields,
			zap.String("model", chatCtx.model),
			zap.String("model_provider", chatCtx.modelProvider),
			zap.Int("memories_count", len(chatCtx.memories)),
		)
		if chatCtx.chat != nil {
			fields = append(fields,
				zap.String("chat_id", chatCtx.chat.ID.String()),
				zap.String("user_id", chatCtx.chat.UserID.String()),
			)
		}
	}
	// output_tokens is the field that separates the two causes: non-zero means the model
	// generated text that extraction dropped; zero means nothing came back at all.
	a.logger.Error("model returned an empty response; failing the turn instead of persisting a blank assistant message", fields...)

	// A max-tokens truncation is a distinct, common cause with a distinct remedy, so it
	// gets its own user-facing message instead of the generic "empty response" dump. It
	// happens when the whole output budget is spent on non-text content — extended
	// reasoning or a long/partial tool call — and generation is cut off before any reply
	// text is emitted. There is nothing to clip (no text block was produced), and the
	// budget is a fixed cap, not a setting that can "truncate instead of fail". The
	// always-on reasoning providers (z.ai GLM, MiMo) have already retried the call once
	// with reasoning cut back before reaching here; a manual retry usually succeeds
	// because the tool-use path shortens.
	if isTruncationStopReason(stopReason) {
		return fmt.Errorf("%s response was cut off at the length limit before any reply text was produced "+
			"(the turn used its entire %d-token output budget on tool use or reasoning); please try again",
			providerName, result.OutputTokens)
	}

	return fmt.Errorf("%s model returned an empty response (stop_reason=%s, output_tokens=%d)",
		providerName, stopReason, result.OutputTokens)
}

// isTruncationStopReason reports whether a provider's verbatim stop reason indicates
// the response was cut off at the output-token limit. Anthropic (and z.ai GLM, which
// rides the Anthropic path) report "max_tokens"; the OpenAI Responses API reports
// "max_output_tokens" via IncompleteDetails.Reason; Chat Completions providers (Xiaomi
// MiMo) report finish_reason "length". Kept provider-neutral so every empty-turn path
// surfaces the same clearer message.
func isTruncationStopReason(stopReason string) bool {
	switch strings.TrimSpace(stopReason) {
	case "max_tokens", "max_output_tokens", "length":
		return true
	default:
		return false
	}
}

// saveAgentResponse saves the agent's response message and tool calls using the
// provider-agnostic GenerateResponse. OpenAI-native attachment persistence is
// handled separately by the OpenAI adapter path.
// agentRun is the structured record of an Advanced turn (nil on Standard turns, whose reasoning is
// result.Reasoning).
// excludeFromMemory flags the reply of a turn kept out of memory (chatContext.memorySaveOff).
// A generated file that cannot be stored does not fail the turn, whose text is already saved: the
// reply is given a note about it instead (noteUnsavedFiles).
func (a *Agent) saveAgentResponse(ctx context.Context, userID, chatID uuid.UUID, result *provider.GenerateResponse, toolCalls []*models.ToolCall, generatedAttachments []*models.FileAttachment, generationModel string, generationPersonality string, generationMoodID *uuid.UUID, agentRun *models.AgentRun, excludeFromMemory bool) (*models.ChatMessage, error) {
	agentMessage, err := a.ds.CreateChatMessage(ctx, userID, models.ChatMessage{
		ChatID:           chatID,
		Message:          result.Text,
		FinalRoundOffset: result.FinalRoundStart,
		// Standard turns only: an Advanced run's earlier steps end in answers of their own.
		PreambleCommentary: result.PreambleCommentary && agentRun == nil,
		Origin:             models.MessageOriginAssistant,
		ResponseID:         &result.ID,
		Tokens:             result.OutputTokens,
		ModelReasoning:     nonEmptyStringPtr(result.Reasoning),
		AgentRun:           agentRun,
		// A scheduled run's reply records its job (ADR 0x040); nil on every other turn.
		JobRun:                models.JobRunFromContext(ctx),
		GenerationModel:       generationModel,
		GenerationPersonality: generationPersonality,
		GenerationMoodID:      generationMoodID,
		ToolCalls:             toolCalls,
		// The comments the reply made on the user's files, shown as links (ADR 0x046).
		CommentRefs:       tools.CommentRefsFromCalls(toolCalls),
		ExcludeFromMemory: excludeFromMemory,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create chat message: %w", err)
	}

	// The reply is in the thread from here on, so its files are saved even if the turn is stopped.
	ctx = context.WithoutCancel(ctx)
	a.saveTurnFiles(ctx, userID, agentMessage, generatedAttachments)

	// Reload message so returned model includes attachments created post-save.
	if refreshed, err := a.ds.GetChatMessage(ctx, userID, agentMessage.ID); err == nil && refreshed != nil {
		agentMessage = refreshed
	} else if err != nil {
		a.logger.Error("failed to reload assistant message after saving attachments",
			zap.String("chat_message_id", agentMessage.ID.String()),
			zap.Error(err),
		)
	}

	return agentMessage, nil
}

// linkContextAttachment shows an existing file the model fetched to look at (ContextOnly) on the
// reply, as a reference row sharing the original's stored object rather than a fresh copy. A file
// fetched more than once in a turn is shown once. It is best effort: the reply stands without it,
// so a failure is logged and does not count against the turn's generated attachments.
func (a *Agent) linkContextAttachment(ctx context.Context, userID, replyID uuid.UUID, att *models.FileAttachment, shown map[uuid.UUID]bool) {
	if att.ID == uuid.Nil || shown[att.ID] {
		return
	}
	shown[att.ID] = true
	ref, err := a.ds.CreateContextReference(ctx, userID, att.ID, replyID)
	if err != nil {
		a.logger.Warn("failed to show a fetched file on the reply",
			zap.String("chat_message_id", replyID.String()),
			zap.String("source_attachment_id", att.ID.String()),
			zap.Error(err))
		return
	}
	if ref != nil && strings.HasPrefix(att.FileType, models.ImageMIMEPrefix) {
		// Thumbnails are stored per attachment id, so the reference needs its own.
		imageutil.CopyThumbnail(a.fileStore, a.logger, userID, att.ID, ref.ID)
	}
}

func (a *Agent) resolvePersonalityName(ctx context.Context, userID, personalityID uuid.UUID) string {
	if personalityID == uuid.Nil {
		return ""
	}
	personality, err := a.ds.GetPersonality(ctx, userID, personalityID)
	if err != nil || personality == nil {
		return ""
	}
	return strings.TrimSpace(personality.Name)
}

// isDefaultChatName reports whether name is still a client-supplied placeholder (current or legacy).
func isDefaultChatName(name string) bool {
	return name == defaultChatName || name == legacyDefaultChatName
}

// finalizeChat finalizes the chat by generating a name if needed and extracting memories
func (a *Agent) finalizeChat(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) {
	start := time.Now()
	defer func() {
		a.recordTurnStage(ctx, turnStagePostProcess, time.Since(start))
	}()
	// Generate chat name if it's still the default. A message with no text, such as an image
	// alone, leaves it for the next message that has some.
	if isDefaultChatName(chatCtx.chat.Name) && strings.TrimSpace(chatMessage.Message) != "" {
		doneChatName := a.timeTurnStage(ctx, turnStageChatName)
		nameCtx, cancelName := context.WithTimeout(ctx, chatNameTimeout)
		chatName, err := a.generateChatName(nameCtx, chatMessage.Message)
		cancelName()
		doneChatName()
		a.recordTurnUtility(ctx, userID, chatCtx.chat.ID, models.BackgroundStepChatName, err)
		if err != nil {
			a.logger.Error("failed to generate chat name", zap.Error(err))
		} else {
			// Write only the name, and only over the placeholder: the rest of chatCtx.chat is the
			// turn-start copy, and the user may have renamed the thread or changed its model or
			// personality while this reply generated (#347).
			renamed, err := a.ds.RenameChatIfNamed(ctx, userID, chatCtx.chat.ID, chatName, defaultChatName, legacyDefaultChatName)
			if err != nil {
				a.logger.Error("failed to update chat name", zap.Error(err))
			} else if renamed {
				chatCtx.chat.Name = chatName
			}
		}
	}

	// Perform any post-message processing (checkpointing, scratchpad updates, memory extraction, etc.)

	a.postMessageProcessing(ctx, userID, chatMessage, agentMessage, chatCtx, modelContext)
}

func isFirstCheckpoint(chatCtx *chatContext) bool {
	return chatCtx.chat.CheckpointSummary == ""
}

func maxTurnsBeforeCheckpoint(chatCtx *chatContext) int {
	if isFirstCheckpoint(chatCtx) {
		return checkpointMaxAssistantMessagesSinceStart
	}
	return checkpointMaxAssistantMessagesSinceSummary
}

// claimCheckpoint takes the chat's checkpoint claim for a due checkpoint, so only one runs per chat
// at a time. The next turn no longer waits for a running checkpoint, so its own end-of-turn check
// can fire while the pass is still going; it would summarize the same turns again and race the
// pass's writes. A turn that does not get the claim just carries on with the saved summary, and the
// check runs again at the end of the next turn. checkpointCount is the chat's count the decision used:
// a checkpoint that finished since the turn loaded the chat has moved it, and this turn's messages
// were not due after all. ok is false when the checkpoint must not run; call release when it is over.
func (a *Agent) claimCheckpoint(ctx context.Context, userID, chatID uuid.UUID, checkpointCount int, decision checkpointDecision) (release func(), ok bool) {
	claimedAt, claimed, err := a.ds.ClaimChatCheckpoint(ctx, userID, chatID, checkpointCount, checkpointClaimStaleAfter)
	if err != nil {
		a.logger.Warn("failed to claim the chat checkpoint; skipping it this turn",
			zap.String("chat_id", chatID.String()), zap.Error(err))
		return nil, false
	}
	if !claimed {
		a.metrics().Add(ctx, telemetry.ChatCheckpointsSkipped, 1, telemetry.AttrReason.String(decision.Trigger))
		a.logger.Info("another checkpoint is running or has finished since this turn started; skipping",
			zap.String("chat_id", chatID.String()), zap.String("reason", decision.Reason))
		return nil, false
	}
	return func() {
		// Detached: the turn's context may already be cancelled, and the claim must not outlive it.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTerminalPersistTimeout)
		defer cancel()
		_ = a.ds.ReleaseChatCheckpoint(releaseCtx, userID, chatID, claimedAt)
	}, true
}

// recordTurnUsage meters a turn whose reply is saved. Call it as soon as the reply is, before the
// expression pick, naming and checkpoint: those can take minutes, and a Stop or a shutdown during
// them must not lose the charge for work already done. For the same reason the record is written
// on a context that Stop does not cancel (metering.Meter.Record).
//
// When the generate_image tool is invoked during a chat or job turn, this records the LLM turn
// cost (chat_message / job_run) while generateImageTool separately records per-image
// image_generation events. Both charges are intentional: the LLM call that decided to use the
// tool has its own cost, and each generated image is an additional billable action.
func (a *Agent) recordTurnUsage(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, actionType string, qd metering.Decision) {
	recordCtx := context.WithoutCancel(ctx)
	// Link this turn's primary metered event to the assistant message that owns
	// its Context X-ray, so an implementation can surface the turn's cost on the
	// X-ray later. Empty when the turn produced no assistant message.
	var messageID string
	if agentMessage != nil {
		messageID = agentMessage.ID.String()
	}
	a.meter.Record(recordCtx, qd, withTurnSettingsUsage(chatCtx, metering.Usage{
		UserID:     userID,
		ActionType: actionType,
		Model:      chatCtx.model,
		ChatID:     chatMessage.ChatID.String(),
		Tokens:     chatMessage.Tokens,
		MessageID:  messageID,
		Source:     metering.TurnSourceFromContext(ctx),
		OwnKey:     a.ownKey(chatCtx.connection),
	}))

	if usage, ok := a.webSearchUsage(userID, chatMessage.ChatID, chatCtx, actionType); ok {
		a.meter.Record(recordCtx, qd, usage)
	}
}

// postMessageProcessing runs the turn's checkpoint (summary, scratchpad, memories) when one is due.
func (a *Agent) postMessageProcessing(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, modelContext *provider.ModelContext) {
	// Mock/local mode: checkpoint summarization requires provider calls (summary
	// inference, scratchpad/memory archival), so compaction is intentionally
	// skipped rather than allowed to hit the deny transport mid-checkpoint.
	if a.nonVendorLLM() {
		a.logger.Debug("mock/local mode: skipping checkpoint evaluation", zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	if chatCtx.historyUnread {
		a.logger.Warn("skipping the checkpoint check: this turn could not read its history",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	assistantMessageCount, err := a.ds.GetChatMessageCount(ctx, userID, chatMessage.ChatID, models.MessageOriginFilterAssistant)
	if err != nil {
		a.logger.Error("failed to get assistant message count", zap.Error(err))
		return
	}

	// Token-based heuristics: chatMessage.Tokens holds the last call's input token usage.
	lastInputTokens := int(chatMessage.Tokens)

	estimatedContextTokens := 0
	if n, err := a.OpenAIProvider.CountTokens(chatCtx.chat.CheckpointSummary); err == nil {
		estimatedContextTokens += n
	}
	if n, err := a.OpenAIProvider.CountTokens(chatCtx.chat.Scratchpad); err == nil {
		estimatedContextTokens += n
	}
	budget := resolveTurnContextBudget(chatCtx)
	decision := decideCheckpoint(checkpointPolicy{
		MinAssistantMessagesSinceCheckpoint: maxTurnsBeforeCheckpoint(chatCtx),
		MaxLastInputTokens:                  budget.MaxLastInputTokens,
		MaxEstimatedContextTokens:           budget.MaxEstimatedContextTokens,
		MinTurnsBetweenCheckpoints:          budget.MinTurnsBetweenCheckpoints,
	}, checkpointInputs{
		TotalAssistantMessages:          assistantMessageCount,
		CheckpointAssistantMessageCount: chatCtx.chat.CheckpointUserMessageCount, // Backward-compatible storage field; currently tracks checkpoint message count.
		LastInputTokens:                 lastInputTokens,
		EstimatedContextTokens:          estimatedContextTokens,
	})

	if !decision.ShouldCheckpoint {
		return
	}
	releaseCheckpoint, ok := a.claimCheckpoint(ctx, userID, chatMessage.ChatID, chatCtx.chat.CheckpointUserMessageCount, decision)
	if !ok {
		return
	}
	defer releaseCheckpoint()
	a.metrics().Add(ctx, telemetry.ChatCheckpoints, 1, telemetry.AttrReason.String(decision.Trigger))
	a.metrics().Record(ctx, telemetry.ChatCheckpointContextTokens, float64(estimatedContextTokens))
	a.metrics().Record(ctx, telemetry.ChatCheckpointMessages, float64(chatCtx.chat.CheckpointUserMessageCount))
	a.logger.Debug("checkpointing chat",
		zap.String("chat_id", chatMessage.ChatID.String()),
		zap.String("reason", decision.Reason),
		zap.String("user", userID.String()),
		zap.Int("assistant_messages_since_checkpoint", decision.AssistantMessagesSinceCheck),
		zap.Int("assistant_message_count", assistantMessageCount),
		zap.Int("last_input_tokens", lastInputTokens),
		zap.Int("estimated_context_tokens", estimatedContextTokens),
	)
	// The checkpoint is bounded: a provider that hangs costs this checkpoint (and the claim above),
	// which the next one redoes, not the thread.
	checkpointCtx, cancelCheckpoint := context.WithTimeout(ctx, checkpointTimeout)
	defer cancelCheckpoint()
	// Only genuine OpenAI (Responses API) chats can thread checkpoints off a
	// PreviousResponseID. Every other chat (Anthropic, z.ai, Gemini, a connection
	// model) rebuilds context from the DB via the "Claude" checkpoint path. Both paths
	// run their scratchpad, memory and summary steps on the memory role's model.
	// A connection model rebuilds from the DB too: no connection returns an
	// OpenAI response id to chain off.
	//
	// The memory model is resolved once and pinned for the whole checkpoint. Its steps would
	// otherwise each resolve it again, and a choice saved mid-checkpoint, or a settings read
	// that failed only the first time, would send a step that continues the stored response
	// to a model that can't. It is resolved inside the run, so a fallback becomes its notice.
	a.withBackgroundNotices(checkpointCtx, userID, chatMessage.ChatID, func(checkpointCtx context.Context) {
		memory, err := a.utilityTargetFor(checkpointCtx, provider.UtilityRoleMemory)
		if err != nil {
			// Every step runs on the memory role's model: with none to use, none runs, and each
			// says why (or, for a role switched off, clears what it said before).
			a.logCheckpointSkipped(chatMessage.ChatID, err)
			run := backgroundRunFrom(checkpointCtx)
			for _, step := range checkpointNoticeSteps(chatCtx.chat) {
				run.step(step, err)
			}
			return
		}
		checkpointCtx = withUtilityTarget(checkpointCtx, provider.UtilityRoleMemory, memory)
		if !checkpointChainsResponses(chatCtx, memory) {
			a.runCheckpointClaude(checkpointCtx, userID, chatMessage, agentMessage, chatCtx, assistantMessageCount, modelContext, decision.Reason)
		} else {
			a.runCheckpointOpenAI(checkpointCtx, userID, chatMessage, agentMessage, chatCtx, assistantMessageCount, modelContext, decision.Reason)
		}
	})
	if errors.Is(checkpointCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		a.logger.Warn("checkpoint ran out of time; the next checkpoint will retry it",
			zap.String("chat_id", chatMessage.ChatID.String()),
			zap.Duration("budget", checkpointTimeout))
	}
}

// checkpointNoticeSteps are the steps a checkpoint on chat would run with a memory model, so a
// skipped checkpoint leaves notices only for steps whose later success can clear them.
func checkpointNoticeSteps(chat *models.Chat) []models.BackgroundStep {
	steps := []models.BackgroundStep{models.BackgroundStepSummary}
	runScratchpad, _ := checkpointSteps(chat, false)
	if runScratchpad {
		steps = append(steps, models.BackgroundStepScratchpad)
	}
	if _, runExtraction := checkpointSteps(chat, runScratchpad); runExtraction {
		steps = append(steps, models.BackgroundStepMemory)
	}
	return steps
}

// logCheckpointSkipped logs a checkpoint that can't run because its memory model can't be
// resolved: quietly when the role is switched off, which the account chose.
func (a *Agent) logCheckpointSkipped(chatID uuid.UUID, err error) {
	if errors.Is(err, ErrUtilityRoleOff) {
		a.logger.Debug("checkpoint skipped: the memory role is switched off", zap.String("chat_id", chatID.String()))
		return
	}
	a.logger.Warn("checkpoint skipped: no memory model to run it on",
		zap.String("chat_id", chatID.String()), zap.Error(err))
}

// checkpointRebuildsFromDB reports whether a chat's checkpoint rebuilds its
// context from the DB (the "Claude" path) rather than chaining off an OpenAI
// Responses id: every chat but one on OpenAI's own Responses API, and every turn that carried
// pre/post context (models.TurnOptions), whatever its model. That turn's response chain holds the
// caller's context in its input, so chaining off it would let the scratchpad, memories and summary
// see it; the rebuild reads the context with the turn's context stripped. A later turn without
// context chains safely: each turn's Responses input is built afresh from the DB (the adapter
// chains previous_response_id only across one turn's own tool rounds), so its chain never reaches
// an earlier turn's response.
func checkpointRebuildsFromDB(chatCtx *chatContext) bool {
	return chatCtx.turnOptions.HasContext() ||
		chatCtx.connection != nil ||
		models.UsesAnthropicMessagesAPI(chatCtx.modelProvider, chatCtx.model) ||
		models.UsesOpenAIChatCompletionsAPI(chatCtx.modelProvider, chatCtx.model)
}

// runCheckpointOpenAI performs the scratchpad → memory → summary checkpoint sequence for
// OpenAI-model chats using PreviousResponseID threading off the last agent response.
func (a *Agent) runCheckpointOpenAI(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, assistantMessageCount int, inferenceModelContext *provider.ModelContext, reason string) {
	// OpenAI checkpointing relies on PreviousResponseID chaining.
	if agentMessage == nil || agentMessage.ResponseID == nil || strings.TrimSpace(*agentMessage.ResponseID) == "" {
		a.logger.Error("cannot checkpoint OpenAI without a non-empty PreviousResponseID",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}

	// 1) Scratchpad generation
	var newScratchpadContent, oldScratchpadContent string
	var newScratchpadResponseID *string
	hasScratchpad := false
	// A sandboxed chat updates its own sandbox scratchpad, never the personality-wide one; if that
	// fails, memory extraction still runs, off the turn's own response (see checkpointSteps).
	sandboxed := chatCtx.chat.IsSandboxed()
	if runScratchpad, _ := checkpointSteps(chatCtx.chat, false); runScratchpad {
		doneScratchpad := a.timeTurnStage(ctx, turnStageCheckpointScratchpad)
		newScratchpad, err := a.updateScratchpad(ctx, userID, agentMessage.ResponseID, chatCtx)
		doneScratchpad()
		backgroundRunFrom(ctx).step(models.BackgroundStepScratchpad, err)
		if err != nil {
			a.logger.Error("failed to update scratchpad during checkpoint", zap.Error(err))
		} else {
			newScratchpadContent = newScratchpad.Content
			oldScratchpadContent = newScratchpad.Previous
			newScratchpadResponseID = newScratchpad.ResponseID
			hasScratchpad = true
		}
	}

	// Open the compaction audit record now that the new scratchpad exists but BEFORE memory
	// extraction, so every merge/link/create event groups under this compaction.
	compactionEventID := a.beginCompactionEvent(ctx, userID, chatCtx, inferenceModelContext, chatMessage.ChatID, "OpenAI", reason, agentMessage.ID, oldScratchpadContent, newScratchpadContent, hasScratchpad, agentMessage.ToolCalls)

	// 2) Memory extraction — hangs off the scratchpad response so the model sees the scratchpad
	// delta (old vs new) without advancing the user thread pointer. If scratchpad generation
	// failed, intentionally defer both extraction and roll-forward dedupe to the next checkpoint:
	// compaction requires that delta, and a later checkpoint safely retries it.
	if sandboxed && !hasScratchpad {
		newScratchpadResponseID = agentMessage.ResponseID
	}
	if _, runExtraction := checkpointSteps(chatCtx.chat, hasScratchpad); runExtraction && a.checkpointMayExtractMemories(chatCtx, chatMessage.ChatID) {
		doneMemory := a.timeTurnStage(ctx, turnStageCheckpointMemory)
		err := a.extractMemoriesWithScratchpadDelta(ctx, userID, chatMessage.ChatID, newScratchpadResponseID, inferenceModelContext, chatCtx, compactionEventID)
		doneMemory()
		backgroundRunFrom(ctx).step(models.BackgroundStepMemory, err)
	}

	// 3) Conversation summarization
	doneSummary := a.timeTurnStage(ctx, turnStageCheckpointSummary)
	summary, err := a.summarizeConversationForCheckpoint(ctx, userID, chatCtx, checkpointSummarySource{
		PreviousResponseID: agentMessage.ResponseID,
	})
	doneSummary()
	backgroundRunFrom(ctx).step(models.BackgroundStepSummary, err)
	if err != nil {
		a.logger.Error("failed to summarize conversation for checkpoint", zap.Error(err))
		return
	}

	donePersist := a.timeTurnStage(ctx, turnStageCheckpointPersist)
	if a.persistCheckpointSummary(ctx, userID, chatMessage.ChatID, summary, assistantMessageCount, "OpenAI", chatMessage, agentMessage) {
		a.finishCompactionEvent(ctx, userID, compactionEventID, summary)
		a.unloadToolsUnusedInSegment(ctx, userID, chatMessage.ChatID, checkpointSegmentStart(chatCtx))
	}
	donePersist()
}

// runCheckpointClaude performs the scratchpad → memory → summary checkpoint sequence for
// every chat that can't chain off an OpenAI response ("Claude" is historical) by rebuilding
// conversation context from the DB (no PreviousResponseID).
func (a *Agent) runCheckpointClaude(ctx context.Context, userID uuid.UUID, chatMessage, agentMessage *models.ChatMessage, chatCtx *chatContext, assistantMessageCount int, modelContext *provider.ModelContext, reason string) {
	if agentMessage == nil {
		a.logger.Warn("skipping Claude checkpoint: assistant message is nil",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}
	if modelContext == nil {
		a.logger.Error("skipping Claude checkpoint: model context is nil",
			zap.String("chat_id", chatMessage.ChatID.String()))
		return
	}
	// 1) Scratchpad generation.
	//
	// The scratchpad and memory steps mutate the ModelContext they are given
	// (updateScratchpadClaude appends the scratchpad-update *prompt* turn, and the
	// memory step appends the scratchpad content + extraction prompt). Those
	// instruction turns were found to confuse the summarizer into writing about the
	// scratchpad instead of the conversation. So run the scratchpad → memory steps on
	// a clone and keep the original modelContext pristine for the summarizer (step 3).
	// Inference modelContext predates the assistant reply; include it so scratchpad/memory
	// match what OpenAI sees via PreviousResponseID on the same turn.
	archivalCtx := checkpointArchivalContext(modelContext, agentMessage.Message)
	var newScratchpadContent, oldScratchpadContent string
	hasScratchpad := false
	var scratchpadCtx *provider.ModelContext
	runScratchpad, _ := checkpointSteps(chatCtx.chat, false)
	if runScratchpad || chatCtx.chat.IsSandboxed() {
		// Sandboxed chats extract memories from this context even when their scratchpad step fails.
		scratchpadCtx = archivalCtx.Clone()
	}
	if runScratchpad {
		doneScratchpad := a.timeTurnStage(ctx, turnStageCheckpointScratchpad)
		newScratchpad, err := a.updateScratchpadClaude(ctx, userID, chatCtx, scratchpadCtx)
		doneScratchpad()
		backgroundRunFrom(ctx).step(models.BackgroundStepScratchpad, err)
		if err != nil {
			a.logger.Error("failed to update scratchpad during Claude checkpoint", zap.Error(err))
		} else {
			newScratchpadContent = newScratchpad.Content
			oldScratchpadContent = newScratchpad.Previous
			hasScratchpad = true
			scratchpadCtx.Append(provider.SegmentKindScratchpad, provider.RoleDeveloper, newScratchpad.Content, false)
		}
	}

	// Open the compaction audit record before memory extraction so merge events group under it.
	compactionEventID := a.beginCompactionEvent(ctx, userID, chatCtx, modelContext, chatMessage.ChatID, "Claude", reason, agentMessage.ID, oldScratchpadContent, newScratchpadContent, hasScratchpad, agentMessage.ToolCalls)

	// 2) Memory extraction — old scratchpad is chatCtx.chat.Scratchpad (pre-turn value); new
	// scratchpad is the just-generated content. If scratchpad generation failed, intentionally
	// defer both extraction and roll-forward dedupe to the next checkpoint: compaction requires
	// that delta, and a later checkpoint safely retries it.
	if _, runExtraction := checkpointSteps(chatCtx.chat, hasScratchpad); runExtraction && a.checkpointMayExtractMemories(chatCtx, chatMessage.ChatID) {
		doneMemory := a.timeTurnStage(ctx, turnStageCheckpointMemory)
		err := a.extractMemoriesWithScratchpadDeltaClaude(ctx, userID, chatMessage.ChatID, scratchpadCtx, modelContext, chatCtx, compactionEventID)
		backgroundRunFrom(ctx).step(models.BackgroundStepMemory, err)
		if err != nil {
			a.logger.Error("failed to extract memories during Claude checkpoint", zap.Error(err))
		}
		doneMemory()
	}

	// 3) Conversation summarization — uses pristine inference modelContext plus the
	// assistant reply (explicit OpenAI input items; same prompt as the threaded path).
	doneSummary := a.timeTurnStage(ctx, turnStageCheckpointSummary)
	summary, err := a.summarizeConversationForCheckpoint(ctx, userID, chatCtx, checkpointSummarySource{
		ModelContext:   modelContext,
		AssistantReply: agentMessage.Message,
	})
	doneSummary()
	backgroundRunFrom(ctx).step(models.BackgroundStepSummary, err)
	if err != nil {
		a.logger.Error("failed to summarize conversation for Claude checkpoint", zap.Error(err))
		return
	}

	donePersist := a.timeTurnStage(ctx, turnStageCheckpointPersist)
	if a.persistCheckpointSummary(ctx, userID, chatMessage.ChatID, summary, assistantMessageCount, "Claude", chatMessage, agentMessage) {
		a.finishCompactionEvent(ctx, userID, compactionEventID, summary)
		a.unloadToolsUnusedInSegment(ctx, userID, chatMessage.ChatID, checkpointSegmentStart(chatCtx))
	}
	donePersist()
}

// persistCheckpointSummary writes the live checkpoint state for the turn userMsg -> agentMsg (either
// may be nil). It returns false only when that authoritative chat write fails; best-effort
// summary-memory failures do not prevent the checkpoint from completing.
func (a *Agent) persistCheckpointSummary(ctx context.Context, userID, chatID uuid.UUID, summary string, assistantMessageCount int, providerName string, userMsg, agentMsg *models.ChatMessage) bool {
	assistantMessageID := uuid.Nil
	if agentMsg != nil {
		assistantMessageID = agentMsg.ID
	}
	if a.memoryTool != nil {
		embeddingVector, err := a.memoryTool.CreateEmbedding(ctx, summary)
		if err != nil {
			a.logger.Error("failed to create summary memory embedding",
				zap.String("provider", providerName),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		} else if err := a.ds.UpsertChatSummaryMemory(ctx, userID, chatID, summary, embeddingVector); err != nil {
			a.logger.Error("failed to upsert checkpoint summary memory",
				zap.String("provider", providerName),
				zap.String("chat_id", chatID.String()),
				zap.Error(err))
		}
	}

	// Preserve the legacy checkpoint column and clear response_id atomically so
	// conversation continuity survives summary-memory write failures.
	windowStart := a.checkpointWindowStart(ctx, userID, chatID, userMsg, agentMsg)
	if err := a.ds.UpdateChatCheckpointStateAndClearResponseID(ctx, userID, chatID, summary, assistantMessageCount, windowStart); err != nil {
		a.logger.Error("failed to persist chat checkpoint state and clear response id after checkpoint",
			zap.String("provider", providerName),
			zap.String("chat_id", chatID.String()),
			zap.Error(err))
		return false
	}
	if assistantMessageID != uuid.Nil {
		if err := a.ds.SetChatMessageCheckpointCompletedAt(ctx, userID, assistantMessageID, time.Now().UTC()); err != nil {
			a.logger.Warn("failed to set checkpoint_completed_at on assistant message",
				zap.String("message_id", assistantMessageID.String()),
				zap.Error(err))
		}
	}
	return true
}

// checkpointWindowStart returns where the chat's live history window starts after a checkpoint of
// the turn userMsg -> agentMsg. It is stored as last_checkpoint_at, and history loads the messages
// sent at or after it. The summary covers the conversation up to and including agentMsg, so the
// window starts just after the reply, not when the checkpoint finished. A message sent while the
// checkpoint ran (the next user message, queued behind this turn) then stays in history instead of
// hiding behind a summary that never saw it (#268).
//
// A message saved during the turn itself, other than the reply, was not seen by the summary either
// (it arrived mid-inference, from a webhook or a second tab). Then the window starts just before the
// turn's user message, so that message and the whole turn stay live together. With no reply time to
// go on it falls back to now, the old cursor; a failed lookup is logged and treated as no such
// message.
func (a *Agent) checkpointWindowStart(ctx context.Context, userID, chatID uuid.UUID, userMsg, agentMsg *models.ChatMessage) time.Time {
	if agentMsg == nil || agentMsg.SentAt.IsZero() {
		return time.Now()
	}
	if userMsg == nil || userMsg.SentAt.IsZero() || a.ds == nil {
		return checkpointWindowStartAfter(time.Time{}, agentMsg.SentAt, nil)
	}
	firstOther, err := a.ds.FirstChatMessageSentAtSince(ctx, userID, chatID, userMsg.SentAt, userMsg.ID, agentMsg.ID)
	if err != nil {
		a.logger.Warn("checkpoint: failed to look for messages the summary did not see; starting the window after the reply",
			zap.String("chat_id", chatID.String()), zap.Error(err))
		firstOther = nil
	}
	return checkpointWindowStartAfter(userMsg.SentAt, agentMsg.SentAt, firstOther)
}

// checkpointWindowStartAfter is checkpointWindowStart's rule, one microsecond (the database's
// precision) either side: just after the reply, or, when another message (firstOther, the earliest
// sent at or after the user message) came before the reply, just before the user message.
func checkpointWindowStartAfter(userSentAt, replySentAt time.Time, firstOther *time.Time) time.Time {
	afterReply := replySentAt.Add(time.Microsecond)
	if firstOther != nil && firstOther.Before(afterReply) && !userSentAt.IsZero() {
		return userSentAt.Add(-time.Microsecond)
	}
	return afterReply
}

// setJobStatusFailedWithPartial preserves already-streamed text before marking a chat turn
// failed. The user message keeps the failure banner; the partial assistant message remains
// readable rather than disappearing with the draft buffer. It returns the partial's id, or nil
// when there was nothing to keep.
func (a *Agent) setJobStatusFailedWithPartial(
	ctx context.Context,
	chatJob *models.Job,
	userMessage *models.ChatMessage,
	chatCtx *chatContext,
	cause error,
) *uuid.UUID {
	if chatJob == nil {
		a.logger.Error("cannot persist failed chat job with partial response: job is nil", zap.Error(cause))
		return nil
	}
	if cause == nil {
		a.logger.Error("cannot persist failed chat job with partial response: cause is nil",
			zap.String("job_id", chatJob.ID.String()))
		return nil
	}
	if userMessage == nil {
		a.logger.Warn("cannot preserve streamed response without the triggering user message",
			zap.String("job_id", chatJob.ID.String()))
		a.setJobStatusFailed(ctx, chatJob, cause)
		return nil
	}

	generationModel := ""
	generationPersonality := ""
	var moodID *uuid.UUID
	if chatCtx != nil {
		generationModel = chatCtx.model
		moodID = activeMoodID(chatCtx.activeMood)
		if chatCtx.chat != nil {
			generationPersonality = a.resolvePersonalityName(ctx, chatJob.UserID, chatCtx.chat.PersonalityID)
		}
	}
	failureMessage := strings.TrimSpace(providerkeys.FailureText(cause))
	updated, resultID, err := a.ds.FinalizeFailedChatJobWithPartial(
		ctx,
		chatJob.UserID,
		chatJob.ID,
		userMessage.ChatID,
		generationModel,
		generationPersonality,
		failureMessage,
		failureCode(cause),
		moodID,
	)
	if err != nil {
		a.logger.Error("failed to persist failed chat job with partial response", zap.Error(err))
		a.setJobStatusFailed(ctx, chatJob, cause)
		return nil
	}
	*chatJob = *updated
	if failureMessage == "" {
		return resultID
	}
	if err := a.ds.SetChatMessageLastError(ctx, chatJob.UserID, userMessage.ID, &failureMessage, failureCode(cause)); err != nil {
		a.logger.Warn("failed to set user message last_error_message for failed job", zap.Error(err))
	}
	return resultID
}

func (a *Agent) setJobStatusFailed(ctx context.Context, chatJob *models.Job, cause error) {
	if chatJob == nil {
		return
	}
	toSave := *chatJob
	toSave.Status = models.JobStatusFailed
	toSave.Error = providerkeys.FailureText(cause)
	toSave.ErrorCode = failureCode(cause)
	updated, uerr := a.ds.UpdateJob(ctx, chatJob.UserID, toSave)
	if uerr != nil {
		a.logger.Error("failed to update job", zap.Error(uerr))
		return
	}
	if cerr := a.ds.ClearJobDraftDeltas(ctx, chatJob.UserID, chatJob.ID); cerr != nil {
		a.logger.Warn("failed to clear job draft deltas on failed job", zap.Error(cerr))
	} else {
		updated = draftCleared(updated)
	}
	*chatJob = *updated

	if chatJob.JobType != JobTypeChatMessage || cause == nil {
		return
	}
	ref := strings.TrimSpace(chatJob.Reference)
	if ref == "" {
		return
	}
	userMsgID, perr := uuid.Parse(ref)
	if perr != nil {
		return
	}
	errText := strings.TrimSpace(providerkeys.FailureText(cause))
	if errText == "" {
		return
	}
	if serr := a.ds.SetChatMessageLastError(ctx, chatJob.UserID, userMsgID, &errText, failureCode(cause)); serr != nil {
		a.logger.Warn("failed to set user message last_error_message for failed job", zap.Error(serr))
	}
}

func (a *Agent) setJobStatusCancelledWithPartial(ctx context.Context, chatJob *models.Job, userMessage *models.ChatMessage, chatCtx *chatContext) (*uuid.UUID, error) {
	if chatJob == nil || userMessage == nil {
		return nil, nil
	}
	generationPersonality := ""
	generationModel := ""
	var moodID *uuid.UUID
	if chatCtx != nil {
		generationPersonality = a.resolvePersonalityName(ctx, chatJob.UserID, chatCtx.chat.PersonalityID)
		generationModel = chatCtx.model
		moodID = activeMoodID(chatCtx.activeMood)
	}
	updated, resultID, finalizeErr := a.ds.FinalizeCancelledChatJobWithPartial(
		ctx,
		chatJob.UserID,
		chatJob.ID,
		userMessage.ChatID,
		generationModel,
		generationPersonality,
		moodID,
	)
	if finalizeErr != nil {
		return nil, finalizeErr
	}
	*chatJob = *updated
	return resultID, nil
}

func estimateOpenAICancelUsage(modelContext *provider.ModelContext, partialOutputText string, counter *provider.TokenCounter) (inputTokens int64, outputTokens int64, ok bool) {
	if modelContext == nil || counter == nil {
		return 0, 0, false
	}
	segmentEstimates := modelContext.EstimatedTokensBySegment(counter)
	var inputEstimate int64
	for _, n := range segmentEstimates {
		if n > 0 {
			inputEstimate += int64(n)
		}
	}
	if inputEstimate <= 0 {
		return 0, 0, false
	}
	var outputEstimate int64
	if n, err := counter.CountTokens(partialOutputText); err == nil && n > 0 {
		outputEstimate = int64(n)
	}
	return inputEstimate, outputEstimate, true
}

const (
	// cancelUsageLocalEstimate is the token_source of a stopped call whose tokens are counted here,
	// because the provider reported none.
	cancelUsageLocalEstimate = "openai_local_estimate"
	// cancelUsageEarlierCall is the token_source of a stopped call whose input is taken from an
	// earlier call of the turn (minNextCallInput).
	cancelUsageEarlierCall = "earlier_call_input"
)

// minNextCallInput is the least input the turn's next model call can have: every call sends the
// input of the one before it again, with what has happened since. The first call after an Advanced
// run compacted its context starts from the turn's original context instead, which is what the
// turn's first call sent. 0 when no call has finished.
func (c *chatContext) minNextCallInput() int64 {
	n := len(c.calls)
	switch {
	case n == 0:
		return 0
	case n == c.compactedAt:
		return c.calls[0].InputTokens
	default:
		return c.calls[n-1].InputTokens
	}
}

func cancelledInputTokensForBilling(
	err error,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	partialOutputText string,
	counter *provider.TokenCounter,
) (tokens int64, source string, outputTokens int64, outputKnown bool, providerUsageAvailable bool) {
	const fallbackInputTokens int64 = 1
	usage, ok := provider.ExtractCancelUsage(err)
	if ok && usage.InputTokens > 0 {
		return usage.InputTokens, usage.Source, usage.OutputTokens, true, usage.Available
	}
	if chatCtx != nil && !models.IsAnthropicModel(chatCtx.modelProvider, chatCtx.model) {
		if in, out, estimated := estimateOpenAICancelUsage(modelContext, partialOutputText, counter); estimated {
			return in, cancelUsageLocalEstimate, out, true, false
		}
	}
	if ok && usage.Source != "" {
		source = usage.Source
	} else {
		source = "fallback_min_1"
	}
	return fallbackInputTokens, source, 0, false, false
}

func (a *Agent) recordCancelledChatUsage(
	ctx context.Context,
	chatJob *models.Job,
	userMessage *models.ChatMessage,
	chatCtx *chatContext,
	modelContext *provider.ModelContext,
	qd metering.Decision,
	cause error,
	partialAssistantID *uuid.UUID,
) {
	if chatJob == nil || userMessage == nil || chatCtx == nil {
		return
	}
	var partialMsg *models.ChatMessage
	partialText := ""
	if partialAssistantID != nil && *partialAssistantID != uuid.Nil {
		msg, err := a.ds.GetChatMessage(ctx, chatJob.UserID, *partialAssistantID)
		if err != nil {
			a.logger.Warn("failed to load cancelled partial assistant message for billing estimate",
				zap.String("message_id", partialAssistantID.String()),
				zap.Error(err))
		} else {
			partialMsg = msg
			if msg.Message != partialTurnFilesMessage && msg.Message != datastore.PartialAgentRunMessage {
				// Those two are the app's words, not output of the model.
				partialText = msg.Message
			}
		}
	}
	inputTokens, tokenSource, outputTokens, outputKnown, providerUsageAvailable := cancelledInputTokensForBilling(
		cause,
		chatCtx,
		modelContext,
		partialText,
		a.tokenCounter,
	)
	outputEstimated := tokenSource == cancelUsageLocalEstimate
	if least := chatCtx.minNextCallInput(); chatCtx.callInFlight && !providerUsageAvailable && inputTokens < least {
		// The estimate counts only the turn's original context, without tool schemas and results,
		// and some providers have none at all.
		inputTokens, tokenSource = least, cancelUsageEarlierCall
	}
	metadata := map[string]interface{}{
		"cancelled":                true,
		"token_source":             tokenSource,
		"input_tokens":             inputTokens,
		"provider_usage_available": providerUsageAvailable,
	}
	if outputKnown {
		metadata["output_tokens"] = outputTokens
	}
	recordAction := models.ActionTypeChatMessage
	u := withTurnSettingsUsage(chatCtx, metering.Usage{
		UserID:     chatJob.UserID,
		ActionType: recordAction,
		Model:      chatCtx.model,
		ChatID:     userMessage.ChatID.String(),
		Tokens:     inputTokens,
		Source:     metering.TurnSourceFromContext(ctx),
		OwnKey:     a.ownKey(chatCtx.connection),
		Metadata:   metadata,
	})
	if chatCtx.callInFlight {
		// Adapters report only the calls that finished: add the one Stop cut short as an estimate.
		// There is none when Stop landed between calls.
		u.Tokens = inputTokens
		if chatCtx.callsReported {
			call := metering.CallUsage{Model: chatCtx.model, InputTokens: inputTokens}
			if outputKnown {
				call.OutputTokens = outputTokens
			}
			if outputEstimated {
				// Estimated from the whole partial: leave out what the finished calls wrote.
				if n, err := a.tokenCounter.CountTokens(chatCtx.textBeforeCall); err == nil {
					call.OutputTokens = max(0, call.OutputTokens-int64(n))
				}
			}
			u.Calls = append(u.Calls, call)
			metadata["in_flight_call_estimated"] = true
		}
	}
	a.meter.Record(ctx, qd, u)
	if !chatCtx.turnSettings.Advanced() {
		// An Advanced run's web searches were metered as it ended (settleUnfinishedAdvancedRun).
		if usage, ok := a.webSearchUsage(chatJob.UserID, userMessage.ChatID, chatCtx, recordAction); ok {
			a.meter.Record(ctx, qd, usage)
		}
	}
	if partialMsg == nil || !outputKnown {
		return
	}
	partialMsg.Tokens = outputTokens
	if _, err := a.ds.UpdateChatMessage(ctx, chatJob.UserID, *partialMsg); err != nil {
		a.logger.Warn("failed to update cancelled partial assistant output tokens",
			zap.String("message_id", partialMsg.ID.String()),
			zap.Error(err))
	}
}

// nonEmptyStringPtr returns a pointer to s, or nil when s is blank.
func nonEmptyStringPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

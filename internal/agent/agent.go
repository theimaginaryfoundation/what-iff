package agent

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/filechunker"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/websearch"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/filecomments"
	"github.com/theimaginaryfoundation/what-iff/internal/filesave"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/pushnotify"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"go.uber.org/zap"
)

// defaultModel our custom fine-tuned model
var defaultModel = func() string {
	if value := os.Getenv(defaultModelNameKey); value != "" {
		return value
	}
	return models.DefaultModelName
}()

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
	// MoonshotProvider is non-nil when MOONSHOT_API_KEY is configured.
	MoonshotProvider *provider.MoonshotProvider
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
	// MoonshotBaseURL overrides Moonshot's OpenAI-compatible base URL; optional.
	MoonshotBaseURL string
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

	if cfg.KeyResolver.Configured(models.ModelProviderMoonshot) {
		a.MoonshotProvider = provider.NewMoonshotProvider("", cfg.MoonshotBaseURL, tel, cfg.HTTPClient)
	} else {
		logger.Info("no Moonshot credential configured; Kimi models will be unavailable")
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

// ChunkPipeline returns the file chunk pipeline for asynchronous file processing.
func (a *Agent) ChunkPipeline() *filechunker.FileChunkPipeline { return a.chunkPipeline }

// FileStore returns the file store for S3 archival.
func (a *Agent) FileStore() storage.FileStore { return a.fileStore }

// DataStore returns the agent datastore for extension seams.
func (a *Agent) DataStore() *datastore.Datastore { return a.ds }

// Logger returns the agent logger for extension seams.
func (a *Agent) Logger() *zap.Logger { return a.logger }

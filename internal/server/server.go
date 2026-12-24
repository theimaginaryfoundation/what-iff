package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/internal/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/internal/accountkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/agent"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/embedding"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/mcpclient"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/agent/websearch"
	agentjobscheduler "github.com/theimaginaryfoundation/what-iff/internal/agentjobs/scheduler"
	"github.com/theimaginaryfoundation/what-iff/internal/buildinfo"
	"github.com/theimaginaryfoundation/what-iff/internal/database"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/email"
	"github.com/theimaginaryfoundation/what-iff/internal/exportlink"
	"github.com/theimaginaryfoundation/what-iff/internal/featuregate"
	accountdeletionhandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/accountdeletion"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/accountexport"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/agentjob"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/chat"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/fileattachment"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/handlerutils"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/health"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/imagegallery"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/job"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/mcpserver"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/memory"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/model"
	moodhandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/mood"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/personality"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/provideraccess"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/ritual"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/role"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/search"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/sharelink"
	speechhandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/speech"
	startershandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/starters"
	toolshandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/user"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/utilitymodel"
	versionhandler "github.com/theimaginaryfoundation/what-iff/internal/handlers/version"
	"github.com/theimaginaryfoundation/what-iff/internal/handlers/webhook"
	"github.com/theimaginaryfoundation/what-iff/internal/mcpoauth"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/middleware"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/netguard"
	"github.com/theimaginaryfoundation/what-iff/internal/onboarding"
	"github.com/theimaginaryfoundation/what-iff/internal/planlimits"
	"github.com/theimaginaryfoundation/what-iff/internal/plugins"
	"github.com/theimaginaryfoundation/what-iff/internal/providerconnections"
	"github.com/theimaginaryfoundation/what-iff/internal/providerkeys"
	"github.com/theimaginaryfoundation/what-iff/internal/pushnotify"
	"github.com/theimaginaryfoundation/what-iff/internal/reauth"
	"github.com/theimaginaryfoundation/what-iff/internal/signuprequest"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
	"github.com/theimaginaryfoundation/what-iff/internal/userhooks"

	"github.com/gorilla/mux"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gorilla/mux/otelmux"
	noopmetric "go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"
)

type Server struct {
	config    *Config
	logger    *zap.Logger
	telemetry *telemetry.Telemetry
	router    *mux.Router
	server    *http.Server
	db        *ent.Client
	sqlDB     *sql.DB

	agentJobScheduler       *agentjobscheduler.Manager
	agentJobSchedulerCancel context.CancelFunc

	// chatAgent runs chat turns; Shutdown finishes the turn jobs it still has in flight.
	chatAgent *agent.Agent

	// backgroundCtx is for work nobody is waiting on that can be done again (sweeps, account
	// exports and imports). It ends as soon as Shutdown begins.
	backgroundCtx    context.Context
	backgroundCancel context.CancelFunc
	// lifecycleCtx is for what turns and plugins do. It ends once the plugins have drained.
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc

	// drains end plugins' work in order at shutdown (plugins.Deps.OnShutdown).
	drains []func(context.Context)
	// waitForTransfers waits for the account exports and imports in flight, which stop when
	// backgroundCtx is cancelled and then record how they ended.
	waitForTransfers func(context.Context) error
	// oauthSweeperDone closes when the connector token refresh has stopped, after backgroundCtx ends.
	oauthSweeperDone chan struct{}
	// stopTokenRefreshes starts no more token refreshes of connectors, for a turn or the sweep, and
	// returns when the ones under way have ended.
	stopTokenRefreshes func(context.Context) error
}

func NewServer(config *Config, logger *zap.Logger, tel *telemetry.Telemetry, db *ent.Client, sqlDB *sql.DB) *Server {
	backgroundCtx, backgroundCancel := context.WithCancel(context.Background())
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	s := &Server{
		config:    config,
		logger:    logger,
		telemetry: tel,
		router:    mux.NewRouter(),
		db:        db,
		sqlDB:     sqlDB,

		backgroundCtx:    backgroundCtx,
		backgroundCancel: backgroundCancel,
		lifecycleCtx:     lifecycleCtx,
		lifecycleCancel:  lifecycleCancel,
	}

	s.setupMiddleware()
	s.setupRoutes()

	s.server = &http.Server{
		Addr:         fmt.Sprintf("%s:%s", config.Host, config.Port),
		Handler:      s.router,
		WriteTimeout: config.WriteTimeout,
		ReadTimeout:  config.ReadTimeout,
		IdleTimeout:  config.IdleTimeout,
	}

	return s
}

func (s *Server) setupMiddleware() {
	// otelmux normally emits three HTTP server histograms (request/response size + duration)
	// with the same label cardinality as our custom metric. We only need latency here;
	// use a noop MeterProvider for the middleware so traces stay on the real tracer
	// while metricsMiddleware remains the sole HTTP histogram source.
	s.router.Use(otelmux.Middleware("chat-api",
		otelmux.WithMeterProvider(noopmetric.NewMeterProvider()),
		otelmux.WithFilter(traced),
	))
	s.router.Use(s.metricsMiddleware)
	s.router.PathPrefix("/").Methods(http.MethodOptions).HandlerFunc(s.handlePreflight)
	s.router.Use(s.corsMiddleware)
	// mux runs router middleware only on a matched route, so an unmatched path (a route a plugin
	// switched off never registered, e.g. /api/buzz with the relay off) would answer without CORS
	// headers, and a cross-origin browser would see a network error instead of the 404 the web
	// app reads as "off".
	s.router.NotFoundHandler = s.corsMiddleware(http.NotFoundHandler())
	s.router.MethodNotAllowedHandler = s.corsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
}

func (s *Server) setupRoutes() {
	// Dependency metrics: ent query/mutation durations (registered before the client is shared)
	// and connection pool gauges.
	datastore.InstrumentEntClient(s.db, s.telemetry.Metrics)
	if _, err := database.RegisterPoolMetrics(s.telemetry.Metrics, s.sqlDB); err != nil {
		s.logger.Warn("failed to register database pool metrics", zap.Error(err))
	}

	// Create data providers
	dataStore, err := datastore.NewDatastore(s.db, s.sqlDB, s.logger, s.config.TokenEncryptionSecret, s.telemetry.Metrics)
	if err != nil {
		s.logger.Fatal("failed to configure token encryption", zap.Error(err))
	}
	if s.config.ProviderConnectionsPublicOnlyErr != nil {
		s.logger.Fatal("invalid PROVIDER_CONNECTIONS_PUBLIC_ONLY", zap.Error(s.config.ProviderConnectionsPublicOnlyErr))
	}
	if s.config.SignupPolicyErr != nil {
		s.logger.Fatal("invalid SIGNUP_ALLOWED_DOMAINS", zap.Error(s.config.SignupPolicyErr))
	}
	// The same policy goes to the user handler (local registration, below); this copy covers accounts
	// provisioned from an external identity.
	dataStore.SetSignupPolicy(s.config.SignupPolicy)
	if s.config.SignupPolicy.Restricted() {
		s.logger.Info("sign-ups limited to email domains", zap.Strings("domains", s.config.SignupPolicy.Domains()))
	}

	// End the jobs whose worker died, now and for as long as the server runs: one cut off by this
	// restart was written moments ago, so it only passes for abandoned some minutes from now.
	reconcileInterruptedJobs(context.Background(), dataStore, s.logger)
	go watchInterruptedJobs(s.backgroundCtx, dataStore, s.logger, interruptedJobsEvery)

	// Thread summaries too: a dead one leaves its thread waiting for a summary nobody is writing, so
	// the thread is released as well as the job. A running summary heartbeats its job, so the bound
	// can be short.
	if n, rerr := dataStore.ReleaseDeadRehydrations(context.Background(), datastore.TurnJobStaleAfter); rerr != nil {
		s.logger.Warn("startup: failed to release interrupted thread summaries", zap.Error(rerr))
	} else if n > 0 {
		s.logger.Info("startup: released interrupted thread summaries", zap.Int("count", n))
	}

	// Job backlog gauges (unfinished jobs by type/status and the oldest one's age), sampled at
	// each metrics export after the reconcile above so orphans don't show as backlog.
	if _, gerr := dataStore.RegisterJobBacklogGauges(s.telemetry.Metrics); gerr != nil {
		s.logger.Warn("startup: failed to register job backlog gauges", zap.Error(gerr))
	}

	fileStore, err := storage.NewFileStore(context.Background(), s.config.S3FileBucket, s.config.AWSRegion, s.logger)
	if err != nil {
		s.logger.Fatal("failed to initialize S3 file store", zap.Error(err))
	}
	fileStore = storage.Instrument(fileStore)

	// Under a non-vendor LLM_BACKEND every provider SDK client (agent +
	// memory/admin handlers) is built on the deny-network transport: "no
	// provider egress" is enforced at the transport, not by dummy keys.
	// main.go has already fatally rejected mock/local outside an
	// explicitly-set local/test ENV. Local mode still needs its own real
	// egress to reach the local server — that client is constructed
	// separately in agent.NewAgent, not via this shared deny transport.
	//
	// Either way the shared client records one http.client.request.duration sample per attempt
	// (see telemetry.HTTPTransport), labelled by vendor from the request host.
	var baseHTTPClient *http.Client
	if s.config.LLMBackend != "vendor" {
		baseHTTPClient = provider.DenyNetworkHTTPClient()
	}

	// One for every action that asks the owner to confirm, so refused proofs count together.
	ownerCheck := reauth.NewLimited(reauth.New(dataStore))

	// Which credential a request carries is answered once, here, by a resolver
	// every provider client shares. The SDK client value is copied into several
	// independent holders, so there is no field to reassign later; the answer is
	// applied at the transport they all still share. It sits directly on the
	// base transport, so the timeouts and instrumentation below wrap the
	// credentialed request exactly as they wrap any other.
	accountKeys := accountkeys.New(s.db, dataStore, ownerCheck, s.logger)
	keyResolver := providerkeys.New(
		providerkeys.NewDeploymentResolver(s.config.configuredProviderKeys()),
		accountKeys,
	)
	providerHTTPClient := provider.CredentialHTTPClient(
		credentialRules(s.config.providerEndpoints(), keyResolver),
		baseHTTPClient,
	)
	// Every provider call is bounded per HTTP attempt (issue #193). The timeout transport sits
	// inside the instrumentation so a timed-out attempt is recorded with error.type=timeout.
	callTimeouts := s.llmCallTimeouts()
	providerHTTPClient = provider.WithCallTimeouts(providerHTTPClient, callTimeouts)
	// Listing a provider connection's models sends the key being tested, so it
	// stays off the credential transport, which would replace that key with the
	// account's stored one. It keeps the network block, timeouts and
	// instrumentation (ADR 0x027).
	// With PROVIDER_CONNECTIONS_PUBLIC_ONLY it reaches public addresses only.
	listingHTTPClient := telemetry.InstrumentHTTPClient(
		provider.WithCallTimeouts(connectionBaseHTTPClient(baseHTTPClient, s.config.ProviderConnectionsPublicOnly), callTimeouts),
		s.dependencyHosts()...)
	providerHTTPClient = telemetry.InstrumentHTTPClient(providerHTTPClient, s.dependencyHosts()...)
	connectionStore := providerconnections.NewStore(s.db, dataStore)
	connectionPresets := providerconnections.Presets(s.config.builtinProviderURLs(), s.config.LocalServerHost)
	connections := providerconnections.NewResolver(connectionStore, connectionPresets)

	// Connector URLs and OAuth token endpoints are user-chosen, so their requests reach public
	// addresses only, plus loopback when MCP_ALLOW_LOCALHOST_CONNECTIONS is set for local
	// development. This is user-chosen egress governed by netguard, not provider egress, so it
	// stays off the provider transport (and its deny-network block under mock/local backends):
	// connector calls already egressed in those modes, and MCP OAuth now does the same.
	mcpHTTPClient := telemetry.InstrumentHTTPClient(netguard.NewHTTPClient(netguard.Control(s.config.MCPAllowLocalhostConnections), 20*time.Second))

	oauthService := mcpoauth.New(dataStore, mcpHTTPClient, s.logger, mcpoauth.Config{
		RedirectURL:         s.config.MCPOAuthRedirectURL,
		PostAuthRedirectURL: s.config.MCPOAuthPostAuthURL,
		AllowedRedirects:    s.config.MCPOAuthAllowedRedirects,
		ClientMetadataURL:   s.config.MCPOAuthClientMetadataURL,
		Locks:               dataStore,
		MaxRefreshFailures:  s.config.MCPOAuthMaxFailures,
		AllowLocalhost:      s.config.MCPAllowLocalhostConnections,
	})
	s.stopTokenRefreshes = oauthService.StopRefreshes

	agentCfg := agent.AgentConfig{
		LifecycleContext: s.lifecycleCtx,
		HTTPClient:       providerHTTPClient,
		KeyResolver:      keyResolver,
		LLMBackend:       s.config.LLMBackend,
		MockLLMMode:      s.config.MockLLMMode,
		MockLLMFixedResponses: append([]string(nil),
			s.config.MockLLMFixedResponses...),
		MockLLMStreamDelay: s.config.MockLLMStreamDelay,
		LocalLLMBaseURL:    s.config.LocalLLMBaseURL,
		LocalLLMModel:      s.config.LocalLLMModel,
		LLMCallTimeouts:    callTimeouts,
		ZAIBaseURL:         s.config.ZAIBaseURL,
		GeminiBaseURL:      s.config.GeminiBaseURL,
		MistralBaseURL:     s.config.MistralBaseURL,
		DeepSeekBaseURL:    s.config.DeepSeekBaseURL,
		QwenBaseURL:        s.config.QwenBaseURL,
		XiaomiBaseURL:      s.config.XiaomiBaseURL,

		// A connection model's calls go to the address and with the key its
		// connection holds, so they stay off the credential transport too.
		Connections:          agent.ConnectionResolverFunc(connectionEndpoint(connections)),
		ConnectionHTTPClient: listingHTTPClient,

		MCPHTTPClient:   mcpHTTPClient,
		MCPTokenRenewer: oauthService.RenewAccessToken,
	}
	if s.config.LLMBackend == "vendor" {
		// ErrNotConfigured (no PARALLEL_API_KEY) leaves vendor-native search in place; any
		// other error is a misconfiguration and stops startup rather than silently degrading.
		webSearch, err := websearch.New(websearch.Config{
			ParallelAPIKey: s.config.ParallelAPIKey,
			ParallelMode:   s.config.ParallelSearchMode,
			HTTPClient:     telemetry.InstrumentHTTPClient(&http.Client{Timeout: websearch.DefaultTimeout}),
		})
		switch {
		case err == nil:
			agentCfg.WebSearch = webSearch
			s.logger.Info("first-party web search enabled", zap.String("backend", webSearch.Backend.Name()))
		case !errors.Is(err, websearch.ErrNotConfigured):
			s.logger.Fatal("invalid web search configuration", zap.Error(err))
		}
	}
	// The concrete meter is provided by metering.New, which the private metering
	// implementation registers via a blank import in cmd/api-server; it reads its
	// own configuration from the environment. When that package is absent (e.g.
	// open-source build), metering.New is nil and NewAgent falls back to
	// metering.NoopMeter — no wiring required here.
	if metering.New != nil {
		agentCfg.Meter = metering.New(dataStore, s.logger)
	}
	// Optional push-notification sender (linked privately; nil in the open-source
	// build, which notifies nothing). Registered via a blank import in
	// cmd/api-server, same as the meter; it reads its own credentials from the
	// environment. When absent, NewAgent falls back to pushnotify.NoopNotifier.
	if pushnotify.New != nil {
		// Locked accounts (scheduled for deletion) get no pushes.
		agentCfg.PushNotifier = pushnotify.SkipLockedAccounts(pushnotify.New(dataStore, s.logger), dataStore, s.logger)
	}
	// Optional feature-entitlement gate (linked privately; nil in the open-source
	// build, where every feature is available). Registered via a blank import in
	// cmd/api-server, same as the meter.
	if featuregate.New != nil {
		featuregate.Active = featuregate.New(dataStore)
	}
	// Optional plan limits (linked privately; nil in the open-source build, which has no plans).
	if planlimits.New != nil {
		planlimits.Active = planlimits.New(dataStore)
	}
	// Optional post-registration hook (linked privately; nil in the open-source
	// build, where registration has no extra side effects). Registered via a blank
	// import in cmd/api-server, same as the meter and the entitlement gate.
	if userhooks.New != nil {
		userhooks.OnRegistered = userhooks.New(dataStore, s.logger)
	}
	// New-account onboarding (ADR 0x057): mark new accounts so the app offers them the starter
	// catalogue, when the deployment has one (ONBOARDING_CATALOGUE or a build-linked source).
	onboardingSvc := onboarding.NewService(dataStore, s.logger, onboarding.ParseConfig(s.config.OnboardingCatalogue))
	dataStore.OnUserProvisioned(onboardingSvc.MarkNewAccount)
	memoryEmbeddingBackfillCfg := agent.MemoryEmbeddingBackfillConfig{
		LockKey: s.config.MemoryEmbeddingBackfillLockKey,
	}
	agent := agent.NewAgent(dataStore, s.logger, s.telemetry, fileStore, agentCfg)
	s.chatAgent = agent
	agent.StartMemoryEmbeddingBackfill(s.backgroundCtx, memoryEmbeddingBackfillCfg)
	if s.config.EnableAgentJobsScheduler {
		instanceID := "unknown"
		if host, hostErr := os.Hostname(); hostErr == nil && host != "" {
			instanceID = host
		}

		mgr, err := agentjobscheduler.NewManager(dataStore, agent, s.logger, agentjobscheduler.Config{
			Distributed:       s.config.AgentJobsSchedulerDistributed,
			LockKey:           s.config.AgentJobsSchedulerLockKey,
			LockRetryInterval: s.config.AgentJobsSchedulerLockRetryInterval,
			LockRetryJitter:   s.config.AgentJobsSchedulerLockRetryJitter,
			InstanceID:        instanceID,
		})
		if err != nil {
			s.logger.Fatal("failed to initialize agent job scheduler", zap.Error(err))
		}
		schedCtx, cancel := context.WithCancel(context.Background())
		s.agentJobScheduler = mgr
		s.agentJobSchedulerCancel = cancel
		if s.config.AgentJobsSchedulerDistributed {
			go mgr.Run(schedCtx)
		} else {
			mgr.Start(schedCtx)
		}
		s.logger.Info("AgentJobs scheduler enabled",
			zap.Bool("enabled", true),
			zap.Bool("distributed", s.config.AgentJobsSchedulerDistributed),
			zap.Int64("lock_key", s.config.AgentJobsSchedulerLockKey),
		)
	} else {
		s.logger.Info("AgentJobs scheduler disabled (ENABLE_AGENTJOBS_SCHEDULER!=true)")
	}

	// Create handlers
	// Account export: async export runs in-process here in the main app; the bundle lands in the
	// file store and its download link is delivered ONLY out-of-band (a deliberate control — app
	// access alone cannot exfiltrate the account). The concrete email transport is provided by
	// email.New, which a private implementation registers via a blank import in cmd/api-server and
	// which reads its own configuration from the environment. When that package is absent (e.g. the
	// open-source build), email.New is nil and we fall back to email.NoopSender, which logs the link.
	var exportSender email.Sender = email.NoopSender{Logger: s.logger}
	if email.New != nil {
		if snd := email.New(s.logger); snd != nil {
			// The linked transport is SES in the hosted deployment.
			exportSender = email.Instrument(snd, telemetry.DependencySES)
		}
	}
	// The account purge (internal/accountdeletion): the scheduled deletion's runner and the
	// immediate DELETE /user/delete both delete an account through it.
	accountPurger := accountdeletion.NewPurger(dataStore, fileStore, s.logger)
	// Self-service account deletion (internal/accountdeletion): the owner's flow, and the runner
	// that purges accounts whose grace period is over. Every instance runs one; row claims keep
	// two from purging the same account.
	accountdeletion.InitHooks(accountdeletion.Deps{DataStore: dataStore, Logger: s.logger})
	accountDeletionService := accountdeletion.NewService(dataStore, exportSender, s.logger, s.config.AccountDeletionGracePeriod).
		WithEmailHashSecret(os.Getenv("JWT_SECRET"))
	shareLinkConfig := sharelink.Config{
		Secret:            os.Getenv("JWT_SECRET"),
		ClientIPHeader:    s.config.ClientIPHeader,
		DirectConnections: s.config.ClientIPDirect,
		ProxySecret:       s.config.ClientIPProxySecret,
	}
	switch {
	case s.config.ClientIPHeader == "" && !s.config.ClientIPDirect:
		s.logger.Info("sign-in and registration limits are off: CLIENT_IP_HEADER does not say how visitors reach this server")
	case s.config.ClientIPHeader != "" && s.config.ClientIPProxySecret != "":
		// A load balancer in front of the API is such an address: every visitor shares it.
		s.logger.Info("sign-in and registration limits leave out requests that arrive from a private address without CLIENT_IP_PROXY_SECRET: if visitors can reach this server that way, limit /api/user/login and /api/user/register there")
	}
	userHandler := user.NewHandler(dataStore, s.logger, s.config.Environment).
		WithReauth(ownerCheck).
		WithSignupPolicy(s.config.SignupPolicy).
		WithFileStore(fileStore).
		WithAttemptLimits(shareLinkConfig.SignInVisitor).
		WithImmediateDeletion(func(ctx context.Context, userID uuid.UUID) error {
			return accountDeletionService.DeleteNow(ctx, userID, accountPurger)
		}, s.config.immediateAccountDeletionAllowed()).
		WithImageGenerationProviders(func(ctx context.Context) []string { return imageGenerationProviders(ctx, keyResolver) })
	jobHandler := job.NewHandlerWithCanceller(dataStore, agent, s.logger)
	memoryHandler := memory.NewHandler(dataStore, s.logger, keyResolver.Configured(models.ModelProviderOpenAI), providerHTTPClient)
	accountDeletionHandler := accountdeletionhandler.NewHandler(accountDeletionService, s.logger)
	go accountdeletion.NewRunner(dataStore, accountPurger, s.logger, s.config.AccountDeletionPurgeInterval).Run(s.backgroundCtx)
	accountExportHandler := accountexport.NewHandler(dataStore, s.logger, fileStore, exportSender, keyResolver.Configured(models.ModelProviderOpenAI), providerHTTPClient, s.backgroundCtx)
	s.waitForTransfers = accountExportHandler.Wait
	oauthSweeper := mcpoauth.NewSweeper(oauthService, dataStore, s.config.MCPOAuthSweepInterval, s.config.MCPOAuthRefreshAhead, s.config.MCPOAuthMaxFailures)
	s.oauthSweeperDone = make(chan struct{})
	go func() {
		defer close(s.oauthSweeperDone)
		oauthSweeper.Run(s.backgroundCtx)
	}()
	mcpServerHandler := mcpserver.NewHandler(dataStore, mcpclient.New(mcpHTTPClient, s.logger).WithTokenRenewer(oauthService.RenewAccessToken), oauthService, s.logger, mcpserver.Config{
		AllowLocalhostConnections: s.config.MCPAllowLocalhostConnections,
	})
	modelHandler := model.NewHandler(dataStore, s.logger)
	personalityHandler := personality.NewHandler(dataStore, s.logger, agent)
	speechHandler := speechhandler.NewHandler(agent, s.logger)
	onboardingHandler := startershandler.NewHandler(onboardingSvc, s.logger)
	// Deletes the audio of replies nobody plays (ADR 0x052 §7).
	go agent.SweepSpeech(s.backgroundCtx, time.Hour)
	// Deletes agent-generated expression candidates nobody kept.
	go agent.SweepExpressionCandidates(s.backgroundCtx, time.Hour)
	chatHandler := chat.NewHandler(dataStore, s.logger, agent, chat.HandlerConfig{
		RequireBilling: s.config.RequireBilling,
	})
	// Passed only when it exists: a nil *Manager in the interface would not compare equal to nil,
	// so with the scheduler disabled the handler would call into it instead of answering
	// "not enabled".
	var agentJobRunner agentjob.AgentJobRunner
	if s.agentJobScheduler != nil {
		agentJobRunner = s.agentJobScheduler
	}
	agentJobHandler := agentjob.NewHandler(dataStore, agent, agentJobRunner, s.logger)
	ritualHandler := ritual.NewHandler(dataStore, agent.FileStore(), s.logger)
	fileAttachmentHandler := fileattachment.NewHandler(dataStore, s.logger, agent)
	imageGalleryHandler := imagegallery.NewHandler(dataStore, s.logger, agent.FileStore(), agent)
	moodHandler := moodhandler.NewHandler(dataStore, s.logger, agent.FileStore())
	roleHandler := role.NewHandler(dataStore, s.logger)
	webhookHandler := webhook.NewHandler(dataStore, agent, s.logger)
	toolsHandler := toolshandler.NewHandler(s.logger, agent.FirstPartyWebSearch(), agent)
	searchHandler := search.NewHandler(dataStore, s.logger)
	// Setup API routes
	apiRouter := s.router.PathPrefix("/api").Subrouter()

	// Health checks (unauthenticated). /health/live is process liveness only and is
	// what the ALB should use; /health/ready and the legacy /health ping the database.
	healthHandler := health.NewHandler(s.sqlDB, s.logger)
	apiRouter.HandleFunc("/health", healthHandler.Check).Methods("GET")
	apiRouter.HandleFunc("/health/live", healthHandler.Live).Methods("GET")
	apiRouter.HandleFunc("/health/ready", healthHandler.Ready).Methods("GET")

	// Build provenance, stamped at compile time via -ldflags (see internal/buildinfo)
	versionHandler := versionhandler.NewHandler(buildinfo.Get(), s.logger)
	apiRouter.HandleFunc("/version", versionHandler.Get).Methods("GET")

	// Public routes
	apiRouter.HandleFunc("/user/register", userHandler.Register).Methods("POST")
	apiRouter.HandleFunc("/user/login", userHandler.Login).Methods("POST")
	apiRouter.HandleFunc("/user/refresh", userHandler.RefreshToken).Methods("POST")

	webhookRouter := apiRouter.PathPrefix("/webhooks").Subrouter()
	webhookRouter.Use(middleware.WebhookAuthMiddleware(dataStore, s.logger))
	webhookHandler.RegisterWebhookRoutes(webhookRouter)
	mcpServerHandler.RegisterPublicRoutes(apiRouter)
	// Share links (ADR 0x051): the share site's visitors read shared files without signing in.
	shareLinkHandler := sharelink.NewHandler(dataStore, agent.FileStore, s.logger, shareLinkConfig)
	shareLinkHandler.RegisterPublicRoutes(apiRouter)
	// Emailed export download links: the signed token in the path is the credential.
	if links := exportlink.New(os.Getenv("JWT_SECRET"), s.config.PublicAPIURL); links != nil {
		accountExportHandler.UseDownloadLinks(links)
	} else {
		s.logger.Info("PUBLIC_API_URL not set: export emails carry presigned URLs, which expire with the credentials that signed them")
	}
	accountExportHandler.RegisterPublicRoutes(apiRouter)

	// Protected routes
	authRouter := apiRouter.NewRoute().Subrouter()
	authRouter.Use(middleware.AuthMiddleware(s.db, dataStore, s.logger))

	// Diagnostic route: confirms the request is authenticated and echoes the user id.
	authRouter.HandleFunc("/test/auth", func(w http.ResponseWriter, r *http.Request) {
		userID, ok := middleware.GetUserIDFromContext(r.Context())
		if !ok {
			s.logger.Error("Test handler: No user ID in context (auth middleware should have set this)")
			handlerutils.RespondWithError(w, s.logger, http.StatusInternalServerError, handlerutils.CodeNotSet, "Something went wrong. Please try again", nil)
			return
		}

		s.logger.Info("Test handler: Successfully authenticated", zap.String("user_id", userID.String()))
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(w, `{"status":"authenticated","user_id":"%s"}`, userID.String())
	}).Methods("GET")

	// Register protected routes
	userHandler.RegisterRoutes(authRouter)
	webhookHandler.RegisterTokenRoutes(authRouter)
	jobHandler.RegisterRoutes(authRouter)
	chatHandler.RegisterRoutes(authRouter)
	agentJobHandler.RegisterRoutes(authRouter)
	memoryHandler.RegisterRoutes(authRouter)
	accountExportHandler.RegisterRoutes(authRouter)
	accountDeletionHandler.RegisterRoutes(authRouter)
	mcpServerHandler.RegisterRoutes(authRouter)
	modelRouter := apiRouter.PathPrefix("/model").Subrouter()
	modelRouter.Use(middleware.OptionalAuthMiddleware(s.db, dataStore, s.logger))
	modelRouter.HandleFunc("", modelHandler.ListModels).Methods("GET")
	personalityHandler.RegisterRoutes(authRouter)
	speechHandler.RegisterRoutes(authRouter)
	onboardingHandler.RegisterRoutes(authRouter)
	ritualHandler.RegisterRoutes(authRouter)
	fileAttachmentHandler.RegisterRoutes(authRouter)
	imageGalleryHandler.RegisterRoutes(authRouter)
	moodHandler.RegisterRoutes(authRouter)
	connectionLister := providerconnections.NewLister(listingHTTPClient, s.config.LLMBackend == "mock")
	connectionsHandler := providerconnections.NewHandler(
		connectionStore,
		connectionLister,
		connectionPresets,
		ownerCheck,
		s.logger,
	)
	mountAccountKeyRoutes(authRouter, keyResolver, accountKeys, connectionsHandler)
	provideraccess.NewHandler(keyResolver, connectionStore, s.logger).RegisterRoutes(authRouter)
	utilitymodel.NewHandler(dataStore, keyResolver, s.logger).RegisterRoutes(authRouter)
	toolsHandler.RegisterRoutes(authRouter)
	searchHandler.RegisterRoutes(authRouter)
	shareLinkHandler.RegisterRoutes(authRouter)

	// The /api/v1 surface. Authentication only — every route mounted here
	// applies its own authorization.
	//
	// SECURITY: routes under /api/v1 that are staff-only MUST be registered
	// through a handler's RegisterRoutes method that creates a subrouter with
	// RequireRole("admin", "super_admin") applied. Do NOT register such routes
	// directly on apiV1Router: that bypasses the role check and creates a
	// security vulnerability. This holds for plugin-registered routes too — the
	// seam hands out this router, not a pre-authorized one.
	apiV1Router := apiRouter.PathPrefix("/v1").Subrouter()
	apiV1Router.Use(middleware.AuthMiddleware(s.db, dataStore, s.logger))

	// Optional features that this repository does not ship register their routes
	// here (see internal/plugins). No plugin is linked by default, so this is a
	// no-op; a build that blank-imports one in cmd/api-server gets its routes.
	plugins.Apply(plugins.Deps{
		DataStore:       dataStore,
		Logger:          s.logger,
		PublicRouter:    apiRouter,
		AuthRouter:      authRouter,
		V1AuthRouter:    apiV1Router,
		FileStore:       fileStore,
		CreateEmbedding: pluginEmbedder(keyResolver.Configured(models.ModelProviderOpenAI), providerHTTPClient),
		Lifecycle:       s.lifecycleCtx,
		OnShutdown:      func(drain func(context.Context)) { s.drains = append(s.drains, drain) },
		Turns:           agentTurnStarter{agent: agent},
		AccountDeletion: accountDeletionService,
		TurnRevisions:   agentTurnStarter{agent: agent},
		Attachments:     newAgentAttachmentIngester(agent, dataStore),
		ProviderConnections: providerconnections.NewProvisioner(
			connectionStore, connectionLister, connectionPresets, keyResolver.AccountsSupplyKeys()),
		Completions: agentTurnStarter{agent: agent},
		Background:  agentTurnStarter{agent: agent},
	})

	// Register role routes (protected with admin role middleware)
	// Role routes are prefixed with /api/v1/roles
	//
	// SECURITY: as noted on apiV1Router above - all role management routes must
	// be registered through the handler's RegisterRoutes method, which applies
	// RequireRole("admin", "super_admin") middleware.
	roleHandler.RegisterRoutes(apiV1Router)
}

// llmCallTimeouts is the configured per-attempt limits for provider calls.
func (s *Server) llmCallTimeouts() provider.CallTimeouts {
	return provider.CallTimeouts{
		Request:    s.config.LLMRequestTimeout,
		Stream:     s.config.LLMStreamTimeout,
		StreamIdle: s.config.LLMStreamIdleTimeout,
	}
}

// dependencyHosts labels the configured provider base URL overrides, so an LLM provider
// pointed at a non-default host is still attributed to it on http.client.request.duration.
// Unset overrides are skipped by WithDependencyHost; default hosts are built in.
func (s *Server) dependencyHosts() []telemetry.HTTPTransportOption {
	return []telemetry.HTTPTransportOption{
		telemetry.WithDependencyHost(s.config.ZAIBaseURL, telemetry.DependencyZAI),
		telemetry.WithDependencyHost(s.config.GeminiBaseURL, telemetry.DependencyGemini),
		telemetry.WithDependencyHost(s.config.MistralBaseURL, telemetry.DependencyMistral),
		telemetry.WithDependencyHost(s.config.DeepSeekBaseURL, telemetry.DependencyDeepSeek),
		telemetry.WithDependencyHost(s.config.QwenBaseURL, telemetry.DependencyQwen),
		telemetry.WithDependencyHost(s.config.XiaomiBaseURL, telemetry.DependencyXiaomi),
	}
}

// routeRegistrar mounts a package's routes.
type routeRegistrar interface{ RegisterRoutes(*mux.Router) }

// mountAccountKeyRoutes serves the routes an account manages its own keys and
// provider connections through, but only when the resolver takes keys from
// accounts. A deployment that supplies its own keys has nothing for an account
// to manage.
func mountAccountKeyRoutes(router *mux.Router, resolver providerkeys.Resolver, routes ...routeRegistrar) bool {
	if !resolver.AccountsSupplyKeys() {
		return false
	}
	for _, r := range routes {
		r.RegisterRoutes(router)
	}
	return true
}

// connectionBaseHTTPClient is the client requests to a provider connection's
// own address are built on. Under a non-vendor LLM_BACKEND base is the
// deny-network client, kept as it is for every provider. Otherwise, with
// publicOnly, it connects to public addresses only and follows redirects only
// within the same origin (netguard), so an address an account chose can't
// reach this deployment's own network (ADR 0x027); without it, base (nil, the
// default client).
func connectionBaseHTTPClient(base *http.Client, publicOnly bool) *http.Client {
	if base != nil || !publicOnly {
		return base
	}
	return netguard.NewHTTPClient(netguard.PublicOnlyControl, 0)
}

// pluginEmbedder builds the embedding function handed to plugins through
// plugins.Deps, or returns nil when OpenAI is not configured so a plugin can
// tell the feature is unavailable rather than failing per request.
//
// The client is built without a key: httpClient's credential transport adds the
// right one to each request, so a plugin embeds with the key of the account on
// its context. httpClient is also the deny-network transport under a non-vendor
// LLM_BACKEND. Constructing the client here rather than passing a key through
// the seam is what keeps that policy enforceable: a plugin receives the ability
// to embed, not a credential to reach the provider however it likes (ADR 0x018).
func pluginEmbedder(openAIConfigured bool, httpClient *http.Client) func(context.Context, string) ([]float32, error) {
	if !openAIConfigured {
		return nil
	}
	opts := []option.RequestOption{option.WithMiddleware(provider.StopFutileRetries)}
	if httpClient != nil {
		opts = append(opts, option.WithHTTPClient(httpClient))
	}
	client := openai.NewClient(opts...)
	return func(ctx context.Context, input string) ([]float32, error) {
		return embedding.CreateEmbedding(ctx, &client, input)
	}
}

// Start serves until the listener fails or Shutdown is called. It returns nil for a Shutdown, and
// does so before the requests still in flight have finished: wait for Shutdown to return.
func (s *Server) Start() error {
	s.logger.Info("Starting server", zap.String("address", s.server.Addr))
	if err := s.server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown ends the server's work in order. What does not depend on anything else ends side by side,
// so the longest wait counts, not the sum:
//
//  1. Until ctx's deadline: background work is told to stop, running requests finish, scheduled runs
//     end, and the plugins drain (at most shutdownDrainTimeout). A drain may wait for a turn and post
//     its reply, so turns keep running, and so does the lifecycle context, until the drains are over.
//  2. At most shutdownRecordTimeout: what was cut off is recorded, so that nobody waits for it.
//
// The caller then sends the telemetry of all this. With its budgets (cmd/api-server) the process
// needs 25 seconds at most. Keep that under the 30 seconds most platforms give a process, and
// under docker-compose.yml's stop_grace_period.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.backgroundCancel != nil {
		s.backgroundCancel()
	}
	drained := s.drain(ctx)
	scheduledRunsEnded := s.stopScheduler(ctx)
	err := s.server.Shutdown(ctx)
	<-drained
	select {
	case <-scheduledRunsEnded:
	case <-ctx.Done(): // one that does not heed its cancelled context must not hold up the rest
	}
	s.recordInterrupted()
	return err
}

const (
	// shutdownDrainTimeout bounds the plugins' shutdown functions.
	shutdownDrainTimeout = 10 * time.Second
	// shutdownRecordTimeout bounds recording what the shutdown cut off.
	shutdownRecordTimeout = 5 * time.Second
)

// drain runs the plugins' shutdown functions side by side, off the caller's goroutine so that the
// HTTP server stops meanwhile, and then cancels the lifecycle context. The channel it returns is
// closed once that is done.
func (s *Server) drain(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(ctx, shutdownDrainTimeout)
		defer cancel()
		var running sync.WaitGroup
		for _, d := range s.drains {
			running.Go(func() { d(ctx) })
		}
		running.Wait()
		if s.lifecycleCancel != nil {
			s.lifecycleCancel()
		}
	}()
	return done
}

// stopScheduler starts no more scheduled runs and cancels the running ones. The channel it returns
// is closed once they have ended.
func (s *Server) stopScheduler(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if s.agentJobSchedulerCancel != nil {
			s.agentJobSchedulerCancel()
		}
		if s.agentJobScheduler != nil {
			s.agentJobScheduler.Stop(ctx)
		}
	}()
	return done
}

// recordInterrupted writes down how the work the shutdown cut off ended. It has its own time, so
// that it runs even when requests used up all of theirs.
func (s *Server) recordInterrupted() {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownRecordTimeout)
	defer cancel()
	var recording sync.WaitGroup
	// Turns run in detached workers that die with the process. Finish their jobs now, so their
	// chats are not held up (the per-chat turn gate) and clients don't resume a dead turn.
	if s.chatAgent != nil {
		recording.Go(func() {
			s.chatAgent.FailInFlightTurns(ctx)
			s.chatAgent.InterruptInFlightRehydrations(ctx)
		})
	}
	// Account exports and imports mark their jobs failed and remove what they left in storage;
	// otherwise the jobs look unfinished until a later startup reconciles them.
	if s.waitForTransfers != nil {
		recording.Go(func() {
			if err := s.waitForTransfers(ctx); err != nil {
				s.logger.Warn("shutdown: account exports or imports were still ending", zap.Error(err))
			}
		})
	}
	// A token refresh under way holds the only copy of a connector's new tokens until it is saved.
	if s.oauthSweeperDone != nil {
		recording.Go(func() {
			select {
			case <-s.oauthSweeperDone:
			case <-ctx.Done():
				s.logger.Warn("stopped during a connector token refresh; its owner may have to sign in again")
			}
		})
	}
	// A turn may have started one too, and turns run on until the process ends, so none may start now.
	if s.stopTokenRefreshes != nil {
		recording.Go(func() {
			if err := s.stopTokenRefreshes(ctx); err != nil {
				s.logger.Warn("stopped during a turn's connector token refresh; its owner may have to sign in again")
			}
		})
	}
	recording.Wait()
}

// Handler is the server's routes and middleware, for serving them without Start (a test server).
func (s *Server) Handler() http.Handler { return s.router }

// Middleware functions
func (s *Server) isAllowedOrigin(origin string) bool {
	for _, allowed := range s.config.AllowedOrigins {
		if origin == allowed {
			return true
		}
	}
	return false
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")

		// Check if origin is allowed
		if origin != "" && s.isAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}

		// Keep in sync with handlePreflight (and any frontend usage).
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, If-Match, "+signuprequest.DeviceIDHeader)
		w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, Content-Length, Content-Type, ETag")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")

	// Check if origin is allowed
	if origin != "" && s.isAllowedOrigin(origin) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
	}

	w.Header().Set("Access-Control-Allow-Methods", "DELETE, GET, HEAD, OPTIONS, PATCH, POST, PUT")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, If-Match, "+signuprequest.DeviceIDHeader)
	w.WriteHeader(http.StatusOK)
}

// =============================================================================
// Metrics middleware
// =============================================================================

// statusRecorder wraps http.ResponseWriter to capture the written status code.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the connection, so a handler can change its deadlines.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) Flush() {
	flusher, ok := r.ResponseWriter.(http.Flusher)
	if ok {
		flusher.Flush()
	}
}

func (s *Server) metricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip OPTIONS — preflight has its own handler and skews latency stats
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		s.recordHTTP(
			r.Context(),
			r.Method,
			metricHTTPRoute(r),
			rec.status,
			time.Since(start),
		)
	})
}

const metricRouteUnmatched = "unmatched"

// metricHTTPRoute returns a stable, low-cardinality route label: mux path template (preferred),
// else path regexp, else "unmatched". Never uses the raw URL path (IDs would explode series count).
func metricHTTPRoute(r *http.Request) string {
	matched := mux.CurrentRoute(r)
	if matched == nil {
		return metricRouteUnmatched
	}
	if tmpl, err := matched.GetPathTemplate(); err == nil {
		if s := normalizeMetricRoutePattern(tmpl); s != "" {
			return s
		}
	}
	if re, err := matched.GetPathRegexp(); err == nil {
		re = strings.TrimSpace(re)
		if re != "" {
			return re
		}
	}
	return metricRouteUnmatched
}

// normalizeMetricRoutePattern trims, ensures a leading slash, and collapses duplicate slashes.
func normalizeMetricRoutePattern(s string) string {
	s = strings.TrimSpace(s)
	for strings.Contains(s, "//") {
		s = strings.ReplaceAll(s, "//", "/")
	}
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}

// recordHTTP records request latency with method, mux route template, and status class (1xx–5xx).
func (s *Server) recordHTTP(ctx context.Context, method, route string, status int, duration time.Duration) {
	if s.telemetry == nil || s.telemetry.Metrics == nil {
		return
	}
	s.telemetry.Metrics.RecordDuration(ctx, telemetry.HTTPServerDuration, duration,
		telemetry.AttrHTTPMethod.String(method),
		telemetry.AttrHTTPRoute.String(route),
		telemetry.AttrHTTPStatusClass.String(telemetry.HTTPStatusClass(status)),
	)
}

// connectionEndpoint adapts the provider-connection resolver to the agent's
// view of a connection, so neither package imports the other.
func connectionEndpoint(r *providerconnections.Resolver) func(ctx context.Context, userID, connectionID uuid.UUID) (agent.ConnectionEndpoint, error) {
	return func(ctx context.Context, userID, connectionID uuid.UUID) (agent.ConnectionEndpoint, error) {
		ep, err := r.Endpoint(ctx, userID, connectionID)
		if errors.Is(err, providerconnections.ErrRead) {
			return agent.ConnectionEndpoint{}, fmt.Errorf("%w: %w", agent.ErrConnectionUnread, err)
		}
		if err != nil {
			return agent.ConnectionEndpoint{}, err
		}
		flavor, err := agentFlavor(ep.Flavor)
		if err != nil {
			return agent.ConnectionEndpoint{}, err
		}
		return agent.ConnectionEndpoint{Preset: ep.Preset, Flavor: flavor, BaseURL: ep.BaseURL, Key: ep.Key}, nil
	}
}

// agentFlavor maps a connection's flavor to the agent's, one case per flavor,
// so a flavor added to one package and not the other fails a turn clearly
// instead of being sent down the wrong API.
func agentFlavor(f providerconnections.Flavor) (agent.ConnectionFlavor, error) {
	switch f {
	case providerconnections.FlavorOpenAI:
		return agent.ConnectionFlavorOpenAI, nil
	case providerconnections.FlavorAnthropic:
		return agent.ConnectionFlavorAnthropic, nil
	}
	return "", fmt.Errorf("provider connection speaks an unknown flavor %q", f)
}

// traced reports whether a request is traced. A share link's public routes are not: their path
// holds the link's key (/api/shared/{key}/…), the only credential of a link without a passcode,
// and a span records the path, with the client's address, for the tracing backend (ADR 0x051).
// An export download link (/api/export-download/{token}) is left out for the same reason.
func traced(r *http.Request) bool {
	return !strings.HasPrefix(r.URL.Path, "/api/shared/") &&
		!strings.HasPrefix(r.URL.Path, "/api"+exportlink.RoutePrefix)
}

package server

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	"github.com/theimaginaryfoundation/what-iff/internal/signup"
)

type Config struct {
	Host        string
	Port        string
	Environment string
	// EnvironmentExplicit reports whether ENV was present and non-empty, or the
	// legacy ENVIRONMENT alias named a local environment. Environment
	// silently defaults to "development" when unset, so safety gates
	// (LLMBackend != "vendor", DESTRUCTIVE_MIGRATION) must key off this flag
	// instead of the parsed value — otherwise a forgotten ENV in a real
	// deployment would be fail-open.
	EnvironmentExplicit bool
	// EnvironmentConflict is true when ENV and ENVIRONMENT are both set and
	// disagree. Startup must fail fatally rather than pick one silently.
	EnvironmentConflict bool
	// LLMBackend selects how assistant generation is served: "vendor" (real
	// providers, the default), "mock" (in-process MockAdapter, deny-network
	// transport), or "local" (a real local OpenAI-compatible server, e.g.
	// Ollama or LM Studio). "mock" and "local" are only honored under an
	// explicitly-set local/test ENV; main.go fatally rejects them otherwise.
	LLMBackend string
	// MockLLMMode selects the mock response mode: "echo" (default) or "fixed".
	// Only meaningful when LLMBackend == "mock".
	MockLLMMode string
	// MockLLMFixedResponses is the cycling response list for "fixed" mode
	// (MOCK_LLM_FIXED_RESPONSES, "|"-separated).
	MockLLMFixedResponses []string
	// MockLLMStreamDelay is the optional inter-chunk delay for simulated
	// streaming (MOCK_LLM_STREAM_DELAY_MS). Zero streams without delay.
	MockLLMStreamDelay time.Duration
	// LocalLLMBaseURL is the local OpenAI-compatible server endpoint used
	// when LLMBackend == "local" (LOCAL_LLM_BASE_URL). Defaults to Ollama's
	// endpoint when unset.
	LocalLLMBaseURL string
	// LocalLLMModel is the model name requested from the local server
	// (LOCAL_LLM_MODEL). Required when LLMBackend == "local".
	LocalLLMModel string
	// LocalServerHost is the name a model server on this computer is reached
	// by (LOCAL_SERVER_HOST): "localhost" by default, and
	// "host.docker.internal" in the container image, where localhost is the
	// container itself. It fills in the Ollama and LM Studio presets' addresses.
	LocalServerHost string
	// ProviderConnectionsPublicOnly sends every request to a provider
	// connection's own address (OpenRouter, a server at an address, Custom)
	// through a client that connects to public addresses only, checked after
	// DNS resolution on every connection, and follows redirects only within
	// the same origin (PROVIDER_CONNECTIONS_PUBLIC_ONLY, ADR 0x027). It is the
	// guard a deployment needs before letting accounts choose a provider's
	// address; a server on this computer or network is then unreachable.
	ProviderConnectionsPublicOnly bool
	// ProviderConnectionsPublicOnlyErr is set when PROVIDER_CONNECTIONS_PUBLIC_ONLY is neither on nor
	// off; the server refuses to start rather than run without a guard its operator asked for.
	ProviderConnectionsPublicOnlyErr error
	// LLMRequestTimeout, LLMStreamTimeout and LLMStreamIdleTimeout bound each HTTP attempt
	// of a provider SDK call (LLM_REQUEST_TIMEOUT, LLM_STREAM_TIMEOUT,
	// LLM_STREAM_IDLE_TIMEOUT; Go durations, 0 disables). Defaults and their rationale are
	// in provider.DefaultCallTimeouts.
	LLMRequestTimeout    time.Duration
	LLMStreamTimeout     time.Duration
	LLMStreamIdleTimeout time.Duration
	AllowedOrigins       []string
	ReadTimeout          time.Duration
	WriteTimeout         time.Duration
	IdleTimeout          time.Duration
	OpenAIKey            string
	AnthropicKey         string
	// ZAIKey enables z.ai GLM models (Anthropic-compatible endpoint); optional.
	ZAIKey string
	// ZAIBaseURL overrides the z.ai Anthropic-compatible base URL; optional.
	ZAIBaseURL string
	// GeminiKey enables Google Gemini models (OpenAI-compatible Chat Completions); optional.
	GeminiKey string
	// GeminiBaseURL overrides Google's OpenAI-compatible base URL; optional.
	GeminiBaseURL   string
	MistralKey      string
	MistralBaseURL  string
	DeepSeekKey     string
	DeepSeekBaseURL string
	QwenKey         string
	QwenBaseURL     string
	XiaomiKey       string
	XiaomiBaseURL   string
	// First-party web search (ADR 0x021). An empty key leaves the tools off.
	ParallelAPIKey           string
	ParallelSearchMode       string
	TokenEncryptionSecret    string
	MCPOAuthRedirectURL      string
	MCPOAuthPostAuthURL      string
	MCPOAuthAllowedRedirects []string
	// MCPOAuthClientMetadataURL is where this deployment's OAuth Client ID Metadata Document is
	// served (MCP_OAUTH_CLIENT_METADATA_URL, issue #517); empty derives it from the callback URL.
	MCPOAuthClientMetadataURL    string
	MCPAllowLocalhostConnections bool
	MCPOAuthSweepInterval        time.Duration
	MCPOAuthRefreshAhead         time.Duration
	MCPOAuthMaxFailures          int
	// AccountDeletionGracePeriod is how long a confirmed account deletion waits before the purge
	// (ACCOUNT_DELETION_GRACE_PERIOD, default 14 days, i.e. 336h).
	AccountDeletionGracePeriod time.Duration
	// AccountDeletionPurgeInterval is how often each instance looks for due deletions
	// (ACCOUNT_DELETION_PURGE_INTERVAL, default 10m).
	AccountDeletionPurgeInterval time.Duration
	// SignupPolicy limits which email domains may create an account (SIGNUP_ALLOWED_DOMAINS,
	// comma-separated, e.g. "example.com"). Empty accepts every address. It applies to every
	// sign-up path: local registration and accounts provisioned from Cognito.
	SignupPolicy signup.Policy
	// SignupPolicyErr is set when SIGNUP_ALLOWED_DOMAINS can't be read; the server refuses to start
	// rather than open sign-ups by mistake.
	SignupPolicyErr error
	RequireBilling  bool // Feature flag to enable/disable billing
	// ClientIPHeader names a header the deployment's proxy sets to the visitor's address and a
	// visitor cannot set (CLIENT_IP_HEADER, e.g. CloudFront-Viewer-Address); share-link unlock
	// limits (ADR 0x051 §4) and sign-in limits use it. Empty uses the connection's address for share
	// links and, unless ClientIPDirect is set, turns the sign-in limits off.
	ClientIPHeader string
	// ClientIPDirect is set by CLIENT_IP_HEADER=none: visitors connect without a proxy between, so
	// the connection's address is theirs.
	ClientIPDirect bool
	// ClientIPProxySecret (CLIENT_IP_PROXY_SECRET), when set, must arrive in the
	// X-Client-IP-Proxy-Secret header for ClientIPHeader to be trusted: set it where the API can be
	// reached other than through the proxy that sets the address header.
	ClientIPProxySecret string
	// PublicAPIURL (PUBLIC_API_URL) is the API's public address as a browser reaches it, e.g.
	// https://app.example.com/api. When set, export emails carry links to this API, whose
	// page downloads from a fresh presigned URL, instead of presigned URLs that die with the signing credentials.
	PublicAPIURL string
	// OnboardingCatalogue (ONBOARDING_CATALOGUE) is new-account onboarding (internal/onboarding,
	// ADR 0x057): unset offers the starter chooser only when the build links a catalogue source,
	// "builtin" offers the built-in catalogue, a path offers that JSON file, "off" never offers it.
	OnboardingCatalogue string
	// EnableAgentJobsScheduler starts the in-process AgentJob scheduler (single-server MVP).
	EnableAgentJobsScheduler bool
	// AgentJobsSchedulerDistributed enables Postgres-backed leader election so only one
	// instance actively runs the scheduler in multi-instance environments.
	AgentJobsSchedulerDistributed bool
	// AgentJobsSchedulerLockKey is the Postgres advisory lock key used by scheduler leadership.
	// Postgres advisory lock keys in use. They share one namespace, so a new key
	// must be checked against this list (including the private overlay's keys)
	// and added to it:
	//   80920031 AGENTJOBS_SCHEDULER_LOCK_KEY        agent job scheduler leadership
	//   80920032 reserved: DISCORD_GATEWAY_LOCK_KEY  Discord relay gateway leader (private overlay; held for the leader's lifetime)
	//   80920033 MEMORY_EMBEDDING_BACKFILL_LOCK_KEY  memory embedding backfill pass
	//   80920034 BUZZ_GATEWAY_LOCK_KEY               Buzz relay gateway leader (internal/buzzplugin; held for the leader's lifetime)
	//   80920035 SLACK_GATEWAY_LOCK_KEY              Slack relay gateway leader (internal/slackplugin; held for the leader's lifetime)
	AgentJobsSchedulerLockKey int64
	// MemoryEmbeddingBackfillLockKey is the Postgres advisory lock key that lets
	// exactly one instance run each memory embedding backfill pass.
	MemoryEmbeddingBackfillLockKey int64
	// AgentJobsSchedulerLockRetryInterval controls how often followers retry leadership lock acquisition.
	AgentJobsSchedulerLockRetryInterval time.Duration
	// AgentJobsSchedulerLockRetryJitter adds random delay to lock retries to reduce contention spikes.
	AgentJobsSchedulerLockRetryJitter time.Duration
	// RegressionMode enables admin/debug endpoints (never set in production).
	RegressionMode bool

	// S3 file archival configuration.
	S3FileBucket string
	AWSRegion    string

	// RunMigrations controls whether startup migrations and data backfills run.
	RunMigrations bool
}

// durationEnv reads a Go duration (e.g. "90s", "10m") from name, or returns def when it is
// unset, invalid or negative. "0" is kept, and means no limit.
func durationEnv(name string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	parsed, err := time.ParseDuration(v)
	if err != nil || parsed < 0 {
		return def
	}
	return parsed
}

// parseMockLLMConfig reads the LLM_BACKEND/MOCK_LLM_* env vars into the
// values NewConfig stores on Config. Kept separate from NewConfig so the
// mock-LLM option set can grow without adding to that function's size.
func parseMockLLMConfig() (backend, mode string, fixedResponses []string, streamDelay time.Duration) {
	backend = strings.ToLower(strings.TrimSpace(os.Getenv("LLM_BACKEND")))
	if backend == "" {
		backend = "vendor"
	}
	mode = strings.ToLower(strings.TrimSpace(os.Getenv("MOCK_LLM_MODE")))
	if mode == "" {
		mode = "echo"
	}
	for _, r := range strings.Split(os.Getenv("MOCK_LLM_FIXED_RESPONSES"), "|") {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			fixedResponses = append(fixedResponses, trimmed)
		}
	}
	if v := strings.TrimSpace(os.Getenv("MOCK_LLM_STREAM_DELAY_MS")); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil && parsed >= 0 {
			streamDelay = time.Duration(parsed) * time.Millisecond
		}
	}
	return backend, mode, fixedResponses, streamDelay
}

// guardSwitch reads the setting of a protection that is off unless asked for. Unset is off; a value
// that says neither on nor off is an error, so a misspelt one can't leave the protection off unnoticed.
func guardSwitch(value string) (bool, error) {
	switch v := strings.ToLower(strings.TrimSpace(value)); v {
	case "", "false", "0", "off", "no":
		return false, nil
	case "true", "1", "on", "yes":
		return true, nil
	default:
		return false, fmt.Errorf("%q is neither true nor false", v)
	}
}

func NewConfig() *Config {
	port := os.Getenv("SERVER_PORT")
	if port == "" {
		port = "8080"
	}

	host := os.Getenv("SERVER_HOST")
	if host == "" {
		host = "localhost"
	}

	// ENV is canonical and is the only source of Environment's value; the
	// legacy ENVIRONMENT variable is no longer read as a fallback. On its own it
	// counts as declaring the environment only when it names a local one: with
	// ENVIRONMENT=production alone, Environment is still the "development"
	// default, and calling that explicit would open the local-only gates on a
	// server its operator marked as production. An empty string does not count
	// as set. If both are set and disagree, EnvironmentConflict is raised and
	// main.go fails startup fatally.
	envValue, envSet := os.LookupEnv("ENV")
	envValue = strings.ToLower(strings.TrimSpace(envValue))
	envSet = envSet && envValue != ""
	legacyValue, legacySet := os.LookupEnv("ENVIRONMENT")
	legacyValue = strings.ToLower(strings.TrimSpace(legacyValue))
	legacySet = legacySet && legacyValue != ""

	environmentConflict := envSet && legacySet && envValue != legacyValue
	environmentExplicit := envSet || (legacySet && localEnvironments[legacyValue])
	environment := envValue
	if environment == "" {
		environment = "development"
	}

	llmBackend, mockLLMMode, mockLLMFixedResponses, mockLLMStreamDelay := parseMockLLMConfig()
	localLLMBaseURL := strings.TrimSpace(os.Getenv("LOCAL_LLM_BASE_URL"))
	localLLMModel := strings.TrimSpace(os.Getenv("LOCAL_LLM_MODEL"))
	localServerHost := strings.TrimSpace(os.Getenv("LOCAL_SERVER_HOST"))
	if localServerHost == "" {
		localServerHost = "localhost"
	}
	providerConnectionsPublicOnly, providerConnectionsPublicOnlyErr := guardSwitch(os.Getenv("PROVIDER_CONNECTIONS_PUBLIC_ONLY"))

	openAIKey := os.Getenv("OPENAI_API_KEY")
	anthropicKey := os.Getenv("ANTHROPIC_API_KEY")
	zaiKey := os.Getenv("ZAI_API_KEY")
	zaiBaseURL := strings.TrimSpace(os.Getenv("ZAI_BASE_URL"))
	geminiKey := os.Getenv("GEMINI_API_KEY")
	geminiBaseURL := strings.TrimSpace(os.Getenv("GEMINI_BASE_URL"))
	mistralKey := os.Getenv("MISTRAL_API_KEY")
	mistralBaseURL := strings.TrimSpace(os.Getenv("MISTRAL_BASE_URL"))
	deepseekKey := os.Getenv("DEEPSEEK_API_KEY")
	deepseekBaseURL := strings.TrimSpace(os.Getenv("DEEPSEEK_BASE_URL"))
	qwenKey := os.Getenv("QWEN_API_KEY")
	qwenBaseURL := strings.TrimSpace(os.Getenv("QWEN_BASE_URL"))
	xiaomiKey := os.Getenv("XIAOMI_API_KEY")
	xiaomiBaseURL := strings.TrimSpace(os.Getenv("XIAOMI_BASE_URL"))
	parallelAPIKey := strings.TrimSpace(os.Getenv("PARALLEL_API_KEY"))
	parallelSearchMode := strings.TrimSpace(os.Getenv("PARALLEL_SEARCH_MODE"))
	tokenEncryptionSecret := strings.TrimSpace(os.Getenv("TOKEN_ENCRYPTION_SECRET"))
	mcpOAuthRedirectURL := strings.TrimSpace(os.Getenv("MCP_OAUTH_REDIRECT_URL"))
	if mcpOAuthRedirectURL == "" {
		mcpOAuthRedirectURL = "http://localhost:8080/api/mcp-servers/oauth/callback"
	}
	mcpOAuthClientMetadataURL := strings.TrimSpace(os.Getenv("MCP_OAUTH_CLIENT_METADATA_URL"))
	mcpOAuthPostAuthURL := strings.TrimSpace(os.Getenv("MCP_OAUTH_POST_AUTH_URL"))
	if mcpOAuthPostAuthURL == "" {
		mcpOAuthPostAuthURL = "http://localhost:4200/integrations"
	}
	mcpOAuthAllowedRedirects := []string{}
	if v := strings.TrimSpace(os.Getenv("MCP_OAUTH_ALLOWED_REDIRECTS")); v != "" {
		for _, raw := range strings.Split(v, ",") {
			trimmed := strings.TrimSpace(raw)
			if trimmed != "" {
				mcpOAuthAllowedRedirects = append(mcpOAuthAllowedRedirects, trimmed)
			}
		}
	}
	mcpAllowLocalhostConnections := strings.TrimSpace(os.Getenv("MCP_ALLOW_LOCALHOST_CONNECTIONS")) == "true"
	mcpOAuthSweepInterval := 2 * time.Minute
	if v := strings.TrimSpace(os.Getenv("MCP_OAUTH_SWEEP_INTERVAL")); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed > 0 {
			mcpOAuthSweepInterval = parsed
		}
	}
	// Floors keep a mistyped value ("1ms") from purging before anyone can restore, or from
	// polling the database in a tight loop.
	accountDeletionGrace := atLeast("ACCOUNT_DELETION_GRACE_PERIOD",
		positiveDurationEnv("ACCOUNT_DELETION_GRACE_PERIOD", 14*24*time.Hour), time.Minute)
	accountDeletionPurgeInterval := atLeast("ACCOUNT_DELETION_PURGE_INTERVAL",
		positiveDurationEnv("ACCOUNT_DELETION_PURGE_INTERVAL", 10*time.Minute), 10*time.Second)
	mcpOAuthRefreshAhead := 15 * time.Minute
	if v := strings.TrimSpace(os.Getenv("MCP_OAUTH_REFRESH_AHEAD")); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed > 0 {
			mcpOAuthRefreshAhead = parsed
		}
	}
	mcpOAuthMaxFailures := 3
	if v := strings.TrimSpace(os.Getenv("MCP_OAUTH_MAX_FAILURES")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			mcpOAuthMaxFailures = parsed
		}
	}

	// Local-development defaults only. Deployed environments must set
	// ALLOWED_ORIGINS explicitly (comma-separated) — production hostnames are
	// deployment configuration, not compiled-in defaults.
	allowedOrigins := []string{
		"http://localhost:8081",
		"http://localhost:8082",
		"http://localhost:4200",
		"http://localhost:4201",
	}

	if allowedOriginsEnv := strings.TrimSpace(os.Getenv("ALLOWED_ORIGINS")); allowedOriginsEnv != "" {
		allowedOrigins = make([]string, 0)
		for _, origin := range strings.Split(allowedOriginsEnv, ",") {
			trimmed := strings.TrimSpace(origin)
			if trimmed != "" {
				allowedOrigins = append(allowedOrigins, trimmed)
			}
		}
	}

	signupPolicy, signupPolicyErr := signup.ParseDomains(os.Getenv("SIGNUP_ALLOWED_DOMAINS"))
	if strings.TrimSpace(os.Getenv("ALLOWED_EMAILS")) != "" {
		// Config loads before the logger.
		fmt.Fprintln(os.Stderr, "ALLOWED_EMAILS is no longer read and does not restrict sign-ups; use SIGNUP_ALLOWED_DOMAINS (email domains)")
	}

	// Parse billing feature flag
	requireBilling := false
	if os.Getenv("REQUIRE_BILLING") == "true" {
		requireBilling = true
	}

	enableAgentJobsScheduler := false
	if strings.TrimSpace(os.Getenv("ENABLE_AGENTJOBS_SCHEDULER")) == "true" {
		enableAgentJobsScheduler = true
	}
	agentJobsSchedulerDistributed := false
	if strings.TrimSpace(os.Getenv("AGENTJOBS_SCHEDULER_DISTRIBUTED")) == "true" {
		agentJobsSchedulerDistributed = true
	}

	agentJobsSchedulerLockKey := int64(80920031)
	if v := strings.TrimSpace(os.Getenv("AGENTJOBS_SCHEDULER_LOCK_KEY")); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			agentJobsSchedulerLockKey = parsed
		}
	}

	memoryEmbeddingBackfillLockKey := int64(80920033)
	if v := strings.TrimSpace(os.Getenv("MEMORY_EMBEDDING_BACKFILL_LOCK_KEY")); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			memoryEmbeddingBackfillLockKey = parsed
		}
	}

	agentJobsSchedulerLockRetryInterval := 2 * time.Second
	if v := strings.TrimSpace(os.Getenv("AGENTJOBS_SCHEDULER_LOCK_RETRY_INTERVAL")); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed > 0 {
			agentJobsSchedulerLockRetryInterval = parsed
		}
	}

	agentJobsSchedulerLockRetryJitter := 500 * time.Millisecond
	if v := strings.TrimSpace(os.Getenv("AGENTJOBS_SCHEDULER_LOCK_RETRY_JITTER")); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed >= 0 {
			agentJobsSchedulerLockRetryJitter = parsed
		}
	}

	callTimeouts := provider.DefaultCallTimeouts()

	regressionMode := os.Getenv("REGRESSION_MODE") == "true"

	s3FileBucket := os.Getenv("S3_FILE_BUCKET")
	awsRegion := os.Getenv("AWS_REGION")
	if awsRegion == "" {
		awsRegion = "us-east-2"
	}

	clientIPHeader, clientIPDirect := parseClientIPHeader(os.Getenv("CLIENT_IP_HEADER"))

	return &Config{
		Host:                                host,
		Port:                                port,
		Environment:                         environment,
		EnvironmentExplicit:                 environmentExplicit,
		EnvironmentConflict:                 environmentConflict,
		LLMBackend:                          llmBackend,
		MockLLMMode:                         mockLLMMode,
		MockLLMFixedResponses:               mockLLMFixedResponses,
		MockLLMStreamDelay:                  mockLLMStreamDelay,
		LocalLLMBaseURL:                     localLLMBaseURL,
		LocalLLMModel:                       localLLMModel,
		LocalServerHost:                     localServerHost,
		ProviderConnectionsPublicOnly:       providerConnectionsPublicOnly,
		ProviderConnectionsPublicOnlyErr:    providerConnectionsPublicOnlyErr,
		LLMRequestTimeout:                   durationEnv("LLM_REQUEST_TIMEOUT", callTimeouts.Request),
		LLMStreamTimeout:                    durationEnv("LLM_STREAM_TIMEOUT", callTimeouts.Stream),
		LLMStreamIdleTimeout:                durationEnv("LLM_STREAM_IDLE_TIMEOUT", callTimeouts.StreamIdle),
		AllowedOrigins:                      allowedOrigins,
		ReadTimeout:                         15 * time.Second,
		WriteTimeout:                        15 * time.Second,
		IdleTimeout:                         60 * time.Second,
		OpenAIKey:                           openAIKey,
		AnthropicKey:                        anthropicKey,
		ZAIKey:                              zaiKey,
		ZAIBaseURL:                          zaiBaseURL,
		GeminiKey:                           geminiKey,
		GeminiBaseURL:                       geminiBaseURL,
		MistralKey:                          mistralKey,
		MistralBaseURL:                      mistralBaseURL,
		DeepSeekKey:                         deepseekKey,
		DeepSeekBaseURL:                     deepseekBaseURL,
		QwenKey:                             qwenKey,
		QwenBaseURL:                         qwenBaseURL,
		XiaomiKey:                           xiaomiKey,
		XiaomiBaseURL:                       xiaomiBaseURL,
		ParallelAPIKey:                      parallelAPIKey,
		ParallelSearchMode:                  parallelSearchMode,
		TokenEncryptionSecret:               tokenEncryptionSecret,
		MCPOAuthRedirectURL:                 mcpOAuthRedirectURL,
		MCPOAuthPostAuthURL:                 mcpOAuthPostAuthURL,
		MCPOAuthAllowedRedirects:            mcpOAuthAllowedRedirects,
		MCPOAuthClientMetadataURL:           mcpOAuthClientMetadataURL,
		MCPAllowLocalhostConnections:        mcpAllowLocalhostConnections,
		MCPOAuthSweepInterval:               mcpOAuthSweepInterval,
		MCPOAuthRefreshAhead:                mcpOAuthRefreshAhead,
		MCPOAuthMaxFailures:                 mcpOAuthMaxFailures,
		AccountDeletionGracePeriod:          accountDeletionGrace,
		AccountDeletionPurgeInterval:        accountDeletionPurgeInterval,
		SignupPolicy:                        signupPolicy,
		SignupPolicyErr:                     signupPolicyErr,
		RequireBilling:                      requireBilling,
		ClientIPHeader:                      clientIPHeader,
		ClientIPDirect:                      clientIPDirect,
		ClientIPProxySecret:                 os.Getenv("CLIENT_IP_PROXY_SECRET"),
		PublicAPIURL:                        strings.TrimSpace(os.Getenv("PUBLIC_API_URL")),
		OnboardingCatalogue:                 os.Getenv("ONBOARDING_CATALOGUE"),
		EnableAgentJobsScheduler:            enableAgentJobsScheduler,
		AgentJobsSchedulerDistributed:       agentJobsSchedulerDistributed,
		AgentJobsSchedulerLockKey:           agentJobsSchedulerLockKey,
		MemoryEmbeddingBackfillLockKey:      memoryEmbeddingBackfillLockKey,
		AgentJobsSchedulerLockRetryInterval: agentJobsSchedulerLockRetryInterval,
		AgentJobsSchedulerLockRetryJitter:   agentJobsSchedulerLockRetryJitter,
		RegressionMode:                      regressionMode,
		S3FileBucket:                        s3FileBucket,
		AWSRegion:                           awsRegion,
		RunMigrations:                       strings.TrimSpace(os.Getenv("AUTO_MIGRATE")) == "true",
	}
}

// localEnvironments are the ENV values under which mock/destructive behavior
// may be enabled. Unknown explicit values are treated as non-local (fail
// closed) rather than defaulting permissively.
var localEnvironments = map[string]bool{
	"development": true,
	"test":        true,
	"local":       true,
}

// IsExplicitLocalEnv reports whether ENV (or the legacy ENVIRONMENT alias) was
// explicitly set to a local/test environment. This is the only gate that may
// enable a non-vendor LLMBackend ("mock" or "local") or DESTRUCTIVE_MIGRATION:
// the parsed Environment value defaults to "development" when unset, which
// would be fail-open.
func (c *Config) IsExplicitLocalEnv() bool {
	if !c.EnvironmentExplicit || c.EnvironmentConflict {
		return false
	}
	return localEnvironments[c.Environment]
}

// getenvFirst returns the first non-empty trimmed value for the given keys.
// Supports common .env typos (leading space before the key name).
func getenvFirst(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

// positiveDurationEnv reads a Go duration from name, keeping def when it is unset, unparsable or
// not positive.
func positiveDurationEnv(name string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if parsed, err := time.ParseDuration(v); err == nil && parsed > 0 {
			return parsed
		}
	}
	return def
}

// atLeast raises d to min, warning on stderr (config loads before the logger) when it does.
func atLeast(name string, d, min time.Duration) time.Duration {
	if d < min {
		fmt.Fprintf(os.Stderr, "%s=%s is below the minimum; using %s\n", name, d, min)
		return min
	}
	return d
}

// immediateAccountDeletionAllowed reports whether DELETE /api/user/delete may delete an account at
// once, skipping the emailed code and the grace period: only in regression deployments
// (REGRESSION_MODE, dev) and ENV=test (CI e2e, whose clean-up uses it).
func (c *Config) immediateAccountDeletionAllowed() bool {
	return c.RegressionMode || strings.EqualFold(strings.TrimSpace(c.Environment), "test")
}

// parseClientIPHeader reads CLIENT_IP_HEADER: the name of a header, or "none" for a server that
// visitors connect to directly.
func parseClientIPHeader(raw string) (header string, direct bool) {
	header = strings.TrimSpace(raw)
	if strings.EqualFold(header, "none") {
		return "", true
	}
	return header, false
}

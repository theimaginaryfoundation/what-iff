# Package: `internal/server`

## Role

HTTP **API server**: Gorilla mux router, OpenTelemetry/metrics middleware, CORS (also on 404 and 405, which mux serves without middleware, so a browser can read that an optional plugin's route is absent), dependency construction (datastore, S3, agent, scheduler), and registration of all `internal/handlers/*` routes under `/api`.

## Responsibilities

- **`Server`:** Holds config, logger, telemetry, Ent client, `sql.DB`, HTTP server, and optional **agent job scheduler** lifecycle.
- **`NewServer`:** Builds router, middleware (`setupMiddleware`), routes (`setupRoutes`), timeouts from `Config`.
- **`setupRoutes`:** Creates `datastore.Datastore`, `storage.FileStore`, a `metering.Meter` (production implementation when linked, otherwise no-op), `agent.Agent`, scheduler (`internal/agentjobs/scheduler` when enabled), then mounts handlers: health, share links (public `/api/shared/…` and the owner's `/api/share-links/…`), chat, memory, account export/import, personality, ritual, job, file attachment, user, model, agent job, MCP, role, etc. — a linked plugin may register additional routes (see `internal/plugins`).
  Plugins also get the server's lifecycle context (cancelled on `Shutdown`, once they have drained) and a `plugins.TurnStarter` (`plugin_turns.go`), which starts a turn as a user through `agent.HandleUserMessage`, the same path as the app and the webhook user mode.
  The same `agentTurnStarter` is the `plugins.TurnReviser`, which takes a turn back or regenerates it through `agent.SupersedeTurn` / `agent.RegenerateTurn`.
  It is also the `plugins.Completer`, which makes one stateless model call as a user through `agent.Complete` (no chat, memory or tools; metered with the plugin's source).
  And it is the `plugins.BackgroundCaller` (`CallSimple`), which makes one call as a user on the model chosen for the simple background role (the account's, else the deployment's) through `agent.CallSimple`, which refuses an account scheduled for deletion and meters the call as a plugin completion (quota check, usage recorded with the plugin's source); the plugin never picks the model.
  They also get a `plugins.AttachmentIngester` (`plugin_attachments.go`), which saves a file to a user's chat through the chat upload path (`handlerutils.ProcessUpload` then `StoreChatAttachment`), so a file a plugin brings in is checked, normalized, archived and chunked like one attached in the app.
  A file over `handlerutils.MaxUploadBytes` is refused (`plugins.ErrAttachmentTooLarge`) before anything buffers it.
  The ingester depends on a small interface (`attachmentDatastore`) plus the agent's file store and chunk pipeline, wired by `newAgentAttachmentIngester`.
  The attachment it returns goes on the plugin turn's message.
  The completer, the ingester and `SupersedeTurn` ask `Datastore.CheckAccountAccess` first, so a plugin does none of them for an account the build refuses.
  Sub-routers use `/api` prefix; some routes use `/api/v1/...` (see `server.go` comments).
- **`Config` (`config.go`):** Env-driven environment name (`ENV` only; a conflicting `ENVIRONMENT` stops startup), host/port, CORS, OpenAI/Anthropic keys, S3, **agent job scheduler** flags (in-process vs distributed lock), token encryption secret, `ClientIPHeader` (`CLIENT_IP_HEADER`, the proxy-set header share-link unlock and sign-in limits read the visitor's address from, ADR 0x051 §4; `none` sets `ClientIPDirect`, for no proxy) and `ClientIPProxySecret` (`CLIENT_IP_PROXY_SECRET`, which a request must carry for that header to count), and a `RequireBilling` feature flag — consumed by a private billing implementation when one is linked; a no-op otherwise.
  Payment-processor keys (`STRIPE_*`) are not part of `Config`: a linked billing implementation reads them from the environment itself, so the open-source server never looks at them.

## Key types and entry points

| Symbol | Notes |
|--------|--------|
| `Server` | `Start` (nil on a clean stop, before running requests have finished) and `Shutdown` (waits for them, then marks interrupted turns failed). |
| `NewServer` | Single composition root for the API process. |
| `Config` / `NewConfig` | Environment wiring for containerized/local deployment. |
| `Server.Handler` | The routes without a listener, for test servers. |

## Dependencies

- **Inbound:** `cmd/api-server` constructs `Server`.
- **Outbound:** Nearly all of `internal/*` — handlers, datastore, agent, middleware, storage, telemetry, scheduler.

## Non-obvious decisions

- **Explicit-ENV gating:** `Config` captures whether the environment was explicitly declared (`EnvironmentExplicit`, empty string ≠ set) and whether `ENV` and `ENVIRONMENT` conflict (`EnvironmentConflict`).
  `IsExplicitLocalEnv()` is the only gate allowed to enable a non-vendor `LLMBackend` (`mock`/`local`) or `DESTRUCTIVE_MIGRATION` — the parsed `Environment` defaults to `development` when unset, which would be fail-open.
  `cmd/api-server` fatals on conflict, an unrecognized `LLM_BACKEND`, `local` without `LOCAL_LLM_MODEL`, or a non-vendor backend / destructive flag outside an explicit local/test env.
- **LLM backend wiring:** `Config.LLMBackend` (`vendor` default / `mock` / `local`, env `LLM_BACKEND`) plus `LocalLLMBaseURL`/`LocalLLMModel`.
  When non-vendor, `setupRoutes` builds `provider.DenyNetworkHTTPClient()` and threads it into `agent.AgentConfig.HTTPClient`, the memory handler constructor, and the embedder handed to plugins through `plugins.Deps.CreateEmbedding`, so every provider SDK client is egress-denied at the transport (the local backend's own client is constructed separately inside `agent.NewAgent` with real egress).
- **Dependency metrics wiring:** before the datastore is built, `setupRoutes` calls `datastore.InstrumentEntClient` (ent query/mutation durations) and `database.RegisterPoolMetrics` (pool gauges).
  Directly on that base transport sits `provider.CredentialHTTPClient`, which sets each request's provider credential from a `providerkeys.Resolver` (one per server, chosen by `providerkeys.New` from the configured keys and the keys accounts stored), so every client sharing the transport resolves keys the same way and none is rebuilt per request.
  Gemini's native API takes its key as `x-goog-api-key`, so it has path-scoped rules: `/models` (images) and, for speech (ADR 0x052), `/interactions`, `/files` and the Files API upload under `/upload`.
  The memory and account-export handlers and the plugin embedder build their OpenAI clients without a key, gated on the resolver's `Configured(openai)`.
  `mountAccountKeyRoutes` mounts `internal/accountkeys`' and `internal/providerconnections`' routes only when the chosen resolver's `AccountsSupplyKeys()` is true; `GET /provider-access` (`internal/handlers/provideraccess`) reports the same resolver's answer.
  `/utility-models` (`internal/handlers/utilitymodel`) is mounted on the authenticated router with the datastore and the key resolver.
  Startup logs an error with the migration remedy when the `utility_model_settings` table can't be read, and keeps going: every utility call reads it, and one whose read fails skips its work.
  Provider connections list models through their own client, `listingHTTPClient`: the same network block, call timeouts and instrumentation, but **not** the credential transport, which would replace a key being tested with the account's stored one (ADR 0x027).
  With `PROVIDER_CONNECTIONS_PUBLIC_ONLY=true` (vendor backend only) that client is built on `netguard.NewHTTPClient(netguard.PublicOnlyControl, 0)` (`connectionBaseHTTPClient`), so a connection's listing and chat requests reach public addresses only (ADR 0x027 §7); the agent's connection client is the same one.
  A value that is neither on nor off stops the server from starting (`guardSwitch`).
  Plugins get a `providerconnections.Provisioner` over the same store, lister and presets (`plugins.Deps.ProviderConnections`), allowed built-in presets only when accounts supply keys.
  Their presets take the built-in providers' addresses from `builtinProviderURLs` (the same endpoint list as the credential rules) and the address of a server on this computer from `Config.LocalServerHost` (`LOCAL_SERVER_HOST`, default `localhost`; the container image sets `host.docker.internal`).
  The provider HTTP client is always non-nil now: `telemetry.InstrumentHTTPClient` wraps the deny transport under a non-vendor backend and `http.DefaultTransport` under `vendor` (the SDKs' own default is `http.DefaultClient`, so behaviour is unchanged), recording `http.client.request.duration` per attempt with the vendor from the request host; configured provider base URL overrides are added by `dependencyHosts`.
  Inside that instrumentation, `provider.WithCallTimeouts` bounds every attempt with `LLM_REQUEST_TIMEOUT`, `LLM_STREAM_TIMEOUT` and `LLM_STREAM_IDLE_TIMEOUT` (config fields `LLMRequestTimeout`/`LLMStreamTimeout`/`LLMStreamIdleTimeout`, defaults from `provider.DefaultCallTimeouts`, `0` disables).
  The same limits go to `agent.AgentConfig.LLMCallTimeouts` for the local backend's own client.
  Web search gets its own instrumented client that keeps `websearch.DefaultTimeout`, the file store is wrapped with `storage.Instrument`, and a linked email transport with `email.Instrument` (dependency `ses`); the no-op sender is left unwrapped.
- **Metering wiring:** `setupRoutes` calls `metering.New(dataStore, logger)` when it is non-nil.
  The private metering implementation registers `metering.New` via `init()` (reading its own configuration from the environment) and is linked by `cmd/api-server`; when omitted (e.g. the open-source build), `metering.New` is nil and `Agent.NewAgent` falls back to `metering.NoopMeter`.
- **Interrupted jobs (`interrupted_jobs.go`):** imports, exports, chat turns and personality media jobs run in detached goroutines, so a job whose process stops is left unfinished.
  `reconcileInterruptedJobs` marks those not written for a while as failed, at startup and then every minute.
  The bound per group (1 hour for imports and exports, 30 minutes for turns, 2 minutes for personality media jobs) is longer than a live job of that group goes without a write, because another instance may be running it.
  Thread rehydration jobs are not covered: failing the job alone would leave the chat's `rehydration_state` pending.
  `ReleaseDeadRehydrations` ends those together with their chat's state, once at startup; after that, a message in the thread does it for that thread.
  A pass at startup alone would miss the jobs that restart cut off, which were written moments before.
- **Scheduler:** `EnableAgentJobsScheduler`, `AgentJobsSchedulerDistributed`, advisory lock key and retry tuning — only one leader should run scheduled jobs in multi-instance deployments.
- **Shutdown order:** `Shutdown` first ends the background context (sweeps, account exports and imports, token refresh, backfill) and, side by side, lets running requests finish, stops the scheduler and drains the plugins.
  Each drain (`plugins.Deps.OnShutdown`) gets at most `shutdownDrainTimeout`, and the lifecycle context ends only after the last one.
  The lifecycle context is what the reply hook and the chat relays' turns and posts run on, so cancelling it first would lose the replies of turns that finish meanwhile.
  Then, side by side for at most `shutdownRecordTimeout`, interrupted turns, exports and imports are recorded and a token refresh under way, the sweep's or a turn's, is saved; no other one starts.
  In-flight turns must not be marked failed before the drains are over, because a relay may still be waiting for one.
- **Shutdown time budget:** 15 s for requests and drains, 5 s for recording and 5 s for telemetry (`cmd/api-server`), so 25 s at most.
  It stays under the 30 s that `docker-compose.yml` (`stop_grace_period`) and most platforms give a process; change them together.
- **Route ordering:** Comments in `server.go` document mux precedence (specific paths before `/{id}` patterns).
- **Request timeouts:** `ReadTimeout` and `WriteTimeout` (15 s each) run from the request's headers and cover the whole body and the handler's work.
  Routes with large bodies or slow calls extend them through `handlerutils` (`AllowSlowUpload`, `AllowSlowDownload`, `RefreshResponseWriteDeadline`).
  That needs every `ResponseWriter` wrapper to have an `Unwrap` method, as `statusRecorder` does.
  Share links are open to anyone, so they keep these limits.
- **HTTP metrics:** `otelmux` uses a **noop** `MeterProvider` so it does not emit semconv HTTP histograms (body size ×2 + duration); `metricsMiddleware` alone records `http_server_request_duration` with **`http.route`** = mux path template (normalized) or path regexp, else **`unmatched`** — never the raw URL path (avoids ID-shaped cardinality); **`http.status_class`** is `1xx`–`5xx` or `other`.

## Testing

- `testserver_test.go` — `newTestServer` builds the whole server (every route, plugins linked, optional ones switched on) on in-memory SQLite with the mock LLM backend, and `apiRoutes` lists what its router serves.
  Link a plugin there when `cmd/api-server` starts linking it, or its routes go unchecked.
- `routes_auth_test.go` — every route refuses a request without credentials, except those in `publicRoutes`, and `/v1/` routes refuse a user who is not staff; every route answers a CORS preflight, for the allowed origin only.
- `routes_ownership_test.go` — one account cannot read or change another's records by their ids, in the path (every route) or in the query or body (`foreignIDRequests`).
  A new path parameter must be added to `recordAt` or `otherPathValues`, and a new kind of record to `newAccount` in `account_records_test.go`; the test fails until it is.
- `openapi_test.go` — `openapi.yaml` documents every served route and no other, apart from the paths it marks `x-hosted-only` and the few in `undocumentedOnPurpose`.
- `config_test.go` — configuration parsing behavior, including explicit-ENV/`LLM_BACKEND` gating cases.
- `interrupted_jobs_test.go` — each listed job type is checked with its bound, Advanced drafts are saved first, and the passes repeat until the server stops.
- `server_test.go` — the request metric's route template and status class (`telemetry.HTTPStatusClass`), route normalization / `metricHTTPRoute`.
- `deadlines_test.go` — a handler behind the real middleware can extend its request's deadlines.
- `lifecycle_test.go` — a shutdown lets running requests finish and is not an error; a listener that can't open is.
- `plugin_turns_test.go` — the turn starter's and attachment ingester's guards, and the mapping of a rejected upload to the plugin-facing errors.
- `plugin_attachments_test.go` — the ingester end to end over fakes: size limit, chat lookup, save, unsupported type, provider and object-store failures.
- `account_key_routes_test.go` — the key routes follow the resolver's `AccountsSupplyKeys()`, including through a wrapping resolver.
- `shutdown_test.go` — plugins' drains run on a live lifecycle, beside the HTTP shutdown, and `Shutdown` waits for them; background work ends at once, and interrupted work is recorded after the drains.

## Related documentation

- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md) — **Backend**, **Infra & Operations**.

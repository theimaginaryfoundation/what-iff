# Technical Architecture

> A short overview for a first read. [`docs/ARCHITECTURE_SUMMARY.md`](docs/ARCHITECTURE_SUMMARY.md) is the current, detailed source, and each Go package documents itself in `internal/<package>/_PACKAGE_SUMMARY.md`. Where this page and those disagree, trust them.

## 🏛️ System Architecture Overview

WhatIff is a Go REST API, an Angular single-page app and a PostgreSQL database:

```
┌─────────────────┐    ┌─────────────────┐    ┌─────────────────┐
│   Angular SPA   │    │   Go API Server │    │   PostgreSQL    │
│   (Frontend)    │◄──►│   (Backend)     │◄──►│   + pgvector    │
└─────────────────┘    └─────────────────┘    └─────────────────┘
                              │
                              ▼
                    ┌─────────────────┐
                    │ Model providers │
                    └─────────────────┘
```

- **Model providers:** OpenAI, Anthropic, Google (Gemini), Z.ai (GLM), Mistral, DeepSeek, Qwen and Xiaomi are built in; OpenRouter, Ollama, LM Studio and custom servers can be added. By default each account adds its own keys in the app ([ADR 0x027](docs/adr/0x027-provider-connections.md)).
- **Files:** an S3 bucket, or a local directory when none is configured.
- **Authentication:** JWT access and refresh tokens.

## 🔧 Backend Architecture

### Layers

```
┌─────────────────────────────────────────┐
│              HTTP Layer                 │
│   internal/server, middleware, handlers │
├─────────────────────────────────────────┤
│       Agent and business logic          │
│   internal/agent, internal/agentjobs    │
├─────────────────────────────────────────┤
│              Data Layer                 │
│   internal/datastore, ent, storage      │
└─────────────────────────────────────────┘
```

`internal/server` is the composition root: `NewServer` builds the datastore, the file store, the agent and the handlers, and mounts the routes.
Dependencies are passed through constructors (`NewHandler(...)`, `NewAgent(...)`); there is no container.

### Handlers

Each API resource has a package under `internal/handlers`.
Handlers stay thin: read the user from the request context, decode and validate the request, call the datastore or the agent, and answer through `internal/handlers/handlerutils`, so every error has the same JSON shape.

A handler declares the datastore methods it needs as an interface in its own package (for example `chat.Store` in `internal/handlers/chat/provider.go`). `datastore.Datastore` satisfies it, and tests pass a stub.

### Middleware

- `internal/server` applies tracing, request metrics and CORS to every route.
- `internal/middleware` authenticates: `AuthMiddleware` for the app's routes, `WebhookAuthMiddleware` and `RequireWebhookScope` for `/api/webhooks/...`, and `RequireRole` where a role is needed.

### Extension points

A build can add routes and features without changing this repository's code:

- `internal/plugins` hands routes and services to linked plugins. The Discord, Buzz and Slack relays and remote sync are plugins, linked in `cmd/api-server/plugins.go`.
- Small packages with a replaceable implementation, such as `internal/metering` (usage limits) and `internal/email` (sending mail), do nothing or only log until a build links one.
- `web/app/src/app/extensions/` is the frontend's equivalent.

## 🎨 Frontend Architecture

The app in `web/app` uses standalone components, organized by feature:

```
src/app/
├── core/          # Services, guards, interceptors, models, cross-feature components
├── layout/        # App shell: sidebar, command palette, right panel
├── features/      # One folder per feature (chat, memory, personality, gallery, ...)
├── extensions/    # Files another build replaces to add its own UI
└── shared/ui/     # UI primitives
```

- Most signed-in routes are nested under `AppLayoutComponent`, which renders the sidebar, the page and the command palette (⌘K). Pages are loaded lazily.
- State lives in services, as Angular signals or RxJS streams. State that belongs to one page is provided by that page: `ChatPageComponent` provides `ChatSessionService`.
- Components use `OnPush` change detection.
- Conventions for screens are in [`web/app/docs/ui-style-standards.md`](web/app/docs/ui-style-standards.md) and [`docs/design-guide.md`](docs/design-guide.md).

## 🗄️ Database Architecture

### Schema

Entities are defined with Ent in `ent/schema`; the generated code in `ent/` is not committed (`make generate` writes it).
A user's records are reached through their owner.
The central entities:

| Entity | What it holds |
|---|---|
| `User` | An account, with its `Role`s and `UserPreference` |
| `Chat`, `ChatMessage`, `ToolCall` | Threads, their messages and the tools each reply used |
| `Personality`, `Mood`, `Ritual` | Personas, their modes, and skills (called rituals in the code) |
| `Memory`, `Embedding` | Long-term memories and their vectors |
| `FileAttachment`, `FileChunk` | Files, and the embedded text chunks used to search them |
| `Job`, `AgentJob` | Background work in progress, and the user's scheduled jobs |
| `Model`, `ProviderConnection` | Models and how to reach their providers |

### Migrations

With `AUTO_MIGRATE=true` the server creates and updates the schema when it starts, without dropping anything.
`DESTRUCTIVE_MIGRATION=true` also drops columns and indexes the schema no longer has. It is refused unless `ENV` names a local environment.

### Vector search

Memories and file chunks are stored as `vector(1536)` columns and searched in SQL with pgvector's L2 distance operator (`<->`), ordered by distance, up to a cut-off (`datastore.MemoryRelevanceThreshold` for memories).
The same queries filter by owner, so a search never leaves the account.

## 🔌 API Architecture

[`openapi.yaml`](openapi.yaml) is the full specification. Routes live under `/api` and follow REST conventions:

```
GET    /api/chat                         # List chats
POST   /api/chat                         # Create a chat
GET    /api/chat/{id}                    # Get a chat
PATCH  /api/chat/{id}                    # Update some of a chat's fields
DELETE /api/chat/{id}                    # Delete a chat

GET    /api/chat/{chatId}/chat-message   # List a chat's messages
POST   /api/chat/{chatId}/chat-message   # Send a message
```

The specification is also a build input: the end-to-end tests' types are generated from it, so a change to it needs `cd web/app && npm run sdk:generate`.

Outside programs use the smaller webhook surface; see [`docs/integrations.md`](docs/integrations.md).

## ⚙️ How a Reply Is Made

1. `POST /api/chat/{chatId}/chat-message` saves the user's message, creates a `Job` and answers `202 Accepted`.
2. The agent (`internal/agent`) builds a provider-neutral `provider.ModelContext`: the system prompt, the checkpoint summary, recent history, relevant memories, attachments and the message.
3. A provider adapter (`internal/agent/provider`) turns that into the vendor's request. The agent loop runs the tools the model calls and sends back their results until the model answers.
4. Text is written to the job as it streams. The app polls the job (every two seconds by default) and shows the text and the tool calls so far.
5. The reply is saved. When enough has been said since the last checkpoint, the agent extracts memories and summarizes the thread, so later turns can carry the summary instead of the full history.

Scheduled agent jobs run through the same agent, started by `internal/agentjobs/scheduler`. With several API instances, a Postgres advisory lock elects the one that runs it.

## 🛠️ Tools

The tools the assistant can call are listed in one provider-neutral catalog, `internal/agent/tools/catalog.go`. They include:

- **`find_context`** searches memories and files with the app's own pgvector index, and reads past conversations.
- **`list`** browses models, personalities, skills, files, conversations, jobs and connectors.
- **`generate_image`** uses OpenAI, Gemini, Z.ai or Qwen, whichever the user chose and has a key for.
- **`web_search`** and **`fetch_page`** are the app's own when `PARALLEL_API_KEY` is set; otherwise models whose provider has a web search use that ([ADR 0x021](docs/adr/0x021-first-party-web-search.md)).
- **Remote MCP servers** the user connects add their own tools.

## 📎 File Attachments

The accepted types (documents, spreadsheets, code, images, archives) are the `fileTypes` map in `internal/utils/fileutils.go`.

Uploads are handled in `internal/handlers/handlerutils` (`ProcessUpload`, then `StoreChatAttachment` or the equivalent in the personality and gallery handlers):

1. Detect the file type from the name and reject unsupported ones.
2. Buffer the upload to a temp file (30 MB cap) and normalize images (a JPEG stays JPEG at quality 90, anything else becomes a compact PNG; at most 2048 px on the long side; ADR 0x047 §9).
3. Create the `FileAttachment` record and archive the temp file to the object store (S3, or a local directory when `S3_FILE_BUCKET` is unset), plus a thumbnail for images. The object store is the only copy of the file; nothing is uploaded to a model provider.
4. Chunk and embed text files for `find_context` (pgvector).

At inference time an image attachment's bytes are read back from the object store and sent inline in the message (a base64 block for Claude, a data URL for OpenAI and the Chat Completions vendors).
The current turn's images go at full size. Prior turns replay only the 5 most recent images, as their thumbnails (ADR 0x038): every turn re-sends its history, and the provider SDKs' JSON encoding needs roughly ten times the request's image bytes in memory.

Images and files the assistant makes are saved to the object store as attachments too.

## 🔒 Security

- **Sign-in:** `POST /api/user/login` returns an access token (2 hours) and a refresh token (14 days), signed with `JWT_SECRET` and `JWT_REFRESH_SECRET`. `POST /api/user/refresh` exchanges the refresh token for a new pair. Changing the password ends the session: earlier refresh tokens stop working. Failed sign-ins and registrations are limited per visitor address, once `CLIENT_IP_HEADER` says how visitors reach the server. A build can link an external identity provider in front (`auth.ExternalAuthenticatorProvider`).
- **Ownership:** datastore queries filter by the signed-in user. A record that belongs to someone else is answered the same way as one that does not exist.
- **Secrets at rest:** passwords are bcrypt hashes. Provider keys, connector tokens and relay tokens are encrypted with `TOKEN_ENCRYPTION_SECRET`.
- **Startup checks:** the server refuses to start when any of those three secrets is missing, too short or a known placeholder.

To report a vulnerability, see [SECURITY.md](SECURITY.md).

## 🚀 Deployment Architecture

The API ships as a standard container (see `Dockerfile`), so any container
platform works: ECS/Fargate, Cloud Run, Kubernetes, Fly.io, or a plain VM.
A typical cloud topology is a load balancer in front
of one or more API containers, a managed Postgres instance with the pgvector
extension, object storage for file attachments (`S3_FILE_BUCKET`), and a CDN
in front of the static frontend build. `web/app/Dockerfile` builds the frontend
and serves it with nginx.

`docker-compose.yml` is for local development.

Infrastructure-as-code for the maintainers' hosted deployment lives outside
this repository and is not required to run the app.

Configuration is through environment variables, read in `internal/server/config.go` and by the packages that own them. `.env.example` describes them. The database is configured with `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD` and `DB_NAME`.

## 🧪 Testing

- **Backend:** Go tests with `testify`, using stub stores or an in-memory SQLite database. `make test` runs them.
- **Mock model:** `LLM_BACKEND=mock` serves replies from an in-process mock and blocks calls to model providers, so the whole stack can run without keys. `make mock-e2e` tests the backend that way.
- **Frontend:** Vitest unit tests (`npm test` in `web/app`) and a Playwright suite ([`web/app/e2e/README.md`](web/app/e2e/README.md)).

The workflows in `.github/workflows/` run these on pull requests: `pr-validation.yml` for the backend, `frontend-pr-validation.yml` for the app and `e2e-mock.yml` for the Playwright suite on the mock model.

## 🧩 Where to Add Things

1. **A tool:** its spec in `internal/agent/tools`, an entry in `catalog.go`, and its handler in `toolHandlers` (`internal/agent/processtoolcall.go`).
2. **A file type:** the `fileTypes` map in `internal/utils/fileutils.go`.
3. **An entity:** a schema in `ent/schema`, then `make generate`, then its queries in `internal/datastore`.
4. **An API endpoint:** a handler under `internal/handlers`, and `openapi.yaml`.
5. **A screen:** a folder in `web/app/src/app/features` and a route in `app.routes.ts`.

[`AGENTS.md`](AGENTS.md) has the commands and conventions for each.

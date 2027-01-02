# Repository Guidelines

## General Guidelines
- Don't create entire files in one forward pass. Iterate.

## Project Structure & Module Organization
- Backend (Go): `cmd/api-server/main.go`; additional binaries in `cmd/` (e.g. `generate-test-conversations`). Application code in `internal/{handlers,server,auth,agent,datastore,providers,middleware,...}`.
- Data layer: Ent ORM generated code in `ent/`; edit schemas in `ent/schema` and run `make generate` (do not edit generated files in `ent/` directly).
- Frontend (Angular): `web/app/`.
- Docs: `docs/`, `ARCHITECTURE.md`, `openapi.yaml`, `scripts/`.
- User guides: `web/app/guides/` (Markdown, shown in the app at `/guides`).

## Build, Test, and Development Commands
- `make help` — list tasks.
- `make run` — run API locally (reads `.env`); `make run-mock` — same but with the in-process mock LLM (no provider keys/egress).
- Local stack helpers: `make check-env`, `make db-up`/`db-down` (Postgres+pgvector in Docker), `make web` (Angular dev server), `make dev-up`/`dev-down` (background API), `make local-superuser` (interactive local admin), `make mock-e2e` (hermetic backend E2E, local/on-demand).
- `make fmt` / `make fmt-fix` — check/fix Go formatting.
- `make vet` — static analysis; `make test` — run Go tests; `make build` — verify the build (cross-compiles a throwaway `linux/amd64` binary; the `bootstrap` output name is a legacy artifact of the retired Lambda target).
- `make prompt-evals-diff` — show which background prompts (memory, scratchpad, summaries, …) your branch changes, by the requests they send; free. To measure the effect on a pull request, add the label `run-evals`: `cmd/prompt-evals/README.md`. A new background prompt needs a rig there.
- `make tidy` — check `go.mod`/`go.sum` are tidy; `make test-short` — tests without verbose output.
- `make generate` — regenerate Ent code after schema changes.
- `make test-postgres` — the Go tests SQLite cannot run (`TestPostgres_*`), on an isolated Postgres; `make upgrade-e2e` — start this build on a database filled by an earlier one. Both need Docker; run the second after a change in `ent/schema`.
- `make pre-commit` — run all pre-commit checks (`fmt vet tidy test build check-no-local-models check-compose-defaults check-public-hygiene check-package-summaries`). CI runs the same formatting/vet/tidy/build checks but regenerates Ent code first and uses `make test-ci` (mock LLM, dummy keys, race detector) as its test gate; the frontend is validated by its own `frontend-pr-validation` workflow. Passing locally is a strong signal, not a guarantee.
- Frontend: `cd web/app && npm install && npm start`.
- `make web-format` — format `web/app/src` with Prettier; `make web-format-check` is what CI runs.
- Docker stack: `docker compose up --build`. `make compose-smoke` builds the images and checks that stack on its own project and ports; run it after a change to a Dockerfile, `docker-compose.yml` or `nginx.conf`.
- **CI stays on `make` wherever a target exists.** A workflow step must not
  inline a raw command that duplicates a Makefile target (e.g. `go generate
  ./ent` instead of `make generate`) — call the target instead, so the
  Makefile stays the single source of truth for what the check actually runs
  and a developer can reproduce a CI failure locally with the same command.
  Exceptions: bare toolchain/cache steps with no repo-specific behavior
  (`go mod download`, `npm ci`), and CI-only bootstrapping that has no local
  dev equivalent (e.g. e2e workflows building and backgrounding a throwaway
  API binary with container-specific ports/env, which `make run`/`make
  dev-up` aren't shaped for). When adding a new CI step, check `make help`
  first; if the step's logic belongs in a target, add one rather than
  inlining it.

## Coding Style & Naming Conventions
- `.editorconfig` enforced.
  - Go: tabs, `gofmt` required; packages lowercase (no underscores); exported identifiers `CamelCase`.
  - JS/TS/JSON/YAML: 2-space indent; Prettier in `web/app/src`, checked in CI (`make web-format`).
- Keep handlers thin; business logic in services/datastore. Avoid editing files under `ent/` manually.
- API changes must update `openapi.yaml` and related docs.
- Frontend UI: read [`web/app/docs/ui-style-standards.md`](web/app/docs/ui-style-standards.md) before adding or changing screens in `web/app`. Use the `shared/ui` primitives and theme tokens, not browser defaults or one-off Tailwind: `ui-checkbox` for every checkbox (never a bare `<input type="checkbox">`), and `ui-data-table` + `ui-bulk-action-bar` for tables with selection.
- Frontend UX direction: for new screens and meaningful UI updates, also follow [`docs/design-guide.md`](docs/design-guide.md) (the MVP design guide: user job first, full state paths, accessibility, responsive checks). Apply it to the area you are changing; it is not a reason to retrofit working UI or a blanket requirement for unrelated PRs.

### Structure & reuse
Large files and near-duplicate code are a recurring review finding here. They build up one reasonable-looking addition at a time. Check for them as part of the change, not afterwards:
- **Search before writing.** Before adding a helper, request wrapper, mapper or status check, grep for an existing one (`internal/...`, `web/app/src/app/core/{services,utils}`, `features/*/helpers`). Reuse or extend it rather than writing a second copy. If you're about to write the second copy of something, extract it and use it in both places.
- **Watch the file you're growing.** When a change adds a new *responsibility* to a file that is already large (several hundred lines, or a service juggling many independent pieces of state), split along a real seam instead of appending. A seam is a group of state and methods that mostly touch each other, and that the rest of the file touches only through a few calls. Give the extracted piece a small, documented interface. Example: `features/chat/assistant-turn.ts` holds the in-flight-reply state that used to live inside `ChatSessionService`.
- **Keep the public surface stable when splitting.** Callers and tests should not have to change beyond internal references. Prefer a plain class or pure functions owned by the existing service over a new DI provider, unless the new piece really is shared.
- **Scope it.** Refactor what the change touches, and keep it behaviour-preserving: tests green before and after, ideally its own commit. Don't start unrelated refactors mid-task. Mention them in the PR or file an issue instead (see the `gh-issue` skill).

## Testing Guidelines
- Backend: Go `testing` with table-driven tests when appropriate. Files end with `_test.go`; test funcs `TestXxx`. Run `go test ./...` or `make test`.
- Frontend: `cd web/app && npm test`. Runs on Vitest via the `@angular/build:unit-test` builder (jsdom); Karma and Jasmine are gone.
- Frontend coverage: `make web-unit-coverage` runs the same suite with V8 coverage and rewrites the lcov `SF:` paths to repo-root-relative so Codecov's components match. `make lcov-summary LCOV=<path>` prints a total.
- Design review: `make design-review` (or `npm run design:review` from `web/app/`) writes a
  self-contained HTML before/after of every screen the visual suite covers, read from git
  rather than from a test run — a committed baseline update makes the visual suite pass, so
  an intentional design change otherwise leaves no trace in any report. See the
  `design-review` skill and `web/app/e2e/design-review/README.md`.
- Frontend E2E: Playwright suite in `web/app/e2e/` (`poms/`,
  `fixtures/`, `sdk/`, `tests/{functional,journeys,visual,a11y}`) — run via
  `npm run e2e`/`e2e:mock-llm`/`e2e:local-llm`/`e2e:mock-llm:visual`
  (see `e2e/README.md` for prerequisites). Full guidance: the
  `playwright-e2e` Claude Code skill and `web/app/e2e/README.md`.
- Prefer unit tests with mocks over hitting external services. Cover handlers, services, and critical utils.
- Context snapshots: when you add something a model can be sent, or a new situation that changes it (a setting, a source of context, a change between turns), add a conversation for it to `contextCases` in `internal/agent/snapshot_cases_test.go` and run `make contexts`. A change no conversation shows is a change nobody reviews. See `docs/context-snapshots.md`.

## Commit & Pull Request Guidelines
- Conventional Commits (seen in history): `feat:`, `fix:`, `docs:`, `ci:`, etc.
  - Example: `feat(auth): implement JIT user provisioning`.
- Before pushing: `make pre-commit` (or `make install-hooks` once to auto-run checks).
- **If you touched a `_PACKAGE_SUMMARY.md`, run `make reflow-package-summaries` and commit the result.** CI fails a summary line that holds more than one sentence (`check-package-summaries`). It is the check most often missed when `make pre-commit` can't run in full (for example on Windows, where `make test` needs CGO) and you run the other checks by hand. The reflow needs only Python 3.
- **If you touched `openapi.yaml`, regenerate the e2e SDK and commit it** — `cd web/app && npm run sdk:generate`. The spec is a frontend build input, so a backend-only PR that skips this fails `frontend-pr-validation`. Rationale and gotchas in the [architecture summary](docs/ARCHITECTURE_SUMMARY.md).
- PRs: clear description, linked issues, focused diff, tests added/updated, docs updated (README/ARCHITECTURE/OpenAPI, and the [user guides](#user-guides)). Include screenshots for UI changes.

## Architecture & package docs

Read these before reasoning about structure, module relationships, or any
change spanning multiple files — they are the source of truth this file
deliberately does not duplicate:

- **`docs/ARCHITECTURE_SUMMARY.md`** — start here. System architecture: purpose,
  layers, data flow, and cross-cutting rules (agent/model-context, data layer).
  It also defines the repo's documentation map and the `_PACKAGE_SUMMARY.md`
  template.
- **`internal/<package>/_PACKAGE_SUMMARY.md`** — per-package docs: role,
  responsibilities, key entry points, dependencies, non-obvious decisions, and
  testing notes. List them all with `find internal -name _PACKAGE_SUMMARY.md`.
  Write them **one sentence per line**: a long bullet continues on indented
  lines, one sentence each, rather than growing into a single huge line that
  every concurrent PR conflicts on. `make reflow-package-summaries` fixes a file
  mechanically (rendering is unchanged); CI runs `make check-package-summaries`.
- **`ARCHITECTURE.md`** — a short overview of the layers and patterns, for a first read.

**Anti-drift expectation:** any change under `internal/...` that affects
behavior, public API, dependencies, or documented behavior updates the relevant
`_PACKAGE_SUMMARY.md` — and `docs/ARCHITECTURE_SUMMARY.md` if it touches system
boundaries — **in the same PR**. The summary's "Documentation maintenance"
section is the authoritative version of this rule; follow it there rather than
relying on this summary of it. If the architecture summary itself looks
outdated, flag it rather than silently working around it.

## User guides

The guides in `web/app/guides/` are part of the product, and they are released with the code.
**A change to what people see or do updates the guides in the same PR**, screenshots included: new or renamed screens, buttons and settings, changed steps, limits or defaults, new features, and environment variables a guide lists.
Internal refactors need nothing.

1. Run `make guides-affected` on your branch: it lists guides describing code you touched. Also search the guides for the words on the screen you changed.
2. Follow the `user-guides` skill to write, take screenshots and handle wording that differs between editions.
3. Run `make guides-check`.

If nothing needs changing, say so in the PR rather than leaving the reviewer to wonder.

## AI Agent Rules
- Cursor/agent guidance lives in `.cursor/rules/*.mdc` (`general`, `api`, `datastore`, `ent`, `ui`, `uitesting`). Consult the relevant file before making substantive changes in that area.
- `CLAUDE.md` and `GEMINI.md` are intentional symlinks to this file (`AGENTS.md`) so every agent reads one source of truth. Edit `AGENTS.md`; do not replace the symlinks with copies (some editors, Windows checkouts, and archive/CI contexts may not preserve them). Their targets are relative, so any future move of these files must preserve the symlinks or update their targets in the same change.
- Agent skills follow the same one-source-of-truth pattern: `.agents/skills/` is the vendor-neutral source, and `.claude/skills/` contains relative symlinks into it so Claude Code's auto-discovery (which only looks in `.claude/skills/`) still finds them. Edit skill content under `.agents/skills/`; never edit through the `.claude/skills/` symlinks or replace them with copies. `make check-skill-symlinks` (CI-gated on changes under either skills tree or to `AGENTS.md`/`CLAUDE.md`/`GEMINI.md`) verifies every `.agents/skills/<name>` has a matching symlink and that the `CLAUDE.md`/`GEMINI.md` symlinks above exist — run it after adding or renaming a skill.

  For what each skill covers, read `.agents/skills/<name>/SKILL.md` — its
  frontmatter `description` is the summary. Listing them here as well only
  created a second copy to keep in sync, and the copy is the one that goes
  stale: a skill added or renamed under `.agents/skills/` is discovered
  automatically, but nothing makes this file follow. `ls .agents/skills/` is
  the authoritative list.

  Two notes that aren't derivable from the skills themselves: the
  `playwright-cli`, `playwright-component-testing`, and `playwright-trace`
  skills are generated by `npx playwright init-skills --loop agents` and should
  be refreshed with that command rather than hand-edited, and
  `playwright-component-testing` covers React/Vue component testing, so it is
  likely inapplicable here (this repo is Angular, e2e-only).

## PR feedback triage

To address the review feedback on a pull request, produce a triage plan first —
don't edit blind. The workflow lives in the `address-pr-feedback` skill:

- Collector: `.agents/skills/address-pr-feedback/scripts/collect.sh [<N>]` —
  resolves the PR (most recent authored by default) and returns reviews + inline
  + conversation comments as one pre-filtered JSON blob (regression tables and
  bare bot approvals dropped; structured findings and human comments kept).
- Method: `.agents/skills/address-pr-feedback/SKILL.md` — isolate in a worktree,
  triage by **author-first routing** (human comments are never filed as noise),
  present a grouped `file:line` plan.

Read-only — no commits, pushes, or PR replies. Claude Code triggers the skill
automatically; other agents and humans run the collector and follow SKILL.md.

## Security & Configuration Tips
- Never commit secrets. Copy `.env.example` → `.env`. Running natively requires `JWT_SECRET`, `JWT_REFRESH_SECRET` and `TOKEN_ENCRYPTION_SECRET` (Docker Compose generates them), and `AUTO_MIGRATE=true` on a new database; optional: `SERVER_PORT`. Provider keys are added in the app, not in `.env`.
- Deployment: ships as a standard container (see the root `Dockerfile`), runnable on any container platform. Infrastructure-as-code for the maintainers' hosted deployment lives outside this repository and is not required to run the app.

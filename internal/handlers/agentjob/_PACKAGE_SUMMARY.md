# Package: `internal/handlers/agentjob`

## Role

HTTP API for **agent jobs** — async/scheduled assistant work: CRUD, prompt/title/schedule updates, status, and linking jobs to chats.

## Responsibilities

- **`Handler`:** Routes under `/api/agent-job/...` (see `handler.go`): list, get, create, update (including schedule parsing via `parse_schedule.go`), delete, status updates.
  Schedule parsing (`Handler.parseSchedule`, shared by parse, create and update) that can't run for want of a key or of a model for the simple role answers 409 with the cause's code (`provider_not_configured`, `utility_model_not_set`, `utility_role_off`, `utility_model_unavailable`), not 400.
- Uses **`internal/providers.AgentJobProvider`** pattern where interfaces isolate datastore.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore` / provider interfaces, `internal/models`, `internal/agentjobs/schedule`, `mux`, `zap`.

## Non-obvious decisions

- Schedule strings and timezones interact with `internal/agentjobs/schedule` — keep error messages aligned with UI.
- **Update** checks the whole request before its first write, so a refused one saves nothing: it reads the schedule, and asks the datastore about the thread, personality, model and repeat series (`CheckAgentJobUpdate`).
  The prompt and parameters are checked by their own write, which comes first.
  The writes are still separate calls, so one that fails, or is refused because something changed since the check, can leave earlier fields saved.
- `follow_user_timezone` (create, and update when present) makes a recurring job run in the user's current timezone.
  It is never turned on by default.
  Jobs report `effective_timezone`; `timezone` stays the job's own zone, which the job falls back to.
- **Run now** (`run.go`): 202 when accepted; 429 `job_run_limit_reached` when the scheduler's `*RunLimitError` says the user is over the job run window (`details`: `limit`, `window_seconds`, `retry_at` when known, plus `Retry-After`); 409 `job_already_running` when a run of the job is already executing on any instance; 503 "AgentJob scheduler is not enabled" without a runner, and "AgentJob scheduler is not active" only for `ErrSchedulerNotActive` ([ADR 0x053](../../../docs/adr/0x053-manual-job-runs-on-any-instance.md)).
- The list takes one or more `status` values (comma-separated or repeated; an unknown one is a 400); the Jobs page opens on active, needs-setup and failed jobs.
- **Job parameters (ADR 0x044):** create and update carry `parameters` and `parameter_values`.
  Update saves the prompt, definitions and values in one `UpdateAgentJobParameters` call, since each is only valid against the others; the datastore checks them and sets the status.
  `params.go` maps the errors: a `*params.ValidationError` answers 400 `job_parameters_invalid` with it as details, and a missing value answers 409 `job_needs_values` with `missing_parameters`.
  Resuming (`PUT /status` active) and `POST /run` are refused while a parameter has no value, whatever the status.

## Testing

- `create_test.go` — parameters reach the datastore; an undefined placeholder is a 400 with details.
- `list_test.go` — `status` parsing, and the 400 for an unknown one.
- `run_test.go` — run now refuses a job missing parameter values (409).
- `update_test.go` — update flows, including partial `personality_id` / `model_id` patches and **400** on invalid overrides.
- `parse_schedule_test.go` — the 409 when no model can read a schedule, on all three routes, and refused updates saving nothing.
- `run_test.go` — run now: status gates, 503 for a missing or inactive scheduler, 429 with details for a rate-limited run.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md); [`internal/agentjobs/scheduler`](../../agentjobs/scheduler/_PACKAGE_SUMMARY.md).

# Package: `internal/handlers/role`

## Role

HTTP API for **user roles** (authorization labels) at `/api/roles/...` — listing and management for admin/support flows.

## Responsibilities

- **`Handler`:** Role routes in `handler.go` backed by datastore `role.go`.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/models`, `mux`.

## Non-obvious decisions

- Role checks for admin routes are enforced in middleware + handler — keep consistent with `internal/middleware` context keys.

## Testing

- `role_routes_test.go` — the routes over an in-memory database: create, read, list, update and delete, the refused requests with their statuses, and callers who are not staff.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — auth and admin.

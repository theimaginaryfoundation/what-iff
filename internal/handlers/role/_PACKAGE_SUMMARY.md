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
- **Built-in roles keep their names:** the code finds `user`, `admin` and `super_admin` by name, so the datastore refuses to rename or delete them and to give another role one of those names in any case (`ErrBuiltinRole`, answered as 409).
  Creating `super_admin` is allowed while it does not exist, as startup creates only the other two.

## Testing

- `role_routes_test.go` — the routes over an in-memory database: create, read, list, update and delete, the refused requests with their statuses, and callers who are not staff.
- `role_test.go` — the built-in roles' protection and managing other roles, through the routes over SQLite.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — auth and admin.

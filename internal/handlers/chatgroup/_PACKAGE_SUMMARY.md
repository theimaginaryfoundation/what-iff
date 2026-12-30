# Package: `internal/handlers/chatgroup`

## Role
Serves an account's folders and shared sandboxes (`ChatGroup`, ADR 0x069) over HTTP.

## Responsibilities
- `GET /chat-groups` answers all of them by name with their thread counts, unpaged (`models.MaxChatGroupsPerUser` bounds the list).
- `POST /chat-groups` (`{name, context_scope}`) creates one: `account` (the default) is a folder, `sandbox` a shared sandbox.
  With `from_chat_id` the shared sandbox is made around that sandboxed thread.
- `PATCH /chat-groups/{id}` (`{name, hidden}`, both optional) renames, or takes it out of the sidebar and puts it back.
- `DELETE /chat-groups/{id}` deletes and keeps the threads.
- A group that isn't the account's is a 404, a bad name or scope, or a thread no shared sandbox can be made around, a 400, and one past the limit a 409.

## Dependencies
- **Inbound:** `internal/server` mounts it on the authenticated router.
- **Outbound:** `internal/datastore` (through the `Store` interface), `internal/handlers/handlerutils`, `internal/middleware`.

## Non-obvious decisions
- Thin: the rules are in `internal/datastore/chat_group.go`.
- Which group a thread is in is the thread's own `group_id`, set through `internal/handlers/chat`; there are no membership routes here.

## Testing
- `handler_test.go`: what reaches the store, and each error's status and message.

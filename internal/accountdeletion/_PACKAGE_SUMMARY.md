# Package: `internal/accountdeletion`

## Role

Self-service account deletion, Google-style: the owner confirms with a code emailed to the account's address, the account is locked for a grace period (14 days by default) during which signing in offers only to restore it, and afterwards a purge deletes everything the account owns and leaves a tombstone with no content.

## Responsibilities

- **`Service`:** the owner's flow, served by `internal/handlers/accountdeletion` under `/api/account/deletion`.
  `Status`, `SendCode` (a six-digit code through the `email.Sender` seam, 15 minutes, five tries, at most one a minute), `Confirm` (schedules the deletion and locks the account), `Restore` (clears the request and the lock entirely).
  `Confirm` spends an attempt in one conditional update before comparing the code, so parallel guesses can't exceed the five tries.
  A code that could not be emailed is discarded, so the owner can ask for another at once.
  A failing `SelfService` hook makes `Status` show deletion as unavailable rather than failing; `SendCode` and `Confirm` still refuse.
- **`Purger`:** deletes one account.
  Purge hooks first (while the user row still exists), then the stored objects under `users/{id}/` and `exports/{id}/` (paged, `storage.PurgeAccountObjects`), then every table in `PurgeSteps` in batches of `DefaultBatchSize`, and last the user row, whose cascades take what is left.
  Idempotent: an attempt cut short is simply run again.
- **Without a code (`direct.go`):** `DeleteNow` is the immediate `DELETE /api/user/delete`, served only where `ENV=test` or `REGRESSION_MODE` (e2e clean-up); it records, purges and tombstones in one call.
  `ScheduleWithoutCode` schedules a deletion for a caller entitled to decide for the account (a partner deleting a user it provisioned, through `plugins.Deps.AccountDeletion`); it is restorable like any other.
- **`Runner`:** every instance runs one.
  Each tick tidies expired code requests and claims due deletions one at a time with a conditional update on the `account_deletions` row (`claimed_by`, `claimed_until`), renews the claim before each purge hook, each page of stored objects and each batch, and parks a failed attempt with backoff.
- **Inventory (`inventory.go`):** `PurgeSteps` lists the tables the purge deletes directly, `NotUserData` the tables that hold no account's data, and `CheckInventory` fails for any table in `ent/migrate.Tables` neither covers nor reaches through an `ON DELETE CASCADE` key.
- **Hooks (`hooks.go`):** `RegisterHook` / `RegisterHookFactory` attach a build's side effects: `SelfService` (refuse self-service deletion), `OnSchedule`, `OnRestore`, `OnPurge`.
  Once a schedule or restore commits, its hooks run on a context of their own (`afterCommit`), because the change stands even if the request that made it has gone.
  A failed `OnSchedule` is kept on the request (`ScheduleHookFailedRef`); a failed `OnRestore` is written to the audit log, since the request row is gone by then.

## Dependencies

- **Inbound:** `internal/server` builds the service, purger and runner and calls `InitHooks`; `internal/handlers/accountdeletion` and `internal/handlers/user` call them.
- **Outbound:** `internal/datastore` (the `account_deletions` table, `users.deletion_scheduled_for`, `ExecPurgeBatch`), `internal/storage`, `internal/email`, `internal/utils` (an error text the database takes).
- **Lock:** enforced outside this package: `internal/middleware.AuthMiddleware` answers `403 account_pending_deletion` for a locked account except on the deletion routes, `GET /api/user/profile` and the account export (the owner can still take their data out); webhook-token auth refuses the account's tokens; `internal/agent` refuses turns (relays, webhooks, jobs); the agent-job scheduler skips runs; `pushnotify.SkipLockedAccounts` drops pushes.

## Non-obvious decisions

- The lock lives on `users.deletion_scheduled_for` because every authenticated request already loads the user row, so the middleware check costs no query.
- `account_deletions` has no foreign key to `users`: the row is the request, the work item and finally the tombstone, and must outlive the user row.
  It never stores content or a plain-text email; `email_hash` is an HMAC of the lower-cased address under a key derived from `JWT_SECRET` (as share links key visitor addresses), and `refs` holds opaque billing references from hooks.
  Changing `JWT_SECRET` changes the hashes of later deletions only.
- Restore is refused once the purge is due or claimed, so a restore can never race a purge that has started deleting.
- The batched deletes select their batch with a subquery (`DELETE ... WHERE id IN (SELECT id ... LIMIT n)`), so the purge never reads rows into memory, and stored objects are listed a page at a time (`storage.ObjectPageLister`).
- Embeddings reference memories with `NO ACTION`, so the embeddings step must run before memories; tables keyed by a plain `user_id` or `chat_id` column (snapshots, compaction and merge logs, prompt changes, agent prompts, agent-job runs, chat tool and skill state) have no cascade at all and need their own step.
- Audit-log rows whose subject is the account are deleted; rows where it was only the actor (an admin acting on someone else) are kept, since they belong to the other account's record.
  System records with no personal data that keep logs and telemetry coherent are kept in general (the overlay keeps usage events and rollups the same way).
- A private build adds its own tables through the swap point `inventory_ext.go`, so the same inventory test guards the composed schema.
- Without an email transport (`email.NoopSender`) the code is logged at Warn, the same out-of-band channel the export link uses.
- Database backups are outside the purge: a purged account's rows live on in backups until they age out.

## Testing

- `inventory_test.go` — the real schema is fully covered, an uncovered table is reported, and cascades count only through `ON DELETE CASCADE`.
- `purge_test.go` — on SQLite with the real schema: a due account's rows and objects are gone while another account's are untouched, the tombstone keeps refs and the email hash, restore clears everything, and claims are exclusive and lapse.
- `service_test.go` — the code flow, resend throttling, attempt limits, expiry, a code that could not be sent, hooks outliving the request, and a hook refusing self-service.
- `internal/middleware/account_lock_test.go` — which routes a locked account may still call.

## Related documentation

- [`internal/datastore`](../datastore/_PACKAGE_SUMMARY.md)
- [`internal/middleware`](../middleware/_PACKAGE_SUMMARY.md)
- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md)

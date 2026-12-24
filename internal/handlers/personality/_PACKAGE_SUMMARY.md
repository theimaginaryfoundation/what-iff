# Package: `internal/handlers/personality`

## Role

HTTP API for **personalities** — CRUD, defaults, file attachments, and personality generation flows at `/api/personality/...`.

## Responsibilities

- **`Handler`:** Core routes in `handler.go`; file attachment helpers in `fileattachment.go`; provider binding in `provider.go`.
- Generation invokes `internal/agent` (see `generate.go`).
  A regenerate leaves the current draft in place; `SetFlowGenerated` replaces it when the run saves, so a run that fails loses nothing.
  Accepting an already accepted flow returns its personality (200) or 409 when that was deleted, and an accept that can't link its new personality deletes it, so a retry doesn't leave two.
  It keeps the personality when it can't check whether the link was saved, and the steps after creating it finish even if the client disconnects.
- **First-personality auto-default** (create, card import, generation accept) goes through `makeDefault` → `Store.SetDefaultPersonality`, a write of that one field.
  The handler never reads or writes the rest of the user's preferences.
- **Expressions:** slot CRUD in `expressions.go`; `POST .../expressions/generate-default-grid` (`expression_grid.go`) enqueues the default 3×3 grid; `POST .../expressions/generate-candidates` (`expression_candidates.go`) validates nine unique URL-safe keys + optional `reference_image_id` and enqueues an unassigned-candidates run (the UI's Generate modal assigns keepers via `PUT .../expressions/{key}`).
- **Character cards:** `card.go` serves `POST /personality/import/sillytavern` (a SillyTavern `chara_card_v2`/`v3` card as a JSON or PNG body, 8 MB cap) and `GET /personality/{id}/export/sillytavern` (`?format=png` embeds the card in the personality's cover image).
  The conversion rules live in `internal/stcard`; the handler only validates, uniquifies the name (`Name (2)`), creates the personality with the passthrough blob, and makes it the default when it is the user's first.
  An over-long prompt sheds `scenario`/`personality` with a warning rather than failing; one that is still too long is a 400 with `system_prompt_too_long`.
  A PNG card's picture is not stored by the server: the client attaches it as the cover image.
  A character book too big to flatten comes back in the response as `lore_files` for the client to upload through the normal file-attachment route.

## Dependencies

- **Inbound:** `internal/server`.
- **Outbound:** `internal/datastore`, `internal/agent`, `internal/models`, `internal/stcard`, `mux`, `zap`.

## Non-obvious decisions

- Personality files participate in **file search** and **vector store** tool wiring — coordinate with `internal/agent/tools_test.go` when changing attachment behavior.
- **Usage stats on single-personality responses:** `ListPersonalities` fills `stats` (thread count / last used) in the datastore, but `GetPersonality`/`UpdatePersonality` return zeroed `stats` (they sit on hot agent paths).
  `GET`/`PUT /personality/{id}` therefore call `attachUsageStats` (`Store.GetPersonalityUsageStats`) so the stand-alone page matches the list card (#129).
  A stats error is logged and the personality is still returned.
- **What a PUT keeps when omitted:** `system_prompt` and `scratchpad` (`omittedPersonalityText` sets `KeepSystemPrompt`/`KeepScratchpad` and the datastore doesn't write them), and the turn settings and context depth (`keepOmittedSettings`).
  Agents and checkpoints write the scratchpad too, so a client that flips a switch must not have to send its copy back.
  A present key replaces the text, an empty or null scratchpad clears it, and every other omitted field is reset.
- **A create that omits `expressions_enabled` turns it on** (the schema default): the handler decodes onto a personality with it set, and the card import sets it, since the datastore can't tell an unset bool from false.
- **Deleting a personality releases its attachment objects.**
  `DeletePersonality` reads the personality's attachment rows before the cascade and calls `storage.ReleaseAttachmentObjects` after it (reference counted, best effort).

## Testing

- `card_test.go` — card import (blob kept out of the prompt and responses, name collisions, lore files, rejection mapping, first-personality default) and export (native, reconstructed from a blob, 404/400).
- `card_png_test.go` — PNG import, shed-with-warning and still-too-long cases, and PNG export (embedded card, non-PNG cover converted, no cover, omitted fields restored).
- `generate_test.go`, `create_default_test.go` — generation and defaults.
- `expression_candidates_test.go` — candidate request validation and enqueue error mapping (fake `PersonalityAgent`).
- `usage_stats_test.go` — `stats` present on GET/PUT single-personality responses.

## Related documentation

- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md) — agent personalities.

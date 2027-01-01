# Package: `internal/providerconnections`

## Role

How accounts reach model providers (ADR 0x027): the `provider_connections` table, the presets that fill a connection in, listing a provider's models, and the routes an account manages its connections through.

## Responsibilities

- **Storage (`store.go`):** `Store` is the only code that writes `provider_connections`.
  A connection has a preset, a name, an optional flavor and address, and an optional key, encrypted with the deployment's token key (`Sealer`) and write-only: `Connection` carries only `has_key` and the last-four `hint`.
  Built-in connections (`SetBuiltinKey`, `Builtins`, `DeleteBuiltin`, `BuiltinKey`) back `internal/accountkeys`; at most one per built-in provider per account, enforced by the unique `(user_id, builtin)` index.
  `Create`, `Update`, `Delete` and `List` serve any connection; `List` puts built-in connections first.
  Each of an account's connections has its own name, ignoring case, because the model picker groups by it: one named after its preset takes the next free number ("Ollama 2"), and a name chosen twice answers `connection_name_taken`.
- **Presets (`presets.go`):** `Presets` lists the eight built-in providers (at the addresses the deployment reaches them at), OpenRouter, Ollama, LM Studio and Custom.
  Ollama and LM Studio default to the deployment's `LOCAL_SERVER_HOST` (`localhost`, or `host.docker.internal` in the container image), and their address is editable, as Custom's is.
  A connection given exactly its preset's address stores none, so it follows the preset if that default changes.
  `KeysURL` says where to create a key, for the presets where that is known.
- **Listing (`listing.go`):** `Lister.List` reads a provider's models through its OpenAI-compatible `GET {base}/models` or Anthropic-compatible `GET {base}/v1/models`, sorted by id.
  Anthropic pages are walked by hand, going on only while `has_more` is true and the cursor moved (the SDK's auto-pager never checks that, so a server ignoring `after_id` would be asked until the timeout); every listing stops at 50 pages or 5,000 models.
  A failure is a `ConnectError` with a stable code: `provider_address_not_public` (refused by `netguard` on a deployment that connects to public addresses only), `provider_unreachable` (any other network failure, or a timeout), `provider_key_rejected` (401/403), `provider_unavailable` (5xx or 429) or `provider_incompatible` (anything else, such as a 404 or a page that is not JSON).
  Its cause carries the provider's error fields (`openaierr.WithDetail`, since openai-go's own text is a bare status) and has the tested key redacted after, since a provider can echo it.
  Under the mock LLM backend it answers a fixed list and sends nothing.
- **Routes (`routes.go`):** on the authenticated router, mounted with the key routes only when accounts supply keys.
  `GET /provider-connections`, `POST /provider-connections` (lists first, stores only on success, answers with the connection and its models), `GET /provider-connections/presets`, `PATCH` and `DELETE /provider-connections/{id}`, `GET /provider-connections/{id}/models` (the live listing with which models are enabled) and `PUT /provider-connections/{id}/models` (enable and disable).
  A model enabled for the first time must be in the provider's listing, which is asked only then; at most `maxEnabledModels` (200) are on per connection; the default-model check locks the account's preferences first, as saving a new default and removing a connection do, so a default can't land on a model being turned off or removed; and a race on the same new model answers 409, not 500.
- **Connection models (`models.go`):** enabling a model creates its row on the `models` table (`connection_id` set, `provider` the connection's preset), or brings back the one disabled before; disabling soft-deletes it, so anything naming it fails clearly.
  The first model an account enables becomes its default when it has none (ADR 0x027).
- **Speech models (`speech.go`, ADR 0x052 §2):** a built-in provider's known speech and transcription models (`models.KnownSpeechModels`) are listed beside its chat models with their `kind`, voices and style support, whether or not the provider's own listing has them, and enabling one needs no listing.
  On OpenRouter, Ollama and Custom connections a speech or transcription model is added by id with a `kind` (and, for speech, its voices), also without the listing.
  A model's kind is set when its row is created and never changes; a speech model stores the voices it offers (`speech_voices`), the table's by default, narrowed or relabelled by the account.
  Only a chat model can become the default; speech and transcription models take no tools or images.
  A connection's models are deleted with it (the foreign key cascades), and neither the delete nor disabling may take away the account's default model (`default_model_in_use`).
  Capabilities come from the provider's listing where it reports them (OpenRouter: supported parameters and input modalities; Ollama: its native `/api/show`, asked per model; LM Studio: its native model list, `/api/v1/models` or `/api/v0/models`, in one request; both best effort, since their OpenAI-compatible lists report only ids; models that can't chat, such as embedding models, are dropped), then from what the app already knows about a built-in provider's models (`models.CatalogModel`), then from what is known about the API (Anthropic-compatible servers take tools; Anthropic's own models take images); the rest the account confirms when enabling.
  Adding a connection, or changing its key or address, needs the owner's password (`reauth.Confirmer`); a rename or a delete does not.
- **Endpoints (`endpoint.go`):** `Resolver.Endpoint` gives the agent the address, flavor and decrypted key behind an account's connection, for chat, sub-agent and job calls on its models (`internal/server` adapts it to `agent.ConnectionResolver`).
  A database failure is `ErrRead` (`agent.ErrConnectionUnread` to the agent), so a caller can tell it from a connection that is gone or not allowed.
  It refuses another account's connection (`ErrNotFound`), and one at an address the account chose while `CustomAddressesAllowed` is false (`ErrAddressNotAllowed`).
- **Provisioning (`provision.go`, ADR 0x027 §7):** `Provisioner` manages an account's connections for code acting on the account's behalf (handed to plugins as `plugins.Deps.ProviderConnections`).
  `Ensure` makes the connection called `Spec.Name` (ignoring case) what the spec says and enables `Spec.Models`, checking it as the routes do but without a password; when it already is as asked it writes nothing and calls no provider.
  A new model's capabilities left out are what the provider reports.
  A different preset or flavor under the same name is `ErrPresetChanged`; a built-in preset where the deployment supplies keys is `ErrBuiltinNotAllowed`; invalid input is a `*SpecError`.
  `Find`, `Models`, `List` and `Remove` (which keeps the default-model rule) round it out.
- **`CustomAddressesAllowed`:** whether accounts may choose an address.
  True by default; a deployment that serves the public binds it to false in an `init()`, which drops those presets from the list and refuses them with `custom_address_not_allowed`.
  `GET /provider-access` reports it.

- **Provider quirks, found by listing each real provider with a key it does not know (2026-10-29):** OpenAI, Anthropic, Mistral, DeepSeek, Qwen, Xiaomi, Meta and Moonshot (both 2026-12-23) answer 401 from the model list itself.
  z.ai's Anthropic-compatible model list answers without checking the key, so at its default address z.ai is listed through its OpenAI-compatible endpoint, which does; pointed elsewhere by `ZAI_BASE_URL`, it is listed where it was pointed, so the key never goes to a host the deployment did not configure.
  OpenRouter's model list is public, so its key is also checked against `/api/v1/key`.
  Google answers a bad key with 400, which for Google alone counts as a rejected key.
  OpenAI lists every model an account can reach, chat or not (about 140 in October 2026, some 55 of them for speech, transcription, images, video, embeddings or moderation, or completions-only), so its preset drops those by narrow name patterns (`openAICannotChat`); slow or costly chat models are still offered.
  Meta lists its image, video, voice and segmentation models too, which its preset drops the same way (`metaCannotChat`).
  Each quirk is a field on its preset (`Target`), not a branch in the listing code.
  Every listing offers short names (`shortName`): the provider's own without a vendor prefix ("Anthropic: "), or else the last part of the id without ":latest".
  Models whose short names would match, ignoring case, keep their full ids (`keepDistinctNames`), and each listed model carries the name it is offered under (`default_name`), which a cleared name goes back to.
  A model is listed under the name the account saved for it, kept while the model is off.
  On saving, no two of a connection's enabled models may share a name, ignoring case, and none on a built-in provider's connection may take the deployment's own model's name in that provider's group (`model_name_taken`); names are at most 100 characters.
  An `iF:` comment there marks the open decision on listing a deployment's catalog apart from account keys.

## Dependencies

- **Inbound:** `internal/server` (builds the store, lister, presets, routes and provisioner), `internal/plugins` (`Deps.ProviderConnections`), `internal/accountkeys` (built-in connections), `internal/handlers/provideraccess` (`CustomAddressesAllowed`).
- **Outbound:** `ent` (`ProviderConnection`), the OpenAI and Anthropic SDKs (model services only), `internal/telemetry` (error classification), `internal/reauth`, `internal/middleware`, `internal/handlers/handlerutils`, `internal/models`.

## Non-obvious decisions

- **Listing never sends the deployment's keys.**
  The SDK clients' defaults read `OPENAI_API_KEY`, `OPENAI_ORG_ID`, `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` from the environment, so the lister builds the SDKs' model services directly, without those defaults.
  A connection without a key sends no credential at all.
- **Listing does not go through the shared provider client.**
  Its credential transport replaces the key on any request to a built-in provider's host with the account's stored one, so a key being tested would never be the one sent.
  The server gives the lister its own client: the network block, the call timeouts and the instrumentation, without the credential transport.
- **Status codes are read from the SDKs' error types here,** not through `telemetry.ClassifyError`'s registry, which only knows them once `internal/agent/provider` has loaded.
- **A provider's error text is logged, never returned,** and the key is cut out of it where the `ConnectError` is made: a server can echo what it was sent, and no log line may contain a key.
- **`CustomAddressesAllowed` guards every route that reaches an account-chosen address** (adding, a new key or address, listing models), so turning it off also stops connections already stored; renaming and deleting reach nothing and stay allowed.
- **Nothing is cached:** each listing asks the provider.
- **The password check comes before any outbound request,** so an unconfirmed session cannot make the server reach an address.

## Testing

- `listing_test.go` — OpenAI's non-chat models dropped (real ids, both ways) and only for its preset; a built-in provider's known models prefilled with their capabilities, only on its own connection; against local test servers: a key echoed in a provider's error is redacted (mutation-checked); the connection's key is sent and the deployment's environment keys never are (mutation-checked: building the SDK client the usual way fails it), Anthropic paging, the stable code for each failure, the mock listing, address checks, and the presets, Anthropic paging that stops when the cursor does not move (mutation-checked) or at the page cap, z.ai listed at the configured address, `keys_url`, the capabilities OpenRouter reports, Ollama's `/api/show` (a failed lookup leaves that model unknown; embedding models dropped), LM Studio's native list in both versions (embedding models dropped; without it, models kept as listed), the short names models are offered under, and what is known about each API.
- `endpoint_test.go` — the endpoint behind a connection (the preset's address when none is stored, its own address, flavor and decrypted key), another account's refused, and stored connections stopping when custom addresses are turned off while a built-in one keeps working.
- `routes_test.go` — over in-memory SQLite (tables written by hand): adding a built-in connection that the key resolver then reads, a second one refused before any call (`provider_connection_exists`), a local server without a key and an address stored only when it differs from the preset's, Custom (any number), bad input rejected before any call, the password checked before any call (mutation-checked), a failed listing storing nothing, custom addresses turned off (for adding, and for connections already stored), edits (rename without a password; a new key tested and saved; a dead address leaving the connection as it was), a fixed built-in address, listing and deleting, other accounts' connections, and that every route needs an account; speech models (a built-in provider's known ones listed with their kind though the provider doesn't list them; enabling one taking the table's kind over the request's and never becoming the default; on an open-ended connection, added by id with voices, refused without any, narrowed later, while a chat model must still be listed; an unknown kind refused); enabling models (shown in the listing with their capabilities and the name the account gave them, stored with the preset and connection), disabling and enabling again keeping the row, the first enabled model becoming the default (mutation-checked), the default model protected from disabling and from its connection's removal, models going with their connection, and bad choices and other accounts refused, new models checked against the listing (and toggling existing ones never listing), and the per-connection cap; connection names unique per account, ignoring case, on adding and renaming.

- `provision_test.go` — over the same fixture: creating lists once and enables; an unchanged spec writes nothing and calls nothing (name matched ignoring case); a new key is listed then stored; a new model is checked against the listing and an unlisted one refused; capabilities asked for kept, and changed only when asked; built-in presets only where accounts supply keys; another preset under the name refused; the address policy and bad specs refused before any call; a failed listing storing nothing; find and remove scoped to the account; remove keeping the default model.

## Related documentation

- [ADR 0x027](../../docs/adr/0x027-provider-connections.md)
- [`internal/accountkeys`](../accountkeys/_PACKAGE_SUMMARY.md)
- [Architecture summary](../../docs/ARCHITECTURE_SUMMARY.md)

# Package: `internal/handlers/utilitymodel`

## Role

Serves an account's choice of model for each utility role: the background work, such as memory extraction or chat naming, that isn't the assistant talking (ADR 0x027 section 6).

## Responsibilities

- `GET /utility-models` returns `models.UtilityModels`: every role in `models.UtilityRoles` order, with the account's choice and the deployment's (`models.UtilityChoice`: a model, or off); with neither, the role is not set.
  The roles that run on audio models (`models.SpeechUtilityRoles`: `transcription`, dictation, ADR 0x052) are listed apart, in `speech_roles`, so nothing that asks for every background role asks for them.
- `PUT /utility-models/{role}` chooses the account's model for a role (`model_id`) or switches it off (`off`), exactly one of the two, and answers with every role after the change.
  A model choice may carry a `reasoning_effort` and a `service_tier`; a tier goes only on a model on OpenAI's own Responses API (`offersServiceTier`), the only API that takes one, and Off takes neither.
- `DELETE /utility-models/{role}` gives a role back to the deployment's choice; with none, it is a 409, since the role would quietly stop running.
- `PUT` and `DELETE /personality/{id}/background-model` set and clear a personality's background model, answering with the personality.

## Dependencies

- **Inbound:** `internal/server` mounts it on the authenticated router, with the datastore and the key resolver.
- **Outbound:** `internal/datastore` (`ListUtilityModelSettings`, `SetUtilityModel`, `ClearUtilityModel`, `SetPersonalityBackgroundModel`, `GetModel`, `ListModelsForUser`, through the `Store` interface), `internal/backgroundpolicy`, `internal/providerkeys`, `internal/models`, `internal/handlers/handlerutils`.

## Non-obvious decisions

- Accounts choose any model where they bring their own keys (`providerkeys` `AccountsSupplyKeys`), since then they pay for their background work.
  Where the deployment supplies the keys, `accounts_choose` is false and writes are a 403, unless `internal/backgroundpolicy` offers some models: they are listed in `offered_model_ids`, any other is a 400, and Off, an effort, a tier or a dictation model is a 403.
  With no policy, a choice stored before is not reported.
- It writes the account scope and the personality's model only.
  The deployment's choices are set elsewhere; this package only reports them.
- The datastore decides which models an account may choose (the catalog and its own connections' models); a refusal is a 400, "That model is not available".
- A catalog model whose provider the account holds no key for is refused as a 409 `provider_not_configured` naming the provider, since it would fail at every call; a connection model carries its connection's key.
  An experimental model the account hasn't opted into is a 403, and an account deleted while the request ran is a 401.
- An unset choice is `null`, not missing, so a client can tell "not chosen" from an older server.
- A role runs only on a model of its kind (`UtilityRole.ModelKind`): dictation on a transcription model, the rest on chat models.
  A model of the wrong kind is a 400 `model_wrong_kind` saying why (the datastore refuses it too), and dictation takes no reasoning effort or service tier.

## Testing

- `handler_test.go` — over a fake store: every role in order with both scopes, Off and not set, never another account's choice; choosing a model, then Off; clearing back to the deployment's choice, and refused with none; a personality's model set, cleared and refused; the models a deployment offers, and nothing but a model accepted for them; an effort and tier saved and reported, and refused when unknown, on Off, or (the tier) on a model whose API offers none; refusals (a model the account can't use, neither or both of a model and off, an unknown role, no signed-in account) that change nothing; a deployment that supplies the keys refusing account writes; a catalog model without a key refused as `provider_not_configured`; a deleted account answered 401; and a model that can't be read answered 500 before anything is saved; dictation listed in `speech_roles` only, the wrong kind refused both ways, and no tier on dictation.

## Related documentation

- [`internal/agent`](../../agent/_PACKAGE_SUMMARY.md) — how a role's model is resolved and called.
- [`internal/datastore`](../../datastore/_PACKAGE_SUMMARY.md)
- [ADR 0x027](../../../docs/adr/0x027-provider-connections.md)

# Package: `internal/handlers/provideraccess`

## Role

Reports which model providers the requesting account can reach, and whether its keys come from the deployment or from the account.

## Responsibilities

- `GET /provider-access` returns `models.ProviderAccess`: `keys_from` (`deployment` or `account`, from the resolver's `AccountsSupplyKeys()`) `providers`, those the account has a key for right now, in `models.ModelProviders` order, `connections`, how many connections of its own the account has (from `ConnectionLister`, the `providerconnections.Store`; built-in providers' keys are not counted, as they are in `providers`), and `custom_addresses`, whether an account may choose a provider's address (`providerconnections.CustomAddressesAllowed`).

## Dependencies

- **Inbound:** `internal/server` mounts it on the authenticated router with the server's resolver.
- **Outbound:** `internal/providerkeys`, `internal/providerconnections` (the account's connections), `internal/middleware` (the account), `internal/models`, `internal/handlers/handlerutils`.

## Non-obvious decisions

- It asks the same resolver every provider request asks, so the answer matches what a request would carry, in either mode.
- It states the fact only; what to tell the user (add a key, which screen) is the frontend's.
- It names providers, never keys.
- A failed read of the connections counts none, so the frontend asks for a key as it did before connections were counted.

## Testing

- `handler_test.go` — deployment keys, account keys, and an empty list (not null) when the account has none; no key value in any response; the account's own connections counted, built-in ones not.

## Related documentation

- [`internal/providerkeys`](../../providerkeys/_PACKAGE_SUMMARY.md)
- [Architecture summary](../../../docs/ARCHITECTURE_SUMMARY.md)

# Package: `internal/handlers/browser`

## Role

Serves the shared browser's routes (ADR 0x066): opening and closing a chat's browser, and the WebSocket of its live view.

## Responsibilities

- `GET /chat/{chatId}/browser` says whether this server has shared browsers and whether the chat has one open; without a browser host it answers `enabled: false`, and no other route exists.
- `POST /chat/{chatId}/browser` opens one, at an address if given; `DELETE` closes it.
- `POST /chat/{chatId}/browser/ticket` gives a single-use ticket for the live view.
- `GET /browser/live` upgrades to the WebSocket, takes the ticket as its first message and hands the connection to `browser.Service.Live`.

## Dependencies

- **Inbound:** `internal/server` mounts the chat routes on the authenticated router and the live view on the public one.
- **Outbound:** `internal/browser` (through `Browsers`), `internal/datastore` (`GetChatName`, whose chat it is), `internal/handlers/handlerutils`.

## Non-obvious decisions

- A web page can't send our `Authorization` header with a WebSocket, so a ticket stands in for it, sent as a message because an address ends up in access logs.
- The upgrade accepts only the app's allowed origins, or the API's own address.
- The live view ends with the server's lifecycle, not the request's: the connection was taken over from the HTTP server.

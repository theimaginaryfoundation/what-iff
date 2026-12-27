# Package: `internal/browser`

## Role

The shared browser beside a chat (ADR 0x066): a remote Chromium that the agent drives through its `browser` tool and the person watches and uses through a live view, both over the Chrome DevTools Protocol (CDP).

## Responsibilities

- **Configuration (`config.go`):** `Enabled` is the operator switch (`BROWSER_HOST`).
  `Start` builds the `Service` from the environment, runs the guard proxy the host needs and the pass that closes unused browsers and those of deleted threads.
- **Hosts (`host.go`):** `Host` opens, reaches and closes a browser.
  `chromium` gives each person a browser context in one Chromium, with the guard proxy as its only way to the web; `cloudflare` opens a Browser Run browser for each.
- **Guard proxy (`guardproxy.go`):** a forward proxy that connects to public addresses only, checked as each connection is made.
- **Service (`service.go`):** one open browser per chat, limits, control (`agent` or `user`), live view tickets, and closing.
  It asks the `metering.Meter` before a browser opens and records each one when it closes.
- **The agent's actions (`actions.go`):** `Prepare` checks an action and works out what the person must approve, without doing it; the returned `Step` does it, and refuses if the page changed in between.
- **Rules (`rules.go`):** `ClickRisk` and `KeyRisk` say which steps are big, `Site` what counts as one site, `CheckURL` and `AddressOrSearch` what may be opened.
- **Reading a page (`page.go`, `outline.go`, `picture.go`, `scripts.go`):** one tab for one call, the outline from the accessibility tree, and screenshots with secret fields painted over.
- **Frames (`frames.go`):** finds the page's frames, connects to those of other sites, which have a session, node ids and coordinates of their own, and translates between them.
  `watch` runs `paneJS` in all of them while a person watches, for copying and right clicks.
- **Live view (`live.go`, `live_input.go`):** the WebSocket's protocol: pictures, state, message boxes and lists to the client; pointer, keys, navigation and control from it.
- **Site tools (`sitetools.go`):** lists and calls the tools a page offers to agents (WebMCP); every call asks, because what one does can't be checked.
- **Site check (`check.go`):** how a site treats the browser, for `cmd/browser-check`.
- **`cdp/`:** the protocol client: calls, posts that don't wait, events.

## Dependencies

- **Inbound:** `internal/server` (starts it), `internal/agent` (the tool), `internal/handlers/browser` (routes), `cmd/browser-check`.
- **Outbound:** `internal/datastore` (`browser_sessions`), `internal/netguard`, `internal/metering`, `internal/models`, a WebSocket library.

## Non-obvious decisions

- Nothing a session depends on lives in memory (only what `wait` compares with): any instance can attach to a browser from its row, so the agent's turn and the live view need not share a process.
- What must be asked is decided from the element found on the page, never from what the model says about it, and the element is read again after the answer.
- A click is judged by what is at its point on the page (`target`), not by the element the agent named, and looked at again once the pointer is there: pages can put one thing over another.
- `Element.Digest` covers everything a form holds in full; `Fields` is only what the card shows.
- A message box that opens while nothing is connected can block its tab for good, so `attach` checks that the page answers, and `reopenTab` replaces one that doesn't.
- A closed browser is recorded with a meter decision made at closing: the one from opening it may have been made by another instance.
  `openFor` counts neither the time a late sweep added nor the time after a lost browser's last use.
- `attack_test.go` holds pages written to get past the approvals; a change to the rules or scripts should add to them.
- An element reference (`e42`) is a DOM node id and is good only for the document the agent last read.
  One in another site's frame carries `frame.key` too, which changes with the frame's document.
- `apartAt` refuses a frame shown scaled or turned: a lookup would find something other than what a click there hits.
- Anything a page says through `paneBinding` could come from any script in it, so it counts only just after the person pressed something.
- Site approvals live on the session rows and each new browser starts with those of the person's earlier ones, so there is no table of them; `ForgetBrowserSite` clears one from all rows.
- Everything a page shows is labelled as page content for the model; secret fields' values are left out.
- `live.moveMu` is held across calls to the browser and `live.mu` never is: the connection's read loop takes only `mu`, so holding it across a call would deadlock.
- `wait` compares the page with what the agent last saw (`wait.go`) and returns only what is new.
- Input from the person is posted without waiting: a click that opens a message box isn't answered until the box is.
- Tests drive a real Chromium (`BROWSER_TEST_PATH`, or an installed Chrome, Chromium or Edge) and are skipped where there is none.

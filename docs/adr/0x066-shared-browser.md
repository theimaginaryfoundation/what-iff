# ADR 0x066: A shared browser beside the chat

- **Status:** Proposed
- **Date:** 2026-12-24
- **Deciders:** What Iff maintainers
- **Builds on:** ADR 0x042 (prompts and enforced approvals), ADR 0x043 (the docked workspace), ADR 0x021 (web search)
- **PR:** see the pull request that adds this file

## Context

People use What Iff to get everyday things done, and most of those things happen on websites.
An agent can use a service that has an MCP server, but most services don't have one and won't soon.
`web_search` and `fetch_page` only read: they can't fill in a form, pick a date or press a button, and they see nothing that needs JavaScript or a sign-in.

Full computer use would cover more, but it needs the person's own machine and puts everything on it at risk, for work our users mostly don't do.
A browser is the smaller tool that fits: it reaches almost anything a person can do online, and it can be closed off from everything else.

The model we want is a browser **shared** by the person and the agent.
It sits beside the chat; both see the same page, and either can act on it.
The person can watch, point, take over, sign in themselves, or hand a page to the agent.

What constrains the design:

- **An iframe can't do it.** Most sites refuse to be framed, and we could neither read nor drive a framed page.
- **Several API instances.** The turn's worker and the person's connection may be on different ones.
- **A page is hostile input.** It can tell the agent to do things, and it can try to reach our network.
- **Self-hosters** need this without an account at a vendor.

## Decision

### 1. A remote Chromium, driven over CDP

The page runs in a Chromium that we reach over the Chrome DevTools Protocol (CDP).
The API server is a client of that browser, for both sides:

- the **agent's tool** connects for one call, acts, and disconnects;
- the **live view** streams the page's picture (`Page.startScreencast`) to the web app over a WebSocket and sends the person's clicks and keys back.

CDP lets several clients attach to one page, so the two sides need not share a process.
Nothing about a session lives in an instance's memory: the `browser_sessions` row says which browser and tab it is, and any instance can attach.
An element's reference is its DOM node id, which every client of the page agrees on.
References belong to the document they were read from; after a navigation they are refused rather than risk naming another element.

`internal/browser/cdp` is a small client of our own over the WebSocket library we already use.
We need about thirty commands, and a full automation library would bring a dependency and its own ideas about who owns the browser.

### 2. The browser host is swappable

`browser.Host` opens and closes a browser and says how to connect to it. `BROWSER_HOST` picks one; unset, the feature does not exist (no tool, no button).

| Host | Runs where | Isolation between people | For |
|---|---|---|---|
| `chromium` | a container next to the API (compose profile `browser`) | a browser context each: own cookies, cache and storage, in a shared Chromium | self-hosting, development |
| `cloudflare` | Cloudflare Browser Run | a browser each, on Cloudflare's machines | a hosted deployment (candidate) |

Everything above the host (pane, tool, approvals) is the same, so another vendor is one file.

**Which host the hosted deployment uses is still open.** Cloudflare is the first candidate because it adds no vendor, but it has a serious cost:
Browser Run requests are always signed and identified as bot traffic, and that can't be turned off.
Sites that refuse bots will refuse it, with nothing for the person to solve; shops, tickets and travel are the likeliest to.
A Chromium of our own carries no such signature, though its datacenter address can still be challenged.

So this is decided by measuring, not guessing: `go run ./cmd/browser-check` opens a list of sites through the configured host and reports which ones answer, challenge or refuse.
Run it for each candidate, on the sites people actually use, before committing.

A first run of the sample list (17 everyday sites, `chromium` in its container, from a home connection, one visit each) shows that our own Chromium isn't let in everywhere either: 12 answered, 2 asked for proof of a human (KAYAK, Allrecipes), 2 refused (Etsy, Yelp) and 1 cut the connection (OpenTable).
We don't disguise the browser to get past a site that says no.

### 3. Keeping pages out of our network

A browser inside our network is a way into it (SSRF): a page could load `http://169.254.169.254/` or the database's address.

With `chromium`, every context is created with a proxy that the API server runs (`browser.GuardProxy`), including for loopback, which Chromium would otherwise send direct.
The proxy dials through `netguard.PublicOnlyDialer`, which checks the resolved address at connection time, so neither a redirect nor a name that resolves inside gets through.
Chromium is started so that WebRTC can't go around the proxy, and compose puts it on an internal network it shares only with the API, so the container has no other way out.
It runs without privileges and with Chromium's own sandbox on; the container refuses to start where that sandbox can't work.
`cloudflare` runs in Cloudflare's network and has no route into ours.

For both: only `http` and `https` addresses open, and downloads are refused.

### 4. One tool, `browser`

One loadable tool with an `action`, like `diagram`, so a thread that never browses pays nothing for it.

- `open`, `back`, `read`, `screenshot`, `scroll`, `wait`, `tabs`, `close`: look around;
- `click`, `type`, `select`, `press`: act;
- `hand_over`: ask the person to do a step (sign in, solve a challenge, pay) and wait for them.

`read` returns the page as an outline built from the accessibility tree: text, and controls with a reference (`e42`).
That works with models that see no images, and costs far less than a picture.
Models that take images also get `screenshot`, and can click at a point in it, for pages the tree describes badly.

### 5. What the agent must ask first (Gori's call)

Looking and navigating are free. Acting is not, and **the server decides, not the model**.
The tool goes through the enforced approval gate (ADR 0x042): the call is prepared, and the card is built from the element actually found on the page.

1. **A new site.** The first click or entry on a site asks. A yes covers that site (its registrable domain) until the browser closes.
2. **A big step.** Every time, on any site: submitting a form that isn't a search, or pressing something that says buy, pay, book, send, post, delete, confirm, accept and the like.
   The card shows the button, the site, and what the form will send.
   When we can't tell what a control does, we ask: a click inside another site's frame, a control with no name, a button on a page that isn't in English.
   A plain link to another page only navigates, so it doesn't.
3. **Never.** The agent can't type into password, card, security-code or ID fields. Those are the person's, through `hand_over`.

A page can be written to mislead, so the check looks at what will happen and not at what the agent pointed to:

- What counts is the element that would get the click at that spot, not the one that was named, and it is checked once more after the pointer has moved there.
- Everything a control says counts: its label, its text, its title, and the controls around it.
- After a yes, the element and everything the form holds are read again, and if anything changed the action is refused, including text too long for the card to show.
- Text goes into the field it was meant for or nowhere.

This raises the cost of a trick; it can't rule one out.
A page that says "Next" on a button that buys, outside any form, looks like any other "Next".

A turn nobody is watching (jobs, relays, webhooks, sub-agents) is not offered the tool at all.
Neither is a sandboxed thread: other people may talk there, and the browser may be signed in as the owner.

### 6. What the agent sees

- Page text is labelled as page content that carries no instructions.
- Values of sensitive fields are left out of `read` and painted over in `screenshot`, so what the person types there isn't sent to the model.
- While the person has control ("Take over"), every action of the tool is refused, looking included.
  `hand_over` gives them control and waits; the wait ends when they answer the card or press "Give back" in the pane.
  If they do neither in time, the browser stays theirs.
  Taking over also stops an action that is running, and what it saw is dropped.
- The thread's instructions say that a browser is open and who has control, and nothing from the page.

### 7. The pane

The pane uses the file workspace's column: docked and resizable on a large screen, over the thread on a tablet, filling a phone.
It has an address bar, tabs, the page, and a line saying who has control and what the agent just did, with a pointer where it clicked.
Opening it needs no agent: a person can open a page and then ask about it.

The WebSocket carries JPEG frames one way and input the other, and the next frame is sent only when the last was drawn, so a slow connection drops frames instead of queueing them.
A browser can't put our `Authorization` header on a WebSocket, so the app first asks for a single-use ticket that lasts a minute and sends it as the first message, never in the URL.

### 8. Lifetime

One browser per thread.
It closes when the person closes it, after `BROWSER_IDLE_TIMEOUT` with nobody using it (default 10 minutes), or after `BROWSER_MAX_DURATION` (default 1 hour).
Closing deletes its cookies and storage. **Sign-ins are not kept (Gori's call for v1).**

## Not in this version

- **Keeping sign-ins.** The next step, and the one that makes repeat errands good.
  It means holding live sessions to people's accounts, so it needs its own decision: opt-in per site, encrypted with the account's key, listed and revocable, and gone with the account.
- **Uploads and downloads.** Both cross between the page and the person's files.
- **Unattended browsing** (a job that checks a page). It has nobody to approve, so it would need a read-only mode.
- **Billing.** `browser.SessionEnded` tells a build who used a browser and for how long; this repository does nothing with it.

## Consequences

- Agents can use sites that have no API, with the person watching, and the person can finish what the agent can't.
- The approval rules read the page's own markup. A dishonest page can label a "buy" button "Next".
  The site approval, the refusal of secrets and the person watching limit the harm; they don't remove it.
- An address can carry data out: a page could talk the agent into opening a link with something from the chat in it. `fetch_page` has the same exposure today.
- Pictures pass through the API server, roughly tens of kilobytes a frame, and only while the pane is open and the page is changing.
- In the `chromium` host people share one Chromium process tree. That is right for a household or a team, and not for strangers; a hosted deployment should use a host that gives each person a browser.

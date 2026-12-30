---
title: MCP Connectors
heading: MCP Connectors: Give Your Personalities Outside Tools
summary: Give personalities tools from outside services: connect with a token or automatic OAuth, discover tools after sign-in, test connections, and attach them to threads.
description: Let your personality use tools from outside services: add an MCP connector, sign in with a token or automatic OAuth, check it works, bring it into a thread, and keep your context lean.
intro: Let your personality check your issue tracker, read your dashboards, or talk to your own app, right in the middle of a conversation.
section: connect-and-extend
order: 10
editions: [oss, hosted]
covers: [web/app/src/app/features/integrations, internal/mcpoauth, internal/handlers/mcpserver]
---

Out of the box, your personality can search the web, keep notes, and remember things about you. **Connectors** let it do much more. A connector links WhatIff to an [MCP](https://modelcontextprotocol.io/) server: a small service that offers a set of tools, like "list my open issues" or "show this dashboard". Once it's connected, you can just ask ("what's on my plate this week?") and your personality will reach for the right tool, use it, and tell you what it found.

This guide walks you through adding your first connector, signing it in, checking that it works, and inviting it into a conversation. Along the way you'll learn how your personality decides which tools to use, and how to keep things tidy so your context stays lean.

<!-- slot: before-you-start -->
> **Before you start:** connectors reach servers over the network, so the server needs a public `https://` address. Programs that talk over standard input and output ("stdio" servers) can't be connected. For a server on the same machine as WhatIff, see `MCP_ALLOW_LOCALHOST_CONNECTIONS` in the [self-hosting notes](#self-hosting).
<!-- /slot -->

## 1. Add a Connector

Everything starts on the **Tools** page. Switch the sidebar to **Config** and open **Tools** (the wrench icon). You'll land on the **Connectors** tab: your connectors are listed on the left, and the **Add connector** form is on the right.

![The Tools page on the Connectors tab: three connectors (Tracker, Grafana and Team wiki) listed with their status, and an empty Add connector form beside them](images/mcp-connectors/tools-connectors@2x.png)
*The Connectors tab. Each connector shows its address, whether new threads get it automatically, and its status.*

Filling in the form takes a minute:

1. **Name and Description.** Your personality reads both when it decides which tools to use, so a little detail goes a long way. `Our issue tracker: issues, projects and cycles` tells it far more than just `Tracker`.
2. **Connector URL.** Paste the server's address, for example `https://mcp.example.com/mcp`. The service's documentation usually calls this its "MCP endpoint" or "server URL".
3. **Authentication mode.** Choose how WhatIff signs in to the service:
   - **Header token** if the service gave you an API key or token, or doesn't need a sign-in at all. See [Sign in with a token](#header-token).
   - **OAuth** if you sign in through the service's own login page and click "Allow". See [Sign in with OAuth](#oauth).
4. **Enabled by default in new threads** and **Let agents turn this on without asking** are optional; we'll come back to them in [Bring It into a Thread](#threads).
5. **When nobody is watching** sets which tools may run when you aren't there to see them. See [Keeping Your Accounts Safe](#safety). Then select **Create**.

Most connectors don't need anything under **Advanced**. It holds **Fixed tool arguments (JSON)** (values added to every tool call, such as a tenant ID; they aren't encrypted, so don't put secrets there), **Show interactive views**, and [**Custom headers**](#custom-headers).

## <a id="header-token"></a>2a. Sign In with a Token

This is the most common setup: the service gives you an API key or token, and you paste it into **Authentication token**. WhatIff sends it to the server, **exactly as you typed it**, as the `Authorization` header on every request.

That "exactly as you typed it" part matters, because of one small detail that trips up almost everyone the first time:

> **Remember to type "Bearer".** WhatIff doesn't add the word `Bearer` for you. Most services expect `Authorization: Bearer <token>`, so type `Bearer`, a space, and then your token:
>
> `Bearer glsa_7Hq2xNw9cK4mPz8rTb3V`
>
> If a connector fails its test with a `401`, a missing <code>Bearer </code> is the first thing to check.

![The Add connector form filled in for a Grafana connector, with the token field reading Bearer followed by the token, and a green message saying Connection successful, Tools discovered: 12](images/mcp-connectors/test-result@2x.png)
*A token connector, ready to go. Notice `Bearer` at the start of the token, and the successful test underneath.*

Not every service uses Bearer tokens. Whatever its docs say should go in the `Authorization` header, type exactly that:

<!-- table: What to type in the Authentication token field for different kinds of server sign-in. -->
| The service's docs say | Type this |
| --- | --- |
| `Authorization: Bearer <token>` | `Bearer <token>` |
| `Authorization: <key>` (no prefix) | `<key>` |
| `Authorization: Basic <base64>` | `Basic <base64>` |
| No authentication needed | Leave the field empty, and no `Authorization` header is sent. |

A couple of things worth knowing:

- <a id="custom-headers"></a>**A service that wants its key somewhere else,** such as an `X-API-Key` header, needs a custom header. Open **Advanced**, select **+ Add header** under **Custom headers**, and enter the header's name and value. You can add up to 10. Values are encrypted and never shown again. A few headers WhatIff sets itself, including `Authorization`, can't be added here.
- When you edit a connector later, the token field starts out empty so your saved token stays private. Leave it empty to keep the token you have, type a new one to replace it, or select the trash icon to remove it when you save.
- **Moving a connector to a new URL?** Enter its token again, and any custom header values. WhatIff only sends a saved token to the address you saved it for, so it asks rather than passing your old key to a new server.

## <a id="oauth"></a>2b. Sign In with OAuth

Some services don't hand out tokens. Instead, you sign in on their own page and approve access, just like "Sign in with…" buttons elsewhere. That's OAuth. It takes a few more steps than a token, but WhatIff can now set up the sign-in automatically when the service publishes the information it needs.

### <a id="automatic-oauth"></a>Automatic setup (recommended)

You usually don't need to create a developer app or look up OAuth endpoints yourself. WhatIff reads the server's published sign-in settings and gets an OAuth client when the provider supports it.

1. Enter the connector's name, description and URL. Choose **OAuth** as the authentication mode.
2. Under **Sign-in setup**, leave **Automatic** selected (the default for new OAuth connectors).
3. Optionally select **Check server**. WhatIff shows who handles sign-in, the requested permissions (scopes), and how it can get a client ID. This check doesn't sign you in or register a client.
4. Review the information and select **Create**. WhatIff discovers the settings again and registers or identifies its OAuth client as needed.
5. Select **Authenticate** in your connector list, sign in on the provider's page, and approve the permissions. WhatIff then asks the server which tools it offers.

> **What if automatic setup can't finish?** If the service requires a client ID you registered yourself, you can supply it and any client secret while keeping Automatic selected. If the server doesn't publish usable sign-in settings, select **Enter the settings by hand** and follow the manual instructions below. If the check says no sign-in is needed, use **Header token** and leave the token empty for a public server. If a token is required instead, enter the appropriate token.

### <a id="manual-oauth"></a>Manual setup: register WhatIff with the service

Use this fallback if the provider doesn't support automatic discovery, or if you need to enter custom endpoints or scopes. Select **Enter settings by hand** under Sign-in setup.

Look in the service's developer or API settings for a place to create an OAuth app (it might be called an OAuth client, an integration, or an application). It will ask for a **redirect URI**, sometimes called a callback URL. That's the address the service sends you back to after you approve access. <!-- slot: redirect-uri -->It points at your own server, for example:

```
https://whatiff-api.example.com/api/mcp-servers/oauth/callback
```<!-- /slot -->

It needs to match exactly: same `https`, no trailing slash, every character the same. Most providers reject a sign-in if even one character differs. To avoid typos, choose **OAuth** as the authentication mode in WhatIff and use the **Copy** button beside **Redirect URI**.

<!-- slot: redirect-uri-note -->
> The connector form always shows the right address for your server. The [self-hosting notes](#self-hosting) explain where it comes from.
<!-- /slot -->

When you save the app, the service gives you a **client ID**, and usually a **client secret** too. Keep that page open; you'll need both in a moment.

### Manual setup: fill in the connector

![The connector form in OAuth mode, showing the Redirect URI https://api.whatiff.chat/api/mcp-servers/oauth/callback with a Copy button, followed by the OAuth Authorization URL, Token URL, Client ID, Client Secret, Scopes and PKCE Policy fields](images/mcp-connectors/oauth-form@2x.png)
*Manual OAuth fields (older interface shown). Copy the Redirect URI into the provider's app settings, then fill in the details the provider gives you.*

Here's where each value comes from:

<!-- table: OAuth fields in the connector form and where to find each value. -->
| Field | What to put there |
| --- | --- |
| OAuth Authorization URL | The service's sign-in page for apps (its "authorize" endpoint), from its OAuth docs. It often ends in `/authorize`. |
| OAuth Token URL | Where WhatIff exchanges your approval for access (the "token" endpoint). It often ends in `/token`. |
| OAuth Client ID | From the OAuth app you registered with the provider. |
| OAuth Client Secret | From the same app. If the service didn't give you one (some apps are "public" clients), leave it empty. |
| OAuth Scopes | What you're allowing WhatIff to do, separated by spaces, like `read write`. The service's docs list them. Leave it empty to use the service's defaults. |
| PKCE Policy | An extra safety check during sign-in. Prefer **Required** when the provider supports PKCE, or **Supported** for compatibility. Only choose **Not Supported** for a provider that cannot use it. Automatic setup requires PKCE with S256. |

**Can't find those two URLs?** Many services publish them at `/.well-known/oauth-authorization-server` on their sign-in domain. Look for `authorization_endpoint` and `token_endpoint`.

### Sign in after manual setup

1. Select **Create** to save the connector.
2. Find it in your connector list and select **Authenticate**. WhatIff takes you to the service's sign-in page.
3. Sign in and approve access. You'll land back on **Tools** with a confirmation message if authentication succeeds. WhatIff automatically lists the connector's available tools; the status and tool count update when that check finishes.

**Who can finish a sign-in?** Only the WhatIff account that started it. After you approve, the service sends you back to WhatIff, which checks that you're signed in with that same account before it connects anything. If you're asked to sign in to WhatIff at that point (it can happen when you started from the mobile app and approved in your phone's browser), use the account you started from, within ten minutes. If WhatIff says the sign-in isn't confirmed yet, for example because your connection dropped, select **Try again**. Never approve access from a sign-in link somebody else sent you.

From here, WhatIff keeps you signed in by renewing access quietly in the background, as long as the service supports it (it needs to issue a refresh token). If renewal ever stops working, the connector's button changes to **Reauthenticate**; select it to sign in again, and you're back in business.

Want to cut WhatIff off from a service? Delete the connector, and revoke its access in the service's own settings as well. There isn't a separate Disconnect button yet.

## <a id="test"></a>3. Check That It Works

For a token connector, select **Test** before or after saving. WhatIff reaches out to the server with what's in the form, asks what tools it offers, and tells you how it went:

- **Connection successful. Tools discovered: 12.** You're all set, and that's how many tools the server offers.
- **Connection failed.** followed by the reason. The table below covers the usual suspects.

Because Test uses whatever's in the form, it's a handy way to try a URL or token before you commit to it. When you're editing a saved connector, an empty token field tests with the saved token, as long as the URL is the saved one. A successful test of the saved settings also resets the connector's status to **active**. A test of changes you haven't saved yet leaves the status alone.

For OAuth connectors, first save and select **Authenticate**. WhatIff automatically lists the available tools after sign-in. Once authenticated, you can also edit the saved connector and select **Test** to check it again. If you haven't signed in yet, the button reads **Authenticate to test**. A saved OAuth token can only be tested against the saved server address; save URL changes and authenticate as needed before testing.

<!-- table: Common connection test failures and how to fix them. -->
| If the message mentions | Try this |
| --- | --- |
| `status 401` or `403` | The server didn't accept the credentials. For OAuth, authenticate again and check the permissions the provider grants. For a header token, make sure it's current and starts with <code>Bearer </code> if the service expects that. |
| OAuth discovery failed or client ID required | Check the MCP URL and provider documentation. Use **Check server** to see the problem. Supply your own registered client ID when required, or enter the settings by hand if discovery is unavailable. |
| `status 404` | The address isn't quite the MCP endpoint. Double-check the exact path in the service's docs (it often ends in `/mcp`). |
| must use https | Use the `https://` address. Plain `http://` only works for local servers. |
| could not be resolved | That web address doesn't exist. Check for a typo. |
| localhost … disabled, or private network … not allowed | <!-- slot: private-network -->WhatIff refuses private addresses by default. Put the server somewhere public, or, for `localhost` only, set `MCP_ALLOW_LOCALHOST_CONNECTIONS` (see the [self-hosting notes](#self-hosting)).<!-- /slot --> |

## <a id="threads"></a>4. Bring It into a Thread

A connector sits quietly until you invite it into a conversation. That's on purpose: you decide which threads can use which services. To attach one:

1. Open the thread and select the **Tools** wrench icon in the rail beside the conversation. (On a phone, open the thread's context panel and choose **Tools**.)
2. Expand **Connectors**. **Connected** shows what this thread can use; **Available** shows your other connectors.
3. Select **Attach** to bring one in, or **Detach** to send it away. This only changes this thread.

![A thread's Tools panel: the built-in tools in groups, each with a checkbox, and an expanded Connectors section with Tracker under Connected (with a Detach button) and Grafana and Team wiki under Available (each with an Attach button)](images/mcp-connectors/thread-tools-panel@2x.png)
*The thread's Tools panel. Here, Tracker is attached, and Grafana and Team wiki are a click away.*

New connectors aren't attached anywhere until you say so. When a task needs one that isn't on in the thread, your personality can ask to turn it on, and you approve or deny it. Tick **Let agents turn this on without asking** on the connector to skip the question, including in scheduled jobs. If there's a service you want in most conversations, tick **Enabled by default in new threads** on the connector, and every thread you start from then on will have it attached. Threads you already have stay as they are; attach it to those by hand.

**Connectors can travel with skills and Modes, too.** Edit a connector and tick skills under **Also attach to skills**. Whenever a linked skill runs, whether in a thread or a [scheduled job](advanced-features.md), the connector comes along for that run. A Mode with that skill attached turns the connector on in any thread while the Mode is active, so the right tools show up exactly when you need them.

## <a id="discovery"></a>5. How Your Personality Uses Tools

You don't need to tell your personality which tool to call, or how. Just ask for what you want, the way you'd ask a colleague: "What's on my plate in the tracker this week?" Behind the scenes, it:

1. **Looks** at which connectors are attached and what tools they offer.
2. **Loads** the tools it needs: a few by name, or a whole connector's worth if the job calls for it.
3. **Uses** them, then answers you. Loaded tools stay ready in the thread, across replies, until it puts them away.

Curious what it actually did? Open the thread's **Tools** panel and switch to **Tool call history**. Every call is there with its inputs. To see what came back, open the call in the conversation itself; **Raw** there shows the exact data the connector sent. Connector tools show the connector's short ID in their name, like "Mcp 7a1b2c3d List Issues".

![Tool call history showing three calls in order: List with input kind mcp\_servers, Load Mcp Tools with a connector ID, and Mcp 7a1b2c3d List Issues with input assignee me, state open](images/mcp-connectors/tool-call-history@2x.png)
*Looking, loading, then using: one reply's tool calls, in order.*

### Keeping Your Context Lean

To use a tool, the model needs to be told about it: its name, what it does, and what it needs as input. These **tool definitions** take up room in the context window, just like the rest of the conversation. Here's how that works with connectors:

- **Attaching a connector costs almost nothing.** Until your personality loads tools from it, it only sees their names, and only when it goes looking.
- **Loaded tools take up room on every reply** until they're put away, because their full definitions are sent each time. Loading everything from a server with dozens of tools can add up to thousands of tokens.
- Tool **results** take room too. Live data, like status checks and metrics, is dropped after the reply; other results stick around for a few turns so the conversation can build on them.

![The thread's Context tab showing 18,640 of 200,000 tokens used, broken down into History, System prompt, Tool definitions at 19 percent, and Memories](images/mcp-connectors/context-tool-definitions@2x.png)
*The Context tab. The **Tool definitions** row shows what loaded tools are costing this reply.*

If that row is bigger than you'd like, a couple of easy habits help: ask for the specific thing you need rather than "load everything", and when you're done with a service, just say so: "you can unload the tracker tools now." [How Context Works](how-context-works.md) explains the rest of the context window.

## Status and Troubleshooting

Each connector in your list shows a status. When something needs your attention, the reason appears right underneath.

<!-- table: Connector statuses and what to do about each. -->
| Status | What it means |
| --- | --- |
| `active` | All good. WhatIff reached the server and saw its tools. |
| `expiring` | OAuth access is nearly up. WhatIff will renew it for you; nothing to do yet. |
| `needs_more_access` | The server wants permissions you haven't granted yet. Select **Reconnect for more access** and approve them. |
| `refresh_failed` | Something didn't answer just now: the server, or the service's sign-in when access was due for renewal. WhatIff keeps trying by itself, so you can wait, or select **Reauthenticate** to sort out a sign-in now. |
| `invalid` | The server turned WhatIff away, the service no longer accepts your sign-in, or your first sign-in didn't finish. For OAuth, select **Authenticate** or **Reauthenticate**. For a token, edit the connector, enter a working token, and save. |

If you see an amber warning badge under a connector's description, WhatIff can no longer read its saved token, and threads will skip it until it's fixed. Edit the connector, enter the token again, and save.

## <a id="safety"></a>Keeping Your Accounts Safe

Connectors are powerful, so it's worth a moment's thought about what you hand over:

- **A connector can do whatever its token or sign-in allows.** Your personality can use any tool it has loaded without checking with you first, including tools that change or delete things. Where you can, give it read-only tokens and narrow scopes, and attach write-capable connectors only to threads where you want them used.
- **Decide what runs when nobody is watching.** Scheduled jobs, sub-agents and chat apps like Discord use a connector with nobody there to see. **When nobody is watching** on the connector limits them: **Run any tool** (the default), **Run tools that don't delete or overwrite**, or **Only read**. It relies on how the server marks its tools; one it doesn't mark counts as able to delete or overwrite. Threads you're chatting in aren't affected.
- **Tool inputs go to the service.** When your personality calls a tool, the inputs it chooses (often drawn from your conversation) are sent to that server. Connect services you'd trust with that.
- **Your credentials stay private.** Tokens, client secrets, and OAuth sign-ins are encrypted when stored, and never shown again after you save.

## <a id="self-hosting"></a>Self-Hosting Notes

Running WhatIff on your own server? These settings on the API server control OAuth connectors:

<!-- table: Environment variables for MCP connector OAuth on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `MCP_OAUTH_REDIRECT_URL` | The redirect URI sent to providers, and the one the connector form shows. Set it to your API's public address plus `/api/mcp-servers/oauth/callback`. Default: `http://localhost:8080/api/mcp-servers/oauth/callback`. |
| `MCP_OAUTH_CLIENT_METADATA_URL` | Public HTTPS address of this deployment's OAuth client metadata document. By default, it is derived from the HTTPS callback URL at `/api/mcp-servers/oauth/client-metadata.json`. With an HTTP localhost callback, there is no default metadata document; dynamic registration can still be used if the provider allows it. |
| `MCP_OAUTH_ALLOWED_REDIRECTS` | Comma-separated web app origins people can return to after signing in, like `https://whatiff.example.com`. If yours is missing, Authenticate fails with "redirect\_after must be on an allowed origin". |
| `MCP_OAUTH_POST_AUTH_URL` | Where people land when no return page is known. Default: `http://localhost:4200/integrations`. |
| `MCP_ALLOW_LOCALHOST_CONNECTIONS` | Set to `true` to allow connectors that point at `localhost`. Leave it off on any server other people use. |

Most providers only accept `http://` redirect URIs for `localhost`. To use OAuth from anywhere else, serve your API over HTTPS.

## Coming Later

A few things aren't here yet: switching a connector's individual tools on or off, approving a connector's tool calls before they run, and a separate Disconnect button for OAuth.

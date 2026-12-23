---
title: Remote Sync
heading: Remote Sync to Your Own Server
summary: For self-hosters: copy your whatiff.chat threads to your own server automatically, and continue them with your own models.
description: For self-hosters: keep a copy of your whatiff.chat threads on your own WhatIff server, automatically, and continue them with your own models.
intro: Chat on whatiff.chat, and your own server at home keeps a copy to continue with your own models.
section: connect-and-extend
order: 40
editions: [oss, hosted]
covers: [web/app/src/app/features/remote-sync, internal/remotesync, internal/remotesyncplugin]
---

If you run WhatIff yourself, you've probably wished your phone conversations were waiting for you when you sat down at home. Until now, the only way to get them there was an account export: request it, wait for the email, download it, import it. That's a snapshot, and tomorrow's conversations aren't in it.

**Remote sync** closes the loop. Paste one read-only token into your home server once, and from then on it quietly fetches whatever's new from whatiff.chat whenever you use it.

> **For self-hosters, and in beta.** Remote sync runs on your own WhatIff server. In the hosted app, all you do is create a token. It works and it's careful with your data, but it's new, so tell us what feels weird: [open an issue](https://github.com/theimaginaryfoundation/what-iff/issues/new/choose).

## <a id="why"></a>Why You'd Want It

- **Your own models.** Continue a conversation on a model you run yourself (Ollama, LM Studio, anything OpenAI-compatible), or with your own provider API keys. The hosted app is handy on the go, but at home you're not limited to its models or its pricing.
- **A privacy line you draw.** Keep everyday chat on whatiff.chat, and carry on the conversations you'd rather keep to yourself at home. Everything you add there stays on your server, and nothing is ever sent back.
- **Spend where it makes sense.** Use your hosted allowance where it's convenient, and run long or heavy conversations at home on hardware or keys you already pay for.
- **A copy you own.** Every thread you have on whatiff.chat, kept automatically on a machine you control, not just when you remember to export.

## How It Works

- **It reads, never writes.** Your server pulls your threads from whatiff.chat with a read-only token you create there. Copies show up as ordinary threads in your thread list.
- **It syncs when you use it.** Opening the app at home, or coming back to it after a while, fetches whatever's new. It also syncs quietly about once an hour in the background, and there's a **Sync now** button for the impatient.
- **Continue anywhere.** Reply to a copied thread at home and it just works. Copies come with whatiff.chat's running summary, so your personality picks up a long conversation without re-reading all of it.
- **Using both is fine.** If you continue the same thread at home *and* on whatiff.chat, nothing is merged or lost. Your home thread stays exactly as you left it, and the whatiff.chat continuation arrives as a second thread named like *Trip planning (from api.whatiff.chat)*. From then on, that second thread is the one that keeps getting updates.
- **Sync never deletes or changes anything.** Delete a copy at home and it stays deleted. Deleting or editing something on whatiff.chat doesn't touch your copy.

## <a id="setup"></a>Setting It Up

You'll need a self-hosted WhatIff server (see the [quick start](https://github.com/theimaginaryfoundation/what-iff#-quick-start-docker)) and a whatiff.chat account.

### 1. Turn it on for your server

With Docker Compose, remote sync is **on by default**, so there's nothing to do. Anywhere else, set this in your server's environment (or `.env`) and restart:

```
REMOTE_SYNC_ENABLED=true
```

Your server also needs `TOKEN_ENCRYPTION_SECRET` (the compose stack generates one), because the token you paste is stored encrypted.

### 2. Create a read-only token on whatiff.chat

1. Sign in at [app.whatiff.chat](https://app.whatiff.chat), switch the sidebar to **Config**, open **Tools** and choose the **Webhooks** tab.
2. Name the token after your server, like *Home server*.
3. Under **What this token can do**, untick **Post messages** (it starts ticked) and tick **Read threads**. Remote sync only reads.
4. Select **Create Token** and **copy it now**: it's shown only once.

![The Create webhook API token card with the name Home server, Post messages unticked and Read threads ticked, and a Create Token button](images/remote-sync/hosted-token@2x.png)
*A token that can only read your threads. It never sees system prompts or memories.*

### <a id="personas"></a>3. Bring your personalities over (recommended)

Remote sync copies conversations, not the personalities behind them. A personality's prompt is private, and a read token deliberately can't see it. Copied threads are matched to your home personalities **by name**. You can either:

- **Import an export once.** On whatiff.chat, open **Import & Export** and choose **Export** (the download link arrives by email), then import that file on your server. This brings your memories, entities, skills, modes and jobs too (jobs come in paused). Threads that came over in the export are recognized later, so they're continued rather than copied twice.
- **Or just create a personality with the same name.** Make a *Vix* at home and every copied thread written with Vix picks it up straight away.

You can do this before or after the next step. Afterwards, the welcome screen tells you which names your threads are waiting for.

### 4. Paste the token at home

1. Sign in to your server. A brand-new account is asked to create a personality first, but the welcome screen also offers **Keep a copy of those threads here**, which goes straight to the next step.
2. On your home server, switch the sidebar to **Config**, open **Tools** and choose the **Remote sync** tab.
3. Leave **Server** empty (it uses `https://api.whatiff.chat`), paste the token into **Webhook token**, keep **Keep this server in sync** ticked, and select **Save**.

![The first-run welcome card with Generate a personality, Create manually and Browse personalities on Nexus buttons, and the line Talk on whatiff.chat too? Keep a copy of those threads here](images/remote-sync/welcome-offer@2x.png)
*A new account at home can head straight to Remote sync from the welcome screen.*

Saving checks the token with whatiff.chat first and tells you plainly if it's mistyped, revoked, or can't read threads. The first sync starts straight away: the status shows **Syncing…** and then **In sync**, with how many threads and messages came over. A big account comes over in rounds of 50 threads, one straight after another, until it's all there.

![The Remote sync tab showing Saved. The token works; syncing now., a status card marked In sync with 13 threads and 40 messages in sync and 0 forks, a Sync now button, and the Connection card with the server address, the saved token's last four characters, Keep this server in sync ticked, Save, and Stop syncing and forget the token](images/remote-sync/remote-sync-tab@2x.png)
*In sync. (This screenshot syncs from a test server rather than whatiff.chat.)*

If your threads are waiting for a personality, the welcome screen says which one:

![The welcome card saying Your 13 threads from whatiff.chat are here. They were written with Vix: create a persona with that name, or import your whatiff.chat export, and they will use it.](images/remote-sync/welcome-waiting@2x.png)
*Create a personality with that name, or import your export, and the threads use it.*

That's it. From now on, open the app at home and your threads are there.

## Day to Day

<!-- table: Everyday remote sync tasks and how to do each. -->
| You want to… | Do this |
| --- | --- |
| See what you said on your phone | Open the app at home, or come back to its tab after a few minutes away. New messages arrive a few seconds later. |
| Continue a conversation at home | Open the copied thread and reply. |
| Get it now, without waiting | **Tools** › **Remote sync** › **Sync now**. |
| Pause it | Untick **Keep this server in sync** and save. |
| Stop for good | **Stop syncing and forget the token**, then select **Revoke** on the token on whatiff.chat. Copies already at home stay. |
| Not have a thread at home | Delete the copy. Sync won't bring it back. |

## <a id="what-comes-over"></a>What Comes Over, and What Doesn't

<!-- table: What remote sync copies and what it does not. -->
| Comes over | Doesn't (yet) |
| --- | --- |
| Every thread, active and archived, with its name | Personality prompts and settings (bring them with an export, [step 3](#personas)) |
| Every message: who said it, what was said and when, plus the thread's running summary | Memories and entities (an export brings them; copied threads build new ones from what you say at home) |
| Which model and personality wrote each reply, as a label | Attachments and images (their names come over, the files don't) |
| Renames on whatiff.chat, unless you renamed the copy | Tool calls and model reasoning |

Copies are one-way, from whatiff.chat to your server.

## <a id="local-models"></a>Continuing on Your Own Models

To continue copied threads on a model you run yourself, point WhatIff at an OpenAI-compatible server such as Ollama, LM Studio or vLLM:

```
ENV=local
LLM_BACKEND=local
LOCAL_LLM_BASE_URL=http://host.docker.internal:11434/v1   # Ollama on this computer
LOCAL_LLM_MODEL=qwen2.5:14b                                # whatever you have pulled
```

Under Docker Compose the server runs in a container, where `localhost` means the container itself, so it reaches a model server on your computer as `host.docker.internal`. The model server has to listen beyond loopback: start Ollama with `OLLAMA_HOST=0.0.0.0`, or turn on serving on the local network in LM Studio. If you don't use Docker, `http://localhost:11434/v1` works.

`LLM_BACKEND=local` is only honored with `ENV` set to `local`, `development` or `test`, and serves every chat from that one model. With it, **Generate a personality** isn't available, and Advanced replies fall back to Standard. Or keep the default backend and give your server your own provider API keys (see `.env.example`).

## <a id="privacy"></a>Privacy and Security

- **The token can read every thread in your whatiff.chat account**, but never personality prompts, scratchpads or memories. Treat it like a password. Your server stores it encrypted, never logs it, and never shows it again beyond its last four characters. Revoke it on whatiff.chat at any time and syncing stops.
- **Nothing flows back.** Remote sync only reads from whatiff.chat. What you write at home stays at home.
- **Copying isn't moving.** Your conversations stay on whatiff.chat too. To remove something from there, delete it there.
- **Your server only talks to public `https` addresses** for sync, checked on every connection, unless you allow your local network.
- **New summaries are made at home.** Copied threads come with whatiff.chat's running summary. When there isn't one, or a lot has come over since it was written, your server summarizes the thread itself the next time you use it, with your models or keys, not whatiff.chat's.

## Troubleshooting

<!-- table: Common remote sync messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| No **Remote sync** tab under Tools | Your server runs without `REMOTE_SYNC_ENABLED=true`. Set it and restart. |
| "The token cannot read threads" | The token was made without **Read threads**. Create a new one with it ticked. |
| "The remote server did not accept the token" | It's mistyped, or was revoked on whatiff.chat. Paste a fresh one. |
| **Needs attention** | whatiff.chat refused the token during a sync, so syncing paused. Saving a working token resumes it. |
| **Will retry** | A sync hit a network or server problem. It tries again by itself. |
| A copied thread shows **Unassigned** | No personality at home has its name yet. Create one with that name, or import an export, and it takes those threads. You can also pick a personality for the thread yourself. |
| The link in the export email opens, but nothing downloads | Choose **Download** on the page it opens. If that does nothing either, turn off any ad blocker or browser shield for that page and reload it, or open the link in another browser. |
| Two threads with the same name, one ending "(from api.whatiff.chat)" | You continued it in both places, and both continuations are kept. |
| Syncing from a server on your own network fails | Set `REMOTE_SYNC_ALLOW_LOCAL_NETWORK=true` on the server doing the copying. |

## <a id="self-hosting"></a>Settings for Your Server

<!-- table: Environment variables for remote sync. -->
| Variable | What it does |
| --- | --- |
| `REMOTE_SYNC_ENABLED` | Turns remote sync on. Off by default, but on in Docker Compose. When it's off, the **Remote sync** tab under Tools doesn't appear. |
| `REMOTE_SYNC_INTERVAL` | How often copies sync in the background when nobody is looking at them, on top of syncing when the app is used. Default `1h`, at least `1m`, or `off` to sync only when the app is used. Each run is spread randomly over up to a fifth of the interval, so servers don't all call whatiff.chat at once. |
| `REMOTE_SYNC_MAX_THREADS_PER_RUN` | Threads per round, default `50`. A sync with more to do carries on with another round straight away. |
| `REMOTE_SYNC_ALLOW_LOCAL_NETWORK` | Allows `http://` and private addresses, for syncing from another WhatIff server on your own network (or for development). Otherwise sync only connects to public `https` addresses. |

## Coming Later

A few things aren't here yet: bringing personalities, memories and attachments over without an export, sending what you write at home back to whatiff.chat, marking copies in the thread list, linking a thread to the copy it split into, and showing on screen that a sync is running when you come back.

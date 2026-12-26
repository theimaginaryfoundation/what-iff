---
title: Webhooks & API
heading: Webhooks: Connect Other Apps to Your Threads
summary: Connect other apps to your threads: create an API token, send messages, follow replies, and read conversations over HTTPS.
description: Connect other apps to your WhatIff threads: create an API token, send messages, follow replies, and read your conversations over HTTPS.
intro: Post a message into a thread, wait for your personality's reply, and read the conversation back, all from your own app, script, or automation.
section: connect-and-extend
order: 30
editions: [oss, hosted]
covers: [web/app/src/app/features/integrations/integrations-webhooks-tab.component.html, web/app/src/app/features/integrations/integrations-webhooks-tab.component.ts, docs/integrations.md]
---

Webhooks use plain HTTPS and JSON, so they work from `curl`, a script, or any language. Every call acts as **you**, using a token you create and can revoke at any time.

## What You Can Do

<!-- table: What each webhook request does and which token permission it needs. -->
| You want to | Use | Token needs |
| --- | --- | --- |
| Post a message into a thread and get a reply | `POST /webhooks/chat/{chatId}/messages` | Post messages |
| Check whether a reply has finished | `GET /webhooks/job/{jobId}` | Read threads |
| Read a thread's messages | `GET /webhooks/chat/{chatId}/messages` | Read threads |
| Read a thread's running summary | `GET /webhooks/chat/{chatId}/summary` | Read threads |
| Read one message | `GET /webhooks/chat/chat-message/{messageId}` | Read threads |
| List your threads, optionally for one personality | `GET /webhooks/chat` | Read threads |
| List your personalities, to pick one | `GET /webhooks/personality` | Read threads |

A token can only ever see and change **your own** threads. It can't create, edit, or delete threads or personalities, change settings, or read a personality's instructions, scratchpad, or memories.

## 1. Create a Token

1. Open **Tools** in the sidebar (the wrench icon) and choose the **Webhooks** tab.
2. Give the token a name that says what it's for, like `Slack bridge`.
3. Choose what it may do: **Post messages** lets the app post into your threads and trigger replies; **Read threads** lets it read your threads, messages, reply progress, and personality names. Tick only what the app needs. A bridge usually needs both; a read-only dashboard needs only reading. The **MCP** permissions are for something else: [using WhatIff from other agents](use-from-other-agents.md).
4. Select **Create Token** and copy the token. It starts with `wht_` and is shown **once**.

Each token shows what it can do and when it was last used. Revoke one at any time and anything using it stops working immediately.

<!-- slot: plan-note -->
<!-- /slot -->

### Where to Send Requests

The examples use two placeholders:

<!-- slot: api-address -->
```
export WHATIFF_API="http://localhost:8080/api"   # your API server's address, plus /api
export WHATIFF_TOKEN="wht_..."                   # the token you just copied
```
<!-- /slot -->

Send the token in the `Authorization` header on every request: `Authorization: Bearer $WHATIFF_TOKEN`.

## 2. Find the IDs You Need

A **thread's ID** is the last part of its address. Open the thread in WhatIff and copy it from the URL: `https://<your WhatIff address>/chat/<chatId>`.

You can also list your threads (needs **Read threads**):

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/chat?limit=5"
```

## 3. Send a Message

```
curl -s -X POST "$WHATIFF_API/webhooks/chat/$CHAT_ID/messages" \
  -H "Authorization: Bearer $WHATIFF_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"mode": "user", "message": "Summarise the latest alerts"}'
```

`mode` says what you want to happen:

<!-- table: The three message modes, what each does, and what comes back. -->
| Mode | What it does | Response |
| --- | --- | --- |
| `user` | Posts your message as you, and your personality replies. | `202 Accepted`, with a `job_id` to follow |
| `background` | Asks your personality to do something without adding your instruction to the thread. Optionally add `"model_id": "<id>"` to use a different model for this run. | `202 Accepted`, with a `job_id` |
| `assistant` | Adds a message to the thread as the assistant. Nothing is run. Handy for notes and alerts. | `201 Created` |

You can also send `"client_timezone": "Europe/London"` so the personality sees times in your timezone.

A `user` message answers like this:

```
{
  "id": "5b0e8f1a-6c1d-4b8e-9d51-2e4f7a9c0b33",
  "job_id": "8d9b7e54-3f0a-4a52-9a43-0f6f2d7a1c11",
  "type": "chat_message",
  "mode": "user"
}
```

`id` is your message's ID. `job_id` is the reply being written. Replies take a few seconds, so the call returns right away and you follow the job.

A `background` message counts as one of your [10 job runs in 30 minutes](advanced-features.md#how-often-jobs-can-run). It always runs, but it can leave less room for your scheduled jobs.

<!-- slot: cost -->
> **What it costs.** A `user` or `background` message runs your personality, so your model provider bills it like any other reply. An `assistant` message runs no model, so it costs nothing.
<!-- /slot -->

## 4. Get the Reply

Ask about the job until it has a `result_id`:

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/job/$JOB_ID"
```

```
{
  "id": "8d9b7e54-3f0a-4a52-9a43-0f6f2d7a1c11",
  "job_type": "chat_message",
  "status": "inference_complete",
  "result_id": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d",
  "created_at": "2026-10-01T14:30:05Z",
  "updated_at": "2026-10-01T14:30:11Z"
}
```

- **`result_id` appears** as soon as the reply exists, when `status` reaches `inference_complete`. That is the ID of the reply message.
- `status` finishes at **`complete`** once the reply's follow-up work (picking an expression, tidying up context) is done too. You don't need to wait for it.
- **`failed`** or **`cancelled`** means no reply is coming. A failed job has an `error` saying why.
- Earlier values (`pending`, `processing`) mean it's still working. Check again in a second or two.

Then read the reply:

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/chat/chat-message/$RESULT_ID"
```

```
{
  "id": "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d",
  "chat_id": "3e8c1f20-7a4b-4d6e-9f12-5b8a0c2d4e66",
  "message": "Here's the summary you asked for.",
  "origin": "Assistant",
  "read_status": "unread",
  "sent_at": "2026-10-01T14:30:10Z",
  "generation_model": "claude-sonnet-4",
  "generation_personality": "Vix",
  "generation_mood_name": "Research",
  "generation_expression_label": "warm smile",
  "attachments": [
    { "id": "f0e1d2c3-b4a5-4968-8776-655443322110", "name": "chart.png", "file_type": "image/png", "description": "quarterly chart" }
  ]
}
```

`origin` is `User` or `Assistant`. `sent_at` is always present. The `generation_*` fields describe the reply: the model, the personality, the [mode](advanced-features.md#modes) that was active (the API still calls modes "moods", hence `generation_mood_name`), and the expression it showed. Fields that don't apply are left out. Attachments are listed (name, type, description) but their files can't be downloaded this way. For a `background` run, follow the job the same way; the reply lands in the thread, so read the newest messages (below).

### All Together, in Python

This sends a message, waits for the reply, and prints it. It uses only the standard library.

```
import json, os, time, urllib.request

API, TOKEN = os.environ["WHATIFF_API"], os.environ["WHATIFF_TOKEN"]

def call(method, path, body=None):
    req = urllib.request.Request(
        f"{API}{path}", method=method,
        data=json.dumps(body).encode() if body is not None else None,
        headers={"Authorization": f"Bearer {TOKEN}", "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req) as resp:
        return json.load(resp)

def ask(chat_id, text, timeout=120):
    sent = call("POST", f"/webhooks/chat/{chat_id}/messages", {"mode": "user", "message": text})
    deadline = time.time() + timeout
    while time.time() < deadline:
        job = call("GET", f"/webhooks/job/{sent['job_id']}")
        if job.get("result_id"):
            return call("GET", f"/webhooks/chat/chat-message/{job['result_id']}")["message"]
        if job["status"] in ("failed", "cancelled"):
            raise RuntimeError(job.get("error") or f"job {job['status']}")
        time.sleep(1.5)
    raise TimeoutError("no reply yet; check the job later")

print(ask(os.environ["CHAT_ID"], "Summarise the latest alerts"))
```

## 5. Read a Thread

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/chat/$CHAT_ID/messages?limit=20"
```

Messages come back **newest first**:

```
{
  "results": [ { "id": "a1b2c3d4-…", "origin": "Assistant", "message": "Here's the summary you asked for.", "sent_at": "2026-10-01T14:30:10Z" } ],
  "total_count": 42,
  "page": 1,
  "next_cursor": "MjAyNi0xMC0wMVQxNDozMDowNVp8NWIw…"
}
```

(Each entry is a full message like the one above; two fields are shown here to keep it short.)

To go further back, pass `next_cursor` as `cursor`:

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/chat/$CHAT_ID/messages?limit=100&cursor=$NEXT_CURSOR"
```

Use `cursor` rather than `page` for walking a whole thread: it stays correct even if new messages arrive while you read, which page numbers don't. When a page comes back empty, you've reached the start.

Filters (all optional):

<!-- table: Optional filters for reading a thread's messages. -->
| Parameter | Meaning |
| --- | --- |
| `limit` | Messages per page. Default 20, at most 100 (larger values are capped). |
| `origin` | `user` or `assistant`: only that side of the conversation. |
| `min_date`, `max_date` | Only messages sent at or after / at or before this time, like `2026-10-01T00:00:00Z`. |

## 6. Find Threads by Personality

List your personalities to find the one you want:

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/personality"
```

```
{
  "results": [
    { "id": "9c8b7a6f-5e4d-4c3b-8a29-1807f6e5d4c3", "name": "Vix", "accent_color": "#7a5cff",
      "cover_image_url": "https://…", "created_at": "2026-07-01T14:30:05Z", "updated_at": "2026-10-01T14:30:05Z" }
  ],
  "total_count": 1,
  "page": 1
}
```

Then list that personality's threads:

```
curl -s -H "Authorization: Bearer $WHATIFF_TOKEN" "$WHATIFF_API/webhooks/chat?personality_id=$PERSONALITY_ID"
```

Threads come back with their `id` and `name`, so you can look them up by personality whenever you need them instead of saving thread IDs that may change. Other filters: `search`, `name`, `tag`, `is_favorite`, `archived` (archived threads are left out unless you ask), `min_date`, `max_date`, plus `page` and `limit` as above. The personality list also accepts `name` and `search`.

## Errors

Errors come back with the matching status and a JSON body:

```
{ "error": "…", "message": "Chat not found", "code": "not_found" }
```

Read `message` for the explanation and `code` for something to branch on (`error` is an older copy of `message`).

<!-- table: Error statuses and what they mean. -->
| Status | Meaning |
| --- | --- |
| `400` | Something in the request is wrong: a malformed ID, `limit=0`, an unknown `origin`, a date that isn't RFC 3339, a bad `cursor`, or a missing `message`. The message says which. Filters are never silently ignored. |
| `401` | No token, a malformed `Authorization` header, or a token that is wrong or revoked. |
| `403` | The token is valid but isn't allowed to do this. The error message names the missing permission: `chat:read` is **Read threads** and `messages:write` is **Post messages**. Create a token that has it. |
| `404` | The thread, message, or job doesn't exist **or isn't yours**. WhatIff answers both the same way on purpose. |
| `500` | Something went wrong on our side. Try again shortly. |

Good to know:

- Reading is safe to retry. **Posting isn't:** if a post fails or times out, check the thread before sending again, or you may get the message twice.
- Please poll for replies no more than about once a second.
- WhatIff doesn't call your app when something happens, so poll for replies as shown above. However, you *can* wire WhatIff to your app the other way: attach your app as an MCP connector under **Tools → Connectors** and ask your agent to use it. See [MCP Connectors](mcp-connectors.md).

## Keeping Your Tokens Safe

- A token acts as you. Treat it like a password: keep it out of source control, chat logs, and screenshots.
- Give each app its own token, with only the permissions it needs, so you can revoke one without breaking the others.
- If a token leaks, revoke it under **Tools → Webhooks** and make a new one.
- A token that can post can run your personality and <!-- slot: token-cost -->spend money on your provider account<!-- /slot -->. Prefer a read-only token for anything that only looks.

## Not Available Yet

Sending attachments (this guide doesn't cover them), downloading attachment files, searching message text, restricting a token to specific threads, and notifications pushed to your app.

## For Developers

The full request and response definitions are in the [OpenAPI spec](https://github.com/theimaginaryfoundation/what-iff/blob/main/openapi.yaml) (see the **Webhooks** and **Webhook Tokens** sections).

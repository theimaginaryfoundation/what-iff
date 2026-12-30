---
title: Slack
heading: Slack: Bring Your Personality to Your Workspace
summary: Give your personality its own Slack app, invite it to channels, and keep each channel's conversation in its own sandboxed thread.
description: Bring your personality into a Slack workspace as its own app: create the app, connect its tokens, connect channels, and see what it can do there.
intro: Give your personality its own Slack app, with each channel's conversation walled off from the rest of your account.
section: chat-apps
order: 20
editions: [oss, hosted]
covers: [web/app/src/app/features/slack, internal/slackrelay, internal/slackplugin]
---

Your personality doesn't have to live only in the app. With the Slack integration, it joins a Slack workspace as its own app. Mention it in a channel and it answers in a thread under your message, in its own voice, with everything it's learned in that channel.

Inviting other people in raises a fair question, though: what can they see? Your personality knows a lot about you, and you probably don't want a colleague asking it about your other conversations. So every channel you connect gets its own [sandboxed thread](sandboxed-threads.md), which can't reach your memories, other conversations, scratchpad or files. If you haven't met sandboxes yet, that guide is a quick read and worth it.

If you've already set up [Discord](discord.md), most of this will feel familiar: relay threads, allow lists and external memories work the same way. What's different is the setup on Slack's side, plus a few Slack habits: replies go in threads, and a 👀 reaction stands in for "typing."

<!-- slot: plan-note -->
> Slack is switched off until whoever runs your server turns it on. See [Self-hosting notes](#self-hosting).
<!-- /slot -->

## How It Works

Here's the shape of it. Your personality gets its own Slack app, which you create in a few minutes from a ready-made setup WhatIff prepares. You install it in your workspace, give WhatIff two tokens from it, then invite it to a channel and connect that channel in WhatIff. Whenever someone mentions your personality there, it answers in a Slack thread under their message. The whole conversation is kept in a **relay thread** in WhatIff, which is sandboxed from the start.

WhatIff connects out to Slack using Slack's **Socket Mode**, so nothing needs to be reachable from the internet, and there are no web addresses to set up in Slack.

## <a id="ideas"></a>Things You Can Do There

A personality in a team channel is a different kind of useful from a personality in your pocket. A few ideas to get you started:

- **Keep the team's memory.** In a project channel, a club or a long-running side project, it remembers what the channel tells it. "What did we decide about the launch date?" and "who's on call this week?" just work.
- **Be the friendly expert.** Give a study group, a hobby workspace or a small team someone patient to ask, in your personality's voice.
- **Keep threads tidy.** Every answer lands in a thread under the question, so a busy channel stays readable, and whoever asked can keep talking to it in that thread without mentioning it again.
- **Post from the app.** Work on an announcement with your personality in the relay thread, then tick **Post the next reply** and ask for the final version. Or, from any of that personality's threads, just ask: "post that to #general."
- **Share what it makes.** Switch on image generation in the relay thread's Tools tab and the pictures it creates arrive in Slack as files.
- **Bring a friend.** Each personality can have its own app, so two can share a channel. By default they won't answer each other (so no endless bot-to-bot loops), but everyone can mention either one.

## <a id="setup"></a>Setting It Up

### <a id="create-app"></a>1. Create a Slack app for your personality

Each personality gets its own app, so it shows up in Slack with its own name. In WhatIff, switch the sidebar to **Config**, open **Tools**, and choose the **Slack** tab. Under **Connect a persona**, choose your personality. The steps appear right there:

1. Select **Create the Slack app**. Slack opens with the app already filled in: your personality's name, Socket Mode, and exactly the permissions it needs. Pick the workspace and choose **Create**. (Curious what it asks for? Open **What the app may do** under the button, or see [The app's setup](#manifest) below.)
2. On the app's **Install App** page, choose **Install to Workspace** and allow it. Some workspaces send this to an admin for approval first.
3. On **OAuth & Permissions**, copy the **Bot User OAuth Token**. It starts with `xoxb-`.
4. On **Basic Information**, under **App-Level Tokens**, choose **Generate Token and Scopes**, add the `connections:write` scope, and copy the token. It starts with `xapp-`.
5. Back in WhatIff, paste both tokens into **Bot User OAuth Token** and **App-Level Token**, and select **Connect &lt;persona>**. WhatIff checks with Slack that both tokens belong to the same app, and stores them encrypted. They're never shown again.

![The Connect a persona card on the Slack tab, with Vix chosen, a Create the Slack app button, five numbered steps, fields for the Bot User OAuth Token and the App-Level Token, and a Connect Vix button](images/slack/connect-persona@2x.png)
*The steps are right there in the app, too.*

Your personality's app appears as a card below, showing the workspace and its **@name** in Slack. One thing is worth doing straight away:

- **Give it a face.** Slack doesn't let an app set its own picture, so this one's by hand. Select **App settings in Slack** on the card, and upload your personality's portrait under **Basic Information → Display Information**.

Unlike Discord, there's no button to sync the name later, either. The name comes from the app's setup, so if you rename your personality, rename the app in Slack too.

> **Good to know:** a free Slack workspace allows 10 apps and integrations in all, and each personality uses one. A personality can be in several workspaces (one app in each), but only one app per workspace.

### <a id="manifest"></a>The app's setup (manifest)

**Create the Slack app** fills this in for you, with your personality's name. If you'd rather build the app by hand, in Slack choose **Create New App → From a manifest**, pick your workspace, and paste this, replacing *Your Persona* with your personality's name:

```
{
	"display_information": {
		"name": "Your Persona",
		"description": "Your Persona, a What Iff persona."
	},
	"features": {
		"bot_user": {
			"display_name": "Your Persona",
			"always_online": true
		}
	},
	"oauth_config": {
		"scopes": {
			"bot": [
				"channels:history",
				"groups:history",
				"channels:read",
				"groups:read",
				"channels:join",
				"chat:write",
				"files:read",
				"files:write",
				"reactions:write",
				"users:read"
			]
		}
	},
	"settings": {
		"event_subscriptions": {
			"bot_events": [
				"message.channels",
				"message.groups",
				"channel_rename",
				"group_rename",
				"channel_left",
				"group_left",
				"app_uninstalled",
				"tokens_revoked"
			]
		},
		"socket_mode_enabled": true,
		"token_rotation_enabled": false,
		"org_deploy_enabled": false,
		"interactivity": {
			"is_enabled": false
		}
	}
}
```

What those permissions are for:

- **Reading messages** (`channels:history`, `groups:history`) in public and private channels the app is in, so it sees mentions and follow-ups in its threads.
- **Seeing channels** (`channels:read`, `groups:read`) to list them for you, and notice when one is renamed.
- **Joining public channels** (`channels:join`), for the **Join** button in WhatIff.
- **Posting** (`chat:write`) its replies.
- **Files** (`files:read`, `files:write`), to read files posted with a mention and share the ones it makes.
- **Reactions** (`reactions:write`), for the 👀 "working on it" reaction.
- **People's names** (`users:read`), so it knows who's talking and which messages come from bots.

Keep **token rotation** off: a rotating token expires, and the app would stop working.

### <a id="connect-channel"></a>2. Connect a channel

First, the app needs to be in the channel. On its card, choose **+ Connect a channel** to see the workspace's channels:

- For a **public channel** it isn't in yet, select **Join**.
- A **private channel** doesn't appear in the list until the app is in it. Type `/invite @name` in the channel in Slack, then select **Refresh**.

Once it's in, select **Connect** next to the channel. Leave **Thread** on **A new relay thread (sandboxed, recommended)**, and select **Connect, with a new relay thread**.

WhatIff creates a thread named after the channel (like **Slack · #book-club**) to hold that channel's conversation. You can connect as many channels as you like, each with its own thread.

**Want to choose who can talk to it?** Add Slack member IDs under **Only these Slack members may mention it**. To copy someone's ID in Slack, open their profile, select the **⋮** menu, and choose **Copy member ID** (it starts with U or W). Leave the list empty and anyone in the channel can talk to your personality. You can change this any time.

### 3. Say hello in Slack

In the connected channel, **@mention your personality**, and it answers. A 👀 reaction appears on your message while it works, and its answer arrives in a thread under your message.

- It only answers when it's mentioned. It doesn't jump into every message in the channel.
- Once it has answered you in a thread, you can keep talking to it there without mentioning it again. Anyone else in that thread still needs to mention it.
- It always answers in a thread, never as a new message in the channel. Slack notifies everyone following the thread, but your personality never pings anyone itself: no @mentions, @here or @channel.
- It doesn't answer messages it sent itself, including ones a Slack connector using its app posts under your name.
- By default it never answers other apps' bots, so two personalities can share a channel without talking in circles. You can change that per channel.
- Formatting is converted to Slack's style: bold, links and lists carry over, and tables arrive as code blocks. Long answers are split into several messages, and files it creates are uploaded to the same thread.
- Files you post with a mention come along too, up to four per reply.

### 4. Your side: the relay thread

Every mention and every answer lands in the channel's relay thread in WhatIff. Messages from Slack are labelled with who said them and where, like *sam (Slack, #book-club): …*, so your personality always knows it's talking with someone other than you. If someone mentions it in a Slack thread started by somebody else, the first message of that thread comes along as a quote, so it has the context.

You can chat in the relay thread yourself, too. Normally those replies stay in the app, but tick **Post the next reply to #channel in Slack** above the message box and the next reply goes to Slack as well. It's off by default and resets after each use, so nothing reaches the channel by accident. If the thread is connected to more than two channels, they fold into one line that always names the ones your next reply will go to.

You can also just ask: in any of that personality's threads, say something like "post that to #general" and it will post its reply to that channel, exactly as written. If the app tucks part of a reply into collapsed [**Progress notes**](advanced-reasoning.md), only the answer below them is posted. (From a sandboxed or relay thread, it can only post to that thread's own channels.)

Because the channel's relay thread is sandboxed and yours isn't, WhatIff checks with you first: an [approval card](approvals-and-questions.md#approvals) names the channel, and nothing is posted unless you select **Approve**. The card comes before the reply is written, so it can't show you the text. If you move the channel to another thread before the reply is finished, the reply isn't posted there. If you'd rather your personality posted there on its own, tick **Agents may post here without asking** on the channel ([below](#who-can-mention)). Scheduled jobs, webhooks and other runs nobody is watching can post to a sandboxed channel only with that switch on.

Don't want it posting from a particular thread at all? Untick **Post To Slack** in that thread's **Tools** tab. It's listed there once the personality has a channel connected.

### <a id="who-can-mention"></a>5. Who can mention it, and when

Each connected channel appears on the app's card with its status and a few handy controls.

- **Who can mention the persona here** holds the **Allow** and **Deny** lists of Slack member IDs. An empty allow list means anyone in the channel; deny always wins. Select **Save** after changing them.
- **Answer when mentioned**, when unticked, turns the channel into "post only": your personality can still post there from the app, but it won't answer mentions.
- **Answer other apps' bots** is off by default. Turn it on to let other bots, including another personality's app, talk to it. After a few in a row it wraps up, and a person has to speak before it answers bots again.
- **Agents may post here without asking** is off by default. Tick it to let your personality post to this channel from its other threads, and from scheduled jobs, without asking you first. It only matters while the relay thread is sandboxed, and it stays as you set it if you move the channel to another thread.
- **Open relay thread** jumps to the conversation. **Move to another thread** continues the channel's conversation in a different thread (a new sandboxed one is the default); the old thread stays in your list.

### 6. What your personality learns from Slack

Your personality remembers things in Slack just as it does with you, but it knows the difference. Memories from a connected channel are saved as **External** memories, labelled with who said it, and treated as **unverified**: your personality knows "Sam said he's presenting" isn't the same as you telling it so.

In a sandboxed relay thread, those memories stay inside that thread. To review them, open the **Memory Manager** and set the **Source** filter to **External**. You can edit or delete any of them.

### <a id="existing-thread"></a>Connecting a thread that isn't sandboxed

You *can* connect a channel to one of your existing, ordinary threads, but we really don't recommend it. An ordinary thread can read your name, memories, other conversations, files, scratchpad and tools, and anyone allowed to mention your personality could get at all of that. Its replies are also posted where other people can read them.

WhatIff makes this a deliberate choice: you'll see the warning **This thread is not sandboxed.**, and you have to tick **I understand** before you can connect.

The same goes if you turn off the sandbox on a relay thread later. Mentions in that channel pause (the channel shows **Not sandboxed: paused**) until you either tick the acknowledgment on the channel in the Slack tab, or use **Move to another thread** to give the channel a fresh sandboxed thread. Moving is almost always the better choice.

**A thread in a [shared sandbox](sandboxed-threads.md#shared) needs the same kind of acknowledgment**, even though it's sandboxed: WhatIff tells you which shared sandbox it's in, and you have to tick **I understand**. The thread still can't reach your account, but it goes by the same notes as the other threads in there. Anyone allowed to mention your personality could find out what's in those notes, and what they say can end up in them, for the other threads to go by. If you untick it later, mentions pause and the channel shows **Shared sandbox: paused**. A sandboxed thread of its own, like the relay thread WhatIff makes, doesn't have that problem.

## <a id="workspace-admin"></a>Adding It to a Workspace You Don't Run

Want your personality in a workspace someone else manages, like your company's or a community's? Unlike Discord, there's no invite link to send. The app is created *inside* the workspace, so you need to be a member who's allowed to create and install apps there. Many workspaces also need an admin to approve the install.

If **Install to Workspace** says it's waiting for approval, it helps to give the admin some context. Feel free to borrow this:

<!-- message-template -->
> Hi! I've asked to install a Slack app called **\[name\]**. It's my AI companion, which I run through WhatIff, and I'd like it in **#\[channel\]**.
>
> A few things about it:
>
> - It only replies when someone @mentions it, or when the person it just answered writes on in that thread. It doesn't jump into other conversations.
> - It only sees channels it's invited to. I'd like it in **#\[channel\]** only.
> - It asks to read messages in channels it's in, list channels, join public channels, post messages, read and upload files, add reactions and see people's names. No admin permissions.
> - It always answers in a thread, never pings anyone, and ignores other bots unless I switch that on.
> - It connects out to Slack (Socket Mode), so it doesn't need any web address of its own.
> - I can limit who's able to mention it, and I can pause it from my end at any time. You can always remove the app, too.

Once it's approved and installed, carry on from step 3 of [Create a Slack app](#create-app) (copying the tokens).

> **Be a good guest:** <!-- slot: guest-cost -->replies to mentions are billed to *your* provider account<!-- /slot -->, so in a big or busy workspace, an [allow list](#who-can-mention) is your friend. And check in with the admins before connecting extra channels.

## What It Costs

Each time your personality answers a mention in Slack, it's a reply on your account, started by someone other than you. <!-- slot: cost -->Your model provider bills it to your key like any other reply.<!-- /slot -->

If your channel is busy, an allow list is the easiest way to keep usage in check. Your personality also answers one turn at a time per channel. Mentions that arrive while it's busy are gathered up and answered together in one reply, so a burst of ten pings doesn't cost ten replies. If too many pile up at once, it skips some and says so: "I'm getting a lot of messages at once, so I skipped some. Mention me again if I missed yours."

## Pausing, Disconnecting and Removing

- **Pause** (on the app's card) quiets your personality in that workspace without removing anything. **Resume** brings it back.
- **Disconnect** (on a channel) stops relaying that channel. The relay thread stays in your thread list, and the app stays in the channel in Slack.
- **Remove** (on the app's card) forgets the app's tokens, disconnects all of its channels and removes it from WhatIff. Relay threads stay in your list, and nothing is deleted in Slack.
- To fully cut ties, also remove the app from your workspace in Slack (or delete it from the app's settings page).

## Troubleshooting

<!-- table: Common Slack integration messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "This one starts with xoxb-" or "This one starts with xapp-" | The tokens are in the wrong boxes, or one is something else (like the signing secret). The **Bot User OAuth Token** is on **OAuth & Permissions**; the **App-Level Token** is on **Basic Information**. |
| "Slack rejected the bot token. Copy the Bot User OAuth Token (xoxb-) from OAuth & Permissions." | Make sure the app is installed to the workspace, then copy the bot token again. Reinstalling can give a new one. |
| "Slack rejected the app-level token. Create one with the connections:write scope, and check Socket Mode is on." | On **Basic Information → App-Level Tokens**, generate a token with `connections:write`. Check **Socket Mode** is switched on in the app's settings. |
| "The app-level token belongs to a different Slack app than the bot token." | Both tokens must come from the same app. Copy them again from that one app's settings. |
| "Slack would not say which app the bot belongs to. Check the app has the users:read scope, then reinstall it." | Add `users:read` under **OAuth & Permissions → Bot Token Scopes** (or recreate the app with **Create the Slack app**), reinstall it, and paste the new bot token. |
| "That Slack app is already connected, or the persona already has an app in that workspace." | Each personality has one app per workspace. Use the existing one, or remove it first. |
| The app shows **Invalid token** | The app was uninstalled, or its token was revoked or reset in Slack. Reinstall the app if needed, then use **Replace tokens** on the card and paste the new ones. |
| "That channel is private: invite the persona in Slack (/invite) instead." | The app can't join private channels by itself. Type `/invite @name` in the channel in Slack, then select **Refresh**. |
| "The app cannot see that channel." | Check the channel still exists and the app is in it; invite it again if needed. |
| A channel shows **Broken** | The message under it says why. If the app was removed from the channel, invite it back in Slack and select **Reactivate**. If the relay thread was deleted, use **Move to another thread**. |
| "That channel is paused or needs attention, so nothing is posted there. Turn it back on first." | The app is paused, its tokens are refused, or the channel is broken. Fix that on the Slack tab, then try posting again. |
| It doesn't answer a mention | Check **Answer when mentioned** is ticked, the person isn't blocked by the allow or deny list, and the app isn't paused. If the thread was taken out of its sandbox, or is in a shared sandbox and you unticked the acknowledgment, mentions are paused until you acknowledge it or use **Move to another thread**. Messages from other bots are only answered with **Answer other apps' bots** on, and edits to old messages are never answered. |
| "Sorry, I couldn't reply to that just now." | The reply failed on WhatIff's side. The notice deliberately says nothing about your account. Check the relay thread to see what happened, then mention it again. |
| "I was restarted before I could answer. Please ask me again." | WhatIff restarted while your personality was working on that message, or before it got to it. It doesn't start over by itself, because it may already have done part of the work. Mention it again. |

## <a id="self-hosting"></a>Self-Hosting Notes

Running WhatIff on your own server? Slack is off until you switch it on. Once it's on, the API server keeps one connection to Slack open for each personality's app. Because it uses Socket Mode, your server only needs to reach Slack, not the other way around. These settings control it:

<!-- table: Environment variables for the Slack integration on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `SLACK_RELAY_ENABLED` | Off by default. Set to `true` (or `1`, `on`) to switch Slack on for everyone on your server. While it's off, the Slack tab and controls don't appear. |
| `TOKEN_ENCRYPTION_SECRET` | Required. App tokens are encrypted with it, so no app can be added without it. |
| `SLACK_GATEWAY_SINGLE_INSTANCE` | Set to `true` if you run a single API process. Otherwise, with several processes, they agree on which one talks to Slack using a database lock. |
| `SLACK_GATEWAY_LOCK_KEY` | The database lock used for that choice. Only change it if it clashes with something else; the default is `80920035`. |
| `RELAY_BATCH_MAX` | How many mentions can wait for one relay thread while it's busy (shared with Discord and Buzz). Default `8`. |
| `RELAY_AGENT_MAX_DEPTH` | How many bot messages in a row it answers before it stops and waits for a person (shared). Default `3`. |
| `RELAY_AGENT_TURNS_PER_HOUR` | The most bot-started replies per channel per hour (shared). Default `20`. |

## Coming Later

A few things aren't here yet: direct messages, slash commands and shortcuts, Slack's AI assistant panel, following Slack edits and deletes, setting the app's picture for you, a shared ready-made app for workspaces that don't want one app per personality, and bringing chosen memories or reference material into a sandboxed thread.

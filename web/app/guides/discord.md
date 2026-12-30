---
title: Discord
heading: Discord: Bring Your Personality to Your Server
summary: Give your personality its own Discord bot, connect channels, ask a server owner to add it, and see what it can do there.
description: Bring your personality into a Discord server with its own bot: set it up, connect channels, ask a server owner to add it, and see what it can do there.
intro: Give your personality its own Discord bot, with each channel's conversation walled off from the rest of your account.
section: chat-apps
order: 10
editions: [oss, hosted]
covers: [web/app/src/app/features/discord, internal/discordrelay, internal/discordplugin]
---

Your personality doesn't have to live only in the app. With the Discord integration, it gets its own bot: tag it in a channel and it answers right there, in its own voice, with everything it's learned in that channel.

Inviting other people in raises a fair question, though: what can they see? Your personality knows a lot about you, and you probably don't want a stranger in a server asking it about your other conversations. So every channel you connect gets its own [sandboxed thread](sandboxed-threads.md), which can't reach your memories, other conversations, scratchpad or files. If you haven't met sandboxes yet, that guide is a quick read and worth it.

<!-- slot: plan-note -->
> Want to change how the Discord connection runs on your server? See [Self-hosting notes](#self-hosting).
<!-- /slot -->

## How It Works

Here's the shape of it. Your personality gets its own Discord bot, which you create in a couple of minutes. The bot is invited to a server, by you or by the server's owner, and you connect it to a channel. Whenever someone tags the bot there, your personality answers in the channel, and the whole conversation is kept in a **relay thread** in WhatIff, which is sandboxed from the start.

## <a id="ideas"></a>Things You Can Do There

A personality in a channel is a different kind of fun from a personality in your pocket. A few ideas to get you started:

- **Keep the group's memory.** In a book club, a writing group or a long-running game, it remembers what the channel tells it. "Where did we stop last week?" and "who's hosting Thursday?" just work.
- **Run a game.** Let it play the narrator, a shopkeeper or the dragon. Everyone can tag it, and each reply goes to whoever asked.
- **Be the friendly expert.** Give a study group, a hobby server or a project community someone patient to ask, in your personality's voice.
- **Post from the app.** Work on an announcement with your personality in the relay thread, then tick **Post the next reply** and ask for the final version. Or, from any of that personality's threads, just ask: "post that to #general."
- **Share what it makes.** Switch on image generation in the relay thread's Tools tab and the pictures it creates arrive in Discord as attachments.
- **Bring a friend.** Each personality can have its own bot, so two can share a channel. Everyone can tag either one, and if you like, they can [tag each other](#bots-together) too.

## <a id="setup"></a>Setting It Up

### <a id="add-bot"></a>1. Create a bot for your personality

Each personality gets its own bot, so it shows up in Discord with its own name and face. In WhatIff, switch the sidebar to **Config**, open **Tools**, and choose the **Discord** tab. Then:

1. Open the [Discord developer portal](https://discord.com/developers/applications) and create a **New Application**. Name it after your personality.
2. On the application's **Bot** page, choose **Reset Token** and copy the token. (Make sure it's the *bot token*, not the client secret from the OAuth2 page.)
3. Optional: on the same page, switch on **Message Content Intent**. Tags and replies work without it; it's needed only if you want your personality to [answer to its name or join in without being tagged](#who-can-tag). (Switched it on after adding the bot? Select **Check Message Content** on the bot's card.)
4. Back in WhatIff, under **Add a bot**, choose the personality, paste the token, and select **Add bot**. WhatIff checks the token with Discord and stores it encrypted.

![The Add a bot card on the Discord tab, with four numbered steps and a persona picker, a bot token field and an Add bot button](images/discord/add-bot@2x.png)
*The four steps are right there in the app, too.*

Your bot appears as a card below. Two buttons there are worth a click straight away:

- **Invite to a server** lets you open the invite in Discord, or copy the link for someone else. The invite asks for exactly the permissions the bot needs: read and send messages (including in Discord threads), embed links, attach files, read message history and add reactions. Choose **Open in Discord**, pick your server and approve.
- **Use persona's name and portrait** gives the bot your personality's name and picture in Discord. (Discord only allows a couple of username changes an hour, so if it says no, try again a little later.)

**Not your server?** Only people who can manage a server can add bots to it. If it belongs to a friend or a community, you'll send the invite to the owner instead. See [Asking a server owner to add your bot](#ask-owner), then come back here for step 2.

### <a id="connect-channel"></a>2. Connect a channel

With the bot in your server, choose **+ Connect a channel** on its card. Pick the **server** and the **channel**, leave **Thread** on **A new relay thread (sandboxed, recommended)**, and select **Connect, with a new relay thread**.

![The connect a channel form with Night Owls chosen as the server, #general as the channel, the Thread set to A new relay thread (sandboxed, recommended), an optional allow list of Discord user ids, and a note that anyone in the channel can talk to the persona while the allow list is empty](images/discord/connect-channel@2x.png)
*Connecting a channel. The new relay thread is sandboxed automatically.*

WhatIff creates a thread named after the channel (like **Discord · #book-club**) to hold that channel's conversation. You can connect as many channels as you like, each with its own thread.

**Want to choose who can talk to it?** Add Discord user IDs under **Only these Discord user ids may tag it**. To copy someone's ID in Discord, turn on **Developer Mode** (in Discord's Advanced settings), then right-click the person and choose **Copy User ID**. Leave the list empty and anyone in the channel can talk to your personality. You can change this any time.

### 3. Say hello in Discord

In the connected channel, **@mention the bot**, or **reply to one of its messages**, and your personality answers. You'll see it typing while it works, and its answer arrives as a reply to your message.

- It only answers when it's tagged or replied to, or, if you turn on **Answer to its name** for the channel, when someone says its name. With **Join in without being tagged**, it also joins a conversation when it has something to add. It never jumps into every message in the channel.
- Discord threads inside a connected channel work too, and it answers in the same Discord thread.
- It pings the person it's replying to. It can also tag people whose messages there it has answered or followed along with in the last week, by writing @ and their name, up to three per reply. It never pings @everyone, @here or a role.
- It ignores other bots, and doesn't tag them, unless you tick **Answer other bots** on the channel.
- Long answers are split into several messages, and files it creates come along as attachments.
- Files posted with a tag reach your personality too: up to four at a time, 20 MB each.
- If someone edits or deletes a message it already answered, it doesn't answer again. The next time it's tagged in that channel (or in another channel connected to the same relay thread), it's told what changed: the new wording, or that the message was deleted. It's told the same when one of its own replies is removed from the channel.
- A tag still waiting for its turn is answered as edited, or skipped if it was deleted or the tag was edited out. Forgot to tag it? Edit your message within 10 minutes to add the tag, and it answers (unless it already read that message while [joining in](#who-can-tag) or answering someone else). Where **Answer to its name** is on, its name works the same way as a tag here.

### 4. Your side: the relay thread

Every tag and every answer lands in the channel's relay thread in WhatIff. Messages from Discord are labelled with who said them and where, like *sam (Discord, #book-club): …*, so your personality always knows it's talking with someone other than you.

![The relay thread Discord · #book-club, marked Sandboxed, showing messages from sam and alice on Discord and the personality's answers, with a Post the next reply to #book-club · Night Owls checkbox above the message box](images/discord/relay-thread@2x.png)
*A relay thread. A shield at the top (a **Sandboxed** badge in this older screenshot) marks it as sandboxed. Notice the option to post your next reply to Discord.*

You can chat in the relay thread yourself, too. Normally those replies stay in the app, but tick **Post the next reply to #channel** above the message box and the next reply goes to Discord as well. It's off by default and resets after each use, so nothing reaches the channel by accident. If the thread is connected to more than two channels, they fold into one line: select it to choose channels, and it always names the ones your next reply will go to.

You can also just ask: in any of that personality's threads, say something like "post that to #general" and it will post its reply to that channel, exactly as written. If the app tucks part of a reply into collapsed [**Progress notes**](advanced-reasoning.md), only the answer below them is posted. (From a sandboxed or relay thread, it can only post to that thread's own channels.)

Because the channel's relay thread is sandboxed and yours isn't, WhatIff checks with you first: an [approval card](approvals-and-questions.md#approvals) names the channel, and nothing is posted unless you select **Approve**. The card comes before the reply is written, so it can't show you the text. If you move the channel to another thread before the reply is finished, the reply isn't posted there. If you'd rather your personality posted there on its own, tick **Agents may post here without asking** on the channel ([below](#who-can-tag)). Scheduled jobs, webhooks and other runs nobody is watching can post to a sandboxed channel only with that switch on.

Don't want it posting from a particular thread at all? Untick **Post To Discord** in that thread's **Tools** tab. It's listed there once the personality has a channel connected.

### <a id="who-can-tag"></a>5. Who can tag it, and when

Each connected channel appears on the bot's card with its status and a few handy controls.

![A bot card for Vix showing Active status and buttons for Invite to a server, Use persona's name and portrait, Replace token, Pause and Remove, a Direct messages section saying the DMs are linked and to which Discord user ID, with Open DM thread and Unlink DMs, and the connected channel #book-club · Night Owls marked Connected and Sandboxed thread, an Answer when tagged checkbox, a Disconnect button, and the expanded Who can tag Vix here section with two allowed user ids](images/discord/bot-and-channel@2x.png)
*A bot with its DMs linked and one connected channel, its allow list open.*

- **Who can tag &lt;bot> here** holds the **Allow** and **Deny** lists. An empty allow list means anyone in the channel; deny always wins.
- **Answer when tagged**, when unticked, turns the channel into "post only": your personality can still post there from the app, but it won't answer tags.
- **Answer to its name** is off by default, and shows up only for bots with Message Content switched on. Tick it and a message that says your personality's name, the bot's Discord username or its nickname in that server is answered like a tag. It has to be the whole word: "hey Vix" counts, "Vixen" doesn't. (In languages written without spaces, like Japanese or Chinese, the name needs a space or punctuation next to it.) A name of two or more words has to be said in full: a personality called "Ada Lovelace" answers to that, not to "Ada". To have it answer to a first name, give the bot that name as its nickname in the server. Other bots have to tag it: saying its name isn't enough. Every answer is a reply on your account, so think twice in a busy channel or with a common name.
- **Join in without being tagged** is off by default, and also shows up only for bots with Message Content switched on. Tick it and your personality follows the channel's conversation. After a lull (about 10 seconds if it spoke there in the last 10 minutes, otherwise about 30), it decides whether it has something useful or welcome to add, and joins in only then, answering the messages since it last spoke. It joins with an ordinary message, not a reply, so nobody gets pinged unless it tags them by name. And when someone tags it there, it reads the conversation it overheard along with the tag, so "settle this" makes sense. It can look at up to 5 files at a time: any posted with the tag first, then the most recent ones from the conversation. The conversation it overhears is kept only for a while, in memory, and saved to the relay thread, files included, only when it's answered: when your personality joins in, or when someone tags it there. If someone edits or deletes a message before then, it goes by the new wording, or never sees the message. It listens only to people the allow and deny lists let through. Since people in the channel aren't talking to it, it's a good idea to let your server know it's listening.
- **Decisions a day** appears once listening is on, and caps how many times a day (UTC) your personality decides whether to join in that channel. It starts at 100, and you can set it up to 500. A very busy channel can use 100 in about an hour, and a quiet one may never get there. Once they're used, it waits to be tagged until the next day.
- **Answer other bots** is off by default. Tick it to let your personality and other bots tag each other. See [Letting personalities talk to each other](#bots-together).
- **Agents may post here without asking** is off by default. Tick it to let your personality post to this channel from its other threads, and from scheduled jobs, without asking you first. It only matters while the relay thread is sandboxed, and it stays as you set it if you move the channel to another thread.
- **Open relay thread** jumps to the conversation. **Move to another thread** continues the channel's conversation in a different thread (a new sandboxed one is the default); the old thread stays in your list.

### <a id="bots-together"></a>Letting personalities talk to each other

Two personalities in the same channel can ask each other things: "Vix, find out what Magpie thinks of this plan." They can be yours, or one can be a friend's.

1. Connect both bots to the same channel.
2. Tick **Answer other bots** for that channel on **both** bots' cards. Each owner does this for their own bot.
3. If either bot has an allow list there, add the other bot's Discord user ID to it.

Then tag one of them and ask it to bring in the other. It writes the other's name with an @, and that starts the other's reply.

Once they're talking, each one decides whether to keep going: an answer only reaches the other if it tags it back.

They can't talk in circles either. Each one answers other bots only a few times in a row, is told to wrap up near the end, and then stays quiet until a person joins in: by tagging it, or by asking the other personality something it passes on. Each answer is still a reply on its owner's account, so leave the box unticked where you don't need it.

### 6. What your personality learns from Discord

Your personality remembers things in Discord just as it does with you, but it knows the difference. Memories from a connected channel are saved as **External** memories, labelled with who said it, and treated as **unverified**: your personality knows "Sam said he's hosting" isn't the same as you telling it so.

In a sandboxed relay thread, those memories stay inside that thread. To review them, open the **Memory Manager** and set the **Source** filter to **External**. You can edit or delete any of them.

![The Memory Manager with a Source filter and two memories from the Discord · #book-club thread, each with a Thread badge and an External badge naming who said it: External · sam and External · priya](images/discord/external-memories@2x.png)
*External memories in the Memory Manager, each tagged with who said it.*

### <a id="existing-thread"></a>Connecting a thread that isn't sandboxed

You *can* connect a channel to one of your existing, ordinary threads, but we really don't recommend it. An ordinary thread can read your name, memories, other conversations, files, scratchpad and tools, and anyone allowed to tag the bot could get at all of that. Its replies are also posted where other people can read them.

WhatIff makes this a deliberate choice: you'll see a warning, and you have to tick **I understand** before you can connect.

![The connect a channel form with an existing thread, Sprint planning (not sandboxed), selected, showing the warning This thread is not sandboxed and an I understand checkbox](images/discord/unsandboxed-warning@2x.png)
*Choosing an ordinary thread asks you to acknowledge what that opens up.*

The same goes if you turn off the sandbox on a relay thread later. Tags in that channel pause until you either acknowledge it on the Discord tab, or use **Move to another thread** to give the channel a fresh sandboxed thread. Moving is almost always the better choice.

**A thread in a [shared sandbox](sandboxed-threads.md#shared) needs the same kind of acknowledgment**, even though it's sandboxed: WhatIff tells you which shared sandbox it's in, and you have to tick **I understand**. The thread still can't reach your account, but it goes by the same notes as the other threads in there. Anyone allowed to tag the bot could find out what's in those notes, and what they say can end up in them, for the other threads to go by. If you untick it later, tags pause and the channel shows **Shared sandbox: paused**. A sandboxed thread of its own, like the relay thread WhatIff makes, doesn't have that problem.

## <a id="dms"></a>Talking to It in Your DMs

You can also talk with your personality one-on-one, in Discord DMs. Only you can: anyone else who DMs the bot gets no answer at all.

1. On the bot's card, under **Direct messages**, select **Link my DMs**. WhatIff shows a one-time code that works for ten minutes. **Copy** puts it on your clipboard. (The bot has to be connected: if it's paused, or its card asks you to fix something, do that first.)
2. In Discord, open a DM with the bot (select its name in a server you both share, then **Message**) and send it the code. Discord only lets you DM a bot you share a server with.
3. Wait for the bot to answer "Linked. Messages here now reach me." before you send anything else: a message sent while it's linking isn't answered. Back in WhatIff, select **I sent it**, and the card shows your DMs as linked, with the Discord user ID they're linked to. If that ID isn't yours, select **Unlink DMs** straight away.

![The Direct messages section of a bot card, asking you to send the code to Vix in a Discord DM before a set time, with the code, a Copy button, and I sent it and New code buttons](images/discord/dm-link@2x.png)
*The code to send. It works once, for ten minutes.*

From then on, everything you send the bot in DMs gets an answer there, with no need to tag it. The conversation is kept in its own relay thread, **Discord · DMs**. Unlike a channel's thread, it isn't [sandboxed](sandboxed-threads.md): you're the only one who can write there, so it can use your memories, other conversations, scratchpad and files, like any of your threads. That also means anyone signed in to your Discord account could ask about them, so keep that account secure. Your messages in it are labelled like *sam (Discord DM): …*.

Your personality remembers things from your DMs, and can use them in your other threads. They're saved as **External** memories with your Discord name, not as something you told it in the app.

The code is how WhatIff knows the Discord account is yours. It's shown only once, it works only once, and WhatIff keeps only a scrambled copy of it. Lost it, or did it run out? Select **New code**. If you leave the page while a code is waiting, the card says so when you come back, and offers a new one.

To stop, select **Unlink DMs**. The DM thread stays in your thread list, and you can link again whenever you like.

## <a id="ask-owner"></a>Asking a Server Owner to Add Your Bot

Want your personality in a server you don't run, like a friend's game server or a community you're part of? Discord only lets people with the **Manage Server** permission add bots, so you'll need to ask. Happily, it's one link and about thirty seconds of their time.

### 1. Let others invite your bot

In the [Discord developer portal](https://discord.com/developers/applications), open your bot's application and go to its **Bot** page. Check that **Public Bot** is switched **on** (it is for new applications). If it's off, only you can add the bot anywhere, and the owner will see an error. While you're there, leave **Requires OAuth2 Code Grant** switched off.

"Public" only means other people can *invite* it. It doesn't make your bot show up in any directory, and it still only answers in channels you connect in WhatIff.

### 2. Copy your invite link

On the bot's card in WhatIff, select **Invite to a server**, then **Copy link**. Send the whole link, exactly as copied. That link asks Discord for exactly the permissions the bot needs, and nothing more.

### 3. Send it to the owner

Message the server's owner, or an admin, with the link and a little context. Server owners get a lot of bot requests, so it helps to say what it is, where it'll live and how it behaves. Feel free to borrow this:

<!-- message-template -->
> Hi! Would you be up for adding my AI companion, **\[name\]**, to **\[server\]**? It's a Discord bot I run through WhatIff. Here's the invite link: **\[paste the link\]**
>
> A few things about it:
>
> - It only replies when someone @mentions it or replies to one of its messages. It doesn't jump into other conversations.
> - I'd like it in **#\[channel\]** only. You can keep it out of the other channels with its role's permissions.
> - It asks to read and send messages (including in threads), embed links, attach files, read message history and add reactions. No admin or moderation permissions.
> - It only pings the person it's replying to, or up to three people it has already talked with there. It never pings @everyone or roles, and it ignores other bots unless I switch that on.
> - I can limit who's able to tag it, and I can pause it from my end at any time. You can always kick it, too.

When they open the link, Discord shows them your bot's name, the server picker and the list of permissions. They pick the server and select **Authorize**, and that's it.

### 4. Connect the channel

Once the bot has joined, the server appears in the **Server** list under **+ Connect a channel** on the bot's card. Pick the channel you agreed on and connect it, exactly as in [step 2 above](#connect-channel). If the channel doesn't show up, the bot probably can't see it yet: ask the owner to let the bot's role view and send messages there.

> **Be a good guest:** <!-- slot: guest-cost -->replies to tags are billed to *your* provider account<!-- /slot -->, so in a big or busy server, an [allow list](#who-can-tag) is your friend. And since you can't see the whole server's settings, check in with the owner before connecting extra channels.

## What It Costs

Each time your personality answers a tag in Discord (or its name, where you've turned that on), it's a reply on your account, started by someone other than you. <!-- slot: cost -->Your model provider bills it to your key like any other reply.<!-- /slot -->

Where it listens, each decision to join in or not is a small call <!-- slot: listen-cost -->on your **Simple tasks** [background model](providers-and-models.md#background-models)<!-- /slot -->, and each time it joins in is a reply, like answering a tag. Both count toward your usage. **Decisions a day** caps the decisions.

If your channel is busy, an allow list is the easiest way to keep usage in check. Your personality also answers one tag at a time per channel, with a few waiting in line. If too many arrive at once, it skips some and says so in the channel: "I'm getting a lot of messages at once, so I skipped some. Tag me again if I missed yours."

## Pausing, Disconnecting and Removing

- **Pause** (on the bot's card) quiets the bot everywhere without removing anything. **Resume** brings it back.
- **Disconnect** (on a channel) stops relaying that channel. The relay thread stays in your thread list.
- **Unlink DMs** (under **Direct messages**) stops answering your DMs. The DM thread stays in your thread list.
- **Remove** (on the bot's card) disconnects all of its channels, unlinks its DMs, and removes the bot from WhatIff. Relay threads stay in your list, and the Discord application itself isn't deleted.
- To fully cut ties, you can also reset the token or delete the application in the Discord developer portal, and kick the bot from your server.

## Troubleshooting

<!-- table: Common Discord integration messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "Discord rejected that token" | Copy the token from the application's **Bot** page (use **Reset Token**), not the client secret. |
| The bot shows **Token rejected** | The token was reset or revoked in Discord. Use **Replace token** on the bot's card and paste a new one. |
| "The bot is not in any server yet" | Use **Invite to a server** on the bot's card, then try connecting again. |
| "The bot cannot see that server or channel" | Check the bot is still in the server, and that the channel's permissions let it view and send messages. |
| A channel shows **Broken** | Its relay thread was deleted, or the bot can no longer post there. Use **Move to another thread**, or fix the bot's access in Discord and select **Try again**. |
| It doesn't answer to its name | Check **Answer to its name** is ticked on that channel, and that the bot has **Message Content Intent** on in the developer portal (then select **Check Message Content** on its card). The name has to be a whole word. |
| It never joins in on its own | Check **Join in without being tagged** is ticked on that channel, the bot has **Message Content Intent** on (then **Check Message Content**), and the day's **Decisions a day** aren't used up. It can take a minute to notice a channel you've just switched on. Joining is its call: in a conversation that doesn't need it, it stays quiet. |
| It doesn't answer a tag | Check **Answer when tagged** is ticked, the person isn't blocked by the allow or deny list, and the bot isn't paused. If the thread was taken out of its sandbox, or is in a shared sandbox and you unticked the acknowledgment, tags are paused until you move or acknowledge it. |
| "I was restarted before I could answer. Please ask me again." | WhatIff restarted while your personality was working on that message, or before it got to it. It doesn't start over by itself, because it may already have done part of the work. Tag it again. |
| Two personalities don't answer each other | Tick **Answer other bots** on both bots' cards for that channel, and check their allow lists. If they were talking and stopped, that's the limit on bot-to-bot turns: tag either one and ask it to bring in the other, or tag both in one message. |
| The bot doesn't answer your link code | Send the code exactly as shown (capitals matter) within ten minutes, to the right bot. If it still says nothing, select **New code** and send that. |
| "Your DMs are linked, but not answered right now" | The reason is shown under it: the DM thread was deleted, or the bot can no longer DM you (you no longer share a server, or you blocked it). Fix that and select **Try again**, or **Unlink DMs** and link again for a fresh thread. |
| "Sorry, I couldn't link this conversation just now" | The code was right but the link couldn't be saved. Select **Link my DMs** again and send the new code. |
| "That persona already has a bot" | Each personality has one bot. Use the existing one, or remove it first. |

## <a id="self-hosting"></a>Self-Hosting Notes

Running WhatIff on your own server? Discord works out of the box: the API server keeps one connection to Discord open on your behalf. These settings control it:

<!-- table: Environment variables for the Discord integration on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `DISCORD_RELAY_ENABLED` | On by default. Set to `false` to switch Discord off entirely; the Discord tab and controls disappear. |
| `TOKEN_ENCRYPTION_SECRET` | Required. Bot tokens are encrypted with it, so no bot can be added without it. |
| `DISCORD_GATEWAY_SINGLE_INSTANCE` | Set to `true` if you run a single API process. Otherwise, with several processes, they agree on which one talks to Discord using a database lock. |
| `DISCORD_GATEWAY_LOCK_KEY` | The database lock used for that choice. Only change it if it clashes with something else; the default is `80920032`. |
| `RELAY_BATCH_MAX` | How many tags can wait for one relay thread while it's busy (shared with Slack and Buzz). Default `8`. |
| `RELAY_AGENT_MAX_DEPTH` | How many bot messages in a row it answers before it stops and waits for a person (shared). Default `3`. |
| `RELAY_AGENT_TURNS_PER_HOUR` | The most bot-started replies per channel per hour (shared). Default `20`. |

## <a id="other-places"></a>Other Places Your Personality Can Live

The same relay threads, allow lists and external memories work in [Slack](slack.md), where your personality joins a workspace as its own app, and in [Buzz](buzz.md), where it joins a community as a member with its own identity. Each channel you connect gets its own sandboxed thread, wherever it lives.

## Coming Later

A few things aren't here yet: direct messages from anyone but you, slash commands, reading earlier channel history for context, and bringing chosen memories or reference material into a sandboxed thread.

---
title: Questions & Approvals
heading: Questions & Approvals: When Your Personality Checks In
summary: When your personality pauses to ask you something or get your OK, and how to add to a request mid-task.
description: When your personality pauses mid-task to ask you a question or ask your OK: how the question card works, what happens if you step away, sending follow-ups while it works, and questions and apps from your connectors.
intro: Your personality can pause to ask you something or get your OK, and you can add to a request while it works.
section: agents-and-tools
order: 30
editions: [oss, hosted]
covers: [web/app/src/app/features/chat/components/agent-prompt-card, web/app/src/app/features/chat/components/mcp-app-frame]
---

Give your personality a job with a few moving parts, like researching a trip, tidying files or drafting a post for your channel, and it sometimes reaches a fork in the road. It used to have two options: guess, or stop and ask in its reply, which meant starting over once you answered.

Now it can just ask. A small card pops up above your message box with its question, or with what it wants to do and why. You answer, and it picks up right where it left off, in the same reply.

> Questions and approvals work whenever the thread's model can use tools, which most models can. They work in both ordinary replies and Advanced runs.

## How It Works

While your personality is working on a reply, it can pause and send you one of two things:

- **A question** (or up to four of them), usually with a few choices to pick from. You can always write your own answer instead.
- **An approval request**: one action it wants to take, with details on what will change and whether it can be undone. You choose **Approve** or **Deny**. When it rewrites something long, like a personality's prompt, the card shows just the lines that change with the changed words highlighted; select **Show N unchanged lines** to read the rest.

Your personality decides when to ask. It's told to check with you before anything you'd want to OK first, like sending something on your behalf, deleting or overwriting your data, spending money or anything hard to undo. It also asks when it needs a decision only you can make. But it's told *not* to pester you: if it can find something out itself, or there's a sensible default, it makes the call and tells you what it chose.

While it waits, the reply simply pauses. Nothing is lost, and it carries on once you answer.

## <a id="ideas"></a>Things You Can Do With It

- **Ask it to check before acting.** "Clean up my scratchpad, but ask before you delete anything." It'll show you an approval card for the deletion instead of just doing it.
- **Let it narrow things down.** "Help me plan a weekend away." Expect a couple of quick questions like *Budget* and *Vibe*, each with a few options, before it starts digging.
- **Make it your sign-off step.** Before it posts to a Discord or Slack channel from the app, tell it "show me the final version and ask before you post." You get the last word without having to babysit.
- **Answer with a nuance.** Approve *and* add a note: "go ahead, but skip the archive folder." Your personality reads the note along with your answer.
- **Change course mid-run.** Realized you forgot something? Send it while it's still working, and it reads it at its next step instead of finishing the wrong thing.

## <a id="answering"></a>Answering a Question

### 1. Spot the card

When your personality asks, a card appears just above your message box. Its title tells you what kind it is: **A question**, **A few questions**, or **Approval needed**. Next to the title you'll see how long it will wait, like **Waiting until 3:42 PM**.

![A question card above the message box titled A question, showing Waiting until 1:04 PM, the question Which journal format do you prefer: paper, an app, or voice notes?, three choices with Paper marked Recommended, an Other… row, and a Send answer button](images/approvals-and-questions/single-question@2x.png)
*A single question. Pick an answer, or choose **Other…** to write your own.*

### 2. Pick your answers

- **Choices** are listed one per row, each with a short description underneath. If your personality has a favorite, it's first and tagged **Recommended**. Some questions let you tick more than one.
- **Other…** follows the choices. Pick it and a box opens for your own answer.
- **Open questions** (no choices) give you a **Type your answer…** box straight away.
- **Optional questions**, like "Anything else I should know?", are marked **optional**. With choices, they end with a **Skip this one** row after **Other…**, already selected. Without choices, they offer **Nothing to add** or **Add something…**.

### 3. One question at a time

With more than one question, the card shows them one at a time, with **Question 2 of 4** above the question. Small tabs across the top are named after each question, and each gets a tick once answered. Use **Back** and **Next**, or select a tab to jump. Picking an answer on a single-choice question moves you on automatically, and so does **Enter**.

![A card titled A few questions with tabs for Budget, Vibe and Dates, Question 1 of 3 above the question, four budget options and an Other… row, and Back and Next buttons](images/approvals-and-questions/several-questions@2x.png)
*Several questions, one at a time. The tabs across the top let you jump between them.*

### 4. Send

On the last question (or as soon as everything's answered), choose **Send answer** or **Send answers**. If a required question is still blank, the button stays disabled and the card shows **Still to answer: …**.

Rather not answer? Select the **✕** in the card's header (**Dismiss without answering**). Your personality is told you skipped it. It carries on with sensible defaults if it can, saying which it picked, or stops and tells you what it needs.

## <a id="approvals"></a>Approving an Action

Mode and skill authoring uses the same approval cards for new configurations and changes to existing instructions or settings. An approved change can be refused if the mode or skill was edited elsewhere while you were deciding, so your edit is never overwritten; review a fresh proposal rather than approving a stale one. Simple additions in an attended chat may save without a card, and the agent should mention what it added. Mode and skill authoring is not available in unattended runs.

An approval card is titled **Approval needed**. It shows the action in one line, like "Send the draft to the team channel", with why it wants to and exactly what will happen underneath.

![A card titled Approval needed showing the action Save this two-line hello to your scratchpad, a short explanation, an open note box reading Go ahead, but sign it from both of us, and Deny and Approve buttons](images/approvals-and-questions/approval@2x.png)
*An approval request, with a note for your personality.*

- **Approve** lets it go ahead. **Deny** tells it no, and it won't take that action.
- **Add a note for the agent** opens a small box for anything extra, like "go ahead, but skip the archive folder". The note goes along with either answer.
- An approval card has no ✕, because it needs a clear yes or no. If you don't answer, it times out (see below).

> **Good to know:** mostly, your personality decides when to ask for approval. A few actions *always* ask, whatever it decides: creating a personality and changing one (see [Personalities](personalities.md#ask)), creating a mode or skill and changing what one already says, turning on a [connector](mcp-connectors.md#threads) you haven't ticked **Let agents turn this on without asking** for, and posting a reply from one of your own threads to a sandboxed [Discord](discord.md), [Slack](slack.md) or [Buzz](buzz.md) channel, unless you've ticked **Agents may post here without asking** for that channel.<!-- slot: browser-asks --> The first click or entry on a website in the [shared browser](shared-browser.md#asks), and each big step there, like buying or sending, always asks too.<!-- /slot --> Those cards are titled **Approval required** and end with a line like "WhatIff will always ask you before updating a personality." You can't yet pick other tools to always ask. Until then, the easiest way to get a check-in is to ask for one: "ask me before you post anything" or "check with me before deleting."

## <a id="timeouts"></a>If You Step Away

Your personality waits about **10 minutes** for an answer, and the card shows the exact time. If you're not back by then:

- It doesn't guess. It stops what depended on your answer and ends its reply by asking the question again in plain words.
- When you're back, just answer in an ordinary message, and it picks up from there. In an Advanced run, its plan carries over to that next reply, so the unfinished steps aren't forgotten.
- If you answer the old card a moment too late (or in another tab after you've already answered), you'll see "That question is no longer waiting for an answer." Answer in a message instead.

Selecting **Stop** while a card is waiting ends the reply, and the question with it.

Time spent waiting for you doesn't count against an Advanced run's time limit, so a slow answer won't cut a long task short.

## <a id="steering"></a>Adding to a Request While It Works

You don't have to wait for your personality to finish before you speak up. While it's still working on your reply, type a message and send it. Above the message box you'll see **Still working. Send this now and the agent reads it at its next step.**, and the send button changes to **Send to the agent while it works**.

![An Advanced run still in progress with its plan showing, and the message Actually, make it Spain instead typed in the message box, above it the notice Still working. Send this now and the agent reads it at its next step](images/approvals-and-questions/follow-up@2x.png)
*Sending a follow-up while your personality is still working.*

- Your message shows up in the thread as usual. Your personality reads it right after its current step, as an addition to (or change of) what you asked.
- If it's already writing its final answer, your message doesn't interrupt. It's simply answered in the next reply. Either way, nothing you send gets lost or answered twice.
- Only text goes in mid-run. Attachments and slash commands wait until the current reply is done.
- Replies from scheduled jobs can't be steered this way; wait for them to finish.

## <a id="where"></a>Where Questions Can Appear

A question needs someone there to answer it, so your personality only asks when *you* started the reply from the app.

<!-- table: Where your personality can and can't ask you questions or for approval. -->
| Where the reply started | Can it ask you? |
| --- | --- |
| You, in a thread in the app (ordinary or Advanced) | Yes. |
| You, in a [relay thread](discord.md) (Discord, Slack or Buzz) | Yes. Messages you send from the app work just as in any other thread. |
| Someone tagging it in Discord, Slack or Buzz | No. They can't see the card, so it doesn't get the option to ask. |
| A scheduled job, webhook or other background run | No. Nobody's watching, so it works with what it has. Write job prompts that spell out the decisions you'd otherwise be asked about. A job can post to a sandboxed channel only if **Agents may post here without asking** is ticked for it. |
| A subagent working for your personality | No. |

Asking works with every model that supports tools, including OpenAI models that use strict tool calling.

## <a id="connectors"></a>Questions and Apps From Your Connectors

The [connectors](mcp-connectors.md) you add can now check in with you too.

### When a connector asks

Some connectors need a bit of information from you while a tool is running. The same card appears, titled **&lt;connector> is asking** (or **A connector is asking**):

- **A short form.** Fill it in and choose **Send**, or choose **Decline**. The card reminds you: **Only what you enter here goes to &lt;connector>.**
- **A link to finish something in your browser**, like signing in or confirming a payment on the connector's own site. The card shows the full link and its site in bold. Choose **Open &lt;site>**, finish there, then come back and choose **I've finished** (or **Open again** if you closed it). If a link looks wrong, choose **Decline**. WhatIff won't open links it can't open safely.

Connector questions follow the same rules as your personality's: they wait for the same time limit and only appear in replies you started from the app. In background runs they're declined automatically.

### Connector apps in your thread

Some connector tools come with a small interactive view, like a chart, card or counter, that appears under the reply that used it. Each sits in its own box, labeled with the tool's name and the connector, with a button to fold it away.

- Apps are walled off from the rest of WhatIff: they can't see your other conversations, your account or your browser storage, and they can only reach the sites they declare.
- If an app wants to open a web page, WhatIff asks first: **Open this link?**, naming the site. Choose **Open link** or **Cancel**.
- If an app suggests a message, it goes into your message box for you to read and send yourself. It never talks to your personality behind your back.
- Some connectors, like GitHub, show a form for you to check and submit before they change anything. The tool call says **See below**, and nothing happens until you submit the form.
- Apps match your thread's theme and appear once the reply is saved, not while it's still being written. If one fails to load, choose **Try again**.
- Scheduled jobs and replies started from Discord, Slack or Buzz keep apps that only show something, like a chart or a forecast, so they're there when you open the thread. Apps that would wait for you, like a form to confirm a change, don't appear in those replies, since nobody's around to fill them in.
- Your personality can read what an app shows, so you can ask about it.

## <a id="cost"></a>What It Costs

- **Waiting is free.** While a card is up, your personality isn't calling the model, so <!-- slot: waiting-cost -->nothing is billed<!-- /slot -->.
- **Answering a card isn't a new message.** Your answer continues the same reply, so it doesn't count as an extra reply.
- **A follow-up sent mid-run** is folded into the reply that's already running. That's part of the same run, not an extra reply. If it arrives too late for that, it becomes its own reply and counts like any message.
- If the card times out and you answer later in a message, that's a normal message.

<!-- slot: cost-link -->
Your model provider bills replies to your own key. See [Providers & Models](providers-and-models.md).
<!-- /slot -->

## Troubleshooting

<!-- table: Common situations with questions, approvals and follow-ups, and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "That question is no longer waiting for an answer." | The card timed out, was answered in another tab, or the reply ended. Answer in an ordinary message instead. |
| **Send answers** is grayed out | A required question is still blank. Check **Still to answer** at the bottom of the card, or look for tabs without a tick. |
| Your personality asked its question in the reply instead of a card | Either the card timed out, or it couldn't ask there because the thread's model doesn't use tools, the reply came from a scheduled job, or someone started it from Discord, Slack or Buzz. Just answer in a message. |
| It went ahead without asking | Your personality decides when to ask, and uses a sensible default for small choices. Tell it plainly: "ask me before you post" or "check with me before deleting anything." |
| Your mid-run message became a separate reply | Your personality was already writing its final answer, so your message was answered next instead. Nothing was lost. |
| The send button won't send an attachment mid-run | Only text goes in while it's working. Wait for the reply to finish, then send the file. |
| "The connector sent a link that can't be opened safely." | The connector's link wasn't a normal web address. Choose **Decline**, and check the connector with whoever runs it. |
| A connector app shows an error | Choose **Try again**. Apps that rely on browser storage won't work yet. |

## <a id="self-hosting"></a>Self-Hosting Notes

Running WhatIff on your own server? Everything here works out of the box. One setting controls how long a card waits:

<!-- table: Environment variables for questions and approvals on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `AGENT_PROMPT_TIMEOUT` | How long a question or approval waits, as a duration like `10m` or `30m`. The default is `10m` and the most is `1h`. Each waiting question holds a worker for that long, so keep it modest. |

## Coming Later

A few things aren't here yet: choosing tools that always need your approval before they run (like posting to a channel or creating a job), connector questions inside subagents and scheduled jobs, connector apps that appear while a reply is still being written, full-screen apps, and follow-ups for ordinary replies that finish without another step.

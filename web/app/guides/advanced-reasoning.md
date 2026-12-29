---
title: Reasoning & Advanced Mode
heading: Reasoning & Advanced Mode: Think Harder, Work Longer
summary: Turn up how hard your personality thinks, let it work through multi-step tasks on its own, and see what each costs.
description: Choose how hard your personality thinks, let it work through long tasks step by step with Advanced mode, and understand what each costs.
intro: Let your personality think harder before it answers, or work through a bigger job step by step while you watch.
section: agents-and-tools
order: 10
editions: [oss, hosted]
covers: [web/app/src/app/features/chat/components/turn-settings-picker, web/app/src/app/features/chat/components/advanced-run-progress, web/app/src/app/features/chat/components/agent-run-notes, internal/agent/advanced_loop.go]
---

Most of the time, your personality answers in one go: it reads your message, uses a tool or two if needed, and replies. That's perfect for conversation, but some requests are bigger. "Compare these three options properly." "Go through my notes and build me a study plan." "Research this, then write it up."

WhatIff gives you two dials for those moments:

- **Reasoning** sets how hard the model thinks before it answers: **Off**, **Low**, **Medium** or **High**.
- **Agent loop** sets how it works. **Standard** answers in one go. **Advanced** works in steps on longer tasks, keeps a plan, and shows its progress as it goes.

Both are opt-in. Leave them alone and your personality uses the model's own default and the Standard loop, as before.

> **Good to know before you start:** <!-- slot: cost-warning -->a higher reasoning level makes the model write more, and Advanced can call it dozens of times, so both cost more on your provider account.<!-- /slot --> [What It Costs](#costs) has the details.

## How It Works

### Reasoning

Many models can "think" privately before they reply. More thinking usually means a more careful answer, but a slower one. The **Reasoning** setting asks the model for more or less of it.

WhatIff shows only the choices your thread's model supports:

- Most thinking models offer **Off**, **Low**, **Medium** and **High**.
- Some models always think, so you'll see only **Low**, **Medium** and **High**.
- Some can only switch thinking on or off, so you'll see **Off** and **On**.
- Models without any thinking control don't show the Reasoning choices at all.

When the model shares its thinking, you'll see it above the reply: **Thinking…** while it works, then a collapsed **Thought process** you can open afterward. In Advanced, the thinking appears inside **Working notes** instead.

When a reply uses tools, your personality often says what it's doing along the way ("Let me check your notes…"). While the reply is coming in you see all of it. Once it's saved, those in-between lines fold into a collapsed **Progress notes** above the answer, so the answer is what you read first. Open it any time to see the steps. **Copy** copies just the answer, and **Read aloud** reads just the answer. Advanced replies keep their **Working notes** as before, and exports still include everything.

### The Advanced loop

In Advanced, your personality treats your message as a task. It writes a short plan and works through it one step at a time, using tools as often as each step needs. It checks items off until nothing is left open, then gives you one final reply that stands on its own.

A simple question still ends after one step, just like Standard. Advanced only keeps going when there's real work left.

While it works, you'll see the current step and the plan, like **Step 3 · 2 of 5 done**, with each item marked to do, in progress, done or dropped. When it's finished, the reply has a collapsed **Working notes** section with everything it wrote, step by step, and each tool call you can open.

![An Advanced run in progress, showing Step 1 · 3 of 4 done above a four-item plan with three items done and the last one in progress, and the run's tool calls listed below](images/advanced-reasoning/advanced-run-progress@2x.png)
*An Advanced run in progress. The plan updates as your personality works.*

## <a id="ideas"></a>When to Use Them

You don't need either dial for everyday chat. They earn their keep on harder or longer requests:

- **A tricky question.** Logic puzzles, knotty planning, math or a decision with lots of trade-offs? Turn **Reasoning** up to **High** for that thread.
- **Quick, light chat.** For banter or a fast back-and-forth, **Low** or **Off** keeps replies snappy.
- **Research and write-ups.** "Look into the three best-reviewed options, compare them, and give me a table." Advanced can search, read, take notes and pull it all together.
- **Working through your own material.** "Go through my files on the trip and make a day-by-day itinerary." Each file, each day, becomes a step.
- **A focused work mode.** Set a [mode](advanced-features.md#modes) to use Advanced with High reasoning, and switch it on when you sit down for deep work. Turn it off and the thread goes back to normal.
- **Scheduled jobs that do real work.** A weekly job that gathers news, checks your notes and writes you a digest can run in Advanced, while the thread itself stays Standard.

## <a id="setup"></a>Setting It Up

### <a id="composer"></a>1. For one thread: the message box

Next to the message box is a small brain-icon button showing what the next reply will use, like **Default**, **High** or **High · Advanced**. Select it to open **Thread settings**.

- Under **Reasoning**, pick **Off**, **Low**, **Medium** or **High** (or whichever the model offers).
- Under **Agent loop**, pick **Standard** or **Advanced**.
- **Inherit** clears the thread's own choice, so it follows the active mode, its personality or your account default again. The hint beside it tells you what that is, like *(High, from personality)* or *(Advanced, from the Research mode)*. In a sandboxed thread it reads **Model default** or **Default** instead.
- **Context depth**, in the same place, is about what your personality looks up before it replies. See [How Context Works](how-context-works.md#context-depth).

Your choice is saved on the thread and applies to every reply in it until you change it.

![The Thread settings popover above the chat composer, with Reasoning set to High and Agent loop set to Advanced, and the button below reading High · Advanced](images/advanced-reasoning/composer-thread-settings@2x.png)
*Thread settings, opened from the brain button next to the message box.*

If the button also says something like **· from personality** or **· account default**, the thread hasn't chosen for itself and is using that setting instead. If it says **· set by mode**, an active mode is in charge (see below).

### <a id="defaults"></a>2. For everything: your account default

To change the starting point for all your threads, open **Profile & Settings** and, on the **Profile** tab, find **Thread defaults**. Set **Reasoning effort** (from **Model default**, **Off**, **Low**, **Medium** or **High**) and **Agent loop** (**Standard (default)** or **Advanced**).

These apply to existing threads too, unless the thread or its personality has its own setting.

### <a id="personality"></a>3. For one personality

Want your research buddy to always think hard, but your casual companion to stay quick? Open **Personalities** in the sidebar, pick your personality, and find the **Thread settings** card. Its **Reasoning effort** and **Agent loop** start on **Use account default**. Pick a value to give this personality its own.

![The Thread settings card on a personality's page, with Reasoning effort set to High and Agent loop set to Use account default](images/advanced-reasoning/personality-thread-settings@2x.png)
*A personality can carry its own reasoning and loop settings.*

### <a id="modes"></a>4. With a mode

A [mode](advanced-features.md#modes) can switch these on for as long as it's active. In the mode editor, set **Reasoning effort** and **Agent loop**, or leave them on **Don't change**. While the mode is on, its values apply to any thread that hasn't chosen its own. The mode never overwrites the thread's setting.

When a mode is in charge, **Thread settings** says so, for example "Deep Work mode sets High while it's active." Pick a value there to override the mode in this thread, for example **Standard** for quick replies while the mode stays on. **Thread settings** then says "Overrides the Deep Work mode's Advanced in this thread." Pick **Inherit** to hand it back to the mode.

### <a id="jobs"></a>5. For a scheduled job

In a job's editor, **Reasoning effort** and **Agent loop** start on **Use thread setting**. Pick a value and it applies to that job's runs only. The thread keeps its own setting for your normal chat.

### <a id="which-wins"></a>Which setting wins?

For each reply, WhatIff checks these in order and uses the first one that's set. Reasoning and the loop are checked separately.

1. The scheduled job (for job runs)
2. The thread, if you picked a value in **Thread settings**
3. The active mode
4. The personality
5. Your account default

If none is set, the reply uses the model's own reasoning default and the Standard loop.

**Sandboxed threads are different.** In a [sandboxed thread](sandboxed-threads.md) (including the relay threads made for Discord, Slack and Buzz channels), other people can start replies on your account, so your modes, personalities and account default don't apply there. A sandboxed thread runs Standard at the model's default unless you set the thread itself.

## <a id="working-with-advanced"></a>Working With an Advanced Run

- **Add to it while it works.** You can keep typing while a run is going. The run reads your message before its next step, so you can redirect it ("skip the third one", "focus on price") without starting over. Only text goes in; attachments and slash commands wait for the next turn.
- **Stop it.** Use the stop button (**Stop generating this reply**) at any time. You'll get a short "stopped before it finished" reply, and its working notes, plan and everything it did so far are kept.
- **Pick up where it left off.** If a run stopped early, the next Advanced reply in that thread within a week is told what was still open on the plan. Just say "continue".
- **Read its notes.** Open **Working notes** on the reply to see each step, what it wrote, and every tool it called. If it stopped early, the notes say why.

![A finished Advanced reply with its Working notes open, showing the step's tool calls and the completed plan](images/advanced-reasoning/working-notes@2x.png)
*Working notes keep the whole run, step by step.*

### How long can a run go?

<!-- slot: run-limits -->
Each run has a limit on steps and on time: 50 steps and 60 minutes, unless whoever runs your server changed them (see [Self-hosting notes](#self-hosting)). When it reaches one, your personality stops and writes you a reply saying what it finished and what's still open.
<!-- /slot -->

When a long run's working context gets large, it swaps its earlier steps for a compact work log (its plan, notes and newest tool calls) and carries on. In the **Turn context** view, an Advanced reply is measured against this run limit, with a second line showing the **Thread checkpoint** at the start of the turn.

## <a id="costs"></a>What It Costs

<!-- slot: costs -->
Your model provider bills every call to your own key, at its own prices.

- **Reasoning is billed as output.** Providers charge several times more for what a model writes than for what it reads, and thinking counts as writing. A higher level usually means a longer, pricier reply.
- **Advanced makes many calls.** Each step reads the thread again and writes something new. Many providers discount input they've recently seen, but a long run still costs far more than one reply.
- **Stopping a run stops the spending.** You pay only for the calls it already made.

For each reply, the **Turn context** view shows an estimate of what its input cost, where WhatIff knows the model's price. Your provider's dashboard has the real numbers.
<!-- /slot -->

## Troubleshooting

<!-- table: Common reasoning and Advanced messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| No **Reasoning** choices in Thread settings | The thread's model has no thinking control. Switch to a model that does, or just use **Agent loop**. |
| Only **Off** and **On**, or no **Off** | That model can only switch thinking on or off, or always thinks. If you'd set a level elsewhere, it uses the closest level the model allows. |
| The button says **· set by mode** | The thread has no setting of its own, so the active mode's applies. Pick a value in **Thread settings** to override it here, turn the mode off, or edit the mode's **Reasoning effort** and **Agent loop**. |
| A Discord or sandboxed thread ignores your default | That's on purpose. Set Reasoning or Agent loop on the thread itself if you want them there. |
| **Stopped: step limit reached** or **Stopped: time limit reached** | <!-- slot: limit-owner -->The run hit the server's limit.<!-- /slot --> Its reply says what's done and what's left; say "continue" to carry on in a new run. |<!-- slot: credit-limit-row --><!-- /slot -->
| **Stopped: no further progress** | The run stopped making progress on its plan. Give it a nudge with more detail, or break the task down. |
| **Stopped: failed** or **Stopped: cancelled** | Something went wrong, or the run was stopped. What it did is saved in **Working notes**; ask it to continue. |<!-- slot: no-credits-row --><!-- /slot -->

## <a id="self-hosting"></a>Self-Hosting Notes

Running WhatIff yourself? Reasoning and Advanced work out of the box, with no credits involved. These settings bound Advanced runs:

<!-- table: Environment variables for the Advanced loop on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `AGENT_ADVANCED_MAX_STEPS` | Most steps a run may take. Default `50`, at most `500`. |
| `AGENT_ADVANCED_MAX_DURATION` | Longest a run may go, as a duration like `90m` or `2h`. Default `60m`, at most `6h`. |
| `AGENT_ADVANCED_COMPACT_TOKENS` | How much a run's context may grow before it compacts its earlier steps. Default `120000`, at most `1000000`. |

An invalid value falls back to the default, and one above its maximum is capped, with a warning in the log either way. With `LLM_BACKEND=local`, replies always use the Standard loop.

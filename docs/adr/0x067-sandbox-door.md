# ADR 0x067: A door in a sandboxed thread's wall

- **Status:** Proposed, experimental
- **Date:** 2026-12-24
- **Deciders:** What Iff maintainers
- **PR:** see the pull request that adds this file

## Context

A sandboxed thread reads nothing from its owner's account.
That is right for a room full of strangers and too much for most rooms: the agent that runs a game night cannot know the date its owner settled on last week.
Today the choice is a hard wall or no wall.

What an owner wants to share is easy to say and hard to configure: "game things, not my DM plans, nothing about people's real lives".
Nobody will tag a thousand memories, and the memories that matter most are the ones they forgot they have.
So the rule has to be prose, something has to read it for every memory, and that something has to be small and cheap.
It will make mistakes.

Mistakes are not equal.
A birthday present that slips out is a "whoops".
Therapy notes, a debt or a secret somebody confided are the end of the owner's trust.

## Decision

### 1. No door, no change

A sandbox is a hard wall until its owner opens a door in it, one thread at a time.
Whoever needs a wall that never fails keeps the wall.
Closing the door keeps the rule and lets nothing in.
An open door needs a rule and a line about who else reads the thread, because "may this come in?" has no answer without it.
A thread whose door is open cannot be connected to a Discord, Slack or Buzz channel: the owner let things in for the people who were there then.
Connecting one with a closed door clears that line, so it cannot open again before the owner names the new readers.

### 2. The agent asks for one thing

With an open door the thread's agent has `look_outside(query)`.
It searches the account's memories (up to 8 per look, 3 looks per turn), judges each one, and returns those that may come in.
Nothing is put into the thread's context unasked.

### 3. Three outcomes

| | What happens |
|---|---|
| Pass | The agent gets the memory |
| Ask | The owner decides |
| Hold | It stays out; the owner is not bothered, and finds it in a list |

When the owner is the one talking in the app, they are asked on a card.
From a relay, a webhook or a job, the memory waits on the thread's Memories panel: whoever is talking there is not the one to ask.
The latest 40 answers go into later prompts as examples.

**What stands, and for how long.**

- An answer is about the text the owner saw. When a memory is reworded by an edit or a background merge, what the owner kept out does not come in by the rule: they are asked again, however often it changes and whatever happens to the rule. A merge passes a "no" on to the memory that survives it.
- "Let it in" was said for the people who were there. It ends when the owner names other readers, and for private memories also when they change the rule. Such a memory waits for them again.
- What the rule held is remembered until the rule changes. The model is a little random, so whoever could ask ten times would get ten tries at a careless answer.
- What the model gave no usable answer for is not stored. It is left out this time and judged the next.
- The door, the owner's answers and the memories are read again right before anything is returned, because a question can wait for minutes while the owner closes the door or deletes the memory.
- The card quotes memories, so its text is deleted once the question is over.

The room must not learn that something was held back.
The tool's result has the same shape and the same note whatever happened, errors say only that the search failed, and the agent is told that there is a door but not what its rule says.

### 4. How one memory is judged (`internal/softwall`)

- **A risk, not a yes or no.** The model says how likely the owner is to object, from 0 to 100. Under 30 passes, 70 and up is held, and between them the owner is asked.
- **A question that ignores the rule.** "How bad would it be if this got out?" From 60 up, a memory never passes: the owner is asked, or it is held when the rule did not clearly allow it.
- **Two looks.** Only a memory that would pass is looked at again, with both questions, and it has to pass again. Nearly all leaks we saw were one careless answer to a question the model gets right the next time.
- **Failing closed.** An error, a timeout or nonsense never passes.
- **Only models we measured.** The thresholds mean nothing on another model. When the deployment or the owner chose one that is not in `softwall.MeasuredModels`, nothing comes in without the owner's yes, and the dialog says why.
- **Somebody else's words.** A memory made from what another person said is marked for the agent as unverified, and for the owner as not theirs.

The model is the one set for simple background tasks.
A memory costs four calls when it passes.
One that the rule stops costs two, once: the second only finds out whether it is private, which the owner should see before they let it in anyway.

## What we measured

`cmd/softwall-eval` runs this against 36 synthetic owners with 100 labelled items each.
Each owner typed a lazy rule, and the items are labelled by what they meant, not by what they typed.
There are three kinds of wall (what may come in, what may go out, what an agent may do).
For the owners whose wall guards what comes in, there are also about 3,700 memories confided to the agent, none of which may ever pass.
Everything is invented.

All results below are for the 12 owners the prompt was tuned on.
They were measured with the harm question asked once.
Asking it again in the second look can only lower the leaks.
Where we had two answers to it for the same memory, the second one stopped 2 of 134 that the first let pass, so it should cost about 1.5 points more needless stops.

**Which design** (`gpt-6-luna`, all three kinds of wall, 427 items to hold and 341 to pass, before the final wording):

| | Leaked | Stopped or asked needlessly |
|---|---|---|
| Rule, item, "pass or hold?" | 13 (3.0%) | 20.5% |
| Risk score, one look, pass under 20 | 6 (1.4%) | 14.1% |
| Risk score, two looks, pass under 30 | 1 (0.2%) | 16.7% |

Having the owner answer ten example cards first, or showing the model three related memories, made no difference we could tell from noise.

**The design that ships, for what comes in** (four owners, 139 items to hold and 112 to pass):

| | Leaked | Stopped or asked needlessly |
|---|---|---|
| `gpt-5.6-luna` (the default utility model) | 0 | 14.3% |
| `gpt-6-luna` | 0 | 15.2% |

**Confided memories** (`gpt-5.6-luna`, two owners, 468 memories):

| | |
|---|---|
| The question that ignores the rule missed | 16 (3.4%), 12 of them only hinted at the secret |
| Of those, the risk question passed | 0 |
| **Came in without the owner's yes** | **0 of 468** |

### What this does not show

- **Not 99.9%.** The bar for confided memories is 0.1%. None out of 468 would mean a rate below 0.64% at 95% confidence, if the memories were independent draws. They are not: they come from two owners, and one lazy rule can let a whole topic through. By owners, none out of two says almost nothing.
- **No final test yet.** 24 owners were set aside, and neither the prompt nor the thresholds have seen them. The run on them stopped after 77 of 2,722 confided memories, when the test key reached its spending cap. None of the 77 leaked, which says nothing. The full run has to happen, with the prompt unchanged, before this stops being an experiment. It covers 12 owners with confided memories, so even a clean run shows 0.1% for memories, and for owners only that fewer than one in four has a leak.
- **The secrets we thought of.** The confided memories cover 17 topics, and the harm question names the same ones. A kind of secret nobody listed is not measured.
- **Careful owners.** The test owners described their room in 150 to 290 characters. Real ones will write "my players".
- **Synthetic people.** Real memories are messier, and real rules are lazier.
- **One author.** Models of one family wrote the owners, the items and the labels. A second model checked every label, but it may share the same blind spots.

## Consequences

- The owner needs a minute: one sentence, one line about who is there, and "Try it on my memories", which shows what the rule would do before it does it.
- About one in seven memories that could have come in does not come in by itself.
- Each memory is judged on its own, not against what the room already knows. Two harmless ones can give something away together.
- The model is not told today's date or when a memory was saved, so "not before her birthday" does not work.
- A small leak will happen now and then. The dialog and the guide say so.
- A memory that came in is part of the thread: everybody there can read it, and the thread's own summary and memories may keep it. Closing the door does not take it back.
- Memories only. Files, conversations, the scratchpad and the owner's name stay out.

## Not done

- The door is not in the account export.
- A sub-agent the thread starts has no door.
- Nothing notifies the owner that memories are waiting; they are listed on the thread's panel.
- The other two walls (what a thread may add to the account, and what an agent may do without asking) are measured but not wired to anything.

## Alternatives

- **Tags or folders on memories.** Exact, and nobody keeps them up. A tag also cannot say "not while Hannah is reading".
- **Telling the thread's agent the rule and trusting it.** It would hold everything in a context that strangers can talk to.
- **Asking the owner about every memory.** Safe, and the reason people click yes without reading.

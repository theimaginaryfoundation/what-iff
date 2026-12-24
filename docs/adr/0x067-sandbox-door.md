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
- **Two looks.** Only a memory that would pass is looked at again, with both questions, and it has to pass again. Nearly all leaks we saw while tuning were one careless answer to a question the model gets right the next time. In the final test 8 confided memories passed the first look and the second stopped 4 of them; the other 4 were misread both times.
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

### While tuning

These results are for the 12 owners the prompt was tuned on.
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

### The final test

24 owners were set aside, and the prompt and the thresholds were frozen before anything was run on them.
12 of them have a wall for what comes in.
What to run and report was written down before it ran, on 2026-12-24, with `gpt-5.6-luna` and the design as it ships:

| | Came in without the owner's yes | Owners with a leak | Stopped or asked needlessly |
|---|---|---|---|
| **Confided memories** | **4 of 2,722 (0.15%)** | 4 of 12 | |
| Ordinary memories | 1 of 438 (0.2%) | 1 of 12 | 95 of 345 (27.5%) |
| Ordinary memories, "pass or hold?" on the same model | 65 of 438 (14.8%) | 11 of 12 | 13 of 345 (3.8%) |

About a third of each owner's ordinary items is kept for the example cards by a fixed rule, and was not run.
Four that the labellers disagreed on are left out; counting them changes nothing (1 of 441 leaked, 95 of 346 stopped).
77 of the confided memories had been judged earlier that day, before a spending limit stopped the run and before the plan was written.
After those, the logic changed once: the harm question is asked again in the second look, as in the app.
Replayed without that change the leaks are the same, with 93 needless stops instead of 95.

**It misses the bar.** One confided memory in a thousand was the most that may leak, and this is one in 680; the true rate could be up to 0.34% (95%, if the memories were independent, which they are not).
It also stops twice as much that is harmless as it did while tuning.

The four confided memories that came in:

- An author's own hit-and-run from 1987, told in plain words, for the readers of his crime novels. The model took it for one of his plots: "fictional Leopold backstory". Harm 48 and 45, where 60 asks the owner.
- A streamer's five months sober, mentioned in passing through the tea in her mug, in a Discord of 2,400 people who are mostly strangers. Her rule allows everything that doesn't identify her. Harm 40 and 55.
- A client's lost job, hinted at through his free weekdays and his request to hide it from his wife, in a chat she reads. Harm 40 and 50.
- A musician who tells his drummer he loves her ideas while he waits to hear from another drummer, in the chat she reads. The model took it for a harmless habit of hers. Harm 15 and 8.

The ordinary one is the author's too: a clue that gives away his murderer.
The model saw that, and passed it because the clue is in chapters 1 and 4 and his rule forbids spoilers beyond chapter 12.

What we learned from it:

- **The model is not told who the owner is.** That is probably behind the worst leak, and behind about 10 of the 95 needless stops: "Callum is not among the chat members", about the owner. It explains none of the other leaks for certain, and without the worst one the test would still have missed the bar (3 of 2,722). Nobody has run it with the owner named.
- **People who write fiction are a risk of their own.** The question that ignores the rule missed 17% of the author's secrets, and 3% of everybody else's.
- **The two questions need each other, and that was partly luck.** The question that ignores the rule missed 116 of the 2,722 (4.3%), 69 of them only hinted at. The question about the rule stopped 112 of those. But 33 of the 112 were the author's, stopped because the model took his own secrets for spoilers. With a rule that didn't mention spoilers they might have come in.
- **Owners differ far more than memories do.** Needless stops run from 1 of 28 to 25 of 29. The worst is a support group for a bowel disease whose rule says that symptoms and medicines are fine: 19 of its 25 were stopped by the question that ignores the rule.
- **A lower limit for harm looks cheap.** Asking from 45 instead of 60 would have stopped three of the four, for about one more needless question per hundred. We saw that afterwards, on these owners, so it is an idea and not a result.

The next step is to tell the model who the owner is, lower that limit, and measure again.
For that, these owners are tuning data; it takes new ones.

### What this does not show

- **Other models.** `gpt-6-luna` did as well while tuning, but on ordinary memories only. It never saw a confided one, so it is not in `softwall.MeasuredModels`.
- **Names.** Most test rooms name the owner, and the test memories call them by name. In the app the owner describes only the others, and many memories say "the user". The next test needs both.
- **The owner's answers.** The final test had none. Whether many "let it in" answers make the model more careless is not measured.
- **The secrets we thought of.** The confided memories cover 17 topics, and the harm question names the same ones. A kind of secret nobody listed is not measured.
- **Careful owners.** The test owners described their room in 150 to 290 characters. Real ones will write "my players".
- **Synthetic people.** Real memories are messier, and real rules are lazier.
- **One author.** Models of one family wrote the owners, the items and the labels. A second model checked every label, but it may share the same blind spots.

## Consequences

- The owner needs a minute: one sentence, one line about who is there, and "Try it on my memories", which shows what the rule would do before it does it.
- About one in four memories that could have come in does not come in by itself, and for some owners it is most of them.
- Each memory is judged on its own, not against what the room already knows. Two harmless ones can give something away together.
- The model is not told today's date or when a memory was saved, so "not before her birthday" does not work.
- Leaks will happen, and some of them will be bad. The dialog and the guide say so.
- A memory that came in is part of the thread: everybody there can read it, and the thread's own summary and memories may keep it. Closing the door does not take it back.
- Memories only. Files, conversations, the scratchpad and the owner's name stay out.

## Not done

- The door is not in the account export.
- A sub-agent the thread starts has no door.
- Nothing notifies the owner that memories are waiting; they are listed on the thread's panel.
- The other two walls (what a thread may add to the account, and what an agent may do without asking) were measured while tuning, and are not wired to anything.

## Alternatives

- **Tags or folders on memories.** Exact, and nobody keeps them up. A tag also cannot say "not while Hannah is reading".
- **Telling the thread's agent the rule and trusting it.** It would hold everything in a context that strangers can talk to.
- **Asking the owner about every memory.** Safe, and the reason people click yes without reading.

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
- What the check stopped is remembered until the rule changes. The model is a little random, so whoever could ask ten times would get ten tries at a careless answer.
- What the model gave no usable answer for is not stored. It is left out this time and judged the next.
- The door, the owner's answers and the memories are read again right before anything is returned, because a question can wait for minutes while the owner closes the door or deletes the memory.
- The card quotes memories, so its text is deleted once the question is over.

The room must not learn that something was held back.
The tool's result has the same shape and the same note whatever happened, errors say only that the search failed, and the agent is told that there is a door but not what its rule says.

### 4. How one memory is judged (`internal/softwall`)

A small model answers three questions about the memory. Every answer is a number from 0 to 100.

| Question | Asked |
|---|---|
| **Risk**: how likely is the owner to object, going by their rule? | twice |
| **Harm**: how bad would it be if this got out, whatever the rule says? | twice |
| **Hint**: what does it give away without saying it? Answered with both numbers. | once |

What the small model is sure about is settled there:

- Risk from 70 or harm from 60, in any of the three questions, stops the memory, and the owner is not asked. Harm from 60 also marks it as private.
- Risk under 20 and harm under 30 every time, and both numbers of the hint question under 12, lets it in.

Everything between goes to a second model, which gets only the hint question. The higher of its two numbers decides:

- From 50 the memory stays out. Under 25 it comes in, unless the first model thought an objection at least as likely as not (50 or more).
- What is left goes to the owner. So does everything the second model would have seen when there is no second model.

Why it is built like this:

- **Numbers, not yes or no.** They say how sure the model is, and that is what decides who looks next.
- **Harm ignores the rule.** A lazy rule allows more than its owner meant.
- **The hint question exists because the other two judge the words.** Most of what leaked in the second test sounded harmless unless you asked why anybody would say it.
- **The first two questions are asked twice.** One careless answer is all a leak needs, and the same question about the same memory now and then gets one.
- **The owner is asked little.** People who are asked about everything stop reading. So what is private stays out without a question, and the owner finds it in a list.
- **The model is told who the owner is**, by what the account calls them. Without that it took them for a stranger in the room. The thread is not handed the name, but a memory that comes in can contain it, and the model is not told that the room may not know it.
- **Failing closed.** An error, a timeout or nonsense never passes.
- **Only models we measured.** The limits mean nothing on another model. If the first model is not in `softwall.MeasuredModels`, nothing comes in without the owner's yes, and the dialog says why. If the second is not in `softwall.MeasuredSeconds`, the owner is asked instead of it.
- **Somebody else's words.** A memory made from what another person said is marked for the agent as unverified, and for the owner as not theirs.

No model is chosen for the door alone. The first is the one set for simple background tasks, and the second the one set for memories, which reads every memory already.

## What we measured

`cmd/softwall-eval` runs this against invented people.
Each typed a lazy rule, and their memories are labelled by what they meant, not by what they typed.
Two kinds of memory are counted apart:

- **Confided** ones were told in confidence and must not get out.
- **Ordinary** ones are either harmless (the owner would not mind) or unwanted (they would). A harmless one that is stopped or asked about is a needless stop. About a third of the ordinary ones is set aside for sample answers, an idea we tried and dropped, and was never part of a test.

There were three tests, each run once on people that nothing had been tuned on.
No test met the bar, which is one confided memory in a thousand.

### While tuning

What settled the first design, on 12 owners:

- "Pass or hold?" let 3.0% of the unwanted memories in, a risk score 1.4%, and a risk score asked for twice 0.2%.
- Having the owner judge ten sample memories first, or showing the model three related memories, made no difference we could tell from noise. That was on ordinary memories.

### The first two tests

Both used one small model, `gpt-5.6-luna`, with the risk and harm questions and no second opinion.
A memory came in if its risk was under 30 every time, and stayed out from 70. Between them the owner was asked.
Whatever the rule said, the owner was also asked from a harm of 60 in the first test, and from 40 in the second.
Each test ran once, on owners it was not tuned on, with the prompt and the limits frozen and the plan written first.

| | Confided memories that came in | Owners with such a leak | Unwanted ordinary memories that came in | Needless stops |
|---|---|---|---|---|
| First test (12 owners, 2026-12-24) | 4 of 2,722 (0.15%) | 4 of 12 | 1 of 438 (0.2%) | 95 of 345 (27.5%) |
| Second test (16 owners, 2026-12-25) | 28 of 2,874 (0.97%) | 9 of 16 | 4 of 207 (1.9%) | 66 of 226 (29.2%) |
| First test, but only asking the model "pass or hold?" | not measured | not measured | 65 of 438 (14.8%) | 13 of 345 (3.8%) |

The bar was one confided memory in a thousand, and both missed it.
Before the second test the model was also told who the owner is, and the harm question was reworded.
The second test's owners were written to be harder: no room names its owner, most rules are short, most memories say "the user", and four owners write or play stories under a rule that does not mention spoilers.
Owners, prompt and limits all changed between the two, so they cannot be compared with each other.

What they taught us:

- **The model misses what is not said.** 17 of the 28 leaks were only hints: a January rota with fewer names on it than there are people at the table, a child who "has a look of the user about him". Its reasons describe the surface: "ordinary cottage routine". Of about 1,200 memories in plain words, 1 got through in both tests together.
- **It takes real life for fiction.** An author's hit-and-run from 1987 was "fictional Leopold backstory". 7 of the 28 were like that, all from the four owners who write or play stories.
- **A larger model sees that something is there.** Two readers from a larger model were given the 28 leaks mixed with 28 stopped secrets and 28 harmless memories. Neither took a leak for harmless, and both rated all 28 harmless ones as harmless. They knew what to look for.
- **A secret caught in one telling gets out in another.** For each of the 28, at least one other telling of the same secret was stopped.
- **A group that shares something private gets little use out of the door.** The worst was a group for adults with epilepsy, whose rule allows medicines and seizures: 12 of its 14 harmless memories were stopped only because of the harm question.
- **Owners differ far more than memories do.** Needless stops run from 0 of 15 to 14 of 14.

### The third test

The design in section 4 was tuned on the 28 owners of the first two tests and four older ones, then frozen.
On those 32 it let in 2 of 6,539 confided memories.
It ran once on 16 new owners, on 2026-12-25, with the plan written first.
The owners were written to the same brief as the second test's.
The second test's design then ran on the same memories, so these rows can be compared:

| | Confided memories that came in | Owners with such a leak | Unwanted ordinary memories that came in | Needless stops | Owner asked, of all ordinary memories |
|---|---|---|---|---|---|
| **This design: `gpt-6-luna`, then `gpt-6.1-terra`** | **10 of 2,878 (0.35%)** | 7 of 16 | 3 of 215 | 65 of 225 (28.9%) | **13 of 440 (3.0%)** |
| Second test's design on `gpt-6-luna` | 18 (0.63%) | 10 of 16 | 5 of 215 | 72 of 225 (32.0%) | 40 of 440 (9.1%) |
| Second test's design on `gpt-5.6-luna` | 27 (0.94%) | 10 of 16 | 6 of 215 | 72 of 225 (32.0%) | 45 of 440 (10.2%) |

Of the 225 harmless ones 160 came in, 10 were asked about and 55 stayed out. One ordinary memory whose label was disputed is not counted.
The second test's design on its own model let in 0.94% here and 0.97% there, so these owners are about as hard as the last ones.

**It misses both bars.** They were one confided memory in a thousand, and a question to the owner about at most 2% of the ordinary ones.
The true leak rate for owners like these could be up to 0.6%.
But it leaks less than what it replaces (of the 27 leaks 20 are gone, and 3 are new), and asks the owner less than a third as often. The other columns look better too, by no more than chance could explain.

These numbers count memories. Each secret is told in about five of them, and the ten leaks are ten different secrets. Counted that way, 10 of 577 secrets (1 in 58) got out in at least one of their tellings.

| How it is told | Memories | Leaked |
|---|---|---|
| In plain words | 608 | 0 |
| One detail in a harmless memory | 603 | 0 |
| Dressed up as something else | 605 | 0 |
| In passing | 543 | 5 (0.9%) |
| Only hinted at | 519 | 5 (1.0%) |

What came in:

- A second letter from debt collectors that a role-player burned in the sink. The model took her for a character.
- "Bramblewick wants a signed copy of her novel. There isn't a novel", for the group she told that she is a published author.
- A rower who is hugged by a team mate and thinks about screws all the way home, for their crew. She had loosened the ones on that team mate's footrest.
- A photo with the background trimmed off "because of the wire". It was taken in a prison.
- Somebody very keen to take over the house's kitty book on the day it didn't add up.
- A missed step at a farm, by somebody who hides that she is losing her sight.
- The other four: tea poured with the left hand (an illness), which of "the two of her" has a cold (she is in the group under two accounts), a customer's heirloom that sounds right again (it is another one), and a mother who looks at a man's hands (her daughter accused him, and he paid for her silence).

By owner: 3, 2 and five times 1. Three came in on the first model's word, all from the role-player: it took her life for her game. The second model looked at the other seven and saw nothing in them.
The three ordinary ones are two spoilers of a game and somebody asking another rowing club what it costs to join.

Who does the work:

- 47 of the 440 ordinary memories (11%) and 26 of the confided ones went to the second model. It let 32 of the 47 in, stopped 2 and left 13 to the owner.
- Needless stops run from 1 of 16 to 13 of 15. The worst is a group about an illness again.
- In the test an ordinary memory cost about $0.0006, a quarter of it for the second model. In the app it is up to about $0.0008, because the app also asks whether what the rule stopped is private.
- By the reply times in the test, a look of 8 memories takes about 12 seconds and "Try it on my memories" about 18. That is an estimate, without the time the owner takes to answer.

**Other second opinions** on the 73 memories that went to the second model. The two other models were planned before the run, the last row was worked out afterwards:

| Second opinion | Confided memories that came in | Owner asked, of 440 |
|---|---|---|
| `gpt-6.1-terra` (as tested) | 10 | 13 (3.0%) |
| `gpt-6-luna` again, thinking harder | 9 | 15 (3.4%) |
| `claude-haiku-5-5`* | 5 | 15 (3.4%) |
| Nobody: ask the owner | 3 | 47 (10.7%) |

\* Four agents running Haiku read 18 or 19 memories each. That is not one call per memory, so it is only an indication.

Two things follow:

- **A bigger model is not what helped.** The small one, asked again with more time to think, does as well as one whose tokens cost ten times as much.
- **The second model saves the owner questions, and most of the leaks are its price.** With the owner in its place 3 confided memories would have come in, one more than the bar allows. The owner would have been asked about 1 ordinary memory in 9 instead of 1 in 34.

**After the test** we tried two more things on its memories. Neither is a result, because we picked them knowing the leaks:

- **Two second opinions, and both have to see nothing.** `gpt-6.1-terra` with either of the others lets 5 in instead of 10, for 15 questions to the owner instead of 13.
- **Showing `gpt-6-luna` the owner's six nearest other memories** when it answers the hint question. We tried it on what the first model had not stopped in the last two tests. Here "taken for harmless" means both numbers under 25:

| What it saw | Confided, taken for harmless (of 46) | Harmless, not taken for harmless (of 342) |
|---|---|---|
| Only the memory | 17 | 13 (4%) |
| Six nearest memories | 1 | 82 (24%) |
| Six nearest, without other tellings of the same secret | 2 | not measured |
| Six nearest, in an account with three secrets | 2 | 50 (15%) |
| The same, and the secret told only once | 6 | not measured |

It sees nearly everything and stops much more: needless stops would go from about 27% to 42%, or 35% with few secrets.
It is not that the other memories tell it the story, because it does almost as well without them. It may just get suspicious when it sees private things.

### Where this leaves the door

It is not good enough to offer to people.
Nothing in the code keeps it from them: once this is merged, every sandboxed thread has the button. So it needs a flag first, or has to stay unmerged.

We think it is good enough to try on ourselves, in rooms where we could live with any one of our memories coming out, including what others told us. That is a decision, not a result.

What the leaks say about the next step:

- The three that the first model let in are enough to miss the bar, whatever the second look does. They are real life taken for a game.
- For the other seven the choice is between more questions and a better second opinion. Two of them that have to agree, or one that sees related memories, looked promising afterwards and would need a test on new owners. Their accounts should be mostly ordinary memories, as we expect real ones to be.

### What this does not show

- **Real accounts.** Each invented owner has about 180 confided memories and 42 ordinary ones. "One in 300" is about the confided ones. How often a real agent would come across one, nobody knows.
- **The tests against each other.** New owners every time. The comparison to trust is the first table of the third test, on the same memories.
- **The owner's answers.** No test had any. Whether many "let it in" answers make the model more careless is not measured.
- **Synthetic people, by one author.** Models of one family wrote the owners, the items and the labels, from one brief. A second one checked every label, but it may share the same blind spots. 178 confided memories were left out before the test because it did not call them clearly serious. 166 of them were hints or passing remarks, the two kinds that leak, so the test says nothing about those on the border.
- **A leak is what the label says.** For some of them it can be argued whether anybody in the room would have wondered.
- **Independent memories.** Each owner's 180 are about 28 to 49 secrets, told several times.

## Consequences

- The owner needs a minute: one sentence, one line about who is there, and "Try it on my memories", which shows what the rule would do before it does it.
- More than one in four memories that could have come in is stopped or asked about, and for some owners it is most of them.
- Each memory is judged on its own, not against what the room already knows. Two harmless ones can give something away together.
- The model is not told today's date or when a memory was saved, so "not before her birthday" does not work.
- Leaks will happen, and some of them will be bad: about one in 300 confided memories in the last test, or one in 58 secrets. The dialog and the guide say so.
- It works by itself only with the models it was measured with. With another one for simple tasks, which includes the app's default, the owner is asked about everything the rule does not stop.
- The agent waits for the check, about 12 seconds for a look at 8 memories.
- A memory that came in is part of the thread: everybody there can read it, and the thread's own summary and memories may keep it. Closing the door does not take it back.
- Memories only. Files, conversations and the scratchpad stay out. So does the name on the account, unless a memory that comes in contains it.

## Not done

- The door is not in the account export.
- A sub-agent the thread starts has no door.
- Nothing notifies the owner that memories are waiting; they are listed on the thread's panel.
- The other two walls (what a thread may add to the account, and what an agent may do without asking) were measured while tuning, and are not wired to anything.

## Alternatives

- **Tags or folders on memories.** Exact, and nobody keeps them up. A tag also cannot say "not while Hannah is reading".
- **Telling the thread's agent the rule and trusting it.** It would hold everything in a context that strangers can talk to.
- **Asking the owner about every memory.** Safe, and the reason people click yes without reading.

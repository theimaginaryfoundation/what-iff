# Context snapshots

What a model is sent is built from many parts: the base prompt, the personality, summaries, history, images, tool results, memories, modes, skills and tool definitions.
A change to one of them can move, drop or duplicate another without any test noticing.
The context snapshots are about 60 short conversations, and every request the model would receive in each, kept as files in [`internal/agent/testdata/contexts`](../internal/agent/testdata/contexts).
A change to what a model sees is a change to those files, so it shows in the pull request's diff.
Merging the pull request accepts it.

No provider is called.
The conversations run through the real agent and datastore up to a fake of the vendors' APIs ([`modeltest`](../internal/agent/provider/modeltest)).

## When the test fails

`TestContextSnapshots` compares the requests with the files, byte for byte.
If it fails after your change:

1. Run `make contexts`, which rewrites the files.
2. Read the diff.
   It is what the models will now see.
3. If it is what you meant, commit it with your change.
   If it is not, you found a bug.

The pull request's checks page says how many conversations changed and by how many tokens.
`make contexts-summary BASE=origin/main` says the same locally.

## Reading a file

A file is named after its conversation and the vendor format, for example `image-earlier.claude.txt`.
Each request is laid out in the order it was sent.

- A request leaves out what the one before it already sent in the same place: `messages: the first 4 the same as request 1, then …`.
- `{{base system prompt}}` and other names in double braces stand for text kept once in `shared/`, so that editing a prompt or a tool shows once and not in every file.
  Images, ids and anything that depends on today's date are named the same way.
- `tools: the usual ones` is the list in `shared/tool-list.txt`.
  A conversation with other tools lists the difference.
- `sizes.txt` has the tokens of every request, and how many of them a prompt cache could reuse.

## The prompt cache

Vendors charge much less for the start of a request they have seen before.
The order they match in is tools, system prompt, messages, and the first difference ends the match.
So the same test fails when:

- a later call in a turn does not begin with everything the earlier call sent;
- a turn does not begin with the tools, the system prompt and the history of the turn before it;
- a Claude cache breakpoint is on something the next request does not repeat, so it is paid for and never read.

What is only true for the moment (memories, the mode, the tool notes) goes after the history for this reason.
A conversation with a good reason to start over says so with `w.startsOver[request] = "why"`, and the reason is printed in its file.

## Adding a conversation

Add one whenever you add something a model can be sent, or a situation that changes it: a new setting, a new source of context, or a change between turns (another model, effort or loop, as `model-changes` and `settings-change` do).
If no conversation shows it, the diff can't either.

Add a case to `contextCases` in `internal/agent/snapshot_cases_test.go` and run `make contexts`.
Set `everyAPI` when the vendors' formats express it differently, such as images and tool calls.
Store everything through the `snapWorld` helpers, which give it fixed ids and times.

## Turn snapshots

`TestTurnSnapshots` keeps the other half: what a turn does.
Each case in `turnCases` (`internal/agent/snapshot_turns_test.go`) scripts the model's answers, such as "call a tool ten times" or "refuse with a 400", and runs a whole turn.
Its file in [`internal/agent/testdata/turns`](../internal/agent/testdata/turns) says what came of it: every call, what the job, the messages, the tool rows and the memories hold afterwards, and everything the usage meter was asked and told.
The cases cover the round limit, Advanced runs, Stop, follow-ups sent mid-turn, vendor errors, scheduled jobs, sub-agents, images and compaction.

The `meter:` lines are what billing works from.
A paid action with no `meter: record` line is not charged for.

A script runs through all four vendor formats and should come out the same.
Where it does not, that vendor has a file of its own, such as `stopped.claude.txt`.
A new file like that in a diff means the vendors started to behave differently.

`make contexts` accepts changes to these files too.

## What this does not cover

- Which memories a search finds.
  The test database is SQLite, which has no vector search, so a case says what was found.
- Whether a model does well with a context, only what the context is.
- Real vendors' refusals beyond the ones the fake knows.

## A build that changes contexts

A build that adds tools, prompts or a meter (an overlay) keeps a set of its own, holding only the files that differ from these.
In a test file it adds to `internal/agent`, an `init` sets `snapshotDir` to the set's directory, `overlayContexts` to a few cases that show all it changes, and `prepareSnapWorld` and `chargedAfter` if it charges for turns.
Set `SNAPSHOT_DIR` when running `make contexts` in a copied tree, to write the files back to where they are kept.

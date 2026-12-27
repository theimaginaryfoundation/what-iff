# ADR 0x068: A learning center with tours over made-up data

- **Status:** Proposed
- **Date:** 2026-12-25
- **Deciders:** What Iff maintainers
- **Builds on:** [PR #523](https://github.com/theimaginaryfoundation/what-iff/pull/523), whose constellation of learning goals this keeps

## Context

New people do not find out what What Iff can do.
After setup they land in a chat, and at first glance it is every other chat app.
The rest (personalities with their own notes, jobs, connectors, modes, the log of what changed) sits behind icons and tabs nobody has a reason to open yet.
Those who do go looking meet all of it at once.

Three things already help, and none of them closes this gap:

- The **starter chooser** (ADR 0x057) gets someone into a first conversation. It does not show what is around that conversation.
- The **guides** explain everything well, to people who already know what to look up.
- **PR #523** draws 46 goals as a star map with prerequisites and XP. It gives a sense of journey, which is worth keeping. But each goal is a line of text and a link to a guide, people tick it off themselves, and seeing 46 at once is the overwhelm we want to remove.

There is also a problem with showing instead of telling: **a new account is empty**.
A tour of the memory page, the compaction log or a scheduled job has nothing to point at until someone has used the app for weeks.

## Decision

### 1. One page with 13 short lessons

`/learn`, the **learning center**, is a normal page inside the app.
It always offers one thing to do next, and shows the rest in three chapters:

| Chapter | For | Lessons |
| --- | --- | --- |
| **First look** (offered to everybody) | "What is this?" in two minutes | One pass over what makes the app different |
| **Settle in** | People who are here to talk | Bringing history, around a thread, memory, personalities |
| **Stay in control** | Anyone who pays for it, or wants to trust it | Models, what a reply costs, seeing and undoing what it did |
| **Put it to work** | People who want things done | Connectors, jobs, skills and modes, making things, thinking harder |

The chapters are the split between conversational and technical users, without asking anyone which one they are.
"Settle in" says "Here to talk? This is all you need", so stopping there is finishing, not giving up.

A lesson has 4 to 7 stops and takes 2 to 3 minutes.
Each stop is a title and two or three plain sentences next to the thing they describe.
A lesson ends with one thing to try for real, in the person's own account.

### 2. Tours run in a sample space: the real app over made-up data

Starting a lesson loads the app again in the same tab, as **Robin's WhatIff**: a made-up person with three personalities, a planned trip, memories, jobs, a Discord channel and a log of changes.
It is the real app with the real screens, so people can click anything, not just "Next".

- **Nothing reaches the server.** An HTTP interceptor, first in the chain, answers every API call from the sample data, and fails a call it has no answer for. It never passes one on.
- **Nothing touches the account.** Before the app starts, `localStorage` and `sessionStorage` are replaced with empty ones in memory. Tokens, drafts and settings are out of reach, even if someone clicks "Sign out".
- **Changes work until the page is reloaded.** Archiving a memory or reverting a scratchpad does what it says, on the samples.
- **It costs nothing and needs no key**, so it is offered before key setup too: "See what it does first".

Entering and leaving are full page loads.
That makes the boundary simple: which app a tab is running is settled before any service starts, and there is no way to be half in.
The browser's Back button leaves too, from any stop.

### 3. The tour engine is small and points at real screens

A stop names a route, an anchor (a CSS selector in one shared file) and, when needed, what to click to get there.
The engine goes to the route, clicks its way to the target the way a person would, and lights it up.
The tour can be hidden at any moment to look around, and picks up where it was.

If a target cannot be found, the card still shows, without the light, and the tour goes on.

### 4. Progress is saved to the account, and the server does not know the lessons

`lesson_completions` holds one row per account and lesson id.
`GET /learning` returns what is done, `POST /learning/complete` adds one, and repeating it is safe.
The catalogue lives in the web app only, so adding a lesson needs no server change.
The server checks the form of an id and caps how many an account can store.

The sample space has no way to reach the server, so it leaves a finished lesson in the browser, and the real app saves it when the learning center opens next.

### 5. Rewards and extra lessons are seams

- `learning.SetRewarder` lets a build pay credits for a lesson. The open-source build links none, and the page then never mentions credits.
- `extensions/learning.ts` lets a build add lessons, or replace one with a lesson that fits it better (billing, or a tool only that build has). `extensions/learning-samples.ts` adds the sample data for them.

A tour is easy to click through, so a reward pays for having looked, not for having learned.
Any amount has to be fine to give away to every new account once.

### 6. It is offered, never forced

| Where | When |
| --- | --- |
| A card with "Show me around" on the first-personality page | Until there is a personality |
| The same card in a chat nobody has written in yet, whether its personality was picked, generated or made by hand | In an account's first 30 days, until a lesson is finished or "Not now" |
| A link in the key setup prompt | Until a key is set up |
| A graduation cap beside Help in the sidebar | Always |
| "Open learning center" in the command palette | Always |

Nothing starts by itself. The card was first a small link, and people who made their own personality never saw it, so it now stands out and follows them into their first chat.
"Not now" is remembered in the browser, so it may come back once on another device.

## Gamification: how much

The page has stars that light up, a constellation per chapter that draws itself as lessons are finished, a count, and credits where a build pays them.
It leaves out XP, ranks and locked lessons.
Every lesson is open from the start, because someone who came for Discord should be able to go straight there.

## Alternatives considered

- **Tours over the person's own data.** Feels more personal, but there is nothing to show in a new account, a tour could change real things, and every stop needs an answer for "you have none yet".
- **Putting sample data into the account.** Every list, search and memory lookup would then have to tell samples from real things, and someone has to clean up.
- **An iframe with a demo account.** Needs a shared account on a server, which self-hosted installs do not have.
- **Screenshots or videos.** Cheap to make, out of date after the next release, and nothing to poke at. The guides have them already.
- **A checklist only (PR #523 as it is).** Tells people what exists but not what it looks like or why they would want it.
- **A tour library** (Shepherd, Driver.js). They draw the box and the light, which is the small part. Finding a target behind tabs, menus and phone layouts is the work, and it is ours either way.

## Consequences

- **Tours break when screens change.** This is the main cost. A browser test walks every stop of every lesson on desktop and phone, and names the lesson and stop that no longer finds its target. Whoever changes the screen fixes the anchor, usually one line.
- **The sample data follows the API.** It is typed with the web app's own models, so a field changed there fails the build. A change made only in the API does not. A new call on a toured screen shows as a console warning in development.
- **Wording is now in two places**, the guides and the lessons. Lessons stay short and link to the guide for the details.
- The sample data is a separate bundle, loaded only when a tour starts. The lessons are a small one that every app start fetches in the background. The first bundle grows by the storage and interceptor code.
- `features/dev-preview` does something close to the sample space, for developers. It could later use this data instead of its own.

## Open questions

1. **Should the first look start by itself for a brand-new account?** Proposed: no. Offer it where newcomers land first and see how many take it.
2. **Should a lesson count only after trying it for real?** "Your first job ran" is better proof than "Finish" was clicked, and a better thing to pay for. Proposed as a next step, on top of what is here, once we know which lessons people open.
3. **Is 13 lessons right?** The order follows what newcomers ask about most. Fewer is always possible.
4. **"Start with a small model."** Two lessons say that small models are often enough because the app brings the notes and memories along. That is a recommendation we have not made in the app before, so it needs a yes from the team.
5. **Do we want numbers?** Completions are stored per account, so "how many finish the first look" is a query. It misses people who have not opened the learning center since. Where people drop out inside a lesson is not recorded.
6. **What happens to PR #523?** Proposed: close it with credit, if its author agrees. Its goals that are not covered here are good candidates for the "try it for real" step.

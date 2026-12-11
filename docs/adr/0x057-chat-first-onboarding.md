# ADR 0x057: Chat-first onboarding with a starter catalogue

- **Status:** Proposed (revised 2026-12-07 after team feedback; supersedes the single-starter draft of 2026-12-04)
- **Date:** 2026-12-07
- **Deciders:** What Iff maintainers

## Context

A new account used to start on a setup screen.
`personalitySetupGuard` sent an account with no personality to the create-your-first-personality wizard, and only after finishing it did the person reach a chat.
That puts a form between someone and the thing they came for, and it asks them to design a companion before they know what the app can do.

The agent can now create and edit personalities itself (`create_personality` / `update_personality`, behind the approval gate), so the setup conversation can happen in a chat with a personality that is already there.

The first draft of this ADR gave every new account the same starter ("guide") personality at signup.
Review raised two problems with one-size-fits-all:

1. People arrive for very different reasons (work, a companion, cooking, learning, writing). A single guide has to be generic to serve all of them, and a generic first chat is exactly the "blank chat box" problem we are trying to fix.
2. Once the person is in the chat, the guide has no plan. It reacts to whatever the person types first, so whether they discover memories, files, jobs, connectors or making their own personality is down to luck.

We also want the people running a deployment to change the starting lineup (which personalities, what they suggest) without a code change, and on the hosted service to point it at Nexus listings.

## Decision

### 1. Two questions, then a chat

A new account opens on a short chooser (`/welcome`) instead of the wizard:

1. **"What brings you here?"** A grid of 4–8 *categories*: for example Work, A companion, Cooking, Learning, Writing, Just exploring.
2. **"Who would you like to start with?"** The 1–6 *options* (starter personalities) for that category, each a name, a one-line tagline and an accent colour.

Choosing one installs that personality, makes it the account's default, and opens the first thread with it.
Each step has a quiet **"I'll set things up myself"** link that leads to the existing wizard, so nobody is forced through it.

The choice is made once per account. It is never shown to existing accounts, and never shown again after a choice or a skip.

### 2. The catalogue is data, behind a seam

What the chooser shows is a **catalogue**: categories, their options, and for each the activities and starter chips described below.
It is JSON with a published shape (`internal/onboarding.Catalogue`, validated on load and on save):

```json
{
  "heading": "What brings you here?",
  "categories": [{
    "id": "cooking", "label": "Cooking", "emoji": "🍳",
    "description": "Recipes, meal plans, what to do with half a cabbage",
    "activities": ["Plan this week's dinners around what they already have", "..."],
    "starters": [{ "label": "What's for dinner?", "prompt": "..." }],
    "options": [{
      "id": "saffron", "name": "Saffron", "tagline": "A home cook who plans around your week",
      "accent_color": "#e07a2f",
      "personality": { "name": "Saffron", "system_prompt": "..." },
      "source": { "kind": "nexus", "ref": "<listing id>" }
    }]
  }]
}
```

An option's personality comes from one of two places:

- **`personality`**: the personality inline (name, prompt, accent, and optionally `image_style` and `expressions_enabled`). Always installable. `"image_style": "none"` makes the **no-pictures** starter: the account lands straight in no-picture mode (no portraits, expressions off) without having to find the setting. An inline personality has no pictures of its own, so a starter with pictures is a `source` (a Nexus listing carries its own image style and expression set).
- **`source`**: a reference a build knows how to install (`kind` plus `ref`). Builds register an installer per kind (`onboarding.RegisterInstaller`). The hosted service registers `nexus`, so an option can be a published Nexus listing, installed through the normal Nexus install path (it keeps its install link and can follow updates).

When an option has both, the source is tried first and the inline personality is the fallback.

The chooser shows each starter's portrait, or says it comes without pictures, before it is picked. An option's `avatar_url` wins. An inline-only option is always marked "no pictures", since it installs from its prompt alone. For a source, a build may register a presenter per kind (`onboarding.RegisterPresenter`) that reports the personality's portrait (`avatar_path`, a path on the API) and whether it has pictures; the hosted service's presenter reads the Nexus listing's cover and image settings.

Where the catalogue comes from:

| Deployment | Catalogue |
|---|---|
| Open source, `ONBOARDING_CATALOGUE` unset | None: the chooser never appears and new accounts get the wizard, as before. |
| `ONBOARDING_CATALOGUE=builtin` | The built-in catalogue embedded in the binary (`internal/onboarding/catalogue/`). |
| `ONBOARDING_CATALOGUE=/path/file.json` | That file (prompts can live in files next to it via `system_prompt_file`). Falls back to the built-in one, with an error logged, if it fails to load. |
| A build that links a catalogue source (`onboarding.SetCatalogueSource`) | The source's catalogue; the built-in one while the source has nothing configured. |
| `ONBOARDING_CATALOGUE=off` | None, whatever the build links. |

The hosted service links a source that reads the catalogue from a deployment setting edited in the **admin app** (Onboarding page): categories and options, each option either a Nexus listing or an inline personality, plus the activities and starters.
Saving validates the whole catalogue, including that every Nexus listing is an approved personality.
"Start from the built-in catalogue" copies the built-in one into the editor as a starting point.

### 3. Activities are seeded into the starter's scratchpad

Each category (and optionally each option) carries a short list of **activities**: things worth showing a new person who came for that reason.
When the starter is installed, they are written into its scratchpad as a section of its own:

```
## Getting started (seeded when they picked you)
They're new to WhatIff and came for: Cooking.
Ideas to weave in, one at a time, when the moment fits. Never list them all at once.
- Plan this week's dinners around what they already have
- Save their dietary preferences as memories so they don't have to repeat them
- ...
Cross items off or drop them as you go. Once they've found their feet, delete this section.
```

The scratchpad is already in every turn's context and is rewritten by the personality at each checkpoint, so:

- the starter knows why the person came and has a plan, from the first message, without a special prompt path;
- it can tick items off, reorder them or drop them as it learns about the person, using the machinery it already has;
- the section fades on its own: the personality is told to delete it once it is done, and the checkpoint rewrite keeps the scratchpad within its budget anyway.

It is written once, at install. A personality installed from Nexus keeps whatever scratchpad its listing shipped with; the section is appended after it.
The intro text (`scratchpad_intro`) is part of the catalogue, so it can be reworded without a release.

### 4. Starter chips come from the catalogue too

The first thread shows a static welcome line and **starter chips**, as before, but the chips now come from the chosen option (or its category), so someone who came for cooking sees cooking starters.
With none configured the app uses its generic set (**Show me around**, **Make me a personality**, **Help me with a project**, **Surprise me**).
Each chip sends one ordinary message. The welcome line is static, so opening the thread costs no model call.
While the account still needs a provider key or a default model, the chips are disabled with a hint.

### 5. Server state, client-created thread

Onboarding state lives on `user_preferences`:

| Column | Meaning |
|---|---|
| `onboarding_status` | null (not offered: older accounts, onboarding off), `pending`, `chosen`, `skipped` |
| `starter_option_id` | the catalogue option chosen |
| `starter_personality_id` | the personality that was installed |

- **Signup** (the post-commit `datastore.OnUserProvisioned` hook) only marks a new account `pending`, and only when the deployment has a catalogue. Nothing slow happens during signup any more.
- **`GET /api/v1/onboarding`** returns the status, the catalogue (while `pending`; options without prompts or source references), and the chips for the chosen option.
- **`POST /api/v1/onboarding/choose {option_id}`** claims the choice with a conditional update (`pending` → `chosen`, so a double click or a second tab installs once), installs the option, seeds its scratchpad, makes it the default and records it, with the outcome in the audit log (category `onboarding`). If the install fails, the claim is released back to `pending` and the person can pick again. Repeating the same choice after it succeeded returns the same result.
- **`POST /api/v1/onboarding/skip`** sets `skipped`.

The web app's guard sends an account with no personality to `/welcome` while its status is `pending` and a catalogue came back, and to the wizard otherwise.
After a choice the app opens `/chat`, where `IntroChatService` creates the "Welcome" thread with the starter (as in the first draft), so a thread never exists before the account has a model it can use.

### 6. The wizard stays

The personality wizard is unchanged. It is the path for "I'll set things up myself", for accounts whose deployment has no catalogue, and from the Personalities page.
A person who wants their own companion later can ask the starter (**Make me a personality**), which uses `create_personality` through the approval gate.

## Consequences

- A new person answers two taps' worth of questions and lands in a conversation with a personality suited to why they came, which already has a plan for showing them around.
- The lineup and the activities are content, not code: the hosted service edits them in the admin app and can point options at Nexus listings; self-hosters can ship a JSON file.
- Someone has to write and maintain the starter personalities. The built-in catalogue ships one starter per category, their prompts written with WhatIff's own personality generator.
- Signup no longer installs anything, so it is no slower than before. The install happens on the choose request instead (up to ~20s in the worst case for a slow Nexus install, with a spinner).
- The seeded section uses part of the starter's scratchpad budget (a few hundred characters) until the starter removes it.
- Four nullable columns on `user_preferences`; ent auto-migrate adds them. Nothing is backfilled.
- The open-source build is unchanged by default.

## Alternatives considered

- **One starter for everyone, installed at signup** (the first draft). Simpler, but generic, and it has no plan once the chat starts. Kept as a special case: a catalogue with a single category and a single option.
- **Seed the activities into the system prompt instead of the scratchpad.** Rejected: the prompt is the personality's identity and is shared with anyone the personality is published to; a per-account onboarding plan would leak into it, and the personality could not tick items off.
- **Seed them as memories.** Rejected: memories are about the person; these are the starter's own to-do list, which is what the scratchpad is for, and memories don't fade.
- **A generated first message from the starter.** Rejected for now: a model call per new account before they've said anything, and on bring-your-own-key deployments there may be no key yet. The chips plus the seeded plan do the same job at no cost.
- **Ask the questions inside the chat** (the starter asks "what brings you here?"). Rejected: it needs a model and a key before the person has chosen anything, and choosing who you talk to is part of the answer.
- **Hard-code the catalogue in the web app.** Rejected: every change would be a release, and the hosted service could not use Nexus listings.

## Open questions

1. **Category list and copy.** The built-in catalogue's six categories, their wording and the "I'll set things up myself" link are a first pass for the team to argue over.
2. **How many options per category?** The chooser handles 1–6. With one option, should the second step be skipped (straight to "Start with Saffron")? The current build still shows it, as a confirm step.
3. **Placeholder starters.** Which of the built-in placeholders become real personalities, and do the hosted ones live in Nexus (so they can be updated without a release) or inline?
4. **Should the starter mention its plan?** The seeded intro tells it to weave activities in one at a time. An alternative is to have it say up front "I've got a few things I'd love to show you".
5. **Open-source default.** Should `ONBOARDING_CATALOGUE` default to `builtin`? It changes the first-run e2e journeys and visual baselines.
6. **Nexus install counts.** Onboarding installs count towards a listing's install count, as any install does. Fine, or exclude them?
7. **Re-running onboarding.** Should an account be able to see the chooser again later (a "Start over with a different starter" link), or is the Personalities page enough?
   Built for the narrow case that hurt in testing: an account that deletes its only personality (the starter) is stuck on the empty Personalities card, with no way back to the starters.
   The empty card now has a "Pick a starter" button (`POST /onboarding/restart`, offered via `can_restart`), which puts a chosen or skipped account back to pending.
   Team feedback (2026-12-10): the Personalities page now also has a dotted "Add a personality" card that opens that same card view (generate, create, import, Nexus, "Pick a starter"), so the starters are reachable for accounts that still have personalities.
   The server therefore no longer refuses a restart while personalities exist; a starter picked that way is added beside them and does not become the default.

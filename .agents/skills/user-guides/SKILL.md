---
name: user-guides
description: >-
  Write, update and screenshot the user guides in web/app/guides, the help
  pages that ship inside the app at /guides. Use in any change that alters what
  people see or do: a new feature, screen, setting, button or limit, renamed or
  moved UI, changed steps or defaults, a new environment variable a guide
  lists. Also use when asked to "update the docs", "write a guide for this",
  "retake the screenshots", "is this documented?", or when `make
  guides-affected` or the Guides check on a PR names a guide.
---

# User guides

The rules for the files are in [`web/app/guides/README.md`](../../../web/app/guides/README.md): front matter, links, tables, images, slots. Read it before writing. This is how to work.

## 1. Find what your change made wrong

```bash
make guides-affected
grep -rniE "<the old label>|<the new label>" web/app/guides --include='*.md'
```

The first knows which code each guide covers. The second catches guides that mention your screen in passing. Read each hit against the new behaviour, and look at its screenshots too: a renamed button makes the picture wrong as well as the text.

Decide which case you are in:

- **An existing guide covers it.** Edit it where a reader would look. Don't append a "What's new" section.
- **A new feature with its own screen or concept.** Write a guide, and link it from the ones that lead there.
- **Nothing a user can notice.** Change nothing and say so in the PR.

## 2. Write from the app, not from the diff

Open the screen, or read its template, and use the labels exactly as they appear. Check every number, default and limit in the code. A guide that is confidently wrong is worse than a missing one.

Match the neighbouring guides: second person, short sentences, the goal first and then the steps. Cover what it's for, how to do it, what it costs or limits, and what to do when it goes wrong.

If the app should link to the guide (a help hint, an empty state), use `guidePath('slug')` from `core/constants/guides.constants.ts`, in a new tab.

## 3. Take the screenshots

Write or update `web/app/e2e/guide-shots/<slug>.shots.ts`, then run `npm run guides:shots -- <slug>` from `web/app`, with the mock backend up (`make db-up`, then `make run-mock`). Open every image you produced and look at it. Reject it if it is clipped, shows a loading state or a test id, or has the wrong thing in focus.

## 4. Mind the other edition

These guides are also the base for whatiff.chat's. Write what is true for someone running this open-source app. Where the hosted app differs, use a slot, and say in the PR which slots you added: the hosted build fails until it has text for each one.

This repository is public. Nothing about hosted plans, prices or unreleased hosted features goes in it.

## 5. Check

```bash
make guides-check
```

Then read the page itself at `http://localhost:4200/guides/<slug>`.

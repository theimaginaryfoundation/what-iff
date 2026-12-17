# User guides

These are the guides people read in the app, at `/guides`. They ship with the code they describe, so a guide is never ahead of or behind the version it is part of.

```
guides/
  <slug>.md        one guide; the file name is its address (/guides/<slug>)
  images/<slug>/   its screenshots
  sections.json    the sections, in order
  edition.json     which edition this tree builds
  slots/           another edition's wording (none in this repository)
```

Check your work with `make guides-check`. See it with `npm start` and <http://localhost:4200/guides> (after an edit, run `npm run guides:dev` and reload; after adding a guide or image, restart `npm start`).

## Front matter

```
---
title: Voice                      short name, for menus
heading: Voice                    page heading, if longer than the title (optional)
summary: …                        one sentence for the list of guides
description: …                    one sentence for search engines
intro: …                          the first line under the heading
section: getting-started          an id from sections.json
order: 50                         position in the section; leave gaps
editions: [oss, hosted]           who gets it; required
redirect_from: [old-name#anchor]  old addresses that should lead here (optional)
covers: [web/app/src/app/…]       code this guide describes, from the repository root (optional)
---
```

It is `key: value` lines, not full YAML: no quotes, no multi-line values.

Set `covers` on every guide. `make guides-affected` uses it to tell people which guides their change might have made wrong.

## Writing

- Plain Markdown. Write for someone using the app, not someone who knows the code. Use the exact words on the screen, in **bold**.
- **Links:** other guides as `[Voice](voice.md#cost)`, so they work on GitHub too. The build checks every guide, heading and image.
- **Headings** get an id from their text. To keep a link working when the text changes, give one: `## <a id="cost"></a>What It Costs`.
- **Renaming or removing a guide:** add its old name to `redirect_from` on the guide that replaces it.
- **Callouts** are quotes (`>`).
- **Tables** need a caption for screen readers on the line above: `<!-- table: What each setting does. -->`. The first column is read as row headings.
- **A message to copy** is a quote with `<!-- message-template -->` above it.
- **HTML** is for what Markdown can't do: `<kbd>`, a heading's `<a id>`, or a table with merged cells. The build rejects anything else, including `<a href>` and `<img>`. Write a placeholder like `<your key>` in backticks.
- **Images** are PNGs. An image alone in a paragraph is a figure, and a line of italics right under it is its caption. Alt text is required: say what the picture shows.

```markdown
![The Voice section with a voice chosen and a Play preview button](images/voice/add-voice@2x.png)
*Press Play preview to hear it first.*
```

## Screenshots

Script them, so that whoever changes the screen can retake them. Scripts are in `e2e/guide-shots/<slug>.shots.ts`, and use the same fixtures and page objects as the e2e suite:

```bash
npm run guides:shots                  # all of them
npm run guides:shots -- voice         # one guide's
```

They need the mock backend running, like the e2e suite (see `e2e/README.md`). Shots are taken in the dark theme at double resolution, which the `@2x` in the name says. Show the part being explained, with believable content: no test ids, no "Mock Large".

Keep a screenshot's file name when you retake it. On the website the name is its address, and search engines and other sites link to it.

Older screenshots were taken by hand and have no script yet. When one needs retaking, write the script.

## Editions

The open-source app and whatiff.chat share most guides. `editions` says who gets a guide. Where only a passage differs, put it in a slot:

```markdown
Asking about a file <!-- slot: cost -->is billed by your model provider<!-- /slot -->.
```

The text inside is what this repository's readers see. The hosted build replaces it with its own file, `slots/<guide>/cost.md`, and fails if it has none, so adding a slot here means adding its text there. Reach for a slot only when the two really differ, and keep it as small as the difference.

Never write about hosted plans, credits or unreleased hosted features here. They belong in the hosted build's slots and guides.

Something that only works on the website, like a table its script fills in, goes between `<!-- site-only -->` and `<!-- /site-only -->`. The app leaves it out.

A shared guide can't link to a guide that only one edition has. Put the link in a slot.

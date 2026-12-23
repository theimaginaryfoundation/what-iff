---
title: Expressions
summary: How expression images work, defaults, customization, and growing a shared visual language.
description: How WhatIff expressions work: default sets, customization, emotional continuity, and growing a shared visual language with your AI.
intro: Bring your AI personality to life with images that react in real time: emotional texture, memes, symbols, and a shared visual language that grows over time.
section: getting-started
order: 30
editions: [oss, hosted]
covers: [web/app/src/app/features/personality/detail/personality-expressions-manager.component.ts, web/app/src/app/features/chat/components/expression-candidates-card, web/app/src/app/features/chat/components/message-avatar]
---

## What Are Expressions?

Expressions bring your AI personality to life.

![A row of expression thumbnails showing different emotional states](images/expressions/image3.png)
*Each expression pairs an image with a key (or name) and optional guidance about when to use it.*

Every time your personality responds, it chooses the expression that best fits its reply, and that image shows alongside the message.

![An expression image displayed beside a chat message](images/expressions/image1.png)

You can think of expressions as your personality's face: a small but meaningful way to surface emotional texture and context in a conversation beyond words.

Behind the scenes, your personality also *sees*:

- which expression it used last turn (including the actual thumbnail image)
- the reason it chose that expression.

That means you can build real emotional continuity and more complex visual “vocabularies” over time, not just one-off emojis.

## Default Expressions

When you create a personality with the guided generator, you can choose whether to generate a default set of expression images. If you select that option, the images are generated in the background and may take a few messages to begin appearing. Personalities created from scratch do not generate expression images automatically.

**Defaults:**

- Happy
- Content
- Sad
- Angry
- Surprised
- Confused
- Tired
- In Love
- Thinking *(special; see below)*

You can:

- Replace any expression image at any time
- Change the guidance on when to use an expression
- Delete expressions, except **Thinking**
- Add completely new ones

On a computer, move the pointer over an expression to see its buttons. On a phone or tablet, tap the picture to open a larger view with **Delete**, **Clear image** and **Replace image**, or tap the trash icon in its corner to delete it. An empty expression opens the image picker instead.

The defaults are only a starting point. Over time, you can build a mix of emotional states, memes, symbols, and custom art that fits the personality.

## How Expressions Work

### While your personality is thinking

![The Thinking expression shown while the personality composes a response](images/expressions/image4.png)

If you have a **Thinking** expression, it appears while your personality is composing its response, a small visual cue that something is happening on the other end of the conversation.

- **Thinking is a reserved name.** This expression can't be deleted. If you'd rather not see an image while your personality composes, clear the picture from it.

### On every response

Once your personality has written a reply, it chooses its face in a separate, quick step, with its own prompt and the conversation in view. It:

1. Looks at the content and tone of what it just said.
2. Evaluates all available expressions (names and labels).
3. Picks the expression that best fits.

That expression’s image appears beside the message in the chat window.

Want to know why it chose that face? Point at the picture, or select it with a tap or the keyboard, to see the expression's name, its guidance and your personality's reason. Your personality is reminded of it at the start of its next turn. Reasons on older replies may read like notes about the conversation rather than your personality talking.

Expression selection happens on every turn <!-- slot: cost -->and runs on your **Simple tasks** [background model](providers-and-models.md#background-models)<!-- /slot -->.

### Across turns: emotional continuity

Your personality remembers:

- the last expression it showed, and
- the specific thumbnail image it used.

Because it has access to that image (and the reasoning for why it was chosen), it can maintain a sense of emotional continuity across turns, staying worried, relieved, playful, or unsettled in a way that actually tracks the conversation rather than resetting every message.

This is also what makes more advanced and playful use cases possible.

In practice, personalities really seem to enjoy having expressions. They LOVE to talk about their images and what they “mean”, even when we ask them (nicely) to only mention it if it’s relevant. Apparently, cute pictures are always relevant.

## Advanced: Beyond Emotional Affect

Under the hood, the expression system is an **“image + label (+ optional description)” per turn** mechanism. Emotional affect is the default use case, but it’s not the only one.

### Memes and in-jokes

You can treat expressions as a shared meme board between you and the personality:

1. Create an expression with a meme or in-joke image.
2. Give it a label and (optionally) a short description explaining what it “means” in your shared language.
3. Let your personality deploy it whenever the situation fits.

Because the personality sees the thumbnail image itself, not just the label, the visual landing is part of the joke. It’s not just a text tag.

This is where the expression system really shines.

### Symbols, sigils, and sentiment cues

If certain images or symbols carry specific meaning for you (e.g., a grounding sigil, a “we’re safe” marker, or a “system overloaded, slow down” icon), you can:

1. Create a new expression with that image.
2. Name it and add a description of when it should appear.

Your personality can begin using that visual cue when those contexts arise, weaving it directly into the conversation instead of leaving it in a separate app or notebook.

### General principle

Any time you want your personality to have access to a **small set of context-tagged images** it can choose between on each turn, expressions can do that job.

## Customizing and Growing Your Expression Set

You’re not limited to the initial nine expressions. Over time, each personality can develop their own expression library. A common flow looks like this:

1. **Start with the defaults.** Use them for a while to get a feel for how the personality picks and uses expressions.
2. **Add memes and symbols as they show up in your conversations.** When a joke or symbol lands, turn it into an expression so the personality can call it back later.
3. **Attach descriptions when the name isn’t obvious.** If the label alone doesn’t fully explain when to use it, add a one-line description. The personality will read this and use it to decide when that expression fits.
4. **Generate new images in-app.** Use **Generate** on the personality's page or in the Expression Manager, or ask your personality to make some for itself, then keep the ones you like.
5. **Refine over time.** Delete expressions that don’t get used, update the note on ones whose meaning has evolved, and keep adding new ones as your shared “vocabulary” grows.

The goal isn’t to get a perfect set on day one. It’s to give you a lightweight way to **grow a shared visual language with your personality over time.**

## Managing Expressions in the App

You can manage expressions from two places:

**Gallery → Expression Manager**

![The Expression Manager in the Gallery](images/expressions/image5.png)

**Personality → Edit personality → “Manage expressions”**

![Manage Expressions from the personality editor](images/expressions/image2.png)

From the expression manager page, you can:

- **Generate** nine new portraits at once. Name each one, then **Keep** or **Discard** it before you save. You can regenerate just the ones you discarded.
- **Edit any existing expression:** change the picture, or update its **Label / when to use** note.
- **Add new expressions** with your own images, memes, symbols, and in-jokes.

> **Note:** Only the portraits you keep are saved; one with the same name as an expression you have replaces its image. The images they replace aren’t deleted. They stay in the Gallery, and you can assign them back to any expression whenever you like.

Over time, this is where you’ll tune your personality’s “face” and keep your shared visual language up to date.

## Disabling

If you’d rather not see expression images in chat, you can turn them off without removing your expressions. Go to **Gallery → Expression Manager** and turn off **Images in chat**. The same switch is on the personality's page.

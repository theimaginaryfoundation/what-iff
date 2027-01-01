---
title: Voice
summary: Dictate messages, give a personality a voice, hear replies read aloud, and what voice costs.
description: Talk to your WhatIff personality and hear it talk back: dictation, giving a personality a voice, reading replies aloud, and what voice costs.
intro: Dictate instead of typing, give your personality a voice, and hear its replies read aloud.
section: getting-started
order: 50
editions: [oss, hosted]
covers: [web/app/src/app/features/profile-settings/voice, web/app/src/app/features/chat/components/dictation-button, web/app/src/app/features/chat/components/message-actions, web/app/src/app/features/chat/components/autoplay-toggle, web/app/src/app/features/chat/components/speech-status]
---

## <a id="overview"></a>Two Ways to Use Your Voice

WhatIff can work out loud in both directions:

- **Dictation:** talk instead of typing. What you say is turned into text in the message box, and you send it when you're ready.
- **Read aloud:** your personality's replies are spoken in a voice you pick for it, either when you select the **Read aloud** button or automatically as each reply arrives.

Put the two together and you have a spoken back-and-forth: dictate, send, and hear the reply. There isn't a hands-free conversation mode yet, so you still press send yourself.

## Dictation

The microphone button sits in the message box, just before **Send**.

1. Press the microphone once to start. A timer and a level meter show it's listening.
2. Press it again to stop. Your words are transcribed and dropped into the message box where your cursor is.
3. Read it over, fix anything it misheard, and send.

- **Hold to talk.** Hold <kbd>Ctrl</kbd>+<kbd>Space</kbd> (<kbd>⌥ Option</kbd>+<kbd>Space</kbd> on a Mac) to record for as long as you hold it. You can change the key in **Profile & Settings → Profile → Hold to talk**.
- **Changed your mind?** Press <kbd>Escape</kbd> while recording to throw the clip away. Nothing is transcribed or charged.
- **Clips can be up to 5 minutes long.** At the limit, recording stops by itself and transcribes what it has.
- **Dictation never sends for you.** It only fills the message box. Starting a recording also stops any reply that's being read aloud.

The first time, your browser will ask to use the microphone. If you said no, you'll see "Allow the microphone to dictate." Allow it in your browser's site settings and try again.

<!-- slot: hands-free -->
Use the microphone button or the hold-to-talk shortcut to start dictation.
<!-- /slot -->

## <a id="voices"></a>Give Your Personality a Voice

Without a voice, a personality's replies are read by your browser's own voice, where it has one, and can't be read automatically. To give it a voice:

1. Open **Personalities** in the sidebar and pick your personality.
2. In the **Voice** section, select **Add a voice**.
3. Choose a **Voice model**, then a **Voice**.
4. Some voice models also take a short description of how it should sound (**How … sounds**), such as "warm and unhurried, with a slight smile". Use it to fine-tune delivery.
5. Press **Play preview** to hear a sample. You can edit the sample text first. Then select **Save voice**.

Use **Change voice** to try another, or **Remove** to take the voice away. Each personality has its own voice, so different personalities can sound different.

## <a id="listening"></a>Listening to Replies

- **Read aloud:** hover over a reply (on a phone, tap it) and select the speaker button to hear it. Select it again to stop. A reply from a personality without a voice is read by your browser's own voice, where the browser has one.
- **Read replies aloud automatically:** on the personality's page, turn on **Read replies aloud as they arrive**. Replies start playing while they're still being written, so you don't wait for the whole thing.
- **Per thread:** the speaker button in the message box sets this for one thread: **Personality default**, **Always, in this chat**, or **Never, in this chat**.

Only the answer is read. Your personality's progress notes before it used a tool, code blocks, tables and links are skipped, because they don't make sense out loud.

Browsers block sound until you've interacted with the page. If autoplay can't start, you'll see **▶ Tap to listen**; one tap and you're set for the rest of the visit. Phones, iPhones especially, are the strictest about this.

Under a reply you may see **Generating audio…**, **Playing audio**, or **Couldn't generate audio**. Hover over that last one to see why.

## <a id="cost"></a>What It Costs

<!-- slot: cost -->
Voice and dictation run on your own provider key, so your provider bills them at its own price. Cheaper and pricier voice models can differ a lot, so it's worth comparing.

- **Reading aloud** sends the text of each reply to the voice model.
- **Dictation** sends the recording to the dictation model you chose.
- **Replaying is free.** Once a reply has been read aloud, playing it again doesn't cost anything. The audio is kept for 30 days after you last played it.
<!-- /slot -->

**Tip:** autoplay reads every reply, so it adds up in long or chatty threads. If you only want to hear some replies, leave autoplay off and use **Read aloud**.

## <a id="troubleshooting"></a>If Something Doesn't Work

- **No microphone button?** Your browser needs microphone access and audio support. Try a current version of Chrome, Edge, Firefox or Safari.
- **No Read aloud button?** The personality has no voice, and your browser doesn't have one of its own to use instead. Add a voice on the personality's page.
<!-- slot: out-of-credits -->
- **No microphone button, though your browser allows it?** No dictation model is chosen. Pick one under [background models](providers-and-models.md#background-models).
<!-- /slot -->
- **"This browser can't play audio."** Try another browser, or update this one.

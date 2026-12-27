---
title: Shared Browser
heading: Shared Browser: Use Websites Together
summary: Open a browser beside your thread that you and your personality both use, with your OK for the big steps.
description: Open a web browser beside your thread that you and your personality share: watch it work, click and type yourself, take over for sign-ins and payments, and approve the big steps.
intro: A browser beside your thread that you and your personality can both see and use.
section: agents-and-tools
order: 35
editions: [oss]
covers: [web/app/src/app/features/browser, internal/browser, internal/agent/browser_tool.go]
---

Some errands only exist as a website: the restaurant's booking form, the council's bin-day lookup, the shop with the good returns policy. Your personality can read web pages without this, but it can't press the buttons.

With the shared browser it can. A real web browser opens beside your thread. Your personality looks around and fills things in while you watch, and you can click, type or steer in the same window at any time.

> The shared browser is off until whoever runs your WhatIff server turns it on (see [Self-Hosting Notes](#self-hosting)). If there's no globe button at the top of your threads, it's off.

## <a id="ideas"></a>Things to Try

- "Find a table for four on Friday around seven, and stop before you book it."
- "Fill in this form with what you know about me. I'll check it over."
- "Compare these three on the shop's own site and tell me which one is actually in stock."
- Open a page yourself, then ask: "What does this cancellation policy really say?"

## <a id="open"></a>Opening It

There are two ways in:

- **Ask.** Name the errand, and your personality opens the browser when it needs one. On a large screen it appears beside the thread. On a phone or tablet it would cover the thread, so you'll see "A browser is open in this thread." above your message box instead. Select **Show browser** to look.
- **Open it yourself.** Select the globe button at the top of the thread, then type an address or a search.

![A thread titled Friday dinner on the left, where Vix has picked a 19:00 table and asks whether to request the booking. On the right, the Browser pane shows a restaurant's booking form with 19:00 selected](images/shared-browser/beside-the-thread@2x.png)
*Vix picked a time and stopped before sending. The line at the bottom says what it did last.*

You get the usual controls: back, forward, reload, an address bar, and tabs once there's more than one. Drag the pane's edge to resize it, or use **Expand the browser** to give it the whole window.

The ✕ only hides the pane. The browser stays open, and the globe button brings it back. **Close browser** really closes it.

Each thread has its own browser, and you can have two open at once.

## <a id="together"></a>Using It Together

You can both use the page at the same time. The line at the bottom says what your personality did last, and a pointer shows where it clicked.

When you want the page to yourself, select **Take over**. Until you select **Give back**, your personality can't act in the browser *or see it*. If it was in the middle of something, it stops.

![The bar at the bottom of the browser, reading You're in control, Vix can't see or use this until you give it back, with a Give back button](images/shared-browser/take-over@2x.png)
*While you're in control, your personality can't look.*

Sometimes it asks you to take a turn, because a site wants a sign-in, a payment or proof that you're human. A card titled **Your turn in the browser** says what it needs. Do the step in the browser, then select **Give back** in the pane, or answer **Done** on the card. If you'd rather not, choose **Not now**.

**Copying works as you'd expect.** Select text and press Ctrl+C (⌘C on a Mac), right-click it and choose **Copy**, or use the page's own copy button. It goes to your computer's clipboard.

## <a id="waiting"></a>Errands That Take a While

Some errands involve waiting: for a search to finish, or for someone to answer in a chat on another site. Your personality can wait up to 45 seconds at a time and carries on as soon as the page is done, but an ordinary reply only has so many steps, and it may run out before the answer comes.

For those, switch the thread's **Agent loop** to [**Advanced**](advanced-reasoning.md#composer) (also known as ReAct) first. It gives your personality many more steps to work with, so it can wait, look again and carry on.

## <a id="asks"></a>What It Asks First

Looking at pages and following addresses needs no OK. Clicking and typing do:

<!-- table: What your personality can do in the shared browser, and when it needs your approval. -->
| What it wants to do | What happens |
| --- | --- |
| Open, read and scroll pages | It just does it. |
| Click or type on a site for the first time | It asks. Your OK covers that site from then on, in every thread. |
| Take a big step: submit a form, buy, book, send, post, delete, accept | It asks **every time**, and the card shows the button and what the form will send. |
| Use a tool the site offers to AI assistants | It asks **every time**, and the card shows what the site says the tool does and what it will be given. |
| Press something unclear, like a button with no name or one that isn't in English | It asks. |
| Fill in a password, a card or ID number, or a code you were sent | It can't. You do that yourself. |

**Tools from the site.** A few sites offer AI assistants their own tools, such as "search flights", which can save a lot of clicking. Your personality finds them by itself. WhatIff can't check what such a tool really does, only what the site says, so it always asks you first.

Changed your mind about a site? Open it in the browser and select **Ask again here** at the bottom of the pane.

WhatIff enforces these, whatever your personality or the website says. The cards work like any other [approval](approvals-and-questions.md#approvals).

> **Stay the judge.** WhatIff goes by what the page says about itself, and a dishonest page can put "Next" on a button that buys. Read the card before you approve, and only send your personality to sites you'd use yourself.

## <a id="privacy"></a>Sign-Ins and Privacy

- **Sign-ins last only as long as the browser.** When it closes, its cookies and sign-ins are deleted, so next time you sign in again.
- **It closes on its own** after 10 minutes without use, or an hour after it was opened.
- **What's in password and card fields is hidden from your personality**, both in what it reads and in the pictures it takes.
- **The rest of the page isn't.** If you're signed in to your email and it reads the page, your messages go to your model provider like anything else in the thread. Select **Take over** first for anything you'd rather keep between you and the site.
- **It runs on the server, not on your computer.** Websites see the server's internet address, and it doesn't have your own browser's bookmarks, saved passwords or sign-ins.

## <a id="limits"></a>What It Can't Do

- **Some sites won't let it in.** It doesn't hide that it's an automated browser. Many everyday sites work, but some shops, ticket and travel sites block it or ask for proof that you're human. You can try to solve that yourself in the pane; if the site still says no, use your own browser for that one.
- **No uploads or downloads** yet.
- **Not while you're away.** Scheduled jobs, chat-app replies and sub-agents can't use it, because nobody is there to approve.
- **Not in [sandboxed threads](sandboxed-threads.md)**, where other people may be talking.
- **No sound**, and video is choppy.

To keep your personality out of the browser in one thread, open the thread's **Tools** tab and untick **Browser**. You can still use the browser yourself.

## <a id="troubleshooting"></a>Troubleshooting

<!-- table: Common situations with the shared browser and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "This address isn't on the public internet, so the shared browser can't open it." | That address is on a private network, like a router or a home server. The shared browser only opens public websites. |
| "The browser is closed" | It closed after a while without use. Select **Open a new one**. |
| "too many browsers are open" | Close the browser in another thread with **Close browser**, then try again. |
| "The connection to the browser was lost." | Select **Try again**. |
| Your personality says a page was loaded again | The page had stopped responding. Anything typed into it is gone, so fill it in again. |
| Your personality says it can't see the page | You still have control. Select **Give back**. |
| It doesn't use the browser at all | Ask by name: "use the browser". Then check that **Browser** is ticked in the thread's **Tools** tab, and that the thread's model can use tools. |

## <a id="self-hosting"></a>Self-Hosting Notes

The browser is a separate program, so it's off until you choose where it runs. With Docker Compose, this starts WhatIff with its own Chromium:

```bash
COMPOSE_PROFILES=browser BROWSER_HOST=chromium docker compose up
```

That Chromium has no way out except through WhatIff, which refuses addresses on your private network. Everyone on your server shares it, each with separate cookies and sign-ins. That suits a household or a team, not strangers.

If you run a Chromium of your own instead, start it with `--enable-features=WebMCPTesting` so your personality can use the [tools some sites offer](#asks). Browsers at Cloudflare don't have them yet.

<!-- table: Environment variables for the shared browser on a self-hosted install. -->
| Variable | What it does |
| --- | --- |
| `BROWSER_HOST` | Where browsers run: `chromium` for one you run, or `cloudflare` for Cloudflare Browser Run. Unset means off. |
| `BROWSER_CHROMIUM_URL` | Where WhatIff reaches Chromium. Docker Compose sets it for you. |
| `BROWSER_PROXY_LISTEN`, `BROWSER_PROXY_URL` | Where WhatIff's proxy listens, and that address as Chromium reaches it. Docker Compose sets both. |
| `BROWSER_CLOUDFLARE_ACCOUNT_ID`, `BROWSER_CLOUDFLARE_API_TOKEN` | Your Cloudflare account, for `cloudflare`. Cloudflare always tells sites that it's a bot, so more of them may refuse it. |
| `BROWSER_IDLE_TIMEOUT` | How long an unused browser stays open. The default is `10m`. |
| `BROWSER_MAX_DURATION` | How long any browser stays open. The default is `1h`. |
| `BROWSER_MAX_PER_USER`, `BROWSER_MAX_TOTAL` | How many can be open at once, per person and on the whole server. The defaults are `2` and `10`. |

If a reverse proxy sits in front of WhatIff, let it pass WebSocket connections to `/api/browser/live`.

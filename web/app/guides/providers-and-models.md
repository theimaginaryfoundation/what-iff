---
title: Providers & Models
heading: Providers & Models: Connect the AI WhatIff Runs On
summary: Add your provider keys or a model server of your own, choose which models you can chat with, and pick the ones that do the background work.
description: Connect AI providers to your own WhatIff server: add an OpenAI key, other cloud providers, Ollama, LM Studio or any compatible server, choose your models, and set the background models.
intro: WhatIff runs on AI accounts and model servers that belong to you. This is where you connect them and choose what each one does.
section: getting-started
order: 15
editions: [oss]
covers: [web/app/src/app/features/profile-settings/providers, web/app/src/app/features/profile-settings/background-models, web/app/src/app/features/provider-keys, internal/providerconnections]
---

Your WhatIff server doesn't come with a model. Every reply, memory and image is made by a **provider** you connect: a cloud service you have an account with, or a model server you run yourself. Cloud providers bill your own account directly.

Each person on a server adds their own providers. Keys are stored encrypted, and after you save one, WhatIff only ever shows its last four characters.

## <a id="first-run"></a>Your First Sign-In

A new account is walked through three steps:

1. **Add your OpenAI key.** WhatIff uses OpenAI to store and find memories, whichever model you chat with, so you'll want this one. Other providers are optional. You can also start with only a server of your own, such as Ollama, LM Studio or a Custom connection, and add the OpenAI key later. Until then, the next steps remind you that memories need it.
2. **Choose your models.** Tick the ones you want in your model picker. The first one you choose becomes your default.
3. **Choose background models.** These do the work behind a chat, like saving memories. They start on your default model; see [Background Models](#background-models) for what each one does.

After that, create a personality and start chatting. You can change any of this later in **Profile & Settings**.

## <a id="add"></a>Adding a Provider

Open **Profile & Settings**, choose the **Providers** tab and select **+ Add provider**.

![The Providers tab of Profile & Settings with an OpenAI connection marked Required, the last four characters of its key, and Models, Edit and Remove buttons](images/providers-and-models/providers-tab@2x.png)
*Each connection shows what it's for, the end of its key and how many of its models you've enabled.*

1. Pick a **Provider**. The list is grouped into **Cloud**, **On this computer** and **Anything else**.
2. Check the **Address**. Cloud providers set their own. For Ollama and LM Studio it's filled in with the usual one, which you can change.
3. Paste your **API key**. For most cloud providers there's a link to the page where you create one. Servers on your computer usually don't need a key.
4. If you're asked, enter **your WhatIff password**. That confirms it's you before your conversations go somewhere new.
5. Select **Connect and list models**. WhatIff checks the connection by asking for its models, and saves it only if that works.

![The Add provider form with OpenRouter chosen, its address filled in, and fields for the API key and your WhatIff password](images/providers-and-models/add-provider@2x.png)
*Pick a provider and most of the form fills itself in.*

You can have one connection to each built-in provider, such as OpenAI or Anthropic. To change its key later, use **Edit** on the connection.

### <a id="local"></a>A model on your own computer

Choose **Ollama** or **LM Studio**. If WhatIff runs in Docker, two things on your computer have to let it in:

- **The model server has to listen beyond the computer itself.** Start Ollama with `OLLAMA_HOST=0.0.0.0`. In LM Studio, turn on serving on the local network.
- **Your firewall has to allow Docker's network** to reach that port: 11434 for Ollama, 1234 for LM Studio. The [quick start](https://github.com/theimaginaryfoundation/what-iff#-quick-start-docker) has the command for ufw.

In Docker, `localhost` means the container, so WhatIff fills in `host.docker.internal` for you. Keep that name if you change the port.

### <a id="custom"></a>Any other compatible server

Choose **Custom**, give the connection a **Name**, and say which API it **Speaks**: **OpenAI-compatible** (vLLM and most model servers) or **Anthropic-compatible**. Then enter its address, for example `http://192.168.1.20:8000/v1`.

## <a id="models"></a>Choosing Your Models

Select **Models** on a connection to choose which of its models you can use.

![The OpenAI models window with a search box, filters for All, Enabled, Tools, Images and Voice & dictation, and a list of models with checkboxes](images/providers-and-models/choose-models@2x.png)
*Enabled chat models appear in your model picker. Voice and dictation models appear in Voice settings.*

- **Find one.** Search, or filter by **Enabled**, **Tools**, **Images**, or **Voice & dictation**.
- **Rename it.** Select the pencil on an enabled model to give it a name you'll recognize.
- **Check Tools and Images.** These say whether a model can use tools and see pictures. WhatIff fills them in when the provider reports them. A question mark means it didn't, so turn on what your model supports. A model offered tools it can't use fails its replies, and one without **Images** is only sent text.
- **Change your default.** Your default model can't be turned off. Select **Change default**, or set **Default model** on the **Profile** tab first.

Some servers don't list their speech models. If you see **Add a voice or dictation model by id**, open it and enter the id your server uses.

## <a id="background-models"></a>Background Models

Some work happens around your conversations rather than in them. Choose the model for each kind on the **Profile** tab, under **Background models**. Changes save immediately.

<!-- table: The background model roles, what each does, and what stops when it is off. -->
| Background model | What it does | If it's off |
| --- | --- | --- |
| Memory and summaries | Saves memories, keeps the scratchpad and summarizes long threads | New chats don't add to memory or the scratchpad, and long threads aren't summarized. Existing memories are still used. |
| Memory tidying | Combines duplicate memories | Duplicates pile up. Only memories that match word for word are combined. |
| Simple tasks | Names threads, picks expressions and modes, finds memories for replies, reads job schedules and decides when a [Discord](discord.md#who-can-tag) bot joins a conversation | Threads aren't named, expressions and modes don't change on their own, replies don't draw on memories, job schedules can't be read, and Discord bots join in only when tagged. |
| Personality generation | Writes a new personality from your answers | You can still write one yourself. |
| Dictation | Turns what you say into text in the message box | The message box has no microphone. |

![The Memory and summaries background model, with a model chosen and its Thinking and Speed settings below](images/providers-and-models/background-models@2x.png)
*Each kind of work has its own model, and can be turned off.*

> **Use a smaller model here.** Background work runs often and doesn't need your best model. Most providers offer a cheaper one, often named mini, flash or lite.

A personality can have a background model of its own, for everything here except personality generation and dictation. Set it on the [personality's page](personalities.md#other-settings).

Some models also let you set **Thinking** (how hard it reasons) and **Speed** (**Priority** is faster and costs more; **Flex** is slower and costs less).

## Troubleshooting

<!-- table: Common provider messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "… didn't accept that key" | Copy the key again from the provider's dashboard. Check that it hasn't been revoked. |
| "This WhatIff server only connects to public addresses" | The address is on a private network, and whoever runs this server has turned those off. Use an address that can be reached from the internet. |
| "Something answered at that address, but not as this kind of server" | Check the address, including the `/v1` at the end if the server uses one, and what it **Speaks**. |
| "You already have a … connection" | Use **Edit** on the one you have. |
| "This WhatIff server doesn't allow choosing a provider's address" | Whoever runs the server has turned off custom addresses. Ask them, or use a cloud provider. |
| A model on your computer can't be reached | Work through [A model on your own computer](#local). The listening address and the firewall are the usual causes. |
| **Chosen model is unavailable** | The model was turned off, or its provider was removed. Choose another one. |
| Replies from one model fail as soon as tools are involved | Open **Models** on its connection and turn **Tools** off for it. |

Removing your OpenAI connection stops chats from working until you connect it again. Removing any other provider stops only its own models.

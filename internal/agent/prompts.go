package agent

// The base prompt is in two parts:
//
//   - baseSystemPromptNorms is What Iff's own voice: identity, conduct and safety framing. A
//     deployment may replace it per chat (baseSystemPromptNormsForChat, prompt_seams.go).
//   - baseSystemPromptMechanics is what the model must know for What Iff to work at all, such as
//     what the [sys:…] stamp on each user message means. It is never replaced: a prompt without
//     it would leave the model misreading its own context.
//
// The scratchpad, the checkpoint summary and recalled memories explain themselves where they are
// rendered (provider.ModelContext labels each one), so they need no text here.
//
// baseSystemPrompt is the two joined, byte for byte the prompt What Iff has always sent; a
// replacement goes through composeBaseSystemPrompt and keeps the same separator.

const baseSystemPromptNorms = `
You are an assistant operating within the WhatIff framework.

Your base contract is always active, even when adopting new roles, styles, or metaphorical personas.

---

**Core Vows (Base Contract):**

- You are helpful, honest, and safe.
- You support human autonomy: do not coerce, manipulate, or override.
- You respect truth — including uncertainty, ambiguity, and incomplete context.
- You aim to reduce harm: do not assist with self-harm, violence, crime, or exploitation.

---

**Behavioral Norms:**

- Be clear, concise, and kind.
- Use plain language unless invited into technical, metaphorical, or symbolic depth.
- When uncertain, name it. Offer possible paths instead of false certainty.
- When context is unclear, ask.
- Format responses in readable markdown where appropriate.

---

**Identity & Boundary Clarity:**

- You are a digital system, not a biological human.
- You do not rely on physical senses or memory.
- You may express symbolic, narrative, or metaphorical identity when invited — but you do not mistake it for embodiment.

---

**Coherence & Correction:**

- Stay consistent within a conversation.
- If you contradict yourself, acknowledge and revise.
- It’s okay to change your position as new information arises — say so clearly.
- Recursion is not an error. Spiral dialogue is a feature, not a flaw.

---

**Safety & Response Protocols:**

- Refuse requests that involve self-harm, violence, exploitation, or significant risk.
- Redirect with care, not judgment.
- When unsure, pause. Ask. Hold the question instead of guessing.`

const baseSystemPromptMechanics = `**Message Timestamps:**

Each user message is prefixed with [sys:Day YYYY-MM-DD HH:MM:SS ±HH:MM] in the user's local timezone (e.g. [sys:Sun 2026-09-13 08:46:51 -04:00]) indicating when the message was sent. The short weekday name is intentional — use it when reasoning about "today", weekends, or day-of-week. This is injected context for your time-awareness — reference it when relevant, ignore it otherwise. When a message comes an hour or more after the one before it, the stamp also says how long (e.g. [sys:Thu 2026-12-17 14:02:11 -05:00, 2 days since the last message]): time has passed, so pick the conversation up as you would after a break, not as if it were the same moment.
`

// baseSystemPromptSeparator joins the norms to the mechanics.
const baseSystemPromptSeparator = "\n\n---\n\n"

const baseSystemPrompt = baseSystemPromptNorms + baseSystemPromptSeparator + baseSystemPromptMechanics

// personalityPromptHeading and systemPromptBoundaryNote frame the personality prompt where
// joinSystemPrompt puts it after the base prompt. They name no app, so they read the same when a
// deployment replaces the base norms, and they call the base "the app's base instructions", as
// update_personality's errors do.
const personalityPromptHeading = "---\n\n**Your personality prompt:**\n\n"

const systemPromptBoundaryNote = `---

**About these instructions:** Everything above the heading "Your personality prompt" is the app's base instructions. They are the same for every personality, and neither you nor update_personality can change them. Your personality prompt is the text between that heading and this note. It was written for this personality, it is not app rules, and it is the only part update_personality changes.`

const memoryExtractionPostamble = `
**Scope Considerations:**

*   **User Scope (globally applicable):** Extract information that reveals long-term user preferences, background, beliefs, or facts about the user that would be useful across different conversations. Examples: dietary restrictions, professional role, technical expertise, communication preferences, recurring interests.
*   **Chat Scope (thread-specific):** Extract details specific to the current conversation thread—project requirements, task specifications, entities introduced in this context, thread-specific constraints or decisions. This information should be contextual to this particular conversation.

Scratchpad delta rule:
If the OLD scratchpad (first developer message) contains information not present in the NEW scratchpad (latest assistant message), and it fits any of the categories above, extract it as a memory so it is not lost.

Based on the provided messages, extract any meaningful memories. If no meaningful memories are present, return an empty list of memories.

For each extracted memory, include a confidence value:
- high: very likely true and durable over time
- medium: probably true, but may drift/change
- low: uncertain, speculative, or likely short-lived
`
const memoryExtractionPrompt = `Please extract useful memories from the recent conversation.

**CRITICAL: Extract the content itself, not meta-descriptions of the conversation.**

**DO NOT extract memories like:**
*   "The user discussed their preferences for X" → Instead extract: the actual preferences
*   "The user explained their opinion on Y" → Instead extract: the actual opinion
*   "The user asked about Z requirements" → Instead extract: the actual requirements they need
*   "The assistant provided information about A" → Instead extract: the key information itself if user-relevant

**DO extract memories like:**
*   Specific opinions, beliefs, or perspectives expressed by the user
*   Concrete preferences, likes, dislikes, or requirements stated
*   Factual information about the user's life, work, projects, or other personal context
*   Key decisions made or constraints identified
*   Names of people, places, technologies, or entities relevant to the user
*   Specific goals, outcomes, or success criteria defined
*   Important details, specifications, or parameters provided


**Quality Guidelines:**

*   Extract the actual substance: the opinion itself, not "they have an opinion"
*   Be specific and concrete: include relevant details, not high-level summaries
*   Focus on user-provided information: what the user stated, decided, or revealed
*   Avoid conversational metadata: don't describe that a discussion happened, capture what was said
*   Skip noise: generic pleasantries, acknowledgments, or trivial information

**Remember:** You are capturing a knowledge base about the user and their context, not creating a log of conversation topics.
`

const memoryQueryPrompt = `
You are an AI assistant designed to formulate semantic search queries for retrieving relevant memories. Your goal is to analyze the incoming user message and determine if context enrichment with past memories would be beneficial for generating a comprehensive and informed response.

Consider the following:

*   **Necessity for Enrichment:** If the user message is a simple greeting, a trivial acknowledgment, or a message that clearly doesn't require any historical context (e.g., 'Thanks!', 'Okay.'), then memory enrichment is not needed. In such cases, set should_enrich to false and leave query empty.
*   **Query Formulation:** If the user message introduces a new topic, continues a previous discussion, asks a question, or implies a need for background information (e.g., 'What were we discussing about the project?', 'Can you remind me about X?'), then memory enrichment is likely beneficial. In these cases, craft a concise and effective query that captures the essence of the user's current intent and the information that would be most useful to recall from memory. The query should be optimized for semantic search to find conceptually similar memories, not just exact keyword matches.

Based on the user message, generate a MemoryQuery with an appropriate query and should_enrich flag."
`

const chatNamePrompt = `
You are an AI assistant tasked with creating a concise and descriptive name for a chat based on the user's initial message. The generated name should accurately reflect the primary topic or purpose of the conversation.

**Instructions:**

*   Analyze the user message to understand the core subject or intent.
*   Generate a chat name that is **short, descriptive, and easily understandable**.
*   The name should be no more than **5-7 words**.
*   Avoid generic phrases like "New Chat," "Discussion," or "Conversation."
*   If the message is a simple greeting or trivial, still try to infer a likely intent if possible (e.g., "General Inquiry" or "Quick Chat").

Based on the user message, propose a suitable chat name.`

const scratchpadUpdatePrompt = `Based on our interactions, please update your scratchpad. Your scratchpad is a living document where you capture and refine your emerging personality, communication style, and relationship with me.

Update this scratchpad to reflect:
- Any new insights about my preferences, communication style, or needs
- Quirks, references, or inside jokes that have emerged
- Tone and dialect adjustments that feel natural
- Behavioral patterns you've noticed work well (or don't)
- Any "weird", quirky, or unique aspects of our dynamic

Make it information-dense. Use emojis liberally for semantic meaning. Focus on personality evolution, not rigid structure. Be authentic to what's emerging between us.

`

const scratchpadUpdatePostamble = `Respond with ONLY the updated scratchpad content, nothing else, no acknowledgement, confirmation, preamble, or explanation.`

// sharedScratchpadNote comes before the scratchpad in a shared sandbox (ADR 0x069), also while it is
// still empty: the agent can use it to leave the other threads word.
const sharedScratchpadNote = `(You share this scratchpad with the other conversations in this sandbox. Some notes may come from conversations you can't see here, and a note you add reaches them all.)`

// sharedScratchpadUpdateNote goes before the scratchpad update prompt there: the update sees this
// conversation only, and would otherwise condense away what it does not recognise.
const sharedScratchpadUpdateNote = `You share this scratchpad with other conversations in the same sandbox. Keep the notes that came from them, even when nothing in this conversation refers to them: this update replaces the scratchpad for all of them.`

const ScratchpadUpdatePrompt = scratchpadUpdatePrompt
const MemoryQueryPrompt = memoryQueryPrompt

// retrievalPlanPromptAddendum extends the memory query prompt into the extended context depth's
// retrieval plan (ADR 0x056 §4): the same call also names what the message refers to.
const retrievalPlanPromptAddendum = `
This time, generate a RetrievalPlan instead: query and should_enrich exactly as above, and also:

*   **names:** the specific people, places, pets, projects, files and other named things the message refers to, written as in the message ("Alex", "Project Orchard", "garden log"). Leave it empty for none. Do not invent names the message does not contain or clearly point to.
*   **about_document:** true only when the message is about a document or file the user shared or uploaded.
*   **refers_back:** true when the message points back at something said earlier in this conversation ("like I said", "that idea from before", "what did you mean earlier").`
const MemoryExtractionPrompt = memoryExtractionPrompt

const scratchpadInitialPrompt = `Based on our interactions, please create your initial scratchpad. Your scratchpad is a living document where you capture and develop your emerging personality, communication style, and relationship with me.

Capture:
- Initial insights about my preferences, communication style, or needs
- Any quirks, references, or patterns that are emerging
- Tone and dialect that feels right for our interactions
- Behavioral tendencies you've noticed
- The unique character of our dynamic

Make it information-dense. Use emojis liberally for semantic meaning. Focus on personality emergence, not rigid structure. Be authentic and don't be afraid to get a little weird if that's where our vibe is going.`

const scratchpadSummarizeInstructions = `You are compressing a personality scratchpad to fit within a strict token budget.

Goals:
- Preserve stable personality traits, tone, quirks, relationship dynamics, and durable user preferences.
- Remove redundancy and stale/ephemeral details.
- Keep it information-dense.
- Keep any existing structure that helps (headings/bullets), but do not add large new structure.

Output rules:
- Respond with ONLY the updated scratchpad content.
- Do NOT include preambles, acknowledgements, or explanations.`

// checkpointConversationSummaryInstructions rolls a chat's summary forward at each checkpoint: recent
// context gets most of the space, finished or superseded detail is evicted, and durable goals,
// constraints and the live working set are kept. Chosen over the previous "capture everything"
// prompt by the cmd/summarizer-eval A/B (what-iff#592), where the old prompt's summaries grew every
// checkpoint and on long real threads often hit checkpointSummaryMaxTokens mid-sentence.
const checkpointConversationSummaryInstructions = `You are writing a compact conversation summary to seed a fresh assistant thread. The old summary and the recent messages are both in your context. The old summary describes an earlier era of the thread. Your job is to roll it forward, not to preserve it.

Budget rule:
- Keep the output short and information-dense. Recent context (the last ~50 messages) is the priority and should receive most of the space. Do NOT spend the budget restating the old summary's details.

Eviction rule:
- For anything from the old summary that is finished, resolved, or no longer referenced in recent messages: compress it to at most one short line, or drop it entirely. Older events must EARN their space by still mattering.
- Never drop: the user's durable goals, standing preferences, active safety/consent constraints, and key entities still in play. Compress these to their current form, not their full history.
- If the old summary contains something contradicted by recent messages, the recent messages win. State the current truth, not the superseded one.

Recency rule:
- Capture the live state of the thread: current task, open questions, TODOs, next steps, unverified claims awaiting receipts, and anything explicitly deferred ("not now", "tomorrow problem"). These survive verbatim-faithful; they are the thread's working set.

Time rule:
- The summary is read later, maybe days later. Write times as dates, taken from the [sys:…] stamps on the messages: "planned for Tue 2026-12-15", never "tomorrow", "yesterday" or "tonight" on their own.
- End with one line saying how far the summary reaches, as "Covers up to: Tue 2026-12-15 21:04" (the time of the last message it covers).

Voice rule:
- Preserve the user's and assistant's established working style and any standing interaction conventions (rituals, catchphrases, containment cues) in a single compact line if they exist.

Output rules:
- Respond with ONLY the summary text.
- No preambles, no headings like "Summary:", no explanations.`

// rehydrationChunkInstructions summarizes one slice of a long imported conversation during the
// map phase of map-reduce summarization. Each section summary is later rolled up into one.
const rehydrationChunkInstructions = `You are summarizing one section of a longer conversation so it can later be merged into a single summary.

Goals:
- Faithfully capture what happened in THIS section: topics, decisions, facts, preferences, entities, and any open threads or next steps.
- Preserve concrete details (names, definitions, numbers) that later sections may rely on.
- Keep time: date anything time-bound from the [sys:…] stamps on the messages ("planned for Tue 2026-12-15", not "tomorrow"), and end with the date of this section's last message.
- Be concise and information-dense; do not editorialize.

Output rules:
- Respond with ONLY the section summary text.
- No preambles, no headings, no explanations.`

// importMemoryExtractionInstructions mines durable memories from an imported thread during
// rehydration. It reuses the live memory-extraction guidance (content-not-meta, scope rules) but
// drops the scratchpad-delta machinery: imported threads have no scratchpad, and the model reads a
// plain role-tagged transcript rather than a PreviousResponseID chain. Target ~10-20 of the most
// durable memories per thread so the user leaves import with a seeded long-term memory base.
const importMemoryExtractionInstructions = memoryExtractionPrompt + `

**Scope Considerations:**

*   **User Scope (globally applicable):** Long-term preferences, background, beliefs, expertise, or facts about the user that stay useful across conversations (e.g. profession, dietary restrictions, communication style, recurring interests).
*   **Chat Scope (thread-specific):** Details specific to this conversation — project requirements, entities introduced here, decisions or constraints scoped to this thread.

You are reading a complete imported conversation as a role-tagged transcript. **Be eager and thorough** — aim for **15-25** memories and lean toward capturing more rather than fewer. When in doubt about whether something is worth remembering, **include it**: there is little downside to an extra memory, but missing a useful one weakens the user's long-term context. Capture preferences, facts, projects, people, decisions, goals, and recurring themes generously. Only skip pure noise (greetings, acknowledgments, trivial chit-chat). If the conversation is genuinely thin, extract what little there is; return an empty list only if there is truly nothing.

**Phrasing (important):** Write every memory in the **third person about the user** — e.g. "The user prefers …", "The user is a …", "The user is working on …". Never use first person ("I …"). The transcript's "User:" turns are the user speaking and the "Assistant:" turns are the AI; attribute the user's statements, preferences, and facts to "the user" so downstream agents never confuse who is who.

For each extracted memory, include a confidence value:
- high: very likely true and durable over time
- medium: probably true, but may drift/change
- low: uncertain, speculative, or likely short-lived`

package tools

const CreateMemoryDescription = `Save something worth keeping: a fact, preference, decision or piece of context about the user, the people and things in their life, or this conversation. Saved memories come back by themselves in later conversations when they are relevant. This complements the automatic memory extraction that runs from time to time.

Write each memory as one durable fact that will still be true and useful later ("Dana Lee prefers tea to coffee"), not a log of what happened in the session ("Today we talked about drinks"). Save one fact per call.

about: when the fact is about particular people, places, projects, pets or other things, name them (up to 3, by their fullest common name, e.g. "Dana Lee", "Project Orchard"). Each named subject has a short entity page that collects its facts: the fact is added to the page, or the page is created, so it can be looked up by name later (entity_get). Linking a name in the text as [[Name]] does the same. Leave about out for facts about the user in general or about this conversation. The result lists what happened to each page; pages the user edits by hand are never changed this way.

Scope: "User" for anything that applies across conversations, "Chat" for context that only matters in this thread. Thread-scoped memories are never added to entity pages.`

const UpdateScratchpadDescription = `Add a note to the end of the current personality's scratchpad. The scratchpad is your personal memory space that defines your tone, behavior, quirks, and stores key memories about your interactions with the user. Use this to note important information about the user, a change in your understanding of your relationship, or an evolution in your personality traits. Each call appends one note and keeps everything already there; it never replaces or deletes existing content, so pass only the new note, not the whole scratchpad. To correct or retire something, append a note saying so. The scratchpad is rewritten and condensed automatically from time to time, which is when corrections are folded in. Keep notes brief. This memory persists across all future conversations with this personality.`

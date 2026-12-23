/**
 * Copy the relay tabs share, so the same rule reads the same everywhere. Discord keeps its own
 * unrestricted warning, worded for tagging a bot.
 */

/** What anyone allowed to mention the persona gets from a thread that is not sandboxed. */
export const RELAY_UNRESTRICTED_WARNING =
  'Anyone allowed to mention the persona can use what this thread reads: your name, memories, other conversations, files, scratchpad and tools.';

/** The note shown while a binding's allow list is empty. */
export const RELAY_EMPTY_ALLOW_NOTE = 'Anyone in this channel can talk to this persona.';

/** Under a channel's "Agents may post here without asking" switch (post_without_asking). */
export const RELAY_POST_WITHOUT_ASKING_HINT =
  'Off by default. While the relay thread is sandboxed, a post here from another thread waits for your approval, and scheduled jobs can’t post here at all.';

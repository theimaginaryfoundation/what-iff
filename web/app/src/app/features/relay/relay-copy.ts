import { ChatGroup } from '../../core/models/chat-group.model';

/**
 * Copy the relay tabs share, so the same rule reads the same everywhere. Discord keeps its own
 * unrestricted warning, worded for tagging a bot.
 */

/** What anyone allowed to mention the persona gets from a thread that is not sandboxed. */
export const RELAY_UNRESTRICTED_WARNING =
  'Anyone allowed to mention the persona can use what this thread reads: your name, memories, other conversations, files, scratchpad and tools.';

/** What they get from a thread in a shared sandbox, whose scratchpad its other threads use too (ADR 0x069). */
export const RELAY_SHARED_SANDBOX_WARNING =
  'People in the channel could read notes from its other threads and leave notes those threads go by.';

/** More about connecting a thread that is not sandboxed. */
export const RELAY_UNSANDBOXED_NOTE =
  'Everything said in the channel is read and answered as you, and replies are posted where other people can read them.';

/**
 * What a thread that needs the owner's acknowledgement is, and what it opens to a channel: one in a
 * shared sandbox, or (null) one that is not sandboxed, with the relay's own warning about that.
 */
export function relayThreadRisk(
  sharedSandbox: Pick<ChatGroup, 'name'> | null,
  unsandboxedWarning: string,
  subject = 'This thread',
): { heading: string; warning: string } {
  return sharedSandbox
    ? { heading: `${subject} is in the shared sandbox “${sharedSandbox.name}”.`, warning: RELAY_SHARED_SANDBOX_WARNING }
    : { heading: `${subject} is not sandboxed.`, warning: unsandboxedWarning };
}

/** The note shown while a binding's allow list is empty. */
export const RELAY_EMPTY_ALLOW_NOTE = 'Anyone in this channel can talk to this persona.';

/** Under a channel's "Agents may post here without asking" switch (post_without_asking). */
export const RELAY_POST_WITHOUT_ASKING_HINT =
  'Off by default. While the relay thread is sandboxed, a post here from another thread waits for your approval, and scheduled jobs can’t post here at all.';

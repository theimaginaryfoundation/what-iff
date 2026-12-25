import { UtilityRole } from '../models/utility-model.model';

/**
 * What each utility role is called and covers, in the words a person would use, and what stops
 * when it is off or has no model.
 */
export const UTILITY_ROLE_COPY: Record<UtilityRole, { label: string; covers: string; stops: string }> = {
  memory: {
    label: 'Memory and summaries',
    covers: 'Saves memories, keeps the scratchpad, summarizes long threads and takes a second look at memories for a sandboxed thread',
    stops:
      "New chats don't add to memory or the scratchpad, and long threads aren't summarized. Existing memories are still used. A sandboxed thread that lets memories in asks you about more of them.",
  },
  memory_merge: {
    label: 'Memory tidying',
    covers: "Combines duplicate memories, so the same fact isn't saved and recalled several times",
    stops: 'Duplicates pile up: only memories that match word for word are combined.',
  },
  simple: {
    label: 'Simple tasks',
    covers:
      'Names threads, picks expressions and moods, finds memories for replies, reads job schedules and checks which memories may come into a sandboxed thread',
    stops:
      "Threads aren't named, expressions and moods don't change on their own, replies don't draw on memories, job schedules can't be read, and no memories come into a sandboxed thread by your rule.",
  },
  personality: {
    label: 'Personality generation',
    covers: 'Writes a new personality from your answers',
    stops: "Personalities can't be generated; you can still write one yourself.",
  },
  transcription: {
    label: 'Dictation',
    covers: 'Turns what you say into text in the message box, for you to read and send',
    stops: 'The message box has no microphone.',
  },
};

/**
 * What to tell a person whose action needed background work that its role keeps from running
 * (codes `utility_model_not_set`, `utility_role_off` and `utility_model_unavailable`), or null
 * for any other code. Where the
 * account chooses, the fix is in Settings; elsewhere the server chose, and there is nothing to fix.
 */
export function utilityRoleUnavailableMessage(code: string | null | undefined, role: UtilityRole, accountsChoose: boolean): string | null {
  const label = UTILITY_ROLE_COPY[role].label;
  if (code === 'utility_model_not_set') {
    return accountsChoose
      ? `No model is chosen for ${label}. Choose one in Settings, under Background models.`
      : `This server hasn't chosen a model for ${label}.`;
  }
  if (code === 'utility_role_off') {
    return accountsChoose
      ? `${label} is switched off. Choose a model for it in Settings, under Background models.`
      : `${label} is switched off on this server.`;
  }
  if (code === 'utility_model_unavailable') {
    return accountsChoose
      ? `The model chosen for ${label} can't be used any more. Choose another in Settings, under Background models.`
      : `The model this server chose for ${label} can't be used right now.`;
  }
  return null;
}

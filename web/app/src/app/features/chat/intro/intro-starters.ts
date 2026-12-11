/**
 * Starter prompts: one-tap ways into a conversation, shown in an empty thread.
 *
 * Kept as data so the chips component stays generic: the intro thread uses
 * {@link INTRO_STARTERS} today, and a personality could carry its own list later.
 */
export interface StarterPrompt {
  /** Short chip text. */
  readonly label: string;
  /** The message sent when the chip is chosen. */
  readonly prompt: string;
}

/** Name of the thread new accounts start in with their guide personality. */
export const INTRO_CHAT_NAME = 'Welcome';

/** Breadcrumbs into the app for a new account's first thread with its guide. */
export const INTRO_STARTERS: readonly StarterPrompt[] = [
  {
    label: 'Show me around',
    prompt: 'Show me around! What can I do here, and where should I start?',
  },
  {
    label: 'Make me a personality',
    prompt: "I'd like a personality of my own to talk to. Can you help me create one?",
  },
  {
    label: 'Help me with a project',
    prompt: "I've got a project I'd like help with. Ask me a few questions about it and suggest how we could tackle it here.",
  },
  {
    label: 'Surprise me',
    prompt: 'Surprise me: suggest something fun and creative we could try together right now.',
  },
];

/**
 * The static line above the starters in a new account's first thread. It costs no model call,
 * unlike a generated greeting.
 */
export function introWelcomeLine(guideName: string | null | undefined): string {
  const name = guideName?.trim() || 'Your guide';
  return `${name} is here to help you find your feet. Pick a place to start, or just say hello.`;
}

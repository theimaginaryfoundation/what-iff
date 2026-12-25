/**
 * Context depth (ADR 0x056): how much the app fetches into a turn before it runs. `standard` is
 * today's window plus a few cheap entity hints; `extended` plans the fetch with one small model
 * call, pulls related entities, earlier conversations and your agent files, and raises the
 * context window bound. Nullable on the personality (the default for its threads) and on the
 * thread (an override). A sandboxed thread uses only its own value. Unset means Standard.
 */

export const CONTEXT_DEPTHS = ['standard', 'extended'] as const;
export type ContextDepth = (typeof CONTEXT_DEPTHS)[number];

/** A value on `PATCH /chat/{id}` / `PUT /chat/{id}`: `''` clears the thread's own value. */
export type ContextDepthUpdate = ContextDepth | '';

export const CONTEXT_DEPTH_LABELS: Record<ContextDepth, string> = {
  standard: 'Standard',
  extended: 'Extended',
};

export const CONTEXT_DEPTH_DESCRIPTIONS: Record<ContextDepth, string> = {
  standard: 'Recent messages, memories, and short notes on people and things you mention.',
  extended:
    'Also looks up related earlier conversations with the same personality before each turn, and keeps a longer window. Slower to start and uses more credits.',
};

export const CONTEXT_DEPTH_OPTIONS: readonly { value: ContextDepth; label: string }[] = CONTEXT_DEPTHS.map(value => ({
  value,
  label: CONTEXT_DEPTH_LABELS[value],
}));

export function isContextDepth(value: unknown): value is ContextDepth {
  return typeof value === 'string' && (CONTEXT_DEPTHS as readonly string[]).includes(value);
}

/** Reads a `<select>` value: a depth, or null for the "not set" option (`''`) and anything unknown. */
export function parseContextDepth(value: unknown): ContextDepth | null {
  return isContextDepth(value) ? value : null;
}

export type ContextDepthSource = 'thread' | 'personality';

/**
 * What a turn uses, as the server resolves it (`Chat.EffectiveContextDepth`): the thread's own
 * value, else (not in a sandbox) the personality's, else Standard with no source.
 */
export function resolveContextDepth(
  thread: ContextDepth | null | undefined,
  personality: ContextDepth | null | undefined,
  sandboxed: boolean,
): { value: ContextDepth; source: ContextDepthSource | null } {
  if (isContextDepth(thread)) return { value: thread, source: 'thread' };
  if (!sandboxed && isContextDepth(personality)) return { value: personality, source: 'personality' };
  return { value: 'standard', source: null };
}

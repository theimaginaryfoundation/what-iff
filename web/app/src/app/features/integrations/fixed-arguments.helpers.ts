/** Matches the server's cap on a connector's fixed arguments (issue #561). */
export const MAX_FIXED_ARGUMENTS_BYTES = 4096;

export type FixedArgumentsParse = { ok: true; value: Record<string, unknown> | null } | { ok: false; error: string };

/**
 * Reads the fixed-arguments text from the connector form. Blank, `null` and `{}` mean none
 * (value null); anything else must be a JSON object within the size cap, the same rules the
 * server enforces, so a mistake shows before saving.
 */
export function parseFixedArguments(text: string): FixedArgumentsParse {
  const trimmed = text.trim();
  if (trimmed === '' || trimmed === 'null') return { ok: true, value: null };
  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return { ok: false, error: 'Not valid JSON.' };
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
    return { ok: false, error: 'Must be a JSON object, like {"key": "value"}.' };
  }
  // The cap is on the compact JSON the form sends (save() sends JSON.stringify(value)), as the
  // server measures it, not on the text shown: a saved object opens pretty-printed, which can be
  // well over the cap while the object itself is within it.
  if (new TextEncoder().encode(JSON.stringify(parsed)).length > MAX_FIXED_ARGUMENTS_BYTES) {
    return { ok: false, error: `Must be at most ${MAX_FIXED_ARGUMENTS_BYTES} bytes as compact JSON.` };
  }
  const value = parsed as Record<string, unknown>;
  return { ok: true, value: Object.keys(value).length === 0 ? null : value };
}

/** The form text for a saved connector's fixed arguments: pretty-printed, or empty for none. */
export function formatFixedArguments(value: Record<string, unknown> | undefined | null): string {
  return value && Object.keys(value).length > 0 ? JSON.stringify(value, null, 2) : '';
}

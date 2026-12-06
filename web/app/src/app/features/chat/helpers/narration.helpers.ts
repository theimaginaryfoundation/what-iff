/**
 * Pre-tool narration in an assistant reply (ADR 0x052).
 *
 * A reply with tool rounds is stored whole: every round's text, in order, with
 * `final_round_offset` marking where the last round starts. Models narrate before a tool
 * call ("let me check your notes…") and then write a final answer that stands alone, often
 * restating that narration. The bubble shows the earlier rounds as collapsed progress notes
 * and the final round as the body, the same split read-aloud makes (speechtext.Spoken).
 */

import { ChatMessage } from '../../../core/models/message.model';

export interface NarrationSplit {
  /** Text written before the last tool call, trimmed; '' when the reply has none to show. */
  readonly narration: string;
  /** The rest of what is shown: the final round, or everything when there is no split. */
  readonly body: string;
}

const encoder = new TextEncoder();
const decoder = new TextDecoder();

/**
 * Where the final round starts in `text` as a string index, from its UTF-8 byte offset; null
 * when the offset doesn't split the text into narration and a final answer (absent, out of
 * range, or either side blank). A blank final round falls back to all-body, as read-aloud
 * falls back to reading everything.
 */
export function finalRoundIndex(text: string, byteOffset: number | null | undefined): number | null {
  if (!text || !byteOffset || byteOffset <= 0) return null;
  const bytes = encoder.encode(text);
  if (byteOffset >= bytes.length) return null;
  const index = decoder.decode(bytes.subarray(0, byteOffset)).length;
  if (!text.slice(0, index).trim() || !text.slice(index).trim()) return null;
  return index;
}

/**
 * What Copy puts on the clipboard: a reply's final answer when narration comes before it (the
 * stored answer, also while the bubble is still typing it in), otherwise what is shown, or the
 * stored text when nothing is shown yet. Export keeps the whole reply.
 */
export function messageCopyText(message: Pick<ChatMessage, 'origin' | 'message' | 'final_round_offset'>, shown: string): string {
  const full = message.message ?? '';
  const index = message.origin === 'Assistant' ? finalRoundIndex(full, message.final_round_offset) : null;
  if (index !== null) return full.slice(index).trim();
  return shown.trim() ? shown : full;
}

/**
 * Splits what the bubble shows at the final round. `shown` is `full` or a prefix of it (the
 * saved reply typing in); anything else, or no index, is all body.
 */
export function splitNarration(full: string, shown: string, index: number | null): NarrationSplit {
  if (index === null || !full.startsWith(shown)) return { narration: '', body: shown };
  return { narration: shown.slice(0, index).trim(), body: shown.slice(index).trimStart() };
}

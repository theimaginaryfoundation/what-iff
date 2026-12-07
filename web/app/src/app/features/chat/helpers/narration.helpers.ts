/**
 * Pre-tool narration in an assistant reply (ADR 0x052).
 *
 * A reply with tool rounds is stored whole: every round's text, in order, with
 * `final_round_offset` marking where the last round starts. Only when the vendor labelled all
 * of the earlier text commentary (`preamble_commentary`: the OpenAI Responses phase, whose
 * final answer is written to stand alone and restates it) does the bubble fold it into
 * collapsed progress notes, with the final round as the body. Other models put the substance
 * of a reply between tool calls (a diagnosis, the options, a recommendation) and close with a
 * short wrap-up, so their replies show whole, as before.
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

type FoldableMessage = Pick<ChatMessage, 'origin' | 'message' | 'final_round_offset' | 'preamble_commentary'>;

/**
 * The final answer must be at least this share of the notes' length for them to fold. GPT
 * tags whatever it writes before a tool call commentary, substance included: asked to
 * diagnose first, it put the whole diagnosis before the tool and answered "Filed." (live,
 * gpt-5.6-luna). A final answer that much shorter than its notes can't be restating them.
 */
const MIN_ANSWER_TO_NOTES_RATIO = 0.25;

/**
 * Where a saved reply's narration folds away (a string index), or null when the reply shows
 * whole: not an assistant reply, no final-round offset, text before it that the vendor did
 * not label commentary (every non-OpenAI reply, and every reply saved before the label), or a
 * final answer too short to stand in for the notes.
 */
export function foldedNarrationIndex(message: FoldableMessage): number | null {
  if (message.origin !== 'Assistant' || !message.preamble_commentary) return null;
  const text = message.message ?? '';
  const index = finalRoundIndex(text, message.final_round_offset);
  if (index === null) return null;
  const notes = text.slice(0, index).trim().length;
  const answer = text.slice(index).trim().length;
  return answer >= notes * MIN_ANSWER_TO_NOTES_RATIO ? index : null;
}

/**
 * What Copy puts on the clipboard: a reply's final answer when its narration is folded away
 * (the stored answer, also while the bubble is still typing it in), otherwise what is shown, or
 * the stored text when nothing is shown yet. Export keeps the whole reply.
 */
export function messageCopyText(message: FoldableMessage, shown: string): string {
  const index = foldedNarrationIndex(message);
  if (index !== null) return (message.message ?? '').slice(index).trim();
  return shown.trim() ? shown : (message.message ?? '');
}

/**
 * Splits what the bubble shows at the final round. `shown` is `full` or a prefix of it (the
 * saved reply typing in); anything else, or no index, is all body.
 */
export function splitNarration(full: string, shown: string, index: number | null): NarrationSplit {
  if (index === null || !full.startsWith(shown)) return { narration: '', body: shown };
  return { narration: shown.slice(0, index).trim(), body: shown.slice(index).trimStart() };
}

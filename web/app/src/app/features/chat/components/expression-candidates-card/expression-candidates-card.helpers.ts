import { ExpressionCandidatesProgress } from '../../../../core/models/personality-media-job.model';
import { PersonalityExpression } from '../../../../core/models/personality.model';

/** The tool whose calls get an expression-candidates card. */
export const GENERATE_EXPRESSIONS_TOOL = 'generate_expressions';

/**
 * What `generate_expressions` returns (internal/agent/expression_tools.go,
 * generateExpressionsResult). Only the fields the card reads.
 */
export interface GenerateExpressionsOutput {
  status: 'ready' | 'pending' | 'failed' | 'refused';
  personality_id?: string;
  personality_name?: string;
  job_id?: string;
  candidates?: { candidate_id: string; expression: string; replaces_existing?: boolean }[];
}

/**
 * Where a candidate stands on the card:
 * - `undecided`, `keep`, `discard`: the person's pending choice
 * - `kept`: assigned to an expression (on this card or in the personality's expressions)
 * - `gone`: deleted (discarded here or elsewhere, or expired)
 */
export type CandidateState = 'undecided' | 'keep' | 'discard' | 'kept' | 'gone';

export interface CardCandidate {
  imageId: string;
  key: string;
  replacesExisting: boolean;
  state: CandidateState;
  /** Expression key the image is assigned to, when kept (may differ from `key` if renamed). */
  keptAs?: string;
}

/** Parses a generate_expressions tool output, or null when it isn't one the card can show. */
export function parseGenerateExpressionsOutput(output: string | null | undefined): GenerateExpressionsOutput | null {
  if (!output) return null;
  try {
    const parsed = JSON.parse(output) as Partial<GenerateExpressionsOutput>;
    if (!parsed || typeof parsed.status !== 'string' || !parsed.personality_id || !parsed.job_id) return null;
    if (parsed.status !== 'ready' && parsed.status !== 'pending') return null;
    return parsed as GenerateExpressionsOutput;
  } catch {
    return null;
  }
}

/** Card candidates from a ready tool output. */
export function candidatesFromOutput(out: GenerateExpressionsOutput): CardCandidate[] {
  return (out.candidates ?? []).map(c => ({
    imageId: c.candidate_id,
    key: c.expression,
    replacesExisting: !!c.replaces_existing,
    state: 'undecided' as const,
  }));
}

/**
 * Card candidates from a completed run's job progress (when the tool returned `pending`). Only the
 * expressions the agent asked for (`requested`) are shown; the rest of the grid only padded it.
 */
export function candidatesFromProgress(
  progress: ExpressionCandidatesProgress & { requested?: number },
  existing: readonly PersonalityExpression[],
): CardCandidate[] {
  const withImage = new Set(existing.filter(e => !!e.image_id).map(e => e.expression_key));
  const all = progress.candidates ?? [];
  const requested = progress.requested ?? 0;
  const shown = requested > 0 ? all.slice(0, requested) : all;
  return shown.map(c => ({
    imageId: c.image_id,
    key: c.expression_key,
    replacesExisting: withImage.has(c.expression_key),
    state: 'undecided' as const,
  }));
}

/**
 * Applies the personality's current expressions: a candidate assigned to any slot is `kept`
 * (whoever kept it). Pending choices on the others are left alone.
 */
export function applyExpressions(candidates: readonly CardCandidate[], expressions: readonly PersonalityExpression[]): CardCandidate[] {
  const keyByImage = new Map<string, string>();
  for (const e of expressions) {
    if (e.image_id) keyByImage.set(e.image_id, e.expression_key);
  }
  return candidates.map(c => {
    const keptAs = keyByImage.get(c.imageId);
    if (keptAs) return { ...c, state: 'kept' as const, keptAs };
    if (c.state === 'kept') return { ...c, state: 'undecided' as const, keptAs: undefined };
    return c;
  });
}

/** A short summary of where the card stands, for its footer. */
export function cardSummary(candidates: readonly CardCandidate[]): string {
  const count = (s: CandidateState) => candidates.filter(c => c.state === s).length;
  const kept = count('kept');
  const gone = count('gone');
  const open = candidates.length - kept - gone;
  if (open === 0) return `${kept} kept · ${gone} discarded`;
  const parts = [`${open} to decide`];
  if (kept) parts.push(`${kept} kept`);
  if (gone) parts.push(`${gone} discarded`);
  return parts.join(' · ');
}

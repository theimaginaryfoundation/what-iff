export interface PersonalityMediaJobResponse {
  job_id: string;
  job_type: 'expression_grid' | 'personality_portrait' | 'personality_generation';
}

export interface ActivePersonalityMediaJob {
  job_id: string;
  job_type: 'expression_grid' | 'personality_portrait' | 'personality_generation';
  reference: string;
  status: string;
  personality_id?: string;
  personality_name?: string;
  flow_id?: string;
  /**
   * For `expression_grid` jobs: `default` assigns the default grid; `candidates` is an unassigned
   * run owned by the expressions Generate modal.
   */
  expression_mode?: 'default' | 'candidates';
  /**
   * For `candidates` runs: `agent` when an agent started the run in a chat (generate_expressions).
   * Its candidates are kept or discarded on that chat's card, not in the Generate modal.
   */
  expression_origin?: 'agent' | 'modal';
  /** The thread an agent-started candidates run belongs to. */
  expression_chat_id?: string | null;
  error?: string;
}

export interface PersonalityMediaJobConflict {
  message: string;
  active: ActivePersonalityMediaJob;
}

/** One generated-but-unassigned expression portrait (gallery image pinned to the personality). */
export interface ExpressionCandidate {
  expression_key: string;
  image_id: string;
}

/**
 * Decoded shape of `Job.progress` for expression candidate runs
 * (`POST /personality/{id}/expressions/generate-candidates`). `candidates` is present once the
 * job completes.
 */
export interface ExpressionCandidatesProgress {
  mode: 'candidates';
  expressions: string[];
  reference_image_id?: string;
  candidates?: ExpressionCandidate[];
  /** `agent` for a run an agent started with generate_expressions, `modal` for the Generate modal's. */
  origin?: 'agent' | 'modal';
  chat_id?: string;
  /** How many leading `expressions` the agent asked for; the rest filled the grid. */
  requested?: number;
}

/** Parses a job's opaque progress string as {@link ExpressionCandidatesProgress}, or null. */
export function parseExpressionCandidatesProgress(progress: string | undefined | null): ExpressionCandidatesProgress | null {
  if (!progress) return null;
  try {
    const parsed = JSON.parse(progress) as Partial<ExpressionCandidatesProgress>;
    if (parsed?.mode !== 'candidates' || !Array.isArray(parsed.expressions)) return null;
    return parsed as ExpressionCandidatesProgress;
  } catch {
    return null;
  }
}

/**
 * An agent's generate_expressions run in a chat (`GET /chat/{chatId}/expression-runs`). The chat
 * shows a candidates card for a run no tool call in the thread shows: a turn stopped mid-tool, or
 * before its reply was saved, saves no tool call, but its run carries on.
 */
export interface ChatExpressionRun {
  job_id: string;
  status: 'pending' | 'processing' | 'complete';
  personality_id: string;
  personality_name?: string;
  /** The portraits once the run is complete; empty before. */
  candidates: { candidate_id: string; expression: string }[];
  created_at: string;
}


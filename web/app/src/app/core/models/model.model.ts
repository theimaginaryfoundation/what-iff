import { ReasoningSupport } from './turn-settings.model';

export interface Model {
  id: string;
  name: string;
  display_name: string;
  description: string;
  /** Provider backend for this model (e.g. openai, anthropic). */
  provider?: string;
  tool_support: boolean;
  /**
   * Whether the model accepts image input. Optional for rollout safety; absence
   * is treated as vision-capable so no icon shows until the backend says otherwise.
   */
  vision_support?: boolean;
  /**
   * Credits consumed per billing increment (≈ 15k input tokens for chat).
   * Optional so older backend responses remain safe during a rollout.
   * The backend schema has a non-zero default, so absence means "not yet returned".
   */
  base_credits_per_slab?: number;
  /** Credits per 1,000 characters a speech model reads aloud, where a meter bills (ADR 0x052). */
  credits_per_1k_chars?: number;
  /** Credits per minute a transcription model transcribes, where a meter bills. */
  credits_per_minute?: number;
  /**
   * Billing grade: 'low', 'medium', 'high' or 'ultra'. The API sends it only
   * where the deployment bills by tier, so it is absent otherwise.
   */
  subscription_tier?: string;
  /** The account's plan does not include this model (ADR 0x062): show it, but it can't be used. */
  locked?: boolean;
  /**
   * How the model takes a reasoning effort (ADR 0x026). Optional for rollout safety; absence is
   * treated as `none` (no control shown).
   */
  reasoning_support?: ReasoningSupport;
  /** Admin-only: an override of `reasoning_support` (which then equals it); null derives it from the provider and model. */
  reasoning_support_override?: ReasoningSupport | null;
  /** The account's provider connection the model was enabled on (ADR 0x027); absent for the deployment's own models. */
  connection_id?: string;
  /** That connection's name, as the account named it; absent where connection_id is. */
  connection_name?: string;
  /** What the model does (ADR 0x052). Chat lists only ever carry chat models; absent reads as chat. */
  kind?: ModelKind;
  /** The voices a speech model offers; absent for other kinds. */
  speech_voices?: SpeechVoice[];
  /** Whether a speech model takes a style instruction. */
  speech_style?: boolean;
  /** All the voices a known speech model has, so one narrowed away can be offered again. */
  available_voices?: SpeechVoice[];
}

/** What a model does (ADR 0x052): chat, a voice (speech), or dictation (transcription). */
export type ModelKind = 'chat' | 'speech' | 'transcription';

/** One base voice a speech model offers: the provider's id, and the name people see. */
export interface SpeechVoice {
  id: string;
  name: string;
}

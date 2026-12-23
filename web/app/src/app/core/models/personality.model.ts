import { ContextDepth } from './context-depth.model';
import { PersonalityVoice } from './speech.model';
import { AgentLoop, ReasoningEffort } from './turn-settings.model';

export interface Personality {
  id: string;
  name: string;
  system_prompt: string;
  scratchpad?: string;
  scratchpad_history?: string[];
  /** @deprecated Ignored by the server; column retained for compatibility. */
  archival_model?: string;
  scratchpad_update_prompt?: string;
  /** @deprecated Ignored by the server; column retained for compatibility. */
  memory_search_prompt?: string;
  /** @deprecated Ignored by the server; column retained for compatibility. */
  memory_write_prompt?: string;
  auto_pin_memories: boolean;
  /** UUIDs of moods attached to this personality as available moods. */
  mood_ids?: string[];
  /** Image gallery file attachment ID used as the personality's portrait. */
  cover_image_id: string | null;
  /** Read-only authenticated URL for the cover image. */
  cover_image_url: string | null;
  /** Optional custom accent color for this personality. */
  accent_color?: string | null;
  /** Optional normalized portrait focus circle for circular thumbnails. */
  thumbnail_circle?: PersonalityThumbnailCircle | null;
  /** When false, expression frames are hidden in chat and expression picking is skipped. */
  expressions_enabled: boolean;
  /** Preferred image generation style (e.g. 'auto', 'anime', 'none'). */
  image_style: string;
  /** The personality's voice (ADR 0x052); absent for none. Set on its own route, never by a personality save. */
  voice?: PersonalityVoice | null;
  /**
   * The model this personality's background work runs on, over the account's choices (ADR 0x027);
   * absent to follow them. Set on its own route, never by a personality save.
   */
  background_model_id?: string | null;
  /**
   * Reasoning effort for this personality's threads that set none of their own, over the account
   * default (ADR 0x026). Read at each turn, so a change applies to existing threads; not used in
   * sandboxed threads.
   */
  reasoning_effort?: ReasoningEffort | null;
  /** Agent loop for this personality's threads that set none of their own, like `reasoning_effort`. */
  agent_loop?: AgentLoop | null;
  /**
   * Context depth for this personality's threads that set none of their own (ADR 0x056); null is
   * Standard. Read at each turn; not used in sandboxed threads.
   */
  context_depth?: ContextDepth | null;
  created_at: string;
  updated_at: string;
  stats: PersonalityUsageStats;
}

export interface PersonalityPromptChange {
  id: string;
  user_id: string;
  personality_id: string;
  old_prompt: string;
  new_prompt: string;
  action: 'edit' | 'revert';
  reverted_change_id?: string | null;
  created_at: string;
}

export interface PersonalityThumbnailCircle {
  cx: number;
  cy: number;
  r: number;
}

export interface PersonalityUsageStats {
  chat_count: number;
  last_used_at: string | null;
}

export interface PersonalityExpression {
  expression_key: string;
  /** Short display text and optional when-to-use hint for picker + continuity (max 80 chars server-side). */
  label: string | null;
  image_id: string | null;
  image_url: string | null;
  created_at: string;
  updated_at: string;
}

export interface UpdatePersonalityExpressionRequest {
  image_id?: string | null;
  label?: string | null;
}

export interface PromptDefaults {
  scratchpad_update_prompt: string;
  memory_query_prompt: string;
  memory_extraction_prompt: string;
}

export interface PersonalityFilters {
  name?: string;
  query?: string;
  min_date?: string;
  max_date?: string;
  personality_ids?: string[];
}

export interface CreatePersonalityRequest {
  name: string;
  system_prompt: string;
  /** Optional cover image gallery file attachment ID owned by the user. */
  cover_image_id?: string | null;
  /** Optional custom accent color in hex format. */
  accent_color?: string | null;
  /** Optional normalized portrait focus circle for thumbnails. */
  thumbnail_circle?: PersonalityThumbnailCircle | null;
}

export interface UpdatePersonalityRequest {
  name: string;
  /** Omit to keep the stored prompt; send it only from a form that edited it. */
  system_prompt?: string;
  /** Omit to keep the stored scratchpad, which agents and jobs also write; an empty string clears it. */
  scratchpad?: string;
  /** @deprecated Ignored by the server. */
  archival_model?: string;
  scratchpad_update_prompt?: string;
  /** @deprecated Ignored by the server. */
  memory_search_prompt?: string;
  /** @deprecated Ignored by the server. */
  memory_write_prompt?: string;
  auto_pin_memories?: boolean;
  /** Send a UUID to set, null to clear. PUT semantics: omitting will clear the cover. */
  cover_image_id?: string | null;
  /** Optional custom accent color in hex format. */
  accent_color?: string | null;
  /** Optional normalized portrait focus circle for thumbnails. */
  thumbnail_circle?: PersonalityThumbnailCircle | null;
  /** When false, expression picking is skipped and expression frames are hidden in chat. */
  expressions_enabled?: boolean;
  /** Preferred image generation style. */
  image_style?: string;
  /** Omit to keep it (unlike most fields here); null clears it (back to the account default). */
  reasoning_effort?: ReasoningEffort | null;
  /** Omit to keep it (unlike most fields here); null clears it (back to the account default). */
  agent_loop?: AgentLoop | null;
  /** Omit to keep it (unlike most fields here); null clears it (back to Standard). */
  context_depth?: ContextDepth | null;
}

/**
 * Builds a full PUT body from a saved personality plus the fields being changed. The update
 * endpoint has PUT semantics, so any field left out is cleared (the cover image, accent color and
 * thumbnail circle included); always start from this rather than listing fields by hand. The turn
 * settings, the system prompt and the scratchpad are the exception: the server keeps them when
 * omitted, so they are sent only when an override names them. A turn setting this client does not
 * know is then never written back, and flipping a switch can't undo notes an agent wrote since the
 * page loaded.
 */
export function buildPersonalityUpdateRequest(
  personality: Personality,
  overrides: Partial<UpdatePersonalityRequest> = {},
): UpdatePersonalityRequest {
  return {
    name: personality.name,
    auto_pin_memories: personality.auto_pin_memories,
    cover_image_id: personality.cover_image_id,
    accent_color: personality.accent_color,
    thumbnail_circle: personality.thumbnail_circle,
    scratchpad_update_prompt: personality.scratchpad_update_prompt,
    archival_model: personality.archival_model,
    memory_search_prompt: personality.memory_search_prompt,
    memory_write_prompt: personality.memory_write_prompt,
    expressions_enabled: personality.expressions_enabled,
    image_style: personality.image_style,
    ...overrides,
  };
}

/** A character-book entry the importer could not flatten into the prompt; upload it as a file. */
export interface PersonalityCardLoreFile {
  name: string;
  file_name: string;
  keys: string[];
  content: string;
}

/** Response of importing a SillyTavern character card. */
export interface PersonalityCardImportResult {
  personality: Personality;
  lore_files: PersonalityCardLoreFile[];
  warnings: string[];
}

export interface PaginatedPersonalityResponse {
  results: Personality[];
  total_count: number;
  page: number;
}

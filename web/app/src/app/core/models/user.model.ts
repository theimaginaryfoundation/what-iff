import { AgentLoop, AgentLoopUpdate, ReasoningEffort, ReasoningEffortUpdate } from './turn-settings.model';

export interface UserRegisterRequest {
  username: string;
  email: string;
  password: string;
  first_name?: string;
  last_name?: string;
  // Optional: set when the user accepts terms of service.
  terms_accepted?: boolean;
}

export interface UserLoginRequest {
  username: string;
  password: string;
}

export interface UserResponse {
  id: string;
  username: string;
  email: string;
  first_name?: string;
  last_name?: string;
  timezone?: string;
  /** Timezone the user's browser last reported; jobs that follow the user run in it. */
  current_timezone?: string;
  /** Set (ISO time) while following the user's timezone is paused because their devices disagreed. */
  timezone_following_paused_at?: string | null;
  theme?: 'light' | 'dark' | 'system';
  created_at: string;
  updated_at: string;
  /** Set while the account is scheduled for deletion and locked; only the restore screen works. */
  deletion_scheduled_for?: string;
  /** False when an identity provider manages the account's sign-in: its email cannot be changed here. */
  has_password?: boolean;
}

export interface LoginResponse {
  access_token: string;
  refresh_token: string;
  user: UserResponse;
}

export interface RefreshTokenRequest {
  refresh_token: string;
}

export interface RefreshTokenResponse {
  access_token: string;
  refresh_token: string;
}

export interface UpdateUserRequest {
  email?: string;
  /** Left out, a name is kept; empty, it is cleared. */
  first_name?: string;
  last_name?: string;
  timezone?: string;
  /** Needed only when `email` changes. */
  current_password?: string;
}

export interface UpdatePasswordRequest {
  current_password: string;
  new_password: string;
}

/** A password change ends the account's session; the tokens, when present, are a new one for this browser. */
export interface UpdatePasswordResponse {
  message: string;
  access_token?: string;
  refresh_token?: string;
}

export interface UsageStats {
  chats: number;
  messages: number;
  input_tokens: number;
  output_tokens: number;
}

export type UsagePeriod = 'day' | 'week' | 'month';

export interface UserPreferences {
  id?: string;
  user_id: string;
  default_model_id: string;
  default_personality_id?: string;
  theme?: 'light' | 'dark' | 'system';
  /**
   * Model IDs starred in the model picker. User-global, not per-personality.
   *
   * Always present on a response. On update the field is optional and means
   * "leave the stored list alone" when omitted; when present the array replaces
   * the list wholesale, so send the full set and use `[]` to clear all favorites.
   */
  favorite_model_ids?: string[];
  /**
   * The vendor the generate_image tool and image ritual call. Always present on a
   * response (`openai` when never chosen); omitted on update leaves it unchanged.
   */
  image_generation_provider?: ImageGenerationProvider;
  /** Read-only: the image vendors this deployment has keys for, in display order. */
  image_generation_providers?: ImageGenerationProvider[];
  /**
   * Read-only: the starter (guide) personality new-account onboarding installed, which the app
   * opens the first chat with. Null/absent when none was installed; it may since have been deleted.
   */
  starter_personality_id?: string | null;
  /**
   * Account-default reasoning effort (ADR 0x026): used at each turn whose job, mode, thread and
   * personality set none (never in a sandboxed thread). Null when not set (the model's default).
   */
  reasoning_effort?: ReasoningEffort | null;
  /** Account-default agent loop, used like `reasoning_effort`. Null when not set (standard). */
  agent_loop?: AgentLoop | null;
  /**
   * Opt-in to the agentic memory extraction loop at checkpoints (ADR 0x058). Always present on a
   * response (false by default); omitted on update leaves it unchanged.
   */
  experimental_memory_extraction_loop?: boolean;
}

/**
 * Body of `PUT /user/preferences`. The turn settings are preserved when absent or null, and an
 * empty string clears them.
 */
export interface UserPreferencesUpdateRequest extends Omit<UserPreferences, 'reasoning_effort' | 'agent_loop'> {
  reasoning_effort?: ReasoningEffortUpdate | null;
  agent_loop?: AgentLoopUpdate | null;
}

export type ImageGenerationProvider = 'openai' | 'google' | 'zai' | 'qwen';

/** Display names for the image vendors, naming the model each one uses. */
export const IMAGE_GENERATION_PROVIDER_LABELS: Record<ImageGenerationProvider, string> = {
  openai: 'OpenAI (GPT Image)',
  google: 'Google (Gemini image)',
  zai: 'Z.ai (GLM-Image)',
  qwen: 'Qwen (Qwen-Image)',
};

/** The API's answer to a browser timezone report (ADR 0x054). */
export interface CurrentTimezoneReport {
  current_timezone?: string;
  /** Set while following is paused; the report was not applied. */
  timezone_following_paused_at?: string | null;
  /** True when this report is the one that paused following. */
  paused_now?: boolean;
}

/** The image vendors a person can choose between, labelled: the ones this deployment has keys for. */
export function imageGenerationProviderOptions(
  preferences: UserPreferences | null | undefined,
): { id: ImageGenerationProvider; label: string }[] {
  return (preferences?.image_generation_providers ?? []).map(id => ({ id, label: IMAGE_GENERATION_PROVIDER_LABELS[id] ?? id }));
}

/** The vendor images actually use: the stored pick when it is offered, else the first offered (the server's fallback). */
export function effectiveImageGenerationProvider(preferences: UserPreferences | null | undefined): ImageGenerationProvider | '' {
  const offered = preferences?.image_generation_providers ?? [];
  const chosen = preferences?.image_generation_provider;
  return chosen && offered.includes(chosen) ? chosen : (offered[0] ?? '');
}

/** The image vendors that can edit images and take masks and reference images (ADR 0x047). */
export const IMAGE_EDITING_PROVIDERS: readonly ImageGenerationProvider[] = ['openai', 'google'];

/**
 * Why the agent will not be able to use markup, or null when it will: images are not set up, or the
 * vendor images use cannot edit. Requests never move to another vendor, so the person is told here.
 */
export function imageEditingUnavailableReason(preferences: UserPreferences | null | undefined): string | null {
  if (!preferences) return null;
  const provider = effectiveImageGenerationProvider(preferences);
  if (!provider) return 'Image generation is not set up here, so the agent cannot redraw from your markup.';
  if (IMAGE_EDITING_PROVIDERS.includes(provider)) return null;
  const name = IMAGE_GENERATION_PROVIDER_LABELS[provider] ?? provider;
  return `Your image generation provider, ${name}, cannot edit images, so the agent cannot redraw from this markup. Choose OpenAI or Google under Settings → Image generation to use it.`;
}

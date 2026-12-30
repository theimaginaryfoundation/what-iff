import type { Model } from '../../../../core/models/model.model';
import type { ProviderAccess } from '../../../../core/models/provider-key.model';
import type { UserPreferences, UserResponse } from '../../../../core/models/user.model';
import type { UtilityModels } from '../../../../core/models/utility-model.model';
import { PERSONALITIES } from '../cast';
import { SampleRoute, ago } from '../sample-route';
import { VOICES } from './personalities.data';

/**
 * The models to choose from. Named after real families, without version numbers, so they stay
 * recognizable and do not go out of date.
 */
const model = (id: string, name: string, provider: string, description: string, extra: Partial<Model> = {}): Model => ({
  id: `sample-${id}`,
  name: id,
  display_name: name,
  description,
  provider,
  tool_support: true,
  vision_support: true,
  reasoning_support: 'optional',
  ...extra,
});

export const MODELS: Model[] = [
  model('claude-haiku', 'Claude Haiku', 'anthropic', 'Small and quick'),
  model('claude-sonnet', 'Claude Sonnet', 'anthropic', 'A good all-rounder'),
  model('claude-opus', 'Claude Opus', 'anthropic', 'Large, for hard problems'),
  model('gpt-mini', 'GPT mini', 'openai', 'Small and quick'),
  model('gpt', 'GPT', 'openai', 'Large, for hard problems'),
  model('gemini-flash', 'Gemini Flash', 'google', 'Small and quick'),
];
/** What Robin uses every day, and what the lesson on models points at. */
export const EVERYDAY_MODEL = MODELS[0];
/** What the Deep work mode brings along. */
export const STRONG_MODEL = MODELS[1];

const user: UserResponse = {
  id: 'sample-robin',
  username: 'robin',
  email: 'robin@example.com',
  first_name: 'Robin',
  // No theme: a visit keeps the look the person has.
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  current_timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
  created_at: ago(120),
  updated_at: ago(2),
};

const preferences: UserPreferences = {
  user_id: user.id,
  default_model_id: EVERYDAY_MODEL.id,
  default_personality_id: PERSONALITIES.juno,
  favorite_model_ids: [EVERYDAY_MODEL.id, 'sample-gpt'],
  image_generation_provider: 'openai',
  image_generation_providers: ['openai', 'google'],
  reasoning_effort: null,
  agent_loop: null,
  experimental_memory_extraction_loop: false,
};

const providers: ProviderAccess = {
  keys_from: 'deployment',
  providers: ['openai', 'anthropic', 'google'],
  connections: 0,
  custom_addresses: false,
};

const utilityModels: UtilityModels = { accounts_choose: false, roles: [] };

/** The signed-in account and everything set once for all of it. */
export const ACCOUNT_ROUTES: readonly SampleRoute[] = [
  ['GET /user/profile', () => user],
  ['PUT /user/profile', ({ body }) => Object.assign(user, body)],
  ['PUT /user/current-timezone', () => user],
  ['GET /user/preferences', () => preferences],
  ['PUT /user/preferences', ({ body }) => Object.assign(preferences, body)],
  ['GET /model', ({ query }) => ({ speech: VOICES, transcription: [] })[query.get('kind') ?? ''] ?? MODELS],
  ['GET /provider-access', () => providers],
  ['GET /utility-models', () => utilityModels],
  ['GET /speech/dictation', () => ({ available: false, code: 'utility_model_not_set' })],
  ['GET /speech/chats/:id/pending', () => []],
];

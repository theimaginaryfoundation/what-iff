import createClient from 'openapi-fetch';
import type { components, paths } from './schema.d.ts';

export type Personality = components['schemas']['Personality'];
export type Chat = components['schemas']['Chat'];
export type ChatGroup = components['schemas']['ChatGroup'];
export type ChatMessage = components['schemas']['ChatMessage'];
export type ChatMessageResponse = components['schemas']['ChatMessageResponse'];
export type Memory = components['schemas']['Memory'];
export type MemoryCreateRequest = components['schemas']['MemoryCreateRequest'];
export type MemoryBatchCreateResponse = components['schemas']['MemoryBatchCreateResponse'];
export type Ritual = components['schemas']['Ritual'];
export type WebhookToken = components['schemas']['WebhookToken'];
export type CreateWebhookTokenResponse = components['schemas']['CreateWebhookTokenResponse'];
export type AgentJob = components['schemas']['AgentJob'];
export type AgentJobSchedulePreview = components['schemas']['AgentJobSchedulePreview'];
export type Job = components['schemas']['Job'];
export type RefreshTokenResponse = components['schemas']['RefreshTokenResponse'];
export type Model = components['schemas']['Model'];
export type PersonalityExpression = components['schemas']['PersonalityExpression'];
export type FileAttachment = components['schemas']['FileAttachment'];
export type ChatContext = components['schemas']['ChatContext'];
export type SearchResponse = components['schemas']['SearchResponse'];

/**
 * Hand-written wrapper around the generated OpenAPI types. This is the only
 * file the e2e suite talks HTTP through — see e2e/sdk/README.md.
 */
/**
 * Read per call, not once at module load. Configs publish
 * `E2E_API_BASE_URL` onto `process.env` while they evaluate (see
 * playwright.config.mock-llm.api.ts), and a module-level
 * constant would capture whatever was set at *import* time. That happens to be
 * correct today only because configs are evaluated before test files import
 * this module — a load-order coincidence, not a guarantee, and exactly the
 * kind that breaks silently later.
 */
function apiBaseUrl(): string {
  return process.env['E2E_API_BASE_URL'] ?? 'http://localhost:8080/api';
}

export type ApiClient = ReturnType<typeof createClient<paths>>;

/**
 * Builds a typed client against the backend. Pass a bearer token to have it
 * injected on every request; omit it for unauthenticated calls (register,
 * login).
 */
export function createApiClient(token?: string): ApiClient {
  return createClient<paths>({
    baseUrl: apiBaseUrl(),
    headers: token ? { Authorization: `Bearer ${token}` } : undefined,
  });
}

export interface RegisterUserInput {
  username: string;
  email: string;
  password: string;
  termsAccepted?: boolean;
}

export interface LoginResult {
  accessToken: string;
  refreshToken: string;
}

/** Registers a new user and returns the tokens issued for the new account. */
export async function registerUser(client: ApiClient, user: RegisterUserInput): Promise<LoginResult> {
  const { data, error, response } = await client.POST('/user/register', {
    body: {
      username: user.username,
      email: user.email,
      password: user.password,
      terms_accepted: user.termsAccepted ?? true,
    },
  });
  if (error || !data) {
    // Status only: the request body held a password, and auth error responses
    // are the ones most likely to echo it back. See `safeDetail`.
    throw new ApiError(`register failed: ${response.status}`, response.status);
  }
  if (!data.access_token || !data.refresh_token) {
    throw new Error('register response missing tokens');
  }
  return { accessToken: data.access_token, refreshToken: data.refresh_token };
}

/** Logs in and returns the access/refresh tokens. Does not require an authenticated client. */
export async function loginUser(client: ApiClient, credentials: { username: string; password: string }): Promise<LoginResult> {
  const { data, error, response } = await client.POST('/user/login', {
    body: credentials,
  });
  if (error || !data) {
    // Status only — same reasoning as `registerUser`.
    throw new ApiError(`login failed: ${response.status}`, response.status);
  }
  if (!data.access_token || !data.refresh_token) {
    throw new Error('login response missing tokens');
  }
  return { accessToken: data.access_token, refreshToken: data.refresh_token };
}

/** Exchanges a refresh token for a new access/refresh token pair. Does not require an authenticated client. */
export async function refreshToken(client: ApiClient, refreshTokenValue: string): Promise<LoginResult> {
  const { data, error, response } = await client.POST('/user/refresh', {
    body: { refresh_token: refreshTokenValue },
  });
  if (error || !data) {
    // Status only — same reasoning as `registerUser`.
    throw new ApiError(`refresh failed: ${response.status}`, response.status);
  }
  if (!data.access_token || !data.refresh_token) {
    throw new Error('refresh response missing tokens');
  }
  return { accessToken: data.access_token, refreshToken: data.refresh_token };
}

/** Permanently deletes the account of the client's own authenticated user. */
export async function deleteUser(client: ApiClient): Promise<void> {
  const { error, response } = await client.DELETE('/user/delete', {});
  if (error) {
    // Status only — account endpoints get the same treatment as auth.
    throw new ApiError(`delete user failed: ${response.status}`, response.status);
  }
}

/** Where the account's provider keys come from, and which providers it has a key for. */
export async function getProviderAccess(client: ApiClient): Promise<{ keys_from: 'deployment' | 'account'; providers: string[] }> {
  const { data, error, response } = await client.GET('/provider-access', {});
  if (error || !data) {
    throw new ApiError(`provider access failed: ${response.status}`, response.status);
  }
  return data;
}

/** Stores the account's key for a provider; currentPassword confirms the change. */
export async function setProviderKey(
  client: ApiClient,
  provider: 'openai' | 'anthropic' | 'zai' | 'google' | 'mistral' | 'deepseek' | 'qwen' | 'xiaomi' | 'meta',
  key: string,
  currentPassword: string,
): Promise<void> {
  const { error, response } = await client.PUT('/provider-keys/{provider}', {
    params: { path: { provider } },
    body: { key, current_password: currentPassword },
  });
  if (error) {
    // Status only: the request body held a key and a password.
    throw new ApiError(`set provider key failed: ${response.status}`, response.status);
  }
}

/** Thrown by `fail`; carries the HTTP status so callers can branch on it (e.g. treat 404 as already-gone). */
export class ApiError extends Error {
  constructor(
    message: string,
    public readonly status: number,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

const MAX_DETAIL_LENGTH = 200;

/**
 * Reduces a backend error body to a short, known-safe string for the thrown
 * message. Only the top-level `error`/`message`/`code` fields are read, and
 * only when they are strings — the body itself is never serialised, because
 * these messages land in Playwright output, traces, and CI logs, where an
 * echoed request payload (credentials, tokens) would then be durable. Callers
 * that need the full body should inspect the response themselves.
 */
function safeDetail(error: unknown): string {
  if (typeof error === 'string') {
    return error.slice(0, MAX_DETAIL_LENGTH);
  }
  if (error && typeof error === 'object') {
    for (const key of ['error', 'message', 'code'] as const) {
      const value = (error as Record<string, unknown>)[key];
      if (typeof value === 'string' && value) {
        return value.slice(0, MAX_DETAIL_LENGTH);
      }
    }
  }
  return '';
}

/**
 * Throws when a call came back non-2xx. Keeps the helpers below to "typed
 * call + fail loudly" with no business logic of their own.
 */
function fail(what: string, status: number, error: unknown): never {
  const detail = safeDetail(error);
  throw new ApiError(`${what} failed: ${status}${detail ? ` ${detail}` : ''}`, status);
}

// --- Models ----------------------------------------------------------------

/** Lists the models a user may select for a chat. Returns a bare array, not a paginated envelope. */
export async function listModels(client: ApiClient): Promise<Model[]> {
  const { data, error, response } = await client.GET('/model', {});
  if (error || !data) {
    fail('list models', response.status, error);
  }
  return data;
}

// --- Background models -----------------------------------------------------

/** The account's default chat model, or the nil UUID when it has none. */
export async function getDefaultModelId(client: ApiClient): Promise<string> {
  const { data, error, response } = await client.GET('/user/preferences', {});
  if (error || !data) {
    fail('get preferences', response.status, error);
  }
  return data.default_model_id;
}

/** Every background role's choices: the account's and the deployment's. */
export async function getUtilityModels(client: ApiClient): Promise<components['schemas']['UtilityModels']> {
  const { data, error, response } = await client.GET('/utility-models', {});
  if (error || !data) {
    fail('get utility models', response.status, error);
  }
  return data;
}

/** Chooses the account's model for a background role. */
export async function chooseUtilityModel(client: ApiClient, role: components['schemas']['UtilityRole'], modelId: string): Promise<void> {
  const { error, response } = await client.PUT('/utility-models/{role}', { params: { path: { role } }, body: { model_id: modelId } });
  if (error) {
    fail('choose utility model', response.status, error);
  }
}

// --- Personalities ---------------------------------------------------------

export interface CreatePersonalityInput {
  name: string;
  systemPrompt: string;
}

/** Creates a personality. */
export async function createPersonality(client: ApiClient, input: CreatePersonalityInput): Promise<Personality> {
  const { data, error, response } = await client.POST('/personality', {
    body: {
      name: input.name,
      system_prompt: input.systemPrompt,
    },
  });
  if (error || !data) {
    fail('create personality', response.status, error);
  }
  return data;
}

export interface ListPersonalitiesParams {
  page?: number;
  limit?: number;
  name?: string;
  query?: string;
  /**
   * Comma-separated personality IDs, spelled exactly as the endpoint takes
   * them — this is a filter on the list, not a batch-get, and malformed
   * UUIDs come back 400 rather than being skipped.
   */
  personality_ids?: string;
}

export interface PersonalityPage {
  results: Personality[];
  /** Total matching personalities, ignoring pagination. */
  totalCount: number;
}

/**
 * Lists the authenticated user's personalities with the pagination envelope
 * intact. Callers that assert on how many personalities a filter matched
 * need `totalCount`; everything else wants `listPersonalities` below.
 */
export async function listPersonalitiesPage(client: ApiClient, params: ListPersonalitiesParams = {}): Promise<PersonalityPage> {
  const { data, error, response } = await client.GET('/personality', { params: { query: params } });
  if (error || !data) {
    fail('list personalities', response.status, error);
  }
  return { results: data.results ?? [], totalCount: data.total_count ?? 0 };
}

/** Lists the authenticated user's personalities. */
export async function listPersonalities(client: ApiClient, params: ListPersonalitiesParams = {}): Promise<Personality[]> {
  return (await listPersonalitiesPage(client, params)).results;
}

/** Fetches a single personality by ID. */
export async function getPersonality(client: ApiClient, id: string): Promise<Personality> {
  const { data, error, response } = await client.GET('/personality/{id}', { params: { path: { id } } });
  if (error || !data) {
    fail('get personality', response.status, error);
  }
  return data;
}

export interface UpdatePersonalityInput {
  name: string;
  systemPrompt: string;
  /**
   * Gallery image to use as the cover portrait. `null` clears it — which is
   * why this is spelled as an explicit optional-or-null rather than being
   * omitted, since omitting it is how you leave the cover alone.
   */
  coverImageId?: string | null;
}

/**
 * Replaces a personality. PUT, not PATCH: apart from a few fields the API keeps
 * when omitted (`system_prompt` and `scratchpad` among them), callers pass the
 * values they want to keep.
 */
export async function updatePersonality(client: ApiClient, id: string, input: UpdatePersonalityInput): Promise<Personality> {
  const { data, error, response } = await client.PUT('/personality/{id}', {
    params: { path: { id } },
    body: {
      name: input.name,
      system_prompt: input.systemPrompt,
      cover_image_id: input.coverImageId,
    },
  });
  if (error || !data) {
    fail('update personality', response.status, error);
  }
  return data;
}

// --- Personality expressions -----------------------------------------------

/** Lists a personality's user-defined expression slots. Returns a bare array. */
export async function listPersonalityExpressions(client: ApiClient, personalityId: string): Promise<PersonalityExpression[]> {
  const { data, error, response } = await client.GET('/personality/{id}/expressions', {
    params: { path: { id: personalityId } },
  });
  if (error || !data) {
    fail('list personality expressions', response.status, error);
  }
  return data;
}

export interface UpsertPersonalityExpressionInput {
  /** Gallery image to assign; `null` clears it, omitted leaves it unchanged. */
  imageId?: string | null;
  /** Label to set; `null` clears it, omitted leaves it unchanged. */
  label?: string | null;
}

/** Creates or updates one expression slot. Upsert: the same call makes a new key or edits an existing one. */
export async function upsertPersonalityExpression(
  client: ApiClient,
  personalityId: string,
  expressionKey: string,
  input: UpsertPersonalityExpressionInput,
): Promise<PersonalityExpression> {
  const { data, error, response } = await client.PUT('/personality/{id}/expressions/{expression_key}', {
    params: { path: { id: personalityId, expression_key: expressionKey } },
    body: { image_id: input.imageId, label: input.label },
  });
  if (error || !data) {
    fail('upsert personality expression', response.status, error);
  }
  return data;
}

/** Removes one expression slot from a personality. */
export async function deletePersonalityExpression(client: ApiClient, personalityId: string, expressionKey: string): Promise<void> {
  const { error, response } = await client.DELETE('/personality/{id}/expressions/{expression_key}', {
    params: { path: { id: personalityId, expression_key: expressionKey } },
  });
  if (error) {
    fail('delete personality expression', response.status, error);
  }
}

export interface UploadFileInput {
  filename: string;
  contentType: string;
  bytes: Uint8Array;
}

/**
 * Uploads a file attachment to a personality as `multipart/form-data`.
 *
 * `body` is a placeholder: the generated types model the binary field as a
 * string, and `bodySerializer` throws it away and builds the real FormData.
 * Going through the typed client anyway keeps the bearer token in one place
 * — a hand-rolled `fetch` here would have to re-plumb auth.
 */
export async function uploadPersonalityAttachment(
  client: ApiClient,
  personalityId: string,
  file: UploadFileInput,
): Promise<FileAttachment> {
  const { data, error, response } = await client.POST('/personality/{id}/file-attachment', {
    params: { path: { id: personalityId } },
    body: { attachment: file.filename },
    bodySerializer: () => {
      const form = new FormData();
      form.append('attachment', new Blob([new Uint8Array(file.bytes).buffer], { type: file.contentType }), file.filename);
      return form;
    },
  });
  if (error || !data) {
    fail('upload personality attachment', response.status, error);
  }
  return data;
}

/**
 * Lists the caller's file attachments, newest page first.
 *
 * `GET /file-attachment` was absent from the generated types until the path
 * item it lives under was un-nested in openapi.yaml, which is why this helper
 * is newer than the endpoint.
 */
export async function listFileAttachments(client: ApiClient, query: { page?: number; limit?: number } = {}): Promise<FileAttachment[]> {
  const { data, error, response } = await client.GET('/file-attachment', { params: { query } });
  if (error || !data) {
    fail('list file attachments', response.status, error);
  }
  return data.results ?? [];
}

/** Deletes a file attachment, and the vendor-side file with it. */
export async function deleteFileAttachment(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/file-attachment/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete file attachment', response.status, error);
  }
}

/** Deletes a personality by ID. */
export async function deletePersonality(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/personality/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete personality', response.status, error);
  }
}

// --- Chats / threads -------------------------------------------------------

export interface CreateChatInput {
  name: string;
  personalityId?: string;
  modelId?: string;
  tags?: string[];
  isFavorite?: boolean;
  /** `sandbox` starts the thread sandboxed on its own. A thread in a shared sandbox needs only `groupId`. */
  contextScope?: Chat['context_scope'];
  /** The folder or shared sandbox to start the thread in. */
  groupId?: string;
}

/** Creates a chat thread. */
export async function createChat(client: ApiClient, input: CreateChatInput): Promise<Chat> {
  const { data, error, response } = await client.POST('/chat', {
    body: {
      name: input.name,
      personality_id: input.personalityId,
      model_id: input.modelId,
      tags: input.tags,
      is_favorite: input.isFavorite,
      context_scope: input.contextScope,
      group_id: input.groupId,
    },
  });
  if (error || !data) {
    fail('create chat', response.status, error);
  }
  return data;
}

export interface ListChatsParams {
  page?: number;
  limit?: number;
  name?: string;
  search?: string;
  tag?: string;
  isFavorite?: boolean;
  /**
   * `true` returns *only* archived threads; omitting it returns only active
   * ones. There is no value that returns both — which matters for the import
   * specs, because `POST /chat/import` creates every thread archived, so a
   * default `listChats()` never sees an imported thread at all.
   */
  archived?: boolean;
}

/**
 * Lists the authenticated user's chats.
 *
 * Note the endpoint's default `limit` is 10, not "all" — a caller counting
 * threads it seeded must pass a `limit` above that count or page through,
 * or it will assert against a truncated first page.
 */
export async function listChats(client: ApiClient, params: ListChatsParams = {}): Promise<Chat[]> {
  const { data, error, response } = await client.GET('/chat', {
    params: {
      query: {
        page: params.page,
        limit: params.limit,
        name: params.name,
        search: params.search,
        tag: params.tag,
        is_favorite: params.isFavorite,
        archived: params.archived,
      },
    },
  });
  if (error || !data) {
    fail('list chats', response.status, error);
  }
  return data.results ?? [];
}

/**
 * Every archived thread the caller owns, following pagination to the end.
 *
 * The import specs need a complete list to assert "exactly these five titles,
 * each once" — a single capped page cannot distinguish "the sixth thread was
 * never created" from "the sixth thread is on page two".
 */
export async function listAllArchivedChats(client: ApiClient): Promise<Chat[]> {
  const PAGE_SIZE = 100; // the endpoint's documented maximum
  const all: Chat[] = [];
  for (let page = 1; ; page++) {
    const batch = await listChats(client, { archived: true, page, limit: PAGE_SIZE });
    all.push(...batch);
    if (batch.length < PAGE_SIZE) {
      return all;
    }
  }
}

/** Fetches a single chat thread by ID. */
export async function getChat(client: ApiClient, id: string): Promise<Chat> {
  const { data, error, response } = await client.GET('/chat/{id}', { params: { path: { id } } });
  if (error || !data) {
    fail('get chat', response.status, error);
  }
  return data;
}

export interface UpdateChatInput {
  name?: string;
  tags?: string[];
  isFavorite?: boolean;
  /** PATCH-only: hides the thread from default lists. */
  archived?: boolean;
  /** Reassigns the thread to a different model; the next turn generates with it. */
  modelId?: string;
  /** Reassigns the thread to a different personality. */
  personalityId?: string;
}

/**
 * Partially updates a chat (rename, tag, favorite, archive). Uses PATCH,
 * which is the only verb on this path that accepts `archived`.
 */
export async function updateChat(client: ApiClient, id: string, input: UpdateChatInput): Promise<Chat> {
  const { data, error, response } = await client.PATCH('/chat/{id}', {
    params: { path: { id } },
    body: {
      name: input.name,
      tags: input.tags,
      is_favorite: input.isFavorite,
      archived: input.archived,
      model_id: input.modelId,
      personality_id: input.personalityId,
    },
  });
  if (error || !data) {
    fail('update chat', response.status, error);
  }
  return data;
}

/** Deletes a chat thread by ID. */
export async function deleteChat(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/chat/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete chat', response.status, error);
  }
}

/**
 * Posts a user message to a chat. The backend answers 202 and generates the
 * reply asynchronously — this returns as soon as the message is accepted.
 */
export async function sendChatMessage(client: ApiClient, chatId: string, message: string): Promise<ChatMessageResponse> {
  const { data, error, response } = await client.POST('/chat/{chatId}/chat-message', {
    params: { path: { chatId } },
    body: { message, origin: 'User' },
  });
  if (error || !data) {
    fail('send chat message', response.status, error);
  }
  return data;
}

export interface ListChatMessagesParams {
  page?: number;
  limit?: number;
  origin?: components['schemas']['MessageOrigin'];
  search?: string;
}

/** Lists messages in a chat, paginated. */
export async function listChatMessages(client: ApiClient, chatId: string, params: ListChatMessagesParams = {}): Promise<ChatMessage[]> {
  const { data, error, response } = await client.GET('/chat/{chatId}/chat-message', {
    params: { path: { chatId }, query: params },
  });
  if (error || !data) {
    fail('list chat messages', response.status, error);
  }
  return data.results ?? [];
}

// --- Chat message bookmarks ------------------------------------------------

export type ChatMessageBookmark = components['schemas']['ChatMessageBookmark'];

/** Sets or clears a bookmark on one chat message. Returns the updated message. */
export async function setMessageBookmark(client: ApiClient, chatId: string, messageId: string, bookmarked: boolean): Promise<ChatMessage> {
  const { data, error, response } = await client.PATCH('/chat/{chatId}/chat-message/{messageId}/bookmark', {
    params: { path: { chatId, messageId } },
    body: { bookmarked },
  });
  if (error || !data) {
    fail('set message bookmark', response.status, error);
  }
  return data;
}

/** Lists all bookmarked messages in a chat as lightweight snippets. */
export async function listChatBookmarks(client: ApiClient, chatId: string): Promise<ChatMessageBookmark[]> {
  const { data, error, response } = await client.GET('/chat/{chatId}/bookmarks', {
    params: { path: { chatId } },
  });
  if (error || !data) {
    fail('list chat bookmarks', response.status, error);
  }
  return data;
}

// --- Folders and shared sandboxes --------------------------------------------

/** Creates a folder, or a shared sandbox with `contextScope: 'sandbox'`. */
export async function createChatGroup(
  client: ApiClient,
  name: string,
  contextScope: ChatGroup['context_scope'] = 'account',
): Promise<ChatGroup> {
  const { data, error, response } = await client.POST('/chat-groups', { body: { name, context_scope: contextScope } });
  if (error || !data) {
    fail('create chat group', response.status, error);
  }
  return data;
}

/** Makes a shared sandbox around a sandboxed thread that is on its own. */
export async function createSharedSandboxAround(client: ApiClient, chatId: string, name: string): Promise<ChatGroup> {
  const { data, error, response } = await client.POST('/chat-groups', {
    body: { name, context_scope: 'sandbox', from_chat_id: chatId },
  });
  if (error || !data) {
    fail('create shared sandbox around a chat', response.status, error);
  }
  return data;
}

/** Lists the user's folders and shared sandboxes. */
export async function listChatGroups(client: ApiClient): Promise<ChatGroup[]> {
  const { data, error, response } = await client.GET('/chat-groups');
  if (error || !data) {
    fail('list chat groups', response.status, error);
  }
  return data.results;
}

/** Deletes a folder or shared sandbox; its threads stay. */
export async function deleteChatGroup(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/chat-groups/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete chat group', response.status, error);
  }
}

// --- Chat context ----------------------------------------------------------

/** Reads the scratchpad and checkpoint summary backing a chat session. */
export async function getChatContext(client: ApiClient, chatId: string): Promise<ChatContext> {
  const { data, error, response } = await client.GET('/chat/{id}/context', { params: { path: { id: chatId } } });
  if (error || !data) {
    fail('get chat context', response.status, error);
  }
  return data;
}

/**
 * Overwrites the active scratchpad for the chat's active personality (last write wins). `editedFrom` is the
 * text the edit started from: a sandboxed thread then keeps notes added since, and refuses with 409 when
 * they changed in any other way.
 */
export async function patchChatContext(
  client: ApiClient,
  chatId: string,
  activeScratchpad: string,
  editedFrom?: string,
): Promise<ChatContext> {
  const { data, error, response } = await client.PATCH('/chat/{id}/context', {
    params: { path: { id: chatId } },
    body: { active_scratchpad: activeScratchpad, edited_from: editedFrom },
  });
  if (error || !data) {
    fail('patch chat context', response.status, error);
  }
  return data;
}

// --- Search ------------------------------------------------------------------

export interface SearchParams {
  query: string;
  /** Comma-separated resource types, as the endpoint takes them. Omitted searches all five. */
  types?: string;
  limitPerType?: number;
}

/** Cross-resource command-palette search over chats, personalities, rituals, memories, and gallery images. */
export async function search(client: ApiClient, params: SearchParams): Promise<SearchResponse> {
  const { data, error, response } = await client.GET('/search', {
    params: { query: { query: params.query, types: params.types, limit_per_type: params.limitPerType } },
  });
  if (error || !data) {
    fail('search', response.status, error);
  }
  return data;
}

// --- Jobs --------------------------------------------------------------------

/** Fetches a background job by ID (e.g. the job a chat message spawns to generate its reply). */
export async function getJob(client: ApiClient, id: string): Promise<Job> {
  const { data, error, response } = await client.GET('/job/{id}', { params: { path: { id } } });
  if (error || !data) {
    fail('get job', response.status, error);
  }
  return data;
}

/**
 * `PUT /job/{id}/status` without the throw-on-non-2xx of every other helper
 * here, so a spec can assert on a rejection rather than only on success.
 *
 * `body` is deliberately untyped: the specs that need this helper send
 * statuses the `JobStatus` union does not contain, which is the whole point —
 * a well-typed call could only ever exercise the values the backend already
 * accepts. The generated types are still applied to the path, so a renamed
 * route breaks at build time.
 */
export async function updateJobStatusRaw(
  client: ApiClient,
  jobId: string,
  body: Record<string, unknown>,
): Promise<{ status: number; body: unknown }> {
  const { data, error, response } = await client.PUT('/job/{id}/status', {
    params: { path: { id: jobId } },
    body: body as never,
  });
  return { status: response.status, body: error ?? data };
}

// --- Memories --------------------------------------------------------------

/** Creates a single memory. */
export async function createMemory(client: ApiClient, memory: MemoryCreateRequest): Promise<Memory> {
  const { data, error, response } = await client.POST('/memory', { body: memory });
  if (error || !data) {
    fail('create memory', response.status, error);
  }
  return data;
}

/** Creates several memories in one call. */
export async function createMemoriesBatch(
  client: ApiClient,
  items: MemoryCreateRequest[],
  allOrNone = false,
): Promise<MemoryBatchCreateResponse> {
  const { data, error, response } = await client.POST('/memory/batch', {
    body: { items, all_or_none: allOrNone },
  });
  if (error || !data) {
    fail('create memories batch', response.status, error);
  }
  return data;
}

/** Deletes a memory by ID. */
export async function deleteMemory(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/memory/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete memory', response.status, error);
  }
}

/** Deletes multiple memories in one call. */
export async function deleteMemoriesBatch(
  client: ApiClient,
  ids: string[],
  allOrNone = false,
): Promise<components['schemas']['MemoryBatchDeleteResponse']> {
  const { data, error, response } = await client.POST('/memory/batch/delete', {
    body: { ids, all_or_none: allOrNone },
  });
  if (error || !data) {
    fail('delete memories batch', response.status, error);
  }
  return data;
}

/** Applies the same patch to multiple memories. */
export async function patchMemoriesBatch(
  client: ApiClient,
  ids: string[],
  patch: components['schemas']['MemoryPatchRequest'],
  allOrNone = false,
): Promise<components['schemas']['MemoryBatchPatchResponse']> {
  const { data, error, response } = await client.POST('/memory/batch/patch', {
    body: { ids, patch, all_or_none: allOrNone },
  });
  if (error || !data) {
    fail('patch memories batch', response.status, error);
  }
  return data;
}

export interface ListMemoriesParams {
  page?: number;
  limit?: number;
  chatId?: string;
  level?: components['schemas']['Memory']['level'];
  starred?: boolean;
  query?: string;
  status?: components['schemas']['Memory']['status'];
}

/** Lists the authenticated user's memories, with optional filtering. */
export async function listMemories(client: ApiClient, params: ListMemoriesParams = {}): Promise<Memory[]> {
  const { data, error, response } = await client.GET('/memory', {
    params: {
      query: {
        page: params.page,
        limit: params.limit,
        chat_id: params.chatId,
        level: params.level,
        starred: params.starred,
        query: params.query,
        status: params.status,
      },
    },
  });
  if (error || !data) {
    fail('list memories', response.status, error);
  }
  return data.results ?? [];
}

// --- Rituals (skills) ------------------------------------------------------

export interface CreateRitualInput {
  name: string;
  description: string;
  content: string;
  hotkeys?: string;
  personalityId?: string;
}

/** Creates a user ritual. */
export async function createRitual(client: ApiClient, input: CreateRitualInput): Promise<Ritual> {
  const { data, error, response } = await client.POST('/ritual', {
    body: {
      name: input.name,
      description: input.description,
      content: input.content,
      hotkeys: input.hotkeys,
      personality_id: input.personalityId,
    },
  });
  if (error || !data) {
    fail('create ritual', response.status, error);
  }
  return data;
}

/** Lists the authenticated user's rituals. */
export async function listRituals(client: ApiClient): Promise<Ritual[]> {
  const { data, error, response } = await client.GET('/ritual', {});
  if (error || !data) {
    fail('list rituals', response.status, error);
  }
  return data.results ?? [];
}

/** Deletes a ritual by ID. */
export async function deleteRitual(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/ritual/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete ritual', response.status, error);
  }
}

// --- Webhook tokens --------------------------------------------------------

/** Creates a webhook token; the raw `api_token` is only returned here, once. */
export async function createWebhookToken(client: ApiClient, name: string): Promise<CreateWebhookTokenResponse> {
  const { data, error, response } = await client.POST('/webhook-tokens', { body: { name } });
  if (error || !data) {
    fail('create webhook token', response.status, error);
  }
  return data;
}

/** Lists the authenticated user's webhook tokens. */
export async function listWebhookTokens(client: ApiClient): Promise<WebhookToken[]> {
  const { data, error, response } = await client.GET('/webhook-tokens', {});
  if (error || !data) {
    fail('list webhook tokens', response.status, error);
  }
  return data;
}

/** Revokes (deletes) a webhook token by ID. */
export async function revokeWebhookToken(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/webhook-tokens/{id}', { params: { path: { id } } });
  if (error) {
    fail('revoke webhook token', response.status, error);
  }
}

// --- Agent jobs ------------------------------------------------------------
//
// NOTE: there is no `POST /agent-job` in openapi.yaml — agent jobs are created
// as a side effect of scheduling from a chat, so there's no create helper here.

/** Lists the authenticated user's agent jobs. */
export async function listAgentJobs(client: ApiClient): Promise<AgentJob[]> {
  const { data, error, response } = await client.GET('/agent-job', {});
  if (error || !data) {
    fail('list agent jobs', response.status, error);
  }
  return data.results ?? [];
}

/** Previews how the backend interprets a natural-language schedule string. */
export async function parseSchedule(client: ApiClient, scheduleInput: string, timezone?: string): Promise<AgentJobSchedulePreview> {
  const { data, error, response } = await client.POST('/agent-job/schedule/parse', {
    body: { schedule_input: scheduleInput, timezone },
  });
  if (error || !data) {
    fail('parse schedule', response.status, error);
  }
  return data;
}

/** Deletes an agent job by ID. */
export async function deleteAgentJob(client: ApiClient, id: string): Promise<void> {
  const { error, response } = await client.DELETE('/agent-job/{id}', { params: { path: { id } } });
  if (error) {
    fail('delete agent job', response.status, error);
  }
}

// --- Chat import / export --------------------------------------------------

/** One multipart file part, shaped like the fixture builders in e2e/fixtures/. */
export interface UploadPart {
  name: string;
  mimeType: string;
  buffer: Buffer | Uint8Array;
}

/**
 * Builds the `multipart/form-data` body for an upload part.
 *
 * `new Uint8Array(part.buffer)` copies into a fresh, exactly-sized buffer: a
 * Node `Buffer` is a view into a pooled `ArrayBuffer` shared with unrelated
 * allocations, and the copy is what keeps only the part's own bytes in play —
 * the result has `byteOffset` 0 and a backing buffer its own length. The
 * `Blob` then takes that view directly, so it reads exactly the part's range
 * regardless of any offset (and no `ArrayBuffer` assertion is needed). Same
 * reasoning as `uploadPersonalityAttachment`.
 */
function fileForm(field: string, part: UploadPart): FormData {
  const form = new FormData();
  const bytes = new Uint8Array(part.buffer);
  form.append(field, new Blob([bytes], { type: part.mimeType }), part.name);
  return form;
}

/**
 * `POST /chat/import`, returning the raw status alongside the parsed body.
 *
 * The endpoint answers `202 Accepted` with a Job and does the parse and the
 * persistence in the background — nothing is imported when this resolves.
 * Callers wait on the returned job (see `waitForJobTerminal` in
 * api-tests/fixtures.ts); `importChats` below is the throwing shorthand for
 * the common case.
 */
export async function importChatsRaw(client: ApiClient, part: UploadPart): Promise<{ status: number; job?: Job; error?: unknown }> {
  const { data, error, response } = await client.POST('/chat/import', {
    body: { file: part.name },
    bodySerializer: () => fileForm('file', part),
  });
  return { status: response.status, job: data as Job | undefined, error };
}

/** `POST /chat/import`, failing loudly on anything that is not the documented 202. */
export async function importChats(client: ApiClient, part: UploadPart): Promise<Job> {
  const { status, job, error } = await importChatsRaw(client, part);
  if (status !== 202 || !job?.id) {
    fail('import chats', status, error);
  }
  return job;
}

/**
 * A response whose body is an archive rather than JSON.
 *
 * Both fields are populated from the same read: `bytes` always holds what
 * arrived, and `json` is set only when the server answered with an error
 * document instead. Callers assert on `status` first and then reach for
 * whichever is relevant — an export that fails does so with a JSON body under
 * a 4xx, and a test that assumed bytes would silently see an empty archive.
 */
export interface ArchiveResponse {
  status: number;
  headers: Headers;
  bytes: ArrayBuffer;
  json?: unknown;
}

/**
 * Turns one archive-endpoint call into an `ArchiveResponse`.
 *
 * A `Response` body may only be read once, and the two branches here are read
 * by different readers. `parseAs: 'stream'` keeps openapi-fetch's hands off a
 * *successful* body so the `arrayBuffer()` below is the only read of it — but
 * that setting does not apply to failures, which openapi-fetch always parses
 * itself and hands back as `error`. Reading the body again on that path is
 * what "Body has already been read" means, so the already-parsed value is
 * used instead of re-reading.
 */
async function readArchive(response: Response, error: unknown): Promise<ArchiveResponse> {
  if (!response.ok) {
    return { status: response.status, headers: response.headers, bytes: new ArrayBuffer(0), json: error };
  }
  return { status: response.status, headers: response.headers, bytes: await response.arrayBuffer() };
}

/**
 * `GET /chat/{id}/export` — one thread as a ZIP of `chat.json` and
 * `messages.jsonl`.
 *
 * Never throws on a non-2xx. The failure modes worth testing here are the
 * response itself: a 404 for someone else's thread, a 400 for an unparseable
 * id, and — the reason the risk register lists this endpoint at all — a 200
 * whose body is a truncated archive.
 */
export async function exportChat(client: ApiClient, chatId: string): Promise<ArchiveResponse> {
  const { error, response } = await client.GET('/chat/{id}/export', {
    params: { path: { id: chatId } },
    parseAs: 'stream',
  });
  return readArchive(response, error);
}

/** `GET /memory/export` — every memory the caller owns, as a ZIP of JSONL files. */
export async function exportMemories(client: ApiClient): Promise<ArchiveResponse> {
  const { error, response } = await client.GET('/memory/export', { parseAs: 'stream' });
  return readArchive(response, error);
}

export interface MemoryImportResult {
  imported_count?: number;
  duplicate_count?: number;
  invalid_record_count?: number;
  skipped_missing_chat_count?: number;
  skipped_missing_personality_count?: number;
}

/**
 * `POST /memory/import`, returning the status alongside the parsed body.
 *
 * Non-throwing for the same reason as `importChatsRaw`: most of what is worth
 * asserting about this endpoint is how it rejects things, and a helper that
 * threw would turn each of those into a caught exception the test then has to
 * unpick.
 */
export async function importMemories(
  client: ApiClient,
  part: UploadPart,
): Promise<{ status: number; body: MemoryImportResult & { message?: string; code?: string } }> {
  const { data, error, response } = await client.POST('/memory/import', {
    body: { file: part.name },
    bodySerializer: () => fileForm('file', part),
  });
  return { status: response.status, body: (error ?? data ?? {}) as MemoryImportResult & { message?: string; code?: string } };
}

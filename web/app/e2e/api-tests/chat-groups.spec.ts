import { test, expect } from './fixtures';
import {
  ApiError,
  createChat,
  createChatGroup,
  createPersonality,
  createSharedSandboxAround,
  deleteChatGroup,
  getChat,
  getChatContext,
  listChatGroups,
  listChats,
  patchChatContext,
} from '../sdk/client';

test('a folder only organizes: threads keep their own notes and survive it', async ({ apiClient }) => {
  const folder = await createChatGroup(apiClient, 'Garden');
  const inside = await createChat(apiClient, { name: 'Bed plan', groupId: folder.id });
  await createChat(apiClient, { name: 'Elsewhere' });

  expect(inside.group_id).toBe(folder.id);
  expect(inside.context_scope).toBe('account');
  expect((await listChatGroups(apiClient)).map(g => [g.name, g.thread_count, g.archived_count])).toStrictEqual([['Garden', 1, 0]]);

  await deleteChatGroup(apiClient, folder.id);
  expect((await getChat(apiClient, inside.id!)).group_id).toBeNull();
  expect(await listChats(apiClient)).toHaveLength(2);
});

test('threads started in a shared sandbox read and write the same notes', async ({ apiClient }) => {
  const personality = await createPersonality(apiClient, { name: 'Wren', systemPrompt: 'You are Wren.' });
  const sandbox = await createChatGroup(apiClient, 'Play test', 'sandbox');
  const start = (name: string) => createChat(apiClient, { name, personalityId: personality.id, groupId: sandbox.id });
  const [first, second] = [await start('Table one'), await start('Table two')];
  const outside = await createChat(apiClient, { name: 'Real work', personalityId: personality.id });
  expect(first.context_scope).toBe('sandbox');

  await patchChatContext(apiClient, first.id!, 'The door is locked.', '');
  expect((await getChatContext(apiClient, second.id!)).active_scratchpad).toBe('The door is locked.');
  expect((await getChatContext(apiClient, outside.id!)).active_scratchpad ?? '').toBe('');

  // A save that did not see a note added meanwhile keeps it; one that did not see a rewrite is refused.
  await patchChatContext(apiClient, second.id!, 'The door is locked.\nThe key is under the mat.', 'The door is locked.');
  await patchChatContext(apiClient, first.id!, 'The door is open.', 'The door is locked.');
  const notes = (await getChatContext(apiClient, second.id!)).active_scratchpad;
  expect(notes).toContain('The door is open.');
  expect(notes).toContain('The key is under the mat.');
  const stale = patchChatContext(apiClient, second.id!, 'Nothing here.', 'Something older.');
  await expect(stale).rejects.toMatchObject({ status: 409 } satisfies Partial<ApiError>);

  // Deleting the sandbox leaves each thread sandboxed on its own, with a copy.
  await deleteChatGroup(apiClient, sandbox.id);
  await patchChatContext(apiClient, first.id!, 'Mine now.', notes!);
  expect((await getChatContext(apiClient, second.id!)).active_scratchpad).toBe(notes);
  expect((await getChat(apiClient, second.id!)).context_scope).toBe('sandbox');
});

test('a sandboxed thread becomes the first of a shared sandbox, bringing its notes', async ({ apiClient }) => {
  const personality = await createPersonality(apiClient, { name: 'Wren', systemPrompt: 'You are Wren.' });
  const start = (name: string, groupId?: string) =>
    createChat(apiClient, { name, personalityId: personality.id, groupId, contextScope: groupId ? undefined : 'sandbox' });
  const first = await start('Table one');
  await patchChatContext(apiClient, first.id!, 'The door is locked.', '');

  const sandbox = await createSharedSandboxAround(apiClient, first.id!, 'Play test');
  expect(sandbox.thread_count).toBe(1);
  const second = await start('Table two', sandbox.id);
  expect((await getChatContext(apiClient, second.id!)).active_scratchpad).toBe('The door is locked.');

  const again = createSharedSandboxAround(apiClient, first.id!, 'Again');
  await expect(again).rejects.toMatchObject({ status: 400 } satisfies Partial<ApiError>);
});

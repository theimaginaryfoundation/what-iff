import { test, expect, waitForJobTerminal, importProgress } from './fixtures';
import { buildChatgptExport } from '../fixtures/chatgpt-export';
import { importChats, importChatsRaw, listAllArchivedChats } from '../sdk/client';

/**
 * The `chat_import` job's terminal contract, straight against the API.
 *
 * These run in the `api` project against real Postgres, which is the point:
 * the `(owner_id, import_hash)` unique index that makes re-import a no-op
 * exists only there. The Go handler suite fakes it.
 *
 * Every assertion below is about what the *client* is told. A job that
 * finished badly but reports `complete`, or one that reports a count the user
 * then sees rendered as "Imported 0 threads", is the failure mode this file
 * exists to catch — not whether the rows landed.
 */

/** Bounds a single import's run. Well under API_TEST_TIMEOUT so a hang names this wait, not the test. */
const IMPORT_TERMINAL_TIMEOUT_MS = 30_000;

/** Titles the fixture generated, as a set, for counting occurrences among the caller's threads. */
function titleCounts(chats: { name?: string }[], titles: string[]): Map<string, number> {
  const wanted = new Set(titles);
  const counts = new Map(titles.map(t => [t, 0]));
  for (const chat of chats) {
    if (chat.name && wanted.has(chat.name)) {
      counts.set(chat.name, (counts.get(chat.name) ?? 0) + 1);
    }
  }
  return counts;
}

test.describe('chat import job', () => {
  test('re-importing an export already in the account skips every conversation and still completes', async ({ apiClient }) => {
    const archive = buildChatgptExport(5, 'e2e-dup');

    const first = await waitForJobTerminal(apiClient, (await importChats(apiClient, archive.file)).id!, IMPORT_TERMINAL_TIMEOUT_MS);
    expect(first.status).toBe('complete');
    expect(importProgress(first)).toMatchObject({ phase: 'complete', total: 5, imported: 5, skipped: 0 });

    // The same bytes again: identical conversation_ids, so identical import
    // hashes, so every conversation is recognised as one already held.
    const second = await waitForJobTerminal(apiClient, (await importChats(apiClient, archive.file)).id!, IMPORT_TERMINAL_TIMEOUT_MS);

    // The load-bearing assertion. Importing nothing is only a failure when
    // nothing was deduplicated either; an all-duplicates run is the no-op the
    // UI reports as "No new threads", and must not be reported as an error.
    expect(second.status).toBe('complete');
    expect(second.error ?? '').toBe('');
    expect(importProgress(second)).toMatchObject({ phase: 'complete', total: 5, imported: 0, skipped: 5 });

    const counts = titleCounts(await listAllArchivedChats(apiClient), archive.titles);
    expect([...counts.values()]).toStrictEqual([1, 1, 1, 1, 1]);
  });

  test('an export holding no conversations is refused at upload, without starting a job', async ({ apiClient }) => {
    // An empty array carries nothing the format sniffer can recognise as
    // either an OpenAI or an Anthropic export, so it is turned away before
    // anything is staged.
    //
    // Worth being precise about, because it is easily confused with the
    // handler-level case of a *recognised* export that parses to zero
    // conversations: that one is accepted and the job completes with all
    // three counters at zero. The two cannot both be exercised from here —
    // there is no upload that reaches the parser with nothing in it.
    const empty = buildChatgptExport(0, 'e2e-empty');

    const { status, job, error } = await importChatsRaw(apiClient, empty.file);

    expect(status).toBe(400);
    expect(job?.id).toBeUndefined();
    expect((error as { message?: string })?.message).toBeTruthy();
  });

  test('two uploads of the same export race without duplicating threads', async ({ apiClient }) => {
    const archive = buildChatgptExport(5, 'e2e-race');

    // Deliberately not awaited in sequence. An account runs one import at a
    // time, so the later upload is refused while the earlier one is uploading
    // or running. It is accepted only if the earlier one has already finished,
    // and then it must skip every conversation.
    const uploads = await Promise.all([importChatsRaw(apiClient, archive.file), importChatsRaw(apiClient, archive.file)]);
    const statuses = uploads.map(upload => upload.status).sort();
    expect([
      [202, 409],
      [202, 202],
    ]).toContainEqual(statuses);

    const accepted = uploads.filter(upload => upload.status === 202);
    const terminal = await Promise.all(accepted.map(upload => waitForJobTerminal(apiClient, upload.job!.id!, IMPORT_TERMINAL_TIMEOUT_MS)));

    // Which upload wins is a genuine race, so this is asserted over whichever
    // ran: the conversations were imported once between them, and none may sit
    // unfinished.
    const progress = terminal.map(job => importProgress(job));
    expect(progress.reduce((sum, p) => sum + (p?.imported ?? 0), 0)).toBe(5);

    const counts = titleCounts(await listAllArchivedChats(apiClient), archive.titles);
    expect([...counts.values()]).toStrictEqual([1, 1, 1, 1, 1]);
  });
});

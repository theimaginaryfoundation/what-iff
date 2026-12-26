import {
  ConversationZipService,
  conversationDedupKey,
  conversationSortTime,
  findSplitConversationParts,
  listConversationExportPaths,
  mergeConversationShards,
} from './conversation-zip.service';

describe('listConversationExportPaths', () => {
  it('matches canonical and numbered shards, sorted alphabetically', () => {
    expect(
      listConversationExportPaths([
        'ChatGPT/conversations-002.json',
        'ChatGPT/manifest.json',
        'ChatGPT/conversations.json',
        'ChatGPT/conversations-000.json',
        'ChatGPT/conversations-001.json',
        'notes/conversations-backup.json',
      ]),
    ).toEqual([
      'ChatGPT/conversations-000.json',
      'ChatGPT/conversations-001.json',
      'ChatGPT/conversations-002.json',
      'ChatGPT/conversations.json',
    ]);
  });
});

describe('findSplitConversationParts', () => {
  it('detects numbered OpenAI conversation shards only', () => {
    expect(
      findSplitConversationParts([
        'ChatGPT/conversations-001.json',
        'ChatGPT/conversations-002.json',
        'ChatGPT/conversations.json',
        'ChatGPT/manifest.json',
      ]),
    ).toEqual(['ChatGPT/conversations-001.json', 'ChatGPT/conversations-002.json']);
  });
});

describe('mergeConversationShards', () => {
  it('dedupes by conversation_id and sorts by create_time', () => {
    const merged = mergeConversationShards([
      [
        { conversation_id: 'a', create_time: 200, title: 'later' },
        { conversation_id: 'b', create_time: 50, title: 'early-b' },
      ],
      [
        { conversation_id: 'a', create_time: 200, title: 'later-updated' },
        { id: 'c', create_time: 10, title: 'earliest' },
      ],
    ]);

    expect(merged.map(c => conversationDedupKey(c))).toEqual(['c', 'b', 'a']);
    expect(
      (
        merged[2] as {
          title: string;
        }
      ).title,
    ).toBe('later-updated');
  });

  it('appends conversations without ids after timed ones', () => {
    const merged = mergeConversationShards([[{ title: 'no-id' }, { id: 'x', create_time: 1 }]]);
    expect(conversationDedupKey(merged[0])).toBe('x');
    expect(conversationSortTime(merged[1])).toBeNaN();
  });
});

describe('ConversationZipService', () => {
  async function zipOf(files: Record<string, string>): Promise<File> {
    const { default: JSZip } = await import('jszip');
    const zip = new JSZip();
    for (const [name, text] of Object.entries(files)) zip.file(name, text);
    return new File([await zip.generateAsync({ type: 'arraybuffer' })], 'export.zip', { type: 'application/zip' });
  }

  it('merges what it can read and names the files it could not', async () => {
    const file = await zipOf({
      'export/conversations-000.json': '[{"id":"a"}]',
      'export/conversations-001.json': '[{"id":"b"',
      'export/conversations-002.json': '[{"id":"c"}]',
    });
    const result = await new ConversationZipService().extractConversationsJson(file);

    expect(JSON.parse(await result.blob.text())).toEqual([{ id: 'a' }, { id: 'c' }]);
    expect(result.unreadableFiles).toEqual(['conversations-001.json']);
  });

  it('reports nothing unreadable for a whole export', async () => {
    const result = await new ConversationZipService().extractConversationsJson(await zipOf({ 'conversations.json': '[{"id":"a"}]' }));
    expect(result.unreadableFiles).toEqual([]);
  });
});

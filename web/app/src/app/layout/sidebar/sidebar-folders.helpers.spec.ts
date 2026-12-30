import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { OPEN_FOLDERS_KEY, loadOpenFolderIds, saveOpenFolderIds, sidebarFolders } from './sidebar-folders.helpers';

function group(id: string, thread_count: number): ChatGroup {
  return { id, name: id, context_scope: 'account', thread_count, archived_count: 0, hidden: false, created_at: '', updated_at: '' };
}

function chat(id: string, partial: Partial<Chat> = {}): Chat {
  return {
    id,
    user_id: 'u',
    name: id,
    personality_id: 'p',
    group_id: 'g1',
    created_at: '',
    updated_at: '2026-01-01T00:00:00Z',
    ...partial,
  };
}

describe('sidebarFolders', () => {
  it('puts threads in their folders, latest activity first, and leaves archived ones out', () => {
    const threads = [
      chat('old'),
      chat('new', { last_message_time: '2026-03-01T00:00:00Z' }),
      chat('renamed', { updated_at: '2026-04-01T00:00:00Z', last_message_time: '2026-02-01T00:00:00Z' }),
      chat('archived', { archived: true }),
      chat('elsewhere', { group_id: 'g2' }),
      chat('loose', { group_id: null }),
    ];
    const [first, second] = sidebarFolders([group('g1', 3), group('g2', 1)], threads, false, true);
    expect(first.threads.map(thread => thread.id)).toEqual(['new', 'renamed', 'old']);
    expect(second.threads.map(thread => thread.id)).toEqual(['elsewhere']);
  });

  it('lists ten and counts the rest, unread ones included', () => {
    const threads = Array.from({ length: 12 }, (_, i) => chat(`t${i}`, { unread_count: 1 }));
    const [folder] = sidebarFolders([group('g1', 12)], threads, false, true);
    expect(folder.threads).toHaveLength(10);
    expect(folder.total).toBe(12);
    expect(folder.unread).toBe(12);
  });

  it('takes the total from the folder, or with a filter on from what matches', () => {
    expect(sidebarFolders([group('g1', 40)], [chat('a')], false, true)[0].total).toBe(40);
    expect(sidebarFolders([group('g1', 40)], [chat('a')], true, true)[0].total).toBe(1);
  });

  it('does not know the total with a filter on while threads of the folder are missing from the list', () => {
    expect(sidebarFolders([group('g1', 40)], [chat('a')], true, false)[0].total).toBeNull();
    expect(sidebarFolders([group('g1', 1)], [chat('a')], true, false)[0].total).toBe(1);
    expect(sidebarFolders([group('g1', 0)], [], true, false)[0].total).toBe(0);
  });
});

describe('open folders in storage', () => {
  // Before as well: spec files share the storage.
  beforeEach(() => localStorage.removeItem(OPEN_FOLDERS_KEY));
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.removeItem(OPEN_FOLDERS_KEY);
  });

  it('come back as they were saved, and are none when nothing usable is stored', () => {
    expect([...loadOpenFolderIds()]).toEqual([]);
    saveOpenFolderIds(new Set(['g1', 'g2']));
    expect([...loadOpenFolderIds()]).toEqual(['g1', 'g2']);
    localStorage.setItem(OPEN_FOLDERS_KEY, '{oops');
    expect([...loadOpenFolderIds()]).toEqual([]);
    localStorage.setItem(OPEN_FOLDERS_KEY, '{"g1":true}');
    expect([...loadOpenFolderIds()]).toEqual([]);
  });

  it('are none, without an error, where storage is off', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('denied');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('denied');
    });
    expect([...loadOpenFolderIds()]).toEqual([]);
    expect(() => saveOpenFolderIds(new Set(['g1']))).not.toThrow();
  });
});

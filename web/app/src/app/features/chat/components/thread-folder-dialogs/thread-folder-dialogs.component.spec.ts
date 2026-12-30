import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ChatGroup, isSharedSandbox } from '../../../../core/models/chat-group.model';
import { Chat } from '../../../../core/models/chat.model';
import { AnnouncerService } from '../../../../core/services/announcer.service';
import { ChatGroupService } from '../../../../core/services/chat-group.service';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { ThreadListService } from '../../../../core/services/thread-list.service';
import { ContextPanelService } from '../../services/context-panel.service';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { ThreadFolderDialogsComponent } from './thread-folder-dialogs.component';

const garden = { id: 'garden', name: 'Garden', context_scope: 'account', thread_count: 2, archived_count: 1 } as ChatGroup;
const table = { id: 'table', name: 'Play test', context_scope: 'sandbox', thread_count: 2, archived_count: 0 } as ChatGroup;
const chat = (id: string, groupId: string | null = null) => ({ id, name: `Thread ${id}`, group_id: groupId }) as Chat;

/** The dialogs with the real service behind them; the API-facing services are stand-ins. */
describe('Thread folder dialogs', () => {
  let fixture: ComponentFixture<ThreadFolderDialogsComponent>;
  let folders: ThreadFoldersService;
  let active: ReturnType<typeof signal<Chat | null>>;
  let groups: Record<'load' | 'create' | 'createAround' | 'rename' | 'setHidden' | 'delete', ReturnType<typeof vi.fn>>;
  let threads: {
    bulkMove: ReturnType<typeof vi.fn>;
    forgetGroup: ReturnType<typeof vi.fn>;
    applyChatUpdate: ReturnType<typeof vi.fn>;
    actionError: ReturnType<typeof signal<string | null>>;
  };
  let context: { activeChat: typeof active; activeChatId: () => string | null; publishThreadUpdate: ReturnType<typeof vi.fn> };
  let confirmation: { confirm: ReturnType<typeof vi.fn>; alert: ReturnType<typeof vi.fn> };

  const root = () => fixture.nativeElement as HTMLElement;
  const field = <T extends HTMLElement = HTMLInputElement>(testId: string) => root().querySelector<T>(`[data-testid="${testId}"]`);
  const button = (testId: string) => root().querySelector<HTMLButtonElement>(`[data-testid="${testId}"] button`)!;

  beforeEach(() => {
    const list = signal<ChatGroup[]>([garden, table]);
    active = signal<Chat | null>(null);
    groups = {
      load: vi.fn().mockResolvedValue(undefined),
      create: vi.fn().mockImplementation(async (name: string, scope) => {
        const created = { ...garden, id: 'made', name: name.trim(), context_scope: scope } as ChatGroup;
        list.update(all => [...all, created]);
        return created;
      }),
      createAround: vi.fn().mockImplementation(async (_: string, name: string) => ({ ...table, id: 'made', name })),
      setHidden: vi.fn().mockResolvedValue(garden),
      rename: vi.fn().mockImplementation(async (id: string, name: string) => ({ ...garden, id, name })),
      delete: vi.fn().mockResolvedValue(undefined),
    };
    const get = (id: string | null | undefined) => list().find(group => group.id === id) ?? null;
    threads = {
      bulkMove: vi.fn().mockResolvedValue(undefined),
      forgetGroup: vi.fn(),
      applyChatUpdate: vi.fn(),
      actionError: signal<string | null>(null),
    };
    context = { activeChat: active, activeChatId: () => active()?.id ?? null, publishThreadUpdate: vi.fn() };
    confirmation = { confirm: vi.fn().mockResolvedValue(true), alert: vi.fn().mockResolvedValue(undefined) };
    TestBed.configureTestingModule({
      imports: [ThreadFolderDialogsComponent],
      providers: [
        provideZonelessChangeDetection(),
        {
          provide: ChatGroupService,
          useValue: {
            ...groups,
            get,
            folders: () => list().filter(group => !isSharedSandbox(group)),
            sharedSandboxes: () => list().filter(isSharedSandbox),
            groupOf: (c: Chat) => get(c.group_id),
            sharedSandboxOf: (c: Chat) => (isSharedSandbox(get(c.group_id)) ? get(c.group_id) : null),
          },
        },
        { provide: ThreadListService, useValue: threads },
        { provide: ContextPanelService, useValue: context },
        { provide: ConfirmationService, useValue: confirmation },
        { provide: AnnouncerService, useValue: { announce: vi.fn() } },
      ],
    });
    folders = TestBed.inject(ThreadFoldersService);
    fixture = TestBed.createComponent(ThreadFolderDialogsComponent);
  });

  function type(testId: string, text: string): void {
    const input = field(testId)!;
    input.value = text;
    input.dispatchEvent(new Event('input'));
  }

  it('makes a folder or a shared sandbox and tells whoever asked', async () => {
    const onCreated = vi.fn();
    folders.openCreate('account', onCreated);
    await fixture.whenStable();
    expect(button('folder-name-save').disabled).toBe(true);

    type('folder-name-input', 'Table two');
    field('folder-kind-sandbox')!.click();
    await fixture.whenStable();
    button('folder-name-save').click();
    await fixture.whenStable();

    expect(groups.create).toHaveBeenCalledWith('Table two', 'sandbox');
    expect(onCreated).toHaveBeenCalledWith(expect.objectContaining({ id: 'made' }));
    expect(folders.nameDialog()).toBeNull();
  });

  it('makes a shared sandbox around a sandboxed thread that is on its own', async () => {
    const lone = { ...chat('a', 'garden'), context_scope: 'sandbox' } as Chat;
    folders.openShareSandbox(chat('b'));
    folders.openShareSandbox({ ...lone, group_id: 'table' });
    expect(folders.nameDialog()).toBeNull();

    active.set(lone);
    folders.openShareSandbox(lone);
    await fixture.whenStable();
    expect(field('folder-name-input')!.value).toBe('Thread a');
    expect(field('folder-kind-sandbox')).toBeNull();
    expect(field('folder-around-note')!.textContent).toContain('its scratchpad becomes the shared one');
    button('folder-name-save').click();
    await fixture.whenStable();

    expect(groups.createAround).toHaveBeenCalledWith('a', 'Thread a');
    expect(threads.applyChatUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 'a', group_id: 'made' }));
    expect(context.publishThreadUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 'a', group_id: 'made' }));
    expect(folders.nameDialog()).toBeNull();
  });

  it('moves a dragged thread to the folder it is dropped on, and only where it can go', async () => {
    expect(folders.canDropOn(garden)).toBe(false);
    folders.dragged.set(chat('a', 'garden'));
    expect(folders.canDropOn(garden)).toBe(false);
    folders.dragged.set(chat('a', 'table'));
    expect(folders.canDropOn(garden)).toBe(false);
    folders.dragged.set(chat('a'));
    expect(folders.canDropOn(table)).toBe(false);
    await folders.dropOn(table);
    expect(threads.bulkMove).not.toHaveBeenCalled();

    folders.dragged.set(chat('a'));
    await folders.dropOn(garden);
    expect(threads.bulkMove).toHaveBeenCalledWith([expect.objectContaining({ id: 'a' })], 'garden');
    expect(folders.dragged()).toBeNull();

    threads.bulkMove.mockImplementationOnce(async () => threads.actionError.set('No connection'));
    folders.dragged.set(chat('a'));
    await folders.dropOn(garden);
    expect(confirmation.alert).toHaveBeenCalledWith(expect.objectContaining({ message: 'No connection' }));
  });

  it('says so when a folder could not be hidden', async () => {
    groups.setHidden.mockRejectedValueOnce(new Error('No connection'));
    await folders.setHidden(garden, true);
    expect(confirmation.alert).toHaveBeenCalledWith(expect.objectContaining({ title: "Couldn't hide the folder" }));
  });

  it('renames without offering another kind, and keeps the dialog when it fails', async () => {
    groups.rename.mockRejectedValueOnce(new Error('No connection'));
    folders.openRename(garden);
    await fixture.whenStable();
    expect(field('folder-name-input')!.value).toBe('Garden');
    expect(field('folder-kind-sandbox')).toBeNull();

    type('folder-name-input', 'Allotment');
    await fixture.whenStable();
    button('folder-name-save').click();
    await fixture.whenStable();
    expect(root().querySelector('[role="alert"]')?.textContent).toContain('No connection');

    button('folder-name-save').click();
    await fixture.whenStable();
    expect(groups.rename).toHaveBeenLastCalledWith('garden', 'Allotment');
    expect(folders.nameDialog()).toBeNull();
  });

  it('starts on the current folder and moves a thread to a folder made on the way', async () => {
    active.set(chat('a', 'garden'));
    folders.openMove([chat('a', 'garden')]);
    await fixture.whenStable();
    expect(field('folder-move-garden')!.checked).toBe(true);
    expect(field('folder-move-table')).toBeNull();
    expect(button('folder-move-save').disabled).toBe(true);

    field('folder-move-new')!.click();
    await fixture.whenStable();
    type('folder-move-new-name', 'Orchard');
    await fixture.whenStable();
    button('folder-move-save').click();
    await fixture.whenStable();

    expect(groups.create).toHaveBeenCalledWith('Orchard', 'account');
    expect(threads.bulkMove).toHaveBeenCalledWith([expect.objectContaining({ id: 'a' })], 'made');
    expect(context.publishThreadUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 'a', group_id: 'made' }));
    expect(folders.moving()).toBeNull();
  });

  it('goes to the folder it already made when the move is tried again', async () => {
    threads.bulkMove.mockImplementationOnce(async () => threads.actionError.set('No connection'));
    folders.openMove([chat('a')]);
    await fixture.whenStable();
    field('folder-move-new')!.click();
    await fixture.whenStable();
    type('folder-move-new-name', 'Orchard');
    await fixture.whenStable();
    button('folder-move-save').click();
    await fixture.whenStable();
    expect(root().querySelector('[role="alert"]')?.textContent).toContain('No connection');
    expect(field('folder-move-made')!.checked).toBe(true);

    button('folder-move-save').click();
    await fixture.whenStable();
    expect(groups.create).toHaveBeenCalledTimes(1);
    expect(threads.bulkMove).toHaveBeenLastCalledWith([expect.objectContaining({ id: 'a' })], 'made');
    expect(folders.moving()).toBeNull();
  });

  it('starts on nothing for threads from several places, so none leaves its folder by accident', async () => {
    // Nor for one in a folder that is not on the list yet.
    folders.openMove([chat('a', 'elsewhere'), chat('b')]);
    await fixture.whenStable();
    expect(root().querySelectorAll('input[type="radio"]:checked').length).toBe(0);
    folders.close();

    folders.openMove([chat('a', 'garden'), chat('b')]);
    await fixture.whenStable();
    expect(root().querySelectorAll('input[type="radio"]:checked').length).toBe(0);
    expect(button('folder-move-save').disabled).toBe(true);
    root()
      .querySelector('form')!
      .dispatchEvent(new Event('submit', { cancelable: true }));
    expect(threads.bulkMove).not.toHaveBeenCalled();

    field('folder-move-none')!.click();
    await fixture.whenStable();
    button('folder-move-save').click();
    await fixture.whenStable();
    expect(threads.bulkMove).toHaveBeenCalledWith([expect.objectContaining({ id: 'a' }), expect.objectContaining({ id: 'b' })], null);
  });

  it('closes on logout even while it is saving', async () => {
    let fail = (_: Error): void => undefined;
    groups.create.mockReturnValueOnce(new Promise<ChatGroup>((_, reject) => (fail = reject)));
    folders.openCreate();
    const saving = folders.submitName('Orchard', 'account');
    folders.close();
    expect(folders.nameDialog()).not.toBeNull();

    folders.reset();
    expect(folders.nameDialog()).toBeNull();
    fail(new Error('Signed out'));
    await saving;
    folders.openMove([chat('a')]);
    expect(folders.error()).toBeNull();
  });

  it('leaves threads of a shared sandbox where they are and says so', async () => {
    folders.openMove([chat('a'), chat('b', 'table')]);
    await fixture.whenStable();
    expect(field('folder-move-stuck')!.textContent).toContain('1 of them is in a shared sandbox and stays there.');

    field('folder-move-garden')!.click();
    await fixture.whenStable();
    button('folder-move-save').click();
    await fixture.whenStable();
    expect(threads.bulkMove).toHaveBeenCalledWith([expect.objectContaining({ id: 'a' })], 'garden');
  });

  it('keeps the move dialog open when some threads could not be moved', async () => {
    threads.bulkMove.mockImplementation(async () => threads.actionError.set('Failed to move 2 of 3 threads'));
    folders.openMove([chat('a'), chat('b'), chat('c')]);
    await fixture.whenStable();
    field('folder-move-garden')!.click();
    await fixture.whenStable();
    button('folder-move-save').click();
    await fixture.whenStable();

    expect(root().querySelector('[role="alert"]')?.textContent).toContain('Failed to move 2 of 3 threads');
    expect(threads.actionError()).toBeNull();
    expect(folders.moving()).not.toBeNull();
  });

  it('deletes only after a yes, and says what happens to the threads', async () => {
    active.set(chat('a', 'garden'));
    confirmation.confirm.mockResolvedValueOnce(false);
    await folders.remove(garden);
    expect(groups.delete).not.toHaveBeenCalled();
    expect(confirmation.confirm.mock.lastCall![0].message).toContain('The 3 threads in it stay, outside any folder.');

    await folders.remove(garden);
    expect(threads.forgetGroup).toHaveBeenCalledWith('garden');
    expect(context.publishThreadUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 'a', group_id: null }));

    await folders.remove(table);
    expect(confirmation.confirm.mock.lastCall![0].message).toContain('stay sandboxed, but each on its own');
  });
});

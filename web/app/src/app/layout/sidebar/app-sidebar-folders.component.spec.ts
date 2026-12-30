import { Component, provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ChatGroup } from '../../core/models/chat-group.model';
import { Chat } from '../../core/models/chat.model';
import { ChatGroupService } from '../../core/services/chat-group.service';
import { NewThreadDialogService } from '../../core/services/new-thread-dialog.service';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { AppSidebarFoldersComponent } from './app-sidebar-folders.component';
import { OPEN_FOLDERS_KEY } from './sidebar-folders.helpers';

@Component({
  imports: [AppSidebarFoldersComponent],
  template: `
    <ng-template #row let-thread
      ><span class="thread">{{ thread.name }}</span></ng-template
    >
    <app-sidebar-folders
      [threads]="threads()"
      [filtered]="filtered()"
      [complete]="complete()"
      [loading]="loading()"
      [selecting]="selecting()"
      [threadRow]="row"
      (showAll)="shown = $event"
    />
  `,
})
class HostComponent {
  readonly threads = signal<Chat[]>([]);
  readonly filtered = signal(false);
  readonly complete = signal(true);
  readonly loading = signal(false);
  readonly selecting = signal(false);
  shown: ChatGroup | null = null;
}

function group(partial: Partial<ChatGroup> = {}): ChatGroup {
  return {
    id: 'g1',
    name: 'Garden',
    context_scope: 'account',
    thread_count: 0,
    archived_count: 0,
    hidden: false,
    created_at: '',
    updated_at: '',
    ...partial,
  };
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

describe('AppSidebarFoldersComponent', () => {
  let fixture: ComponentFixture<HostComponent>;
  const groups = signal<ChatGroup[]>([]);
  const loaded = signal(true);
  const dialog = { show: vi.fn().mockName('show') };
  const actions = {
    openCreate: vi.fn().mockName('openCreate'),
    openRename: vi.fn().mockName('openRename'),
    remove: vi.fn().mockName('remove').mockResolvedValue(undefined),
    setHidden: vi.fn().mockName('setHidden'),
    canDropOn: vi.fn().mockName('canDropOn'),
    dropOn: vi.fn().mockName('dropOn'),
  };

  const host = () => fixture.nativeElement as HTMLElement;
  const all = (selector: string) => Array.from(host().querySelectorAll<HTMLElement>(selector));
  const byId = (id: string) => host().querySelector<HTMLButtonElement>(`[data-testid="${id}"]`);
  const toggle = (index = 0) => all('[data-testid="sidebar-folder"] [aria-controls]')[index] as HTMLButtonElement;
  const stored = () => JSON.parse(localStorage.getItem(OPEN_FOLDERS_KEY) ?? '[]') as string[];

  function render(state: { groups?: ChatGroup[]; threads?: Chat[] } = {}): void {
    if (state.groups) groups.set(state.groups);
    fixture = TestBed.createComponent(HostComponent);
    document.body.appendChild(fixture.nativeElement);
    if (state.threads) fixture.componentInstance.threads.set(state.threads);
    fixture.detectChanges();
  }

  function click(el: HTMLElement | null): void {
    el!.click();
    fixture.detectChanges();
  }

  beforeEach(async () => {
    vi.clearAllMocks();
    localStorage.removeItem(OPEN_FOLDERS_KEY);
    groups.set([group()]);
    loaded.set(true);
    await TestBed.configureTestingModule({
      imports: [HostComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: ChatGroupService, useValue: { groups, loaded, get: (id: string) => groups().find(g => g.id === id) ?? null } },
        { provide: NewThreadDialogService, useValue: dialog },
        { provide: ThreadFoldersService, useValue: actions },
      ],
    }).compileComponents();
  });
  afterEach(() => {
    (fixture.nativeElement as HTMLElement).remove();
    localStorage.removeItem(OPEN_FOLDERS_KEY);
  });

  it('is closed at first, opens in place, and is open again after a reload', () => {
    render({ groups: [group({ thread_count: 1 })], threads: [chat('Seeds')] });
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    expect(all('.thread')).toEqual([]);
    expect(document.getElementById(toggle().getAttribute('aria-controls')!)!.hidden).toBe(true);

    click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    expect(document.getElementById(toggle().getAttribute('aria-controls')!)!.textContent).toContain('Seeds');

    fixture.nativeElement.remove();
    render();
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    click(toggle());
    expect(stored()).toEqual([]);
  });

  it('forgets open folders that are gone, but only once the folders are loaded', () => {
    localStorage.setItem(OPEN_FOLDERS_KEY, '["g1","gone"]');
    loaded.set(false);
    render();
    expect(stored()).toEqual(['g1', 'gone']);
    loaded.set(true);
    fixture.detectChanges();
    expect(stored()).toEqual(['g1']);
  });

  it('says what a folder is: name, count, and shared sandbox', () => {
    render({ groups: [group({ thread_count: 1 }), group({ id: 'g2', name: 'Game', context_scope: 'sandbox', thread_count: 3 })] });
    expect(toggle(0).textContent?.replace(/\s+/g, ' ').trim()).toBe('Garden1 thread');
    expect(toggle(0).querySelector('[aria-label="Shared sandbox"]')).toBeNull();
    expect(toggle(1).textContent).toContain('3 threads');
    expect(toggle(1).querySelector('[role="img"][aria-label="Shared sandbox"]')).not.toBeNull();
  });

  it('adds up the unread messages of a closed folder; open, its threads show their own', () => {
    render({ groups: [group({ thread_count: 2 })], threads: [chat('a', { unread_count: 2 }), chat('b', { unread_count: 1 })] });
    expect(toggle().querySelector('[aria-label="3 unread messages"]')?.textContent).toBe('3');
    click(toggle());
    expect(toggle().querySelector('[aria-label="3 unread messages"]')).toBeNull();
  });

  describe('an open folder without threads to list', () => {
    const text = () => all('[data-testid="sidebar-folder"] p').map(p => p.textContent?.trim());

    it('says that it is empty', () => {
      render();
      click(toggle());
      expect(text()).toEqual(['No threads here yet.']);
      expect(byId('sidebar-folder-show-all')).toBeNull();
    });

    it('says so when all of its threads are archived', () => {
      render({ groups: [group({ archived_count: 8 })] });
      click(toggle());
      expect(text()).toEqual(['No active threads (8 archived).']);
    });

    it('says that none match the filter', () => {
      render({ groups: [group({ thread_count: 4 })] });
      fixture.componentInstance.filtered.set(true);
      click(toggle());
      expect(text()).toEqual(['No threads here match the filter.']);
      expect(byId('sidebar-folder-show-all')).toBeNull();
    });

    it('does not say so while older threads may match, and leads to them', () => {
      render({ groups: [group({ thread_count: 4 })] });
      fixture.componentInstance.filtered.set(true);
      fixture.componentInstance.complete.set(false);
      click(toggle());
      expect(text()).toEqual(['None of the latest threads match the filter.']);
      expect(byId('sidebar-folder-show-all')!.textContent?.trim()).toBe('Show all');
      expect(byId('sidebar-folder-show-all')!.getAttribute('aria-label')).toBe('Show all threads in Garden');
    });

    it('waits for the threads while they load, then leads to those the list does not hold', () => {
      render({ groups: [group({ thread_count: 4 })] });
      fixture.componentInstance.loading.set(true);
      click(toggle());
      expect(text()).toEqual(['Loading…']);
      expect(byId('sidebar-folder-show-all')).toBeNull();

      fixture.componentInstance.loading.set(false);
      fixture.detectChanges();
      expect(text()).toEqual([]);
      expect(byId('sidebar-folder-show-all')!.textContent?.trim()).toBe('Show all 4');
    });
  });

  it('lists ten threads and leads to the rest', () => {
    render({ groups: [group({ thread_count: 11 })], threads: Array.from({ length: 11 }, (_, i) => chat(`t${i}`)) });
    click(toggle());
    expect(all('.thread')).toHaveLength(10);
    expect(byId('sidebar-folder-show-all')!.getAttribute('aria-label')).toBe('Show all 11 threads in Garden');
    click(byId('sidebar-folder-show-all'));
    expect(fixture.componentInstance.shown?.id).toBe('g1');
  });

  it('starts a thread in the folder and opens it', () => {
    render();
    expect(byId('sidebar-folder-new-thread')!.getAttribute('aria-label')).toBe('New thread in Garden');
    click(byId('sidebar-folder-new-thread'));
    expect(dialog.show).toHaveBeenCalledWith(groups()[0]);
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    click(byId('sidebar-folder-new-thread'));
    expect(stored()).toEqual(['g1']);
  });

  it('makes a new folder from the header', () => {
    render();
    click(byId('sidebar-new-folder'));
    expect(actions.openCreate).toHaveBeenCalledWith();
  });

  describe('the folder menu', () => {
    const choose = (id: string) => {
      click(byId('sidebar-folder-menu'));
      click(byId(id));
    };

    it('opens the Thread Manager, renames, and deletes', () => {
      render();
      expect(byId('sidebar-folder-menu')!.getAttribute('aria-label')).toBe('Actions for Garden');
      click(byId('sidebar-folder-menu'));
      expect(all('[role="menuitem"]').map(item => item.textContent?.trim())).toEqual([
        'Open in Thread Manager',
        'Rename…',
        'Hide from sidebar',
        'Delete…',
      ]);
      click(byId('sidebar-folder-menu-manager'));
      expect(fixture.componentInstance.shown?.id).toBe('g1');
      expect(all('[role="menuitem"]')).toEqual([]);

      choose('sidebar-folder-menu-rename');
      expect(actions.openRename).toHaveBeenCalledWith(groups()[0]);
      expect(document.activeElement).toBe(byId('sidebar-folder-menu'));
      choose('sidebar-folder-menu-delete');
      expect(actions.remove).toHaveBeenCalledWith(groups()[0]);
    });

    it('moves focus to New folder when the folder it was on is deleted, and leaves it when it is not', async () => {
      render({ groups: [group(), group({ id: 'g2', name: 'House' })] });
      choose('sidebar-folder-menu-delete');
      await fixture.whenStable();
      expect(document.activeElement).toBe(byId('sidebar-folder-menu'));

      actions.remove.mockImplementation(async (gone: ChatGroup) => groups.update(list => list.filter(g => g !== gone)));
      choose('sidebar-folder-menu-delete');
      await fixture.whenStable();
      expect(all('[data-testid="sidebar-folder"]')).toHaveLength(1);
      expect(document.activeElement).toBe(byId('sidebar-new-folder'));
    });
  });

  it('hides a folder, and lists hidden ones on request to bring them back', async () => {
    actions.setHidden.mockImplementation(async (changed: ChatGroup, hidden: boolean) =>
      groups.update(list => list.map(g => (g.id === changed.id ? { ...g, hidden } : g))),
    );
    render({ groups: [group(), group({ id: 'g2', name: 'House' })] });
    expect(byId('sidebar-hidden-folders')).toBeNull();
    click(byId('sidebar-folder-menu'));
    click(byId('sidebar-folder-menu-hide'));
    await fixture.whenStable();
    expect(all('[data-testid="sidebar-folder"]').map(li => li.querySelector('.folder__name')?.textContent)).toEqual(['House']);
    expect(document.activeElement).toBe(byId('sidebar-new-folder'));

    expect(byId('sidebar-hidden-folders')!.textContent?.trim()).toBe('Show 1 hidden');
    click(byId('sidebar-hidden-folders'));
    expect(all('.folder__name').map(name => name.textContent)).toEqual(['House', 'Garden']);
    click(all('[data-testid="sidebar-folder-menu"]')[1]);
    expect(byId('sidebar-folder-menu-hide')!.textContent?.trim()).toBe('Show in sidebar');
    click(byId('sidebar-folder-menu-hide'));
    await fixture.whenStable();
    expect(actions.setHidden).toHaveBeenLastCalledWith(expect.objectContaining({ id: 'g1' }), false);
    expect(byId('sidebar-hidden-folders')).toBeNull();
  });

  it('takes a dragged thread where it can go, and shows it', () => {
    render();
    const folder = all('[data-testid="sidebar-folder"]')[0];
    const drag = (type: string, relatedTarget: Node | null = null) => {
      const event = Object.assign(new Event(type, { bubbles: true, cancelable: true }), { dataTransfer: { dropEffect: 'none' } });
      Object.defineProperty(event, 'relatedTarget', { value: relatedTarget });
      toggle().dispatchEvent(event);
      fixture.detectChanges();
      return event;
    };
    actions.canDropOn.mockReturnValue(false);
    expect(drag('dragover').defaultPrevented).toBe(false);
    drag('drop');
    expect(actions.dropOn).not.toHaveBeenCalled();

    actions.canDropOn.mockReturnValue(true);
    const over = drag('dragover');
    expect(over.defaultPrevented).toBe(true);
    expect(over.dataTransfer.dropEffect).toBe('move');
    expect(folder.classList).toContain('folder--drop');
    drag('dragleave', folder.querySelector('.folder__name'));
    expect(folder.classList).toContain('folder--drop');
    drag('dragleave');
    expect(folder.classList).not.toContain('folder--drop');
    drag('dragover');
    drag('drop');
    expect(actions.dropOn).toHaveBeenCalledWith(groups()[0]);
    expect(folder.classList).not.toContain('folder--drop');
  });

  it('leaves only the folders themselves to press while threads are being picked', () => {
    render();
    fixture.componentInstance.selecting.set(true);
    fixture.detectChanges();
    expect(byId('sidebar-folder-new-thread')).toBeNull();
    expect(byId('sidebar-folder-menu')).toBeNull();
    click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
  });
});

import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { Chat } from '../../core/models/chat.model';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { AppSidebarThreadRowComponent } from './app-sidebar-thread-row.component';

describe('AppSidebarThreadRowComponent', () => {
  let fixture: ComponentFixture<AppSidebarThreadRowComponent>;
  const host = () => fixture.nativeElement as HTMLElement;
  const row = () => host().querySelector<HTMLButtonElement>('.app-sidebar__pinned-thread')!;

  function render(chat: Partial<Chat> = {}, inputs: Record<string, unknown> = {}): void {
    fixture.componentRef.setInput('thread', {
      id: 'c1',
      user_id: 'u',
      name: 'Trip',
      personality_id: 'p',
      created_at: '',
      updated_at: '',
      ...chat,
    });
    for (const [name, value] of Object.entries(inputs)) fixture.componentRef.setInput(name, value);
    fixture.detectChanges();
  }

  function drag(): { event: Event; setData: ReturnType<typeof vi.fn> } {
    const setData = vi.fn().mockName('setData');
    const event = new Event('dragstart', { cancelable: true });
    Object.defineProperty(event, 'dataTransfer', { value: { setData, effectAllowed: 'none' } });
    row().dispatchEvent(event);
    return { event, setData };
  }

  const folders = {
    openMove: vi.fn(),
    canShareSandbox: () => false,
    canMove: vi.fn(),
    dragged: signal<Chat | null>(null),
  };

  beforeEach(async () => {
    folders.canMove.mockReset().mockReturnValue(true);
    folders.dragged.set(null);
    await TestBed.configureTestingModule({
      imports: [AppSidebarThreadRowComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: ThreadFoldersService, useValue: folders },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(AppSidebarThreadRowComponent);
  });

  it('shows the unread count and the shield of a sandboxed thread, and neither when there is none', () => {
    render({ unread_count: 3, context_scope: 'sandbox' });
    expect(host().querySelector('.app-sidebar__thread-badge')?.getAttribute('aria-label')).toBe('3 unread messages');
    expect(host().querySelector('[aria-label="Sandboxed thread"]')).not.toBeNull();

    render({ unread_count: 0 });
    expect(host().querySelector('.app-sidebar__thread-badge')).toBeNull();
    expect(host().querySelector('[aria-label="Sandboxed thread"]')).toBeNull();
  });

  it('can be dragged to the composer and to a folder; the open thread only to a folder', () => {
    render();
    const { event, setData } = drag();
    expect(event.defaultPrevented).toBe(false);
    expect(setData).toHaveBeenCalledWith('text/thread-id', 'c1');
    expect((event as DragEvent).dataTransfer!.effectAllowed).toBe('copyMove');
    expect(folders.dragged()?.id).toBe('c1');
    row().dispatchEvent(new Event('dragend'));
    expect(folders.dragged()).toBeNull();

    render({}, { active: true });
    expect((drag().event as DragEvent).dataTransfer!.effectAllowed).toBe('move');
  });

  it('can only be attached from a shared sandbox, so its open thread goes nowhere', () => {
    folders.canMove.mockReturnValue(false);
    render();
    expect((drag().event as DragEvent).dataTransfer!.effectAllowed).toBe('copy');
    folders.dragged.set(null);
    render({}, { active: true });
    const open = drag();
    expect(open.event.defaultPrevented).toBe(true);
    expect(open.setData).not.toHaveBeenCalled();
    expect(folders.dragged()).toBeNull();
  });

  it('takes the accent of its personality, and one of its own until that is known', () => {
    render();
    const avatar = () => host().querySelector<HTMLElement>('.app-sidebar__thread-avatar')!;
    expect(avatar().style.color).not.toBe('');
    render({}, { personality: { id: 'p', name: 'Ada', accent_color: 'rgb(1, 2, 3)' } });
    expect(avatar().style.color).toBe('rgb(1, 2, 3)');
  });

  it('keeps the row marked while its menu is open, and drops the menu while selecting', () => {
    render();
    host().querySelector<HTMLButtonElement>('[data-testid="thread-menu-trigger"]')!.click();
    fixture.detectChanges();
    expect(host().classList).toContain('app-sidebar__thread-row--menu-open');
    document.body.click();
    fixture.detectChanges();
    expect(host().classList).not.toContain('app-sidebar__thread-row--menu-open');

    render({}, { selecting: true });
    expect(host().querySelector('[data-testid="thread-menu-trigger"]')).toBeNull();
  });
});

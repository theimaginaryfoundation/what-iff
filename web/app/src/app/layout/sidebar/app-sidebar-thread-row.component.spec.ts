import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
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

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [AppSidebarThreadRowComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: ThreadFoldersService, useValue: { openMove: vi.fn() } },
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

  it('carries its thread id when dragged, except for the open thread', () => {
    render();
    const { event, setData } = drag();
    expect(event.defaultPrevented).toBe(false);
    expect(setData).toHaveBeenCalledWith('text/thread-id', 'c1');

    render({}, { active: true });
    const open = drag();
    expect(open.event.defaultPrevented).toBe(true);
    expect(open.setData).not.toHaveBeenCalled();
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

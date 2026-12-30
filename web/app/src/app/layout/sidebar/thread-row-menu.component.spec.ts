import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { Chat } from '../../core/models/chat.model';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { ThreadRowMenuComponent } from './thread-row-menu.component';

function chat(partial: Partial<Chat> = {}): Chat {
  return { id: 'c1', user_id: 'u', name: 'Trip', personality_id: 'p', created_at: '', updated_at: '', ...partial };
}

describe('ThreadRowMenuComponent', () => {
  let fixture: ComponentFixture<ThreadRowMenuComponent>;
  const folders = {
    openMove: vi.fn().mockName('openMove'),
    canShareSandbox: vi.fn().mockName('canShareSandbox'),
    openShareSandbox: vi.fn().mockName('openShareSandbox'),
  };
  const host = () => fixture.nativeElement as HTMLElement;
  const q = (id: string) => host().querySelector(`[data-testid=${id}]`) as HTMLButtonElement | null;

  function render(c: Chat): void {
    fixture.componentRef.setInput('thread', c);
    fixture.detectChanges();
  }

  beforeEach(async () => {
    folders.openMove.mockClear();
    folders.canShareSandbox.mockReset().mockReturnValue(false);
    await TestBed.configureTestingModule({
      imports: [ThreadRowMenuComponent],
      providers: [provideZonelessChangeDetection(), { provide: ThreadFoldersService, useValue: folders }],
    }).compileComponents();
    fixture = TestBed.createComponent(ThreadRowMenuComponent);
  });

  it('is closed until the trigger is clicked, and the trigger names the thread', () => {
    render(chat());
    expect(q('thread-menu-star')).toBeNull();
    expect(q('thread-menu-trigger')!.getAttribute('aria-label')).toBe('Actions for Trip');
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    expect(q('thread-menu-star')).not.toBeNull();
    expect(q('thread-menu-trigger')!.getAttribute('aria-expanded')).toBe('true');
  });

  it('offers Star or Unstar from the favorite state and emits the thread', () => {
    const c = chat({ is_favorite: true });
    render(c);
    const spy = vi.spyOn(fixture.componentInstance.toggleStar, 'emit');
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    expect(q('thread-menu-star')!.textContent).toContain('Unstar');
    q('thread-menu-star')!.click();
    fixture.detectChanges();
    expect(spy).toHaveBeenCalledWith(c);
    expect(q('thread-menu-star')).toBeNull();
  });

  it('links to the Context, Memories, Tools and Files sections and emits the thread with the tab', () => {
    const c = chat();
    render(c);
    const spy = vi.spyOn(fixture.componentInstance.openPanel, 'emit');
    for (const tab of ['scratchpad', 'memories', 'tools', 'files'] as const) {
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      q(`thread-menu-${tab}`)!.click();
      fixture.detectChanges();
      expect(spy).toHaveBeenLastCalledWith({ thread: c, tab });
      expect(q(`thread-menu-${tab}`)).toBeNull();
    }
  });

  it('puts a shield on Memories for a sandboxed thread only', () => {
    render(chat({ context_scope: 'sandbox' }));
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    expect(q('thread-menu-memories')!.querySelector('ui-shield-icon')).not.toBeNull();
    expect(q('thread-menu-tools')!.querySelector('ui-shield-icon')).toBeNull();

    render(chat({ context_scope: 'account' }));
    expect(q('thread-menu-memories')!.querySelector('ui-shield-icon')).toBeNull();
  });

  it('ends with Archive, which emits the thread, and has no sandbox item', () => {
    const c = chat({ context_scope: 'sandbox' });
    render(c);
    const spy = vi.spyOn(fixture.componentInstance.archive, 'emit');
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    expect(q('thread-menu-sandbox')).toBeNull();
    const items = Array.from(host().querySelectorAll('[role="menuitem"]')).map(i => i.textContent?.trim());
    expect(items).toEqual(['Star', 'Scratchpad', 'Memories', 'Tools', 'Files', 'Move to folder…', 'Archive']);
    q('thread-menu-archive')!.click();
    expect(spy).toHaveBeenCalledWith(c);
  });

  it('opens the move dialog for the thread, one in a sandbox included, with focus back on the trigger', () => {
    document.body.appendChild(host());
    const c = chat({ context_scope: 'sandbox', group_id: 'g1' });
    render(c);
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    q('thread-menu-move')!.click();
    fixture.detectChanges();
    expect(folders.openMove).toHaveBeenCalledWith([c]);
    expect(q('thread-menu-move')).toBeNull();
    expect(document.activeElement).toBe(q('thread-menu-trigger'));
    host().remove();
  });

  it('offers to make a shared sandbox around a thread that allows it', () => {
    folders.canShareSandbox.mockReturnValue(true);
    const c = chat({ context_scope: 'sandbox' });
    render(c);
    q('thread-menu-trigger')!.click();
    fixture.detectChanges();
    q('thread-menu-share-sandbox')!.click();
    fixture.detectChanges();
    expect(folders.openShareSandbox).toHaveBeenCalledWith(c);
    expect(q('thread-menu-share-sandbox')).toBeNull();
  });

  describe('keyboard', () => {
    const items = () => Array.from(host().querySelectorAll<HTMLElement>('[role="menuitem"]'));
    const key = (target: Element, k: string) => {
      target.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }));
      fixture.detectChanges();
    };

    beforeEach(() => document.body.appendChild(host()));
    afterEach(() => host().remove());

    it('moves focus to the first item on open, then arrows and Home/End move between items', async () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      await fixture.whenStable();
      expect(document.activeElement).toBe(items()[0]);

      const last = () => items()[items().length - 1];
      expect(items().length).toBe(7);

      key(items()[0], 'ArrowDown');
      expect(document.activeElement).toBe(items()[1]);
      key(items()[1], 'ArrowUp');
      expect(document.activeElement).toBe(items()[0]);
      key(items()[0], 'ArrowUp');
      expect(document.activeElement).toBe(last());
      key(last(), 'ArrowDown');
      expect(document.activeElement).toBe(items()[0]);
      key(items()[0], 'End');
      expect(document.activeElement).toBe(last());
      key(last(), 'Home');
      expect(document.activeElement).toBe(items()[0]);
    });

    it('Escape closes the menu and returns focus to the trigger', async () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      await fixture.whenStable();

      key(items()[0], 'Escape');
      expect(q('thread-menu-star')).toBeNull();
      expect(document.activeElement).toBe(q('thread-menu-trigger'));
    });

    it('keeps the items out of the tab order (roving focus)', () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      expect(items().map(i => i.getAttribute('tabindex'))).toEqual(Array(7).fill('-1'));
    });

    it('Tab closes the menu and returns focus to the trigger, leaving the default to move on from there', async () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      await fixture.whenStable();

      const event = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
      items()[0].dispatchEvent(event);
      fixture.detectChanges();

      expect(event.defaultPrevented).toBe(false);
      expect(q('thread-menu-star')).toBeNull();
      expect(document.activeElement).toBe(q('thread-menu-trigger'));
    });

    it('Star returns focus to the trigger instead of dropping it to the body', async () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      await fixture.whenStable();

      q('thread-menu-star')!.click();
      fixture.detectChanges();

      expect(document.activeElement).toBe(q('thread-menu-trigger'));
    });

    it('the menu is labelled with the thread name', () => {
      render(chat());
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      expect(host().querySelector('[role="menu"]')!.getAttribute('aria-label')).toBe('Actions for Trip');
    });
  });

  describe('placement', () => {
    const panel = () => host().querySelector<HTMLElement>('.menu__panel')!;

    beforeEach(() => {
      document.body.appendChild(host());
      vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(800);
      vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(300);
    });
    afterEach(() => {
      host().remove();
      vi.restoreAllMocks();
    });

    function stubTrigger(top: number): void {
      vi.spyOn(q('thread-menu-trigger')!, 'getBoundingClientRect').mockReturnValue({
        top,
        bottom: top + 24,
        left: 250,
        right: 274,
        width: 24,
        height: 24,
        x: 250,
        y: top,
        toJSON: () => ({}),
      } as DOMRect);
    }

    /** jsdom doesn't lay out: report the panel where its inline style puts it, with this height. */
    function stubPanel(height: number, shift = 0): void {
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
        const top = parseFloat(this.style.top) + shift;
        const right = 300 - parseFloat(this.style.right);
        return {
          top,
          bottom: top + height,
          left: right - 150,
          right,
          width: 150,
          height,
          x: right - 150,
          y: top,
          toJSON: () => ({}),
        } as DOMRect;
      });
    }

    async function open(): Promise<void> {
      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();
    }

    it('opens downward under a row near the top', async () => {
      render(chat());
      stubTrigger(100);
      stubPanel(200);
      await open();

      expect(parseFloat(panel().style.top)).toBe(128); // the button's bottom + 4px gap
      expect(parseFloat(panel().style.right)).toBe(26); // right edges line up
    });

    it('opens upward from a bottom row, with its real bottom edge on the button', async () => {
      render(chat());
      stubTrigger(740);
      stubPanel(180);
      await open();

      expect(parseFloat(panel().style.top) + 180).toBe(736); // the button's top - 4px gap
    });

    it('decides by the height the menu really has', async () => {
      render(chat());
      stubTrigger(540); // 224px below, 528px above
      stubPanel(220);
      await open();
      expect(parseFloat(panel().style.top)).toBe(568);

      q('thread-menu-trigger')!.click();
      vi.restoreAllMocks();
      vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(800);
      vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(300);
      stubTrigger(540);
      stubPanel(240); // the same menu at a larger text size
      await open();
      expect(parseFloat(panel().style.top) + 240).toBe(536);
    });

    it('corrects for a transformed ancestor (the mobile drawer) that offsets the fixed panel', async () => {
      render(chat());
      stubTrigger(100);
      // Drawn 40px lower than its offsets say, as inside a translated drawer.
      stubPanel(200, 40);
      await open();

      expect(parseFloat(panel().style.top)).toBe(88);
    });
  });

  describe('listeners', () => {
    it('registers scroll, resize and outside-click listeners only while open', () => {
      const add = vi.spyOn(window, 'addEventListener');
      const remove = vi.spyOn(window, 'removeEventListener');
      render(chat());
      expect(add.mock.calls.map(([type]) => String(type)).filter(type => type === 'scroll' || type === 'resize')).toEqual([]);

      q('thread-menu-trigger')!.click();
      fixture.detectChanges();
      expect(add.mock.calls.map(([type]) => type)).toEqual(expect.arrayContaining(['scroll', 'resize']));

      document.body.click();
      fixture.detectChanges();
      expect(q('thread-menu-star')).toBeNull();
      expect(remove.mock.calls.map(([type]) => type)).toEqual(expect.arrayContaining(['scroll', 'resize']));
      vi.restoreAllMocks();
    });
  });
});

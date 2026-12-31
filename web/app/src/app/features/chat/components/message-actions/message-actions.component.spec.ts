import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';

import { MessageActionsComponent, formatFullStamp, formatStamp } from './message-actions.component';
import { ChatMessage } from '../../../../core/models/message.model';
import { SpeechPlayerService } from '../../../../core/services/speech-player.service';

function message(patch: Partial<ChatMessage> = {}): ChatMessage {
  return {
    id: 'm1',
    chat_id: 'c1',
    message: 'Hello there. Second sentence.',
    origin: 'Assistant',
    sent_at: '2026-01-01T12:00:00Z',
    ...patch,
  };
}

describe('MessageActionsComponent', () => {
  let fixture: ComponentFixture<MessageActionsComponent>;
  const root = () => fixture.nativeElement as HTMLElement;
  const button = (cls: string) => root().querySelector(`.${cls} button`) as HTMLButtonElement;

  function render(inputs: Record<string, unknown> = {}): void {
    fixture.componentRef.setInput('message', message());
    for (const [key, value] of Object.entries(inputs)) fixture.componentRef.setInput(key, value);
    fixture.detectChanges();
  }

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [MessageActionsComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting()],
    }).compileComponents();
    fixture = TestBed.createComponent(MessageActionsComponent);
  });

  describe('buttons', () => {
    it('is one toolbar of named icon buttons', () => {
      render({ showContextAction: true, threadActions: true });
      expect(root().querySelector('[role="toolbar"]')?.getAttribute('aria-label')).toBe('Message actions');
      const names = Array.from(root().querySelectorAll('.bubble__meta button'), b => b.getAttribute('aria-label'));
      expect(names).toEqual(expect.arrayContaining(['Copy', 'Bookmark this message', 'Context', 'More options']));
    });

    it('offers Context only when asked, and never puts Fork in the row', () => {
      render({ threadActions: true });
      expect(root().querySelector('.bubble__context')).toBeNull();
      expect(root().querySelector('.bubble__meta .bubble__fork')).toBeNull();
    });

    it('shows the date first, on replies and on your own messages', () => {
      for (const origin of ['Assistant', 'User'] as const) {
        render({ message: message({ origin }) });
        expect(root().querySelector('.bubble__meta')?.firstElementChild?.matches('time.bubble__stamp')).toBe(true);
        expect(root().querySelector('.bubble__stamp')?.getAttribute('datetime')).toBe('2026-01-01T12:00:00Z');
      }
    });

    it('gives the full date as a tooltip on your own message, not on a reply, whose date hides on hover', () => {
      vi.stubGlobal('matchMedia', () => ({ matches: false }));
      const tooltipFor = (origin: ChatMessage['origin']) => {
        render({ message: message({ origin }) });
        const stamp = root().querySelector('.bubble__stamp')!;
        stamp.dispatchEvent(new Event('mouseenter'));
        const id = stamp.getAttribute('aria-describedby');
        const text = id ? document.getElementById(id)?.textContent : null;
        stamp.dispatchEvent(new Event('mouseleave'));
        return text;
      };
      expect(tooltipFor('User')).toBe(new Date('2026-01-01T12:00:00Z').toLocaleString());
      expect(tooltipFor('Assistant')).toBeNull();
      vi.unstubAllGlobals();
    });

    it('gives a message you wrote only Copy and Bookmark, with no menu or Fork', () => {
      render({ message: message({ origin: 'User' }), threadActions: true });
      const names = Array.from(root().querySelectorAll('.bubble__meta button'), el => el.getAttribute('aria-label'));
      expect(names).toEqual(['Copy', 'Bookmark this message']);
    });

    it('names the bookmark button by what it will do, without a second pressed state', () => {
      render({ message: message({ bookmarked: true }) });
      expect(button('bubble__bookmark').getAttribute('aria-label')).toBe('Remove bookmark');
      expect(button('bubble__bookmark').hasAttribute('aria-pressed')).toBe(false);
    });

    it('emits copy, bookmark and context with the message', () => {
      render({ showContextAction: true });
      const seen: string[] = [];
      const c = fixture.componentInstance;
      c.copy.subscribe(() => seen.push('copy'));
      c.toggleBookmark.subscribe(() => seen.push('bookmark'));
      c.showContext.subscribe(() => seen.push('context'));
      for (const cls of ['bubble__copy', 'bubble__bookmark', 'bubble__context']) button(cls).click();
      expect(seen).toEqual(['copy', 'bookmark', 'context']);
    });
  });

  describe('keyboard', () => {
    const key = (el: HTMLElement, name: string) =>
      el.dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }));

    it('has a single Tab stop, which follows focus', () => {
      render({ threadActions: true });
      const stops = () => Array.from(root().querySelectorAll<HTMLButtonElement>('.bubble__meta button')).filter(b => b.tabIndex === 0);
      expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Copy']);
      button('bubble__bookmark').focus();
      fixture.detectChanges();
      expect(stops().map(b => b.getAttribute('aria-label'))).toEqual(['Bookmark this message']);
    });

    it('moves between the buttons with the arrow keys, wrapping at the ends', () => {
      render({ threadActions: true });
      button('bubble__copy').focus();
      key(button('bubble__copy'), 'ArrowLeft');
      expect(document.activeElement).toBe(button('bubble__more'));
      key(button('bubble__more'), 'ArrowRight');
      expect(document.activeElement).toBe(button('bubble__copy'));
      key(button('bubble__copy'), 'End');
      expect(document.activeElement).toBe(button('bubble__more'));
      key(button('bubble__more'), 'Home');
      expect(document.activeElement).toBe(button('bubble__copy'));
    });
  });

  describe('More options menu', () => {
    const panel = () => root().querySelector('.more__panel');
    const pointerenter = (pointerType: string) => {
      const event = new Event('pointerenter');
      Object.defineProperty(event, 'pointerType', { value: pointerType });
      root().querySelector('.more')!.dispatchEvent(event);
      fixture.detectChanges();
    };

    it('is closed until opened, and says what it controls', () => {
      render({ model: 'gpt-4o', mode: 'Standard' });
      expect(panel()).toBeNull();
      expect(button('bubble__more').getAttribute('aria-expanded')).toBe('false');
      button('bubble__more').click();
      fixture.detectChanges();
      expect(panel()).not.toBeNull();
      expect(button('bubble__more').getAttribute('aria-expanded')).toBe('true');
      expect(button('bubble__more').getAttribute('aria-controls')).toBe(panel()!.id);
      expect(root().querySelector('.bubble__model')?.textContent).toBe('gpt-4o');
      expect(root().querySelector('.bubble__mode')?.textContent).toBe('Standard');
      const labels = Array.from(root().querySelectorAll('.more__panel > *'), el => el.className || el.tagName.toLowerCase());
      expect(labels).toEqual(['more__details']);
      expect(root().querySelector('.bubble__timestamp')).toBeNull();
    });

    it('gives the full date, so the menu is never empty', () => {
      render();
      button('bubble__more').click();
      fixture.detectChanges();
      expect(root().querySelector('.bubble__sent')?.textContent).toBe(new Date('2026-01-01T12:00:00Z').toLocaleString());
    });

    it('closes on a second click, and on Escape', () => {
      render();
      button('bubble__more').click();
      fixture.detectChanges();
      button('bubble__more').click();
      fixture.detectChanges();
      expect(panel()).toBeNull();

      button('bubble__more').click();
      fixture.detectChanges();
      button('bubble__more').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      fixture.detectChanges();
      expect(panel()).toBeNull();
    });

    it('stays open when clicked while the mouse is already over it', () => {
      render();
      pointerenter('mouse');
      button('bubble__more').click();
      fixture.detectChanges();
      expect(panel()).not.toBeNull();
      root().querySelector('.more')!.dispatchEvent(new Event('pointerleave'));
      fixture.detectChanges();
      expect(panel()).not.toBeNull();
      button('bubble__more').click();
      fixture.detectChanges();
      expect(panel()).toBeNull();
    });

    it('opens when a mouse enters, but not when a touch does, so a tap is one toggle', () => {
      render();
      pointerenter('touch');
      expect(panel()).toBeNull();
      pointerenter('mouse');
      expect(panel()).not.toBeNull();
    });

    it('stays closed after Escape until the mouse comes back', () => {
      render();
      pointerenter('mouse');
      root()
        .querySelector('.more')!
        .dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      fixture.detectChanges();
      expect(panel()).toBeNull();
      pointerenter('mouse');
      expect(panel()).not.toBeNull();
    });

    it('closes when something else is pressed', () => {
      render();
      button('bubble__more').click();
      fixture.detectChanges();
      document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
      fixture.detectChanges();
      expect(panel()).toBeNull();
    });

    it('offers Re-run on a reply when the host supports it, and closes after using it', () => {
      render({ threadActions: true, canRerun: true });
      const rerun = vi.fn();
      fixture.componentInstance.rerun.subscribe(rerun);
      button('bubble__more').click();
      fixture.detectChanges();
      (root().querySelector('.bubble__rerun') as HTMLButtonElement).click();
      fixture.detectChanges();
      expect(rerun).toHaveBeenCalledOnce();
      expect(panel()).toBeNull();
    });

    it('leaves Re-run out of a reply that cannot be run again', () => {
      render({ threadActions: true });
      button('bubble__more').click();
      fixture.detectChanges();
      expect(root().querySelector('.bubble__fork')).not.toBeNull();
      expect(root().querySelector('.bubble__rerun')).toBeNull();
    });

    it('offers Fork in the menu on a reply, and closes after using it', () => {
      render({ threadActions: true });
      const fork = vi.fn();
      fixture.componentInstance.fork.subscribe(fork);
      button('bubble__more').click();
      fixture.detectChanges();
      (root().querySelector('.bubble__fork') as HTMLButtonElement).click();
      fixture.detectChanges();
      expect(fork).toHaveBeenCalledOnce();
      expect(panel()).toBeNull();
    });
  });

  describe('Read aloud', () => {
    class FakeUtterance {
      lang = '';
      onend: (() => void) | null = null;
      onerror: (() => void) | null = null;
      constructor(public text: string) {}
    }
    let spoken: FakeUtterance[];
    let cancel: ReturnType<typeof vi.fn>;

    beforeEach(() => {
      spoken = [];
      cancel = vi.fn();
      vi.stubGlobal('SpeechSynthesisUtterance', FakeUtterance);
      const view = window as unknown as Record<string, unknown>;
      view['speechSynthesis'] = { speak: (u: FakeUtterance) => spoken.push(u), cancel };
      view['SpeechSynthesisUtterance'] = FakeUtterance;
    });

    afterEach(() => {
      vi.unstubAllGlobals();
      delete (window as unknown as Record<string, unknown>)['speechSynthesis'];
    });

    it('reads a reply one sentence at a time, in the page language, and stops on a second press', () => {
      document.documentElement.lang = 'en-GB';
      render({ spokenText: '**Hello** there. Second sentence.' });
      button('bubble__voice').click();
      fixture.detectChanges();
      expect(button('bubble__voice').getAttribute('aria-pressed')).toBe('true');
      expect(spoken.map(u => u.text)).toEqual(['Hello there.']);
      expect(spoken[0].lang).toBe('en-GB');

      spoken[0].onend!();
      expect(spoken.map(u => u.text)).toEqual(['Hello there.', 'Second sentence.']);

      button('bubble__voice').click();
      fixture.detectChanges();
      expect(cancel).toHaveBeenCalled();
      expect(button('bubble__voice').getAttribute('aria-pressed')).toBe('false');
      spoken[1].onend!();
      expect(spoken).toHaveLength(2);
      document.documentElement.lang = '';
    });

    it('has no Voice button on a message you wrote', () => {
      render({ message: message({ origin: 'User' }) });
      expect(root().querySelector('.bubble__voice')).toBeNull();
    });

    it('lets a voiced personality read from the server instead', () => {
      const player = TestBed.inject(SpeechPlayerService);
      player.setChatVoice('c1', true);
      const play = vi.spyOn(player, 'play').mockResolvedValue();
      render();
      button('bubble__voice').click();
      expect(play).toHaveBeenCalledWith('m1');
      expect(spoken).toHaveLength(0);
    });
  });
});

describe('formatStamp', () => {
  const now = new Date(2026, 11, 20);
  // Some engines put a narrow no-break space before AM/PM.
  const stamp = (date: Date, locale = 'en-US') => formatStamp(date.toISOString(), now, locale).replace(/\u202f/g, ' ');
  it('writes MON D  h:mm AM/PM in US English', () => {
    expect(stamp(new Date(2026, 11, 15, 14, 48))).toBe('DEC 15  2:48 PM');
    expect(stamp(new Date(2026, 0, 5, 0, 5))).toBe('JAN 5  12:05 AM');
    expect(stamp(new Date(2026, 5, 30, 12, 0))).toBe('JUN 30  12:00 PM');
    expect(stamp(new Date(2026, 5, 30, 23, 59))).toBe('JUN 30  11:59 PM');
  });
  it('adds the year for another year', () => {
    expect(stamp(new Date(2025, 11, 15, 9, 7))).toBe('DEC 15, 2025  9:07 AM');
  });
  it('follows the reader’s language, 24-hour clock included', () => {
    expect(stamp(new Date(2026, 11, 15, 14, 48), 'en-GB')).toBe('15 DEC  14:48');
  });
  it('is empty for a date it cannot read', () => {
    expect(formatStamp('not a date')).toBe('');
    expect(formatFullStamp('not a date')).toBe('');
  });
});

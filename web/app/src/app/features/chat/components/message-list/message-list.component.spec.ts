import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideMarkdown } from 'ngx-markdown';

import { MessageListComponent } from './message-list.component';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { GroupedItem } from '../../helpers/message-grouping.helpers';

async function flushDoubleRaf(): Promise<void> {
  await new Promise<void>(resolve => {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => resolve());
    });
  });
}

describe('MessageListComponent', () => {
  let fixture: ComponentFixture<MessageListComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [MessageListComponent],
      providers: [provideZonelessChangeDetection(), provideMarkdown()],
    }).compileComponents();

    fixture = TestBed.createComponent(MessageListComponent);
  });

  it('renders grouped messages and exposes a polite log', () => {
    fixture.componentRef.setInput('groups', [messageGroup()]);
    fixture.detectChanges();

    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    expect(log.getAttribute('aria-live')).toBe('polite');
    expect(fixture.nativeElement.querySelector('.message-list__lane')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('app-message-group')).not.toBeNull();
  });

  it('renders model change dividers with a pill and guide lines', () => {
    fixture.componentRef.setInput('groups', [modelDivider()]);
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.message-list__divider-pill')?.textContent).toContain('Model changed from gpt-a to gpt-b');
    expect(fixture.nativeElement.querySelectorAll('.message-list__divider-line').length).toBe(2);
  });

  it('emits loadOlder when load more history is clicked', () => {
    const spy = vi.fn().mockName('loadOlder');
    fixture.componentInstance.loadOlder.subscribe(spy);
    fixture.componentRef.setInput('groups', [messageGroup()]);
    fixture.componentRef.setInput('hasMoreOlder', true);
    fixture.detectChanges();

    const button = fixture.nativeElement.querySelector('.message-list__history') as HTMLButtonElement;
    button.click();

    expect(spy).toHaveBeenCalled();
  });

  it('scrolls to the latest message when requested', () => {
    fixture.componentRef.setInput('groups', [messageGroup()]);
    fixture.detectChanges();
    fixture.componentInstance.isNearBottom.set(false);
    fixture.detectChanges();

    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 1200 });

    const button = fixture.nativeElement.querySelector('.message-list__scroll') as HTMLButtonElement;
    button.click();

    expect(scrollSpy).toHaveBeenCalled();
    const scrollOptions = vi.mocked(scrollSpy).mock.lastCall![0] as unknown as ScrollToOptions;
    expect(scrollOptions).toEqual({ top: 1200, behavior: 'smooth' });
    expect(fixture.componentInstance.isNearBottom()).toBe(true);
  });

  it('scrolls to the latest message after initial messages render', async () => {
    fixture.componentRef.setInput('conversationId', 'chat-1');
    fixture.componentRef.setInput('groups', []);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 900 });

    fixture.componentRef.setInput('groups', [messageGroup()]);
    fixture.detectChanges();
    await flushDoubleRaf();

    expect(scrollSpy).toHaveBeenCalled();
    const scrollOptions = vi.mocked(scrollSpy).mock.lastCall![0] as unknown as ScrollToOptions;
    expect(scrollOptions).toEqual({ top: 900, behavior: 'auto' });
  });

  it('scrolls to latest again when switching conversations', async () => {
    fixture.componentRef.setInput('conversationId', 'chat-1');
    fixture.componentRef.setInput('groups', [messageGroup('m1')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 900 });
    await flushDoubleRaf();
    scrollSpy.mockClear();

    fixture.componentRef.setInput('conversationId', 'chat-2');
    fixture.componentRef.setInput('groups', [messageGroup('m2')]);
    fixture.detectChanges();
    await flushDoubleRaf();

    expect(scrollSpy).toHaveBeenCalled();
    const scrollOptions = vi.mocked(scrollSpy).mock.lastCall![0] as unknown as ScrollToOptions;
    expect(scrollOptions).toEqual({ top: 900, behavior: 'auto' });
  });

  it('scrolls again when a new tail message group is appended while following bottom', async () => {
    fixture.componentRef.setInput('conversationId', 'chat-1');
    fixture.componentRef.setInput('groups', [messageGroup('a')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 900 });
    await flushDoubleRaf();
    scrollSpy.mockClear();

    fixture.componentRef.setInput('groups', [messageGroup('a'), messageGroup('b')]);
    fixture.detectChanges();
    await flushDoubleRaf();

    expect(scrollSpy).toHaveBeenCalled();
  });

  it('does not auto-scroll on tail change after user scrolled away from bottom', async () => {
    fixture.componentRef.setInput('conversationId', 'chat-1');
    fixture.componentRef.setInput('groups', [messageGroup('a')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 1000 });
    Object.defineProperty(log, 'scrollTop', { configurable: true, value: 0, writable: true });
    Object.defineProperty(log, 'clientHeight', { configurable: true, value: 400 });
    await flushDoubleRaf();
    scrollSpy.mockClear();

    fixture.componentInstance.onScroll({
      target: { scrollHeight: 1000, scrollTop: 0, clientHeight: 400 },
    } as unknown as Event);

    fixture.componentRef.setInput('groups', [messageGroup('a'), messageGroup('b')]);
    fixture.detectChanges();
    await flushDoubleRaf();

    expect(scrollSpy).not.toHaveBeenCalled();
  });

  it('stops following bottom as soon as user scrolls slightly up', async () => {
    fixture.componentRef.setInput('conversationId', 'chat-1');
    fixture.componentRef.setInput('groups', [messageGroup('a')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    Object.defineProperty(log, 'scrollHeight', { configurable: true, value: 1000 });
    await flushDoubleRaf();
    scrollSpy.mockClear();

    fixture.componentInstance.onScroll({
      target: { scrollHeight: 1000, scrollTop: 590, clientHeight: 400 }, // distance 10px (not at bottom)
    } as unknown as Event);

    fixture.componentRef.setInput('groups', [messageGroup('a'), messageGroup('b')]);
    fixture.detectChanges();
    await flushDoubleRaf();

    expect(scrollSpy).not.toHaveBeenCalled();
  });

  describe('keeping the reading position while older messages load', () => {
    /** Where each message sits on screen; the list keeps the anchored one still by scrolling. */
    let tops: Record<string, number>;
    let log: HTMLElement;

    const show = (loading: boolean, ...ids: string[]) => {
      fixture.componentRef.setInput(
        'groups',
        ids.map(id => messageGroup(id)),
      );
      fixture.componentRef.setInput('loadingOlder', loading);
      fixture.detectChanges();
    };

    beforeEach(async () => {
      tops = { b: 40, c: 200 };
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
        return { top: tops[this.dataset['messageId'] ?? ''] ?? 0 } as DOMRect;
      });
      fixture.componentRef.setInput('hasMoreOlder', true);
      show(false, 'b', 'c');
      await flushDoubleRaf();
      log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
      vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
      log.scrollTop = 100;
      fixture.componentInstance.requestLoadOlder();
      show(true, 'b', 'c');
    });

    afterEach(() => vi.restoreAllMocks());

    it('moves with the message being read when an older page lands above it', () => {
      tops['b'] = 540;
      show(false, 'a', 'b', 'c');
      expect(log.scrollTop).toBe(600);
    });

    it('still does when a reply arrives at the end during the load', () => {
      show(true, 'b', 'c', 'd');
      tops['b'] = 540;
      show(false, 'a', 'b', 'c', 'd');
      expect(log.scrollTop).toBe(600);
    });

    it('does not jump back on the next message after a load failed', async () => {
      show(false, 'b', 'c');
      tops['b'] = -300;
      show(false, 'b', 'c', 'd');
      await flushDoubleRaf();
      expect(log.scrollTop).toBe(100);
    });
  });

  it('follows the last lines of a streamed reply that came too soon after the previous scroll', async () => {
    let text = 'one';
    fixture.componentRef.setInput('displayResolver', () => text);
    fixture.componentRef.setInput('groups', [messageGroup('a')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    await flushDoubleRaf();
    scrollSpy.mockClear();

    text = 'one two three';
    fixture.componentRef.setInput('displayRevision', 1);
    fixture.detectChanges();

    await vi.waitFor(() => expect(scrollSpy).toHaveBeenCalled());
  });

  it('lets a jump win over the scroll to the bottom of a list that just loaded', async () => {
    fixture.componentRef.setInput('groups', [messageGroup('a'), messageGroup('b')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    const target = log.querySelector('[data-message-id="a"]') as HTMLElement;
    target.scrollIntoView = vi.fn();

    fixture.componentInstance.beginJump();
    expect(await fixture.componentInstance.scrollToMessage('a')).toBe(true);
    fixture.componentInstance.endJump();
    await flushDoubleRaf();

    expect(target.scrollIntoView).toHaveBeenCalled();
    expect(scrollSpy).not.toHaveBeenCalled();
  });

  it('lets a jump win over two scrolls to the bottom scheduled right after each other', async () => {
    fixture.componentRef.setInput('groups', [messageGroup('a')]);
    fixture.detectChanges();
    const log = fixture.nativeElement.querySelector('[role="log"]') as HTMLElement;
    const scrollSpy = vi.spyOn(log, 'scrollTo').mockReturnValue(undefined);
    fixture.componentRef.setInput('groups', [messageGroup('a'), messageGroup('b')]);
    fixture.detectChanges();

    fixture.componentInstance.beginJump();
    await flushDoubleRaf();

    expect(scrollSpy).not.toHaveBeenCalled();
  });

  it('keeps a wide table scrolled when the saved reply takes the place of the streamed one', async () => {
    let layOut: () => void = () => undefined;
    vi.stubGlobal(
      'ResizeObserver',
      class {
        private readonly targets = new Set<Element>();
        constructor(callback: (entries: { target: Element }[]) => void) {
          layOut = () => callback([...this.targets].map(target => ({ target })));
        }
        observe = (target: Element) => this.targets.add(target);
        disconnect = () => this.targets.clear();
      },
    );
    const table = '| Plan | Notes |\n|---|---|\n| Guesthouse | Quiet street |\n| Hotel | Late';
    const reply = (id: string, message: string): GroupedItem => ({
      kind: 'message-group',
      origin: 'Assistant',
      messages: [{ id, chat_id: 'c1', message, origin: 'Assistant', sent_at: '2024-01-01T00:00:00Z' }],
    });
    const shown = async (id: string): Promise<HTMLElement> => {
      const region = await vi.waitFor(() => {
        const el = (fixture.nativeElement as HTMLElement).querySelector<HTMLElement>(`[data-message-id="${id}"] .md-table__scroll`);
        expect(el).not.toBeNull();
        return el!;
      });
      Object.defineProperty(region, 'clientWidth', { configurable: true, value: 300 });
      Object.defineProperty(region, 'scrollWidth', { configurable: true, value: 600 });
      layOut();
      return region;
    };
    try {
      fixture.componentRef.setInput('groups', [reply(CHAT_PENDING_ASSISTANT_MESSAGE_ID, table)]);
      fixture.detectChanges();
      const streamed = await shown(CHAT_PENDING_ASSISTANT_MESSAGE_ID);
      streamed.scrollLeft = 120;
      streamed.dispatchEvent(new Event('scroll'));

      fixture.componentRef.setInput('groups', [reply('saved', `${table} check-in |`)]);
      fixture.detectChanges();
      expect((await shown('saved')).scrollLeft).toBe(120);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

function messageGroup(id = 'm1'): GroupedItem {
  return {
    kind: 'message-group',
    origin: 'User',
    messages: [
      {
        id,
        chat_id: 'c1',
        message: 'Hello',
        origin: 'User',
        sent_at: '2024-01-01T00:00:00Z',
      },
    ],
  };
}

function modelDivider(): GroupedItem {
  return {
    kind: 'model-change-divider',
    messageId: 'm1',
    previousModel: 'gpt-a',
    model: 'gpt-b',
  };
}

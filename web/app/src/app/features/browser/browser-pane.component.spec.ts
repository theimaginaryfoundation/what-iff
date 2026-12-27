import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { BrowserApiService, BrowserStatus } from './browser-api.service';
import { BrowserLiveOptions, BrowserLiveStatus, BrowserState } from './browser-live';
import { BROWSER_LIVE_FACTORY, BrowserPaneComponent } from './browser-pane.component';
import { BrowserPaneService } from './browser-pane.service';

const page: BrowserState = {
  url: 'https://shop.test/',
  title: 'Shop',
  can_back: true,
  can_forward: false,
  tabs: [{ id: 't1', url: 'https://shop.test/', title: 'Shop', active: true }],
  control: 'agent',
};

function fakeLive() {
  return {
    status: signal<BrowserLiveStatus>('live'),
    state: signal<BrowserState | null>(page),
    dialog: signal<unknown>(null),
    list: signal<unknown>(null),
    menu: signal<unknown>(null),
    notice: signal<string | null>(null),
    send: vi.fn(),
    resize: vi.fn(),
    choose: vi.fn(),
    answerDialog: vi.fn(),
    retry: vi.fn(),
    say: vi.fn(),
    stop: vi.fn(),
  };
}

describe('BrowserPaneComponent', () => {
  let fixture: ComponentFixture<BrowserPaneComponent>;
  let el: HTMLElement;
  let live: ReturnType<typeof fakeLive>;
  let options: BrowserLiveOptions;
  let pane: BrowserPaneService;
  let confirm: ReturnType<typeof vi.fn>;
  let close: ReturnType<typeof vi.fn>;
  const render = async () => {
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  };
  const button = (name: string) =>
    Array.from(el.querySelectorAll('button')).find(b => (b.getAttribute('aria-label') ?? b.textContent ?? '').trim() === name)!;

  beforeEach(async () => {
    sessionStorage.clear();
    live = fakeLive();
    confirm = vi.fn().mockResolvedValue(true);
    close = vi.fn(() => of(undefined));
    const status: BrowserStatus = { enabled: true, browser: { id: 'b-1', control: 'agent', created_at: '' } };
    await TestBed.configureTestingModule({
      imports: [BrowserPaneComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        {
          provide: BrowserApiService,
          useValue: { status: () => of(status), open: () => of(status), close, ticket: async () => 't', liveUrl: () => 'ws://x' },
        },
        { provide: ImageGalleryService, useValue: {} },
        { provide: ConfirmationService, useValue: { confirm } },
        {
          provide: BROWSER_LIVE_FACTORY,
          useValue: (given: BrowserLiveOptions) => {
            options = given;
            return live;
          },
        },
      ],
    }).compileComponents();
    pane = TestBed.inject(BrowserPaneService);
    pane.agentName.set('Ada');
    pane.setChat('c-1');
    await Promise.resolve();
    fixture = TestBed.createComponent(BrowserPaneComponent);
    el = fixture.nativeElement;
    await render();
  });

  it('shows the address, sends what is typed there, and leaves the cursor where it was', async () => {
    const address = el.querySelector<HTMLInputElement>('.browser-pane__address')!;
    expect(address.value).toBe('https://shop.test/');
    expect(document.activeElement).not.toBe(address);
    expect(button('Back').disabled).toBe(false);
    expect(button('Forward').disabled).toBe(true);
    expect(el.querySelector('.browser-pane__tabs')).toBeNull();

    address.value = 'bread near me';
    address.dispatchEvent(new Event('input'));
    // A new address from the page doesn't overwrite what is being typed.
    live.state.set({ ...page, url: 'https://shop.test/next' });
    await render();
    expect(address.value).toBe('bread near me');
    address.form!.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(live.send).toHaveBeenCalledWith({ type: 'navigate', url: 'bread near me' });
  });

  it('lists tabs once there is more than one', async () => {
    live.state.set({ ...page, tabs: [...page.tabs, { id: 't2', url: 'https://help.test/', title: '', active: false }] });
    await render();
    button('https://help.test/').click();
    expect(live.send).toHaveBeenCalledWith({ type: 'tab', tab: 't2' });
    button('Close tab: Shop').click();
    expect(live.send).toHaveBeenCalledWith({ type: 'close_tab', tab: 't1' });
  });

  it('hands control over and back, and says what the agent is doing', async () => {
    live.state.set({ ...page, activity: { label: 'Clicking “Add to basket”', at: '1' } });
    await render();
    expect(el.querySelector('.browser-pane__status')?.textContent).toContain('Ada: Clicking “Add to basket”');
    button('Take over').click();
    expect(live.send).toHaveBeenCalledWith({ type: 'control', control: 'user' });
    live.state.set({ ...page, control: 'user' });
    await render();
    expect(el.textContent).toContain('Ada can’t see or use this until you give it back');
    button('Give back').click();
    expect(live.send).toHaveBeenCalledWith({ type: 'control', control: 'agent' });
  });

  it('takes back a site’s approval', async () => {
    expect(el.textContent).not.toContain('Ask again here');
    live.state.set({ ...page, approved: true });
    await render();
    button('Ask me again before clicking or typing on this site').click();
    expect(live.send).toHaveBeenCalledWith({ type: 'forget_site' });
  });

  it('answers the page’s message boxes', async () => {
    live.dialog.set({ kind: 'prompt', message: 'Your name?', default: 'Pat' });
    await render();
    expect(el.querySelector('[role=alertdialog]')?.textContent).toContain('Your name?');
    button('OK').click();
    expect(live.answerDialog).toHaveBeenCalledWith(true, 'Pat');
    button('Cancel').click();
    expect(live.answerDialog).toHaveBeenCalledWith(false, '');
    live.dialog.set({ kind: 'alert', message: 'Saved', default: '' });
    await render();
    expect(button('Cancel')).toBeUndefined();
  });

  it('says when the connection or the browser is lost, with a way on', async () => {
    live.status.set('failed');
    await render();
    button('Try again').click();
    expect(live.retry).toHaveBeenCalled();

    live.status.set('closed');
    await render();
    await render();
    expect(pane.browser()).toBeNull();
    expect(el.textContent).toContain('The browser is closed');
    expect(button('Open a new one')).toBeDefined();
  });

  it('asks before closing the browser for good', async () => {
    confirm.mockResolvedValueOnce(false);
    button('Close the browser and its tabs').click();
    await render();
    expect(close).not.toHaveBeenCalled();
    button('Close the browser and its tabs').click();
    await vi.waitFor(() => expect(close).toHaveBeenCalledWith('c-1'));
  });

  it('points back to a question waiting in the thread only when it covers the thread', async () => {
    pane.answerNeeded.set(true);
    await render();
    expect(el.querySelector('.browser-pane__answer')).toBeNull();
    fixture.componentRef.setInput('coversThread', true);
    await render();
    expect(el.querySelector('.browser-pane__answer')?.textContent).toContain('waiting for your answer');
  });

  it('copies what the page hands over and disconnects when it goes away', async () => {
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
    options.copied('bread');
    await vi.waitFor(() => expect(write).toHaveBeenCalledWith('bread'));
    await vi.waitFor(() => expect(live.say).toHaveBeenCalledWith('Copied.'));
    fixture.destroy();
    expect(live.stop).toHaveBeenCalled();
  });
});

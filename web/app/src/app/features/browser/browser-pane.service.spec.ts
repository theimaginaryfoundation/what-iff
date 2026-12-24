import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Subject, of, throwError } from 'rxjs';
import { HttpErrorResponse } from '@angular/common/http';

import { RightPanelService } from '../../core/services/right-panel.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { ChatTurnToolCall } from '../../core/models/job.model';
import { FileWorkspaceService, LARGE_VIEWPORT_QUERY, MEDIUM_VIEWPORT_QUERY } from '../file-workspace/file-workspace.service';
import { BrowserApiService, BrowserInfo, BrowserStatus } from './browser-api.service';
import { BrowserPaneService } from './browser-pane.service';

const info = (id: string): BrowserInfo => ({ id, control: 'agent', created_at: '' });
const call = (id: string, action: string, status: ChatTurnToolCall['status'] = 'complete', name = 'browser'): ChatTurnToolCall => ({
  id,
  name,
  status,
  input: JSON.stringify({ action }),
  round: 0,
  started_at: '',
});

describe('BrowserPaneService', () => {
  let viewport: 'large' | 'medium' | 'phone';
  let current: BrowserStatus;
  let api: Record<'status' | 'open' | 'close', ReturnType<typeof vi.fn>>;
  let pane: BrowserPaneService;
  const settle = async () => {
    for (let i = 0; i < 5; i++) await Promise.resolve();
    TestBed.tick();
  };

  function create(): void {
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        { provide: BrowserApiService, useValue: api },
        { provide: ImageGalleryService, useValue: { getFileInfo: () => of({ id: 'f-1' }) } },
      ],
    });
    pane = TestBed.inject(BrowserPaneService);
  }

  beforeEach(() => {
    sessionStorage.clear();
    localStorage.clear();
    viewport = 'large';
    current = { enabled: true, browser: null };
    api = {
      status: vi.fn(() => of(current)),
      open: vi.fn(() => of((current = { enabled: true, browser: info('new') }))),
      close: vi.fn(() => of(undefined)),
    };
    vi.spyOn(window, 'matchMedia').mockImplementation(
      query =>
        ({
          matches: (query === LARGE_VIEWPORT_QUERY && viewport === 'large') || (query === MEDIUM_VIEWPORT_QUERY && viewport !== 'phone'),
        }) as MediaQueryList,
    );
  });

  afterEach(() => vi.restoreAllMocks());

  it('appears beside the thread when the agent opens a browser, making room for it', async () => {
    create();
    TestBed.inject(RightPanelService).setVisible(true);
    pane.setChat('c-1');
    await settle();
    expect(pane.enabled()).toBe(true);
    expect(pane.open()).toBe(false);

    current = { enabled: true, browser: info('b-1') };
    pane.followCalls([call('1', 'open', 'running')]);
    expect(api.status).toHaveBeenCalledTimes(1);
    pane.followCalls([call('1', 'open')]);
    await settle();
    expect(pane.dockedOpen()).toBe(true);
    expect(pane.takePersonOpened()).toBe(false);
    expect(TestBed.inject(RightPanelService).visible()).toBe(false);

    // The same calls again, other tools, and actions that move nothing need no look.
    pane.followCalls([call('1', 'open'), call('2', 'read'), call('3', 'open', 'complete', 'web_search')]);
    expect(api.status).toHaveBeenCalledTimes(2);
    pane.followCalls([call('4', 'close')]);
    expect(api.status).toHaveBeenCalledTimes(3);
  });

  it('does not bring back a browser the person put away, but shows the next one', async () => {
    current = { enabled: true, browser: info('b-1') };
    create();
    pane.setChat('c-1');
    await settle();
    expect(pane.open()).toBe(true);
    pane.hide();
    await pane.refresh();
    expect(pane.open()).toBe(false);
    pane.setChat('c-2');
    pane.setChat('c-1');
    await settle();
    expect(pane.open()).toBe(false);

    current = { enabled: true, browser: info('b-2') };
    await pane.refresh();
    expect(pane.open()).toBe(true);

    pane.hide();
    pane.toggle(); // Asked for: it may take the focus, and it's no longer put away.
    expect(pane.open()).toBe(true);
    expect(pane.takePersonOpened()).toBe(true);
    expect(api.open).not.toHaveBeenCalled();
  });

  it('never covers the thread unasked on a tablet or phone', async () => {
    viewport = 'phone';
    current = { enabled: true, browser: info('b-1') };
    create();
    pane.setChat('c-1');
    await settle();
    expect(pane.browser()?.id).toBe('b-1');
    expect(pane.open()).toBe(false);
    pane.show();
    expect(pane.floatingOpen()).toBe(true);
  });

  it('opens a browser when asked, and says why it could not', async () => {
    api.open.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 429, error: { message: 'Close another one first.' } })));
    create();
    pane.setChat('c-1');
    await settle();
    pane.show();
    await settle();
    expect(pane.open()).toBe(true);
    expect(pane.error()).toBe('Close another one first.');
    expect(pane.starting()).toBe(false);
    await pane.start();
    expect(pane.error()).toBeNull();
    expect(pane.browser()?.id).toBe('new');
    await pane.end();
    expect(api.close).toHaveBeenCalledWith('c-1');
    expect(pane.browser()).toBeNull();
    expect(pane.open()).toBe(false);
  });

  it('drops an answer for a thread that is no longer on screen', async () => {
    const slow = new Subject<BrowserStatus>();
    api.status.mockReturnValueOnce(slow);
    create();
    pane.setChat('c-1');
    pane.setChat('c-2');
    slow.next({ enabled: true, browser: info('b-1') });
    slow.complete();
    await settle();
    expect(pane.browser()).toBeNull();
  });

  it('takes turns with a docked file, and leaves one being edited in front', async () => {
    create();
    const files = TestBed.inject(FileWorkspaceService);
    pane.setChat('c-1');
    files.show('chat', 'f-1', { chatId: 'c-1' });
    files.setUnsaved(true);
    await settle();
    current = { enabled: true, browser: info('b-1') };
    await pane.refresh();
    expect(pane.sharesColumn()).toBe(true);
    expect(pane.inFront()).toBe(false);
    pane.toggle();
    expect(pane.inFront()).toBe(true);
    pane.showFile();
    expect(pane.inFront()).toBe(false);
    files.setUnsaved(false);
  });
});

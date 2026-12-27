import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { RightPanelService } from '../../core/services/right-panel.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { FileAttachmentService } from '../../core/services/file-attachment.service';
import { BrowserApiService } from '../../features/browser/browser-api.service';
import { BrowserPaneService } from '../../features/browser/browser-pane.service';
import { FileWorkspaceService, LARGE_VIEWPORT_QUERY, MEDIUM_VIEWPORT_QUERY } from '../../features/file-workspace/file-workspace.service';
import { CommentPeopleService } from '../../features/office/comments/comment-people.service';
import { fakeTextComments } from '../../features/file-workspace/text-comments/fake-text-comments.spec-helper';
import { TextCommentsService } from '../../features/file-workspace/text-comments/text-comments.service';
import { RightPanelHostComponent } from './right-panel-host.component';

describe('RightPanelHostComponent', () => {
  let fixture: ComponentFixture<RightPanelHostComponent>;

  beforeEach(async () => {
    localStorage.clear();
    vi.spyOn(window, 'matchMedia').mockImplementation(
      query => ({ matches: query === LARGE_VIEWPORT_QUERY || query === MEDIUM_VIEWPORT_QUERY }) as MediaQueryList,
    );
    await TestBed.configureTestingModule({
      imports: [RightPanelHostComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        {
          provide: ImageGalleryService,
          useValue: { getFileInfo: () => of({ id: 'f-1', user_id: 'u', name: 'a.txt', file_type: 'text/plain', created_at: '' }) },
        },
        {
          provide: BrowserApiService,
          useValue: {
            status: () => of({ enabled: true, browser: { id: 'b-1', control: 'agent', created_at: '' } }),
            ticket: () => new Promise<string>(() => {}),
            liveUrl: () => 'ws://localhost/api/browser/live',
          },
        },
        { provide: CommentPeopleService, useValue: { me: signal({ id: 'user:u', name: 'Pat Lee' }) } },
        { provide: TextCommentsService, useValue: fakeTextComments() },
        {
          provide: FileAttachmentService,
          useValue: {
            downloadFileAttachment: () => of(new Blob(['x'])),
            downloadFileContent: () => of({ blob: new Blob(['x']), version: null }),
            fileEditGranted: () => of(false),
          },
        },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(RightPanelHostComponent);
  });

  afterEach(() => vi.restoreAllMocks());

  it('shows the context panel in the column, and as a flyout over a docked file', async () => {
    const el = fixture.nativeElement as HTMLElement;
    TestBed.inject(RightPanelService).setVisible(true);
    fixture.detectChanges();
    expect(el.querySelector('.app-right-panel:not(.app-right-panel--workspace) app-context-panel')).not.toBeNull();
    expect(el.querySelector('app-file-workspace-panel')).toBeNull();

    TestBed.inject(FileWorkspaceService).show('chat', 'f-1', { chatId: 'c-1' });
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelector('.app-right-panel--workspace app-file-workspace-panel')).not.toBeNull();
    expect(el.querySelector('.app-right-panel__flyout app-context-panel')).not.toBeNull();

    TestBed.inject(RightPanelService).setVisible(false);
    fixture.detectChanges();
    expect(el.querySelector('.app-right-panel__flyout')).toBeNull();
    expect(el.querySelector('app-file-workspace-panel')).not.toBeNull();
  });

  it('takes turns with the shared browser in the column, keeping the open file', async () => {
    // The panels load on demand, so wait for them.
    const shows = (selector: string, shown = true) =>
      vi.waitFor(() => {
        fixture.detectChanges();
        expect(!!el.querySelector(selector)).toBe(shown);
      });
    const el = fixture.nativeElement as HTMLElement;
    const filePane = () => el.querySelector('app-file-workspace-panel')?.closest<HTMLElement>('.app-right-panel__pane');
    TestBed.inject(BrowserPaneService).setChat('c-1');
    await shows('app-browser-pane');
    expect(el.querySelector('.app-right-panel__switch')).toBeNull();

    TestBed.inject(FileWorkspaceService).show('chat', 'f-1', { chatId: 'c-1' });
    await shows('app-file-workspace-panel');
    expect(filePane()?.hidden).toBe(false);
    expect(el.querySelector('app-browser-pane')).toBeNull();

    const [, browser] = Array.from(el.querySelectorAll<HTMLButtonElement>('.app-right-panel__switch button'));
    browser.click();
    await shows('app-browser-pane');
    expect(filePane()?.hidden).toBe(true);
  });
});

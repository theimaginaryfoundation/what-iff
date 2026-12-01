import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { describe, expect, it, vi } from 'vitest';

import { FileAttachment } from '../../core/models/file-attachment.model';
import { HtmlPageFrameComponent } from './html-page-frame.component';
import { PageFiles } from './page-files.service';

const page = { id: 'p', name: 'index.html', folder: 'site', file_type: 'text/html' } as FileAttachment;

describe('HtmlPageFrameComponent', () => {
  it('tells the page only while the frame shows our page, not after it went to another site', async () => {
    TestBed.configureTestingModule({
      imports: [HtmlPageFrameComponent],
      providers: [
        provideZonelessChangeDetection(),
        {
          provide: PageFiles,
          useValue: {
            build: vi.fn(async (_f: FileAttachment, html: string) => ({ html, missing: [], skipped: [], links: [], key: 'k1' })),
          },
        },
      ],
    });
    const fixture = TestBed.createComponent(HtmlPageFrameComponent);
    fixture.componentRef.setInput('file', page);
    fixture.componentRef.setInput('html', '<p>Hi</p>');
    fixture.detectChanges();
    await vi.waitFor(() => {
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('iframe')).not.toBeNull();
    });
    const iframe = fixture.nativeElement.querySelector('iframe') as HTMLIFrameElement;
    const post = vi.fn();
    const win = { postMessage: post } as unknown as Window;
    Object.defineProperty(iframe, 'contentWindow', { value: win });
    const frame = fixture.componentInstance;
    const ready = (key = 'k1') =>
      window.dispatchEvent(new MessageEvent('message', { data: { wiBridge: { type: 'ready', path: null, key } }, source: win }));

    // The frame loads its page (jsdom may have fired that load itself already).
    await new Promise(resolve => setTimeout(resolve, 20));
    if (frame.loads === 0) iframe.dispatchEvent(new Event('load'));
    frame.sendToPage({ type: 'pick' });
    expect(post).not.toHaveBeenCalled();

    // A "ready" without this build's key is not our bridge's.
    ready('');
    ready('other');
    frame.sendToPage({ type: 'pick' });
    expect(post).not.toHaveBeenCalled();

    ready();
    frame.sendToPage({ type: 'pick' });
    expect(post).toHaveBeenCalledTimes(1);

    // The page sent its frame elsewhere: a load with no bridge of ours to say it is ready.
    iframe.dispatchEvent(new Event('load'));
    frame.sendToPage({ type: 'marks', marks: [] });
    expect(post).toHaveBeenCalledTimes(1);

    // The site it went to says "ready" without the key; still nothing.
    ready('');
    frame.sendToPage({ type: 'marks', marks: [] });
    expect(post).toHaveBeenCalledTimes(1);
  });
});

import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { describe, expect, it, vi } from 'vitest';

import { FileAttachment } from '../../core/models/file-attachment.model';
import { FolderFiles } from './folder-files.service';
import { HtmlPreviewComponent } from './html-preview.component';
import { PageFiles } from './page-files.service';
import { PREVIEW_URL } from './preview-site.config';
import { SiteFrameComponent } from './site-frame.component';

const page = { id: 'p', name: 'index.html', folder: 'site', file_type: 'text/html' } as FileAttachment;

let siteHtml: string | null | undefined;

function render(site: string | null, live = false): HTMLElement {
  TestBed.configureTestingModule({
    imports: [HtmlPreviewComponent],
    providers: [
      provideZonelessChangeDetection(),
      { provide: PREVIEW_URL, useValue: site },
      { provide: FolderFiles, useValue: {} },
      { provide: PageFiles, useValue: { build: vi.fn(async (_f: FileAttachment, html: string) => ({ html, missing: [], skipped: [] })) } },
    ],
  });
  const fixture = TestBed.createComponent(HtmlPreviewComponent);
  fixture.componentRef.setInput('file', page);
  fixture.componentRef.setInput('html', '<p>Hi</p>');
  fixture.componentRef.setInput('live', live);
  fixture.detectChanges();
  const frame = fixture.debugElement.query(By.directive(SiteFrameComponent));
  siteHtml = frame ? (frame.componentInstance as SiteFrameComponent).html() : undefined;
  return fixture.nativeElement as HTMLElement;
}

describe('HtmlPreviewComponent', () => {
  it('serves the page from the preview site where there is one', () => {
    const el = render('https://preview.example.test/index.html');
    expect(el.querySelector('app-site-frame')).not.toBeNull();
    expect(el.querySelector('app-html-page-frame')).toBeNull();
  });

  it("serves a viewer's page from storage, so it reloads when changed elsewhere, and an editor's live text", () => {
    render('https://preview.example.test/index.html');
    expect(siteHtml).toBeNull();
    TestBed.resetTestingModule();
    render('https://preview.example.test/index.html', true);
    expect(siteHtml).toBe('<p>Hi</p>');
  });

  it('renders the page on its own where there is none', () => {
    const el = render(null);
    expect(el.querySelector('app-html-page-frame')).not.toBeNull();
    expect(el.querySelector('app-site-frame')).toBeNull();
  });
});

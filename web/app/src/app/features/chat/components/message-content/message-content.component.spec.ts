import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { Router, provideRouter } from '@angular/router';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { MARKED_EXTENSIONS, SANITIZE, provideMarkdown } from 'ngx-markdown';

import { latexMathExtension } from '../../../../core/utils/latex-math.helpers';
import { markdownSanitizer } from '../../../../core/utils/remote-media.helpers';
import { buildClipboardPayload } from '../../helpers/html-clipboard.helpers';
import { MessageContentComponent } from './message-content.component';
import { of } from 'rxjs';
import { DiagramPictures } from '../../../diagrams/diagram-pictures.service';
import { replaceForTest } from '../../../../core/utils/replace-property.test-fixtures';

describe('MessageContentComponent', () => {
  // KaTeX is a large module the component imports on first use. Load it once up front so a cold
  // import on a busy test worker can't outlast the waitFor below (it failed as "length 0" in CI).
  beforeAll(async () => {
    await import('katex');
  });

  let fixture: ComponentFixture<MessageContentComponent>;
  let httpMock: HttpTestingController;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [MessageContentComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        provideMarkdown({
          sanitize: { provide: SANITIZE, useFactory: markdownSanitizer },
          markedExtensions: [{ provide: MARKED_EXTENSIONS, useFactory: latexMathExtension, multi: true }],
        }),
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(MessageContentComponent);
    httpMock = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    httpMock.verify();
  });

  it('draws a picture that is in the message, once', async () => {
    fixture.componentRef.setInput('content', '![Dot](data:image/gif;base64,R0lGODlhAQABAAAAACw=)');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    await vi.waitFor(() => expect(host.querySelector('img')).not.toBeNull());

    expect([...host.querySelectorAll('img')].map(img => img.alt)).toEqual(['Dot']);
  });

  it('shows a picture from another site only once the reader asks for it', async () => {
    const url = 'https://pictures.example.com/chart.png?size=2';
    fixture.componentRef.setInput('content', `![Sales chart](${url}) and https://pictures.example.com/bare.png`);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    await vi.waitFor(() => expect(host.querySelector('.remote-picture')).not.toBeNull());

    const link = host.querySelector<HTMLAnchorElement>('.remote-picture')!;
    expect(host.querySelector('img')).toBeNull();
    expect(link.textContent).toBe('Show image from pictures.example.com: Sales chart');
    expect(link.href).toBe(url);
    // An address written out in the text stays a link.
    expect(host.querySelector('a:not(.remote-picture)')?.getAttribute('href')).toBe('https://pictures.example.com/bare.png');

    link.click();
    const img = host.querySelector('img')!;
    expect([img.alt, img.src, img.referrerPolicy]).toEqual(['Sales chart', url, 'no-referrer']);

    // The next piece of a streaming reply renders the message again; the picture stays.
    fixture.componentRef.setInput('content', `![Sales chart](${url}) more ![Other](https://pictures.example.com/other.png)`);
    fixture.detectChanges();
    await vi.waitFor(() => expect(host.textContent).toContain('Other'));
    expect([...host.querySelectorAll('img')].map(i => i.src)).toEqual([url]);
    expect(host.querySelectorAll('.remote-picture')).toHaveLength(1);
  });

  it('puts the link back when a picture does not load, to open in a new tab', async () => {
    const url = 'https://pictures.example.com/refused.png';
    const show = async (content: string) => {
      fixture.componentRef.setInput('content', content);
      fixture.detectChanges();
      const host = fixture.nativeElement as HTMLElement;
      await vi.waitFor(() => expect(host.querySelector('.remote-picture')).not.toBeNull());
      return { host, link: host.querySelector<HTMLAnchorElement>('.remote-picture')! };
    };
    const { host, link } = await show(`![Chart](${url})`);
    link.click();
    host.querySelector('img')!.dispatchEvent(new Event('error'));
    expect(host.querySelector('img')).toBeNull();
    expect(host.querySelector('.remote-picture')).toBe(link);
    expect(link.textContent).toBe('Open image from pictures.example.com: Chart');

    const followed = (target: HTMLElement) => {
      const click = new MouseEvent('click', { bubbles: true, cancelable: true });
      // Runs after the directive; keeps the test page where it is.
      document.addEventListener('click', event => event.preventDefault(), { once: true });
      const prevented = vi.spyOn(click, 'preventDefault');
      target.dispatchEvent(click);
      return prevented.mock.calls.length === 1;
    };
    expect(followed(link)).toBe(true);
    expect(link.target).toBe('_blank');

    // Rendered again, it is still a link.
    fixture.componentRef.setInput('content', `![Chart](${url}) again`);
    fixture.detectChanges();
    await vi.waitFor(() => expect(host.textContent).toContain('again'));
    await vi.waitFor(() => expect(host.querySelector('.remote-picture')?.textContent).toMatch(/^Open image/));
    expect(host.querySelector('img')).toBeNull();
  });

  it('sanitizes hostile markdown html', async () => {
    fixture.componentRef.setInput('content', '<script>alert(1)</script><img src="x" onerror="alert(2)">');
    fixture.detectChanges();
    await fixture.whenStable();

    const html = fixture.nativeElement.innerHTML as string;
    expect(html).not.toContain('<script');
    expect(html).not.toContain('onerror');
  });

  it('renders LaTeX through the sanitizer with KaTeX styling intact', async () => {
    fixture.componentRef.setInput(
      'content',
      String.raw`Normalize by $\sqrt{d}$:` +
        '\n\n' +
        String.raw`\[ \text{RMSNorm}(x)=\frac{x}{\sqrt{\frac{1}{d}\sum_i x_i^2+\epsilon}}\odot g \]`,
    );
    fixture.detectChanges();
    await vi.waitFor(() => expect(fixture.nativeElement.querySelectorAll('.katex')).toHaveLength(2));

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelectorAll('.katex-display')).toHaveLength(1);
    // Inline styles are what KaTeX layout depends on; Angular's sanitizer would have stripped them.
    expect(host.querySelector('.katex-html [style]')).not.toBeNull();
    expect(host.querySelector('em')).toBeNull();
  });

  it('adds a copy button to each code block, quote and table that copies just that block', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    replaceForTest(navigator, 'clipboard', { value: { writeText, write: () => Promise.resolve() } });
    fixture.componentRef.setInput('content', 'Intro\n\n```sh\necho hi\n```\n\n> quoted *text*\n\n| A | B |\n| - | - |\n| 1 | 2 |\n');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    await vi.waitFor(() => expect(host.querySelectorAll('.md-copy-block__button')).toHaveLength(3));

    const buttons = Array.from(host.querySelectorAll<HTMLButtonElement>('.md-copy-block__button'));
    expect(buttons.map(b => b.getAttribute('aria-label'))).toEqual(['Copy code', 'Copy quote as markdown', 'Copy table as markdown']);
    // The button stays beside the table's scroll region, and the region adds nothing to a copied selection.
    expect(host.querySelector('.md-copy-block--table > .md-table > .md-table__scroll > table')).not.toBeNull();
    const copied = (selector: string) => {
      const range = document.createRange();
      range.selectNode(host.querySelector(selector)!);
      return buildClipboardPayload(document, { rangeCount: 1, getRangeAt: () => range } as unknown as Selection).plainText;
    };
    expect(copied('table')).toContain('A');
    expect(copied('.md-table')).toBe(copied('table'));
    for (const button of buttons) button.click();
    await vi.waitFor(() => expect(writeText).toHaveBeenCalledTimes(3));
    expect(writeText.mock.calls.map(call => call[0])).toEqual(['echo hi', '> quoted *text*', '| A | B |\n| - | - |\n| 1 | 2 |']);
    await vi.waitFor(() => expect(buttons[0].classList).toContain('md-copy-block__button--copied'));
  });

  it('renders image attachments as constrained preview cards', () => {
    fixture.componentRef.setInput('attachments', [imageAttachment('image-1', 'first.png'), imageAttachment('image-2', 'second.png')]);

    fixture.detectChanges();

    const cards = fixture.nativeElement.querySelectorAll('.message-images__card');
    expect(cards.length).toBe(2);
    expect(fixture.nativeElement.textContent).toContain('first.png');
    expect(fixture.nativeElement.textContent).toContain('second.png');

    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/image-1?size=thumbnail'))
      .flush(new Blob(['one'], { type: 'image/png' }));
    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/image-2?size=thumbnail'))
      .flush(new Blob(['two'], { type: 'image/png' }));
  });

  it('requests the full-resolution variant when imageSize is full', () => {
    fixture.componentRef.setInput('imageSize', 'full');
    fixture.componentRef.setInput('attachments', [imageAttachment('image-1', 'first.png')]);
    fixture.detectChanges();

    httpMock.expectNone(req => req.urlWithParams.includes('/image-gallery/image-1?size=thumbnail'));
    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/image-1?size=full'))
      .flush(new Blob(['full'], { type: 'image/png' }));
    expect(fixture.nativeElement.querySelector('.message-images--full')).toBeTruthy();
  });

  it('downloads the full image attachment from the preview card', () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:download');
    vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
    const click = vi.fn().mockName('click');
    const anchor = document.createElement('a');
    const createElement = document.createElement.bind(document);
    vi.spyOn(anchor, 'click').mockImplementation(click);
    vi.spyOn(document, 'createElement').mockImplementation(((tagName: string) => {
      return tagName === 'a' ? anchor : createElement(tagName);
    }) as typeof document.createElement);

    fixture.componentRef.setInput('attachments', [imageAttachment('image-1', 'first.png')]);
    fixture.detectChanges();
    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/image-1?size=thumbnail'))
      .flush(new Blob(['thumb'], { type: 'image/png' }));

    const button = fixture.nativeElement.querySelector('.message-images__download') as HTMLButtonElement;
    button.click();

    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/image-1?size=full'))
      .flush(new Blob(['full'], { type: 'image/png' }));

    expect(anchor.download).toBe('first.png');
    expect(anchor.href).toBe('blob:download');
    expect(click).toHaveBeenCalled();
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:download');
  });

  it('shows a draw.io diagram as a picture card, as an image is, not as a pill', () => {
    const pictures = TestBed.inject(DiagramPictures);
    const picture = vi.spyOn(pictures, 'picture').mockReturnValue(of('data:image/png;base64,iVBORw0KGgo='));
    fixture.componentRef.setInput('attachments', [
      fileAttachment('d-1', 'flow.drawio', 'application/vnd.jgraph.mxfile'),
      fileAttachment('doc-1', 'notes.txt', 'text/plain'),
    ]);
    fixture.detectChanges();

    const card = fixture.nativeElement.querySelector('.message-images__card') as HTMLElement;
    expect(card.querySelector('img.message-images__diagram')?.getAttribute('src')).toBe('data:image/png;base64,iVBORw0KGgo=');
    expect(card.textContent).toContain('flow.drawio');
    expect(picture).toHaveBeenCalledWith(expect.objectContaining({ id: 'd-1' }));
    const pills = [...fixture.nativeElement.querySelectorAll('[data-testid="message-attachment"]')].map(p =>
      (p as HTMLElement).textContent?.trim(),
    );
    expect(pills).toHaveLength(1);
    expect(pills[0]).toContain('notes.txt');
  });

  it('opens a non-image attachment in the file workspace from the pill', () => {
    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    fixture.componentRef.setInput('attachments', [fileAttachment('doc-1', 'notes.txt', 'text/plain')]);
    fixture.detectChanges();

    const pill = fixture.nativeElement.querySelector('[data-testid="message-attachment"]') as HTMLElement;
    expect(pill.querySelector('button.message-attachment__open')?.textContent?.trim()).toBe('notes.txt');
    (pill.querySelector('button.message-attachment__open') as HTMLButtonElement).click();

    expect(navigate).toHaveBeenCalledWith([], {
      queryParams: { file: 'doc-1', comment: null },
      queryParamsHandling: 'merge',
      replaceUrl: false,
    });
    httpMock.expectNone(req => req.urlWithParams.includes('/file-attachment/doc-1'));
  });

  it('downloads a non-image attachment from the pill click', () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:file-download');
    vi.spyOn(URL, 'revokeObjectURL').mockReturnValue(undefined);
    const click = vi.fn().mockName('click');
    const anchor = document.createElement('a');
    const createElement = document.createElement.bind(document);
    vi.spyOn(anchor, 'click').mockImplementation(click);
    vi.spyOn(document, 'createElement').mockImplementation(((tagName: string) => {
      return tagName === 'a' ? anchor : createElement(tagName);
    }) as typeof document.createElement);

    fixture.componentRef.setInput('attachments', [fileAttachment('doc-1', 'notes.txt', 'text/plain')]);
    fixture.detectChanges();

    const button = fixture.nativeElement.querySelector('button.message-attachment__download') as HTMLButtonElement;
    button.click();

    httpMock.expectOne(req => req.urlWithParams.includes('/file-attachment/doc-1')).flush(new Blob(['notes'], { type: 'text/plain' }));

    expect(anchor.download).toBe('notes.txt');
    expect(anchor.href).toBe('blob:file-download');
    expect(click).toHaveBeenCalled();
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:file-download');
  });

  it('treats uppercase image MIME types as image attachments', () => {
    fixture.componentRef.setInput('attachments', [fileAttachment('img-1', 'cover.PNG', 'IMAGE/PNG')]);
    fixture.detectChanges();

    const previewCards = fixture.nativeElement.querySelectorAll('.message-images__card');
    expect(previewCards.length).toBe(1);
    expect(fixture.nativeElement.querySelector('button.rounded-full')).toBeNull();

    httpMock
      .expectOne(req => req.urlWithParams.includes('/image-gallery/img-1?size=thumbnail'))
      .flush(new Blob(['thumb'], { type: 'image/png' }));
  });

  it('copies sanitized html and preserves list markers in plain text', () => {
    fixture.detectChanges();
    const setData = vi.fn().mockName('setData');
    const preventDefault = vi.fn().mockName('preventDefault');
    const fragment = document.createDocumentFragment();
    const wrapper = document.createElement('div');
    wrapper.innerHTML = '<ul class="x"><li style="background:#000">First</li><li>Second</li></ul>';
    while (wrapper.firstChild) {
      fragment.appendChild(wrapper.firstChild);
    }
    const selection = {
      isCollapsed: false,
      rangeCount: 1,
      getRangeAt: () => ({ cloneContents: () => fragment }) as Range,
      toString: () => 'First\nSecond',
    } as unknown as Selection;
    vi.spyOn(window, 'getSelection').mockReturnValue(selection);
    const event = {
      clipboardData: { setData },
      preventDefault,
    } as unknown as ClipboardEvent;

    fixture.componentInstance.onCopy(event);

    expect(preventDefault).toHaveBeenCalled();
    const plainTextPayload = vi.mocked(setData).mock.calls.find(args => args[0] === 'text/plain')?.[1] as string | undefined;
    expect(plainTextPayload).toContain('• First');
    expect(plainTextPayload).toContain('• Second');
    expect(setData).toHaveBeenCalledWith('text/html', '<ul><li>First</li><li>Second</li></ul>');
  });

  it('preserves nesting and numbering in plain-text list copy', () => {
    fixture.detectChanges();
    const setData = vi.fn().mockName('setData');
    const preventDefault = vi.fn().mockName('preventDefault');
    const fragment = document.createDocumentFragment();
    const wrapper = document.createElement('div');
    wrapper.innerHTML = '<ol start="3"><li>Top<ul><li>Nested</li></ul></li><li>Next</li></ol>';
    while (wrapper.firstChild) {
      fragment.appendChild(wrapper.firstChild);
    }
    const selection = {
      isCollapsed: false,
      rangeCount: 1,
      getRangeAt: () => ({ cloneContents: () => fragment }) as Range,
      toString: () => 'Top\nNested\nNext',
    } as unknown as Selection;
    vi.spyOn(window, 'getSelection').mockReturnValue(selection);
    const event = { clipboardData: { setData }, preventDefault } as unknown as ClipboardEvent;

    fixture.componentInstance.onCopy(event);

    const plainTextPayload = vi.mocked(setData).mock.calls.find(args => args[0] === 'text/plain')?.[1] as string | undefined;
    expect(plainTextPayload).toContain('3. Top');
    expect(plainTextPayload).toContain('  • Nested');
    expect(plainTextPayload).toContain('4. Next');
    expect(setData).toHaveBeenCalledWith('text/html', '<ol start="3"><li>Top<ul><li>Nested</li></ul></li><li>Next</li></ol>');
  });

  it('converts task-list checkboxes to plain text markers', () => {
    fixture.detectChanges();
    const setData = vi.fn().mockName('setData');
    const preventDefault = vi.fn().mockName('preventDefault');
    const fragment = document.createDocumentFragment();
    const wrapper = document.createElement('div');
    wrapper.innerHTML = '<ul><li><input type="checkbox" checked> Done</li><li><input type="checkbox"> Todo</li></ul>';
    while (wrapper.firstChild) {
      fragment.appendChild(wrapper.firstChild);
    }
    const selection = {
      isCollapsed: false,
      rangeCount: 1,
      getRangeAt: () => ({ cloneContents: () => fragment }) as Range,
      toString: () => 'Done\nTodo',
    } as unknown as Selection;
    vi.spyOn(window, 'getSelection').mockReturnValue(selection);
    const event = { clipboardData: { setData }, preventDefault } as unknown as ClipboardEvent;

    fixture.componentInstance.onCopy(event);

    const plainTextPayload = vi.mocked(setData).mock.calls.find(args => args[0] === 'text/plain')?.[1] as string | undefined;
    const normalized = (plainTextPayload ?? '').replace(/[ \t]+/g, ' ');
    expect(normalized).toContain('• [x] Done');
    expect(normalized).toContain('• [ ] Todo');
  });
});

function imageAttachment(id: string, name: string) {
  return fileAttachment(id, name, 'image/png');
}

function fileAttachment(id: string, name: string, fileType: string) {
  return {
    id,
    user_id: 'user-1',
    name,
    file_type: fileType,
    created_at: '',
  };
}

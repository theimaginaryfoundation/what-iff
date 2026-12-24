import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { MARKED_EXTENSIONS, provideMarkdown } from 'ngx-markdown';
import { of } from 'rxjs';
import { CommentPeopleService } from '../../office/comments/comment-people.service';
import { TextCommentsService } from '../text-comments/text-comments.service';
import { COMMENT_SAVER, CommentSaver } from '../editors/file-editor';
import { CommentsPanelState } from '../../office/comments/comments-panel-state.service';
import { fakeTextComments } from '../text-comments/fake-text-comments.spec-helper';

import { FileAttachment } from '../../../core/models/file-attachment.model';
import { latexMathExtension } from '../../../core/utils/latex-math.helpers';
import { mermaidExtension } from '../../../core/utils/mermaid.helpers';
import { fakeMonaco } from '../editors/fake-monaco.spec-helper';
import { MONACO_LOADER } from '../editors/monaco/monaco-loader';
import { PageFiles } from '../../web-preview/page-files.service';
import { PREVIEW_URL } from '../../web-preview/preview-site.config';
import { FileAttachmentService } from '../../../core/services/file-attachment.service';
import { AgentEntity } from '../../../core/models/agent-entity.model';
import { AgentEntityService } from '../../../core/services/agent-entity.service';
import { TextViewerComponent } from './text-viewer.component';

function file(overrides: Partial<FileAttachment> = {}): FileAttachment {
  return { id: 'f-1', user_id: 'u-1', name: 'notes.txt', file_type: 'text/plain', created_at: '2026-05-01T00:00:00Z', ...overrides };
}

let textComments: ReturnType<typeof fakeTextComments>;
/** The workspace's comment saver: comments can be written once a test says the user may change the file. */
const saver = { canComment: signal(false), saveComments: vi.fn(), showCurrentContent: vi.fn() } satisfies CommentSaver;

describe('TextViewerComponent', () => {
  // KaTeX is a large module the component imports on first use. Load it once up front so a cold
  // import on a busy test worker can't outlast the waitFor below (it failed as "length 0" in CI).
  beforeAll(async () => {
    await import('katex');
  });

  let fixture: ComponentFixture<TextViewerComponent>;
  let fake: ReturnType<typeof fakeMonaco>;

  let files: { hasPreview: ReturnType<typeof vi.fn>; putPreview: ReturnType<typeof vi.fn> };

  let entities: { resolve: ReturnType<typeof vi.fn> };

  beforeEach(async () => {
    files = { hasPreview: vi.fn(() => of(true)), putPreview: vi.fn(() => of(undefined)) };
    entities = {
      resolve: vi.fn(() =>
        of([{ id: 'e-1', user_id: 'u-1', key: 'rex', title: 'Rex', body: 'A dog.', created_at: '', updated_at: '' } satisfies AgentEntity]),
      ),
    };
    textComments = fakeTextComments();
    saver.canComment.set(false);
    fake = fakeMonaco();
    await TestBed.configureTestingModule({
      imports: [TextViewerComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideMarkdown({
          markedExtensions: [
            { provide: MARKED_EXTENSIONS, useFactory: latexMathExtension, multi: true },
            { provide: MARKED_EXTENSIONS, useFactory: mermaidExtension, multi: true },
          ],
        }),
        { provide: MONACO_LOADER, useValue: () => Promise.resolve(fake.monaco) },
        { provide: CommentPeopleService, useValue: { me: signal({ id: 'user:u-1', name: 'Pat Lee' }) } },
        { provide: TextCommentsService, useValue: textComments },
        { provide: COMMENT_SAVER, useValue: saver },
        { provide: FileAttachmentService, useValue: files },
        { provide: AgentEntityService, useValue: entities },
        // No preview site: an .html file renders on its own (ADR 0x050 §1).
        { provide: PREVIEW_URL, useValue: null },
        {
          provide: PageFiles,
          useValue: {
            build: vi.fn(async (_file: FileAttachment, html: string) => ({ html, missing: [], skipped: [], links: [] })),
          },
        },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(TextViewerComponent);
  });

  async function show(value: FileAttachment, text: string | Uint8Array): Promise<HTMLElement> {
    fixture.componentRef.setInput('file', value);
    fixture.componentRef.setInput('blob', new Blob([text as BlobPart]));
    fixture.detectChanges();
    await fixture.whenStable();
    await new Promise(resolve => setTimeout(resolve));
    fixture.detectChanges();
    await fixture.whenStable();
    return fixture.nativeElement as HTMLElement;
  }

  const button = (el: HTMLElement, label: string) =>
    [...el.querySelectorAll('button')].find(b => b.textContent?.trim() === label) as HTMLButtonElement | undefined;

  it('shows a text file as text, never as markup', async () => {
    const el = await show(file({ name: 'notes.txt', file_type: 'text/plain' }), '<b>bold?</b>\nline two');
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe('<b>bold?</b>\nline two');
    expect(el.querySelector('b')).toBeNull();
  });

  it('renders an HTML page in a sandboxed frame, with its source a click away', async () => {
    const html = '<!doctype html><html><body><b>bold</b><script>document.title = "x"</script></body></html>';
    const el = await show(file({ name: 'index.html', file_type: 'text/html' }), html);
    await vi.waitFor(() => expect(el.querySelector('iframe')).not.toBeNull());
    const frame = el.querySelector('iframe')!;
    // Scripts run, in an opaque origin: nothing else is allowed.
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
    expect(frame.getAttribute('srcdoc')).toBe(html);
    // The page is in the frame, never in the app's own DOM.
    expect(el.querySelector('b')).toBeNull();
    expect(button(el, 'Page')?.getAttribute('aria-pressed')).toBe('true');

    button(el, 'Source')!.click();
    fixture.detectChanges();
    await fixture.whenStable();
    expect(el.querySelector('iframe')).toBeNull();
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe(html);
  });

  it('highlights code with a known language into static spans', async () => {
    const el = await show(file({ name: 'main.go', file_type: 'text/x-golang' }), 'package main');
    await vi.waitFor(() => expect(el.querySelector('pre.text-viewer__text--highlighted')).not.toBeNull());
    expect(fake.state.colorized).toEqual(['go']);
    expect(el.querySelector('pre.text-viewer__text span.mtk1')?.textContent).toBe('package main');
  });

  it('renders Markdown, with the raw text a click away', async () => {
    const el = await show(file({ name: 'notes.md', file_type: 'text/markdown' }), '# Title\n\nSome *text*.');
    expect(el.querySelector('markdown')).not.toBeNull();
    expect(el.querySelector('pre.text-viewer__text')).toBeNull();

    button(el, 'Raw')!.click();
    fixture.detectChanges();
    expect(el.querySelector('markdown')).toBeNull();
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe('# Title\n\nSome *text*.');
  });

  it('links [[Name]] entity references in formatted Markdown, but not in code or the raw text', async () => {
    const source = 'Fed [[Rex|the dog]]; met [[Ghost]].\n\n`[[Rex]]` is how to link.\n';
    const el = await show(file({ name: 'notes.md', file_type: 'text/markdown' }), source);
    await vi.waitFor(() => expect(el.querySelector('a.entity-link')).not.toBeNull());
    const link = el.querySelector<HTMLAnchorElement>('a.entity-link')!;
    expect(link.textContent).toBe('the dog');
    expect(link.getAttribute('href')).toBe('/memories?status=entities&entity=Rex');
    expect(el.querySelector('.entity-link--missing')?.textContent).toBe('Ghost');
    expect(el.querySelector('code')?.textContent).toBe('[[Rex]]');
    expect(entities.resolve).toHaveBeenCalledTimes(1);
    expect(entities.resolve).toHaveBeenCalledWith(['Rex', 'Ghost']);

    button(el, 'Raw')!.click();
    fixture.detectChanges();
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe(source);
  });

  it('renders LaTeX math in Markdown', async () => {
    const el = await show(file({ name: 'notes.md', file_type: 'text/markdown' }), 'Norm: $\\lVert x \\rVert$\n\n$$\nx_i^2\n$$');
    await vi.waitFor(() => expect(el.querySelectorAll('.katex')).toHaveLength(2));
    expect(el.querySelectorAll('.katex-display')).toHaveLength(1);
  });

  it('draws a Mermaid file, with its source a click away', async () => {
    const source = 'flowchart LR\n  A --> B\n';
    const el = await show(file({ name: 'flow.mmd', file_type: 'text/vnd.mermaid' }), source);
    expect(button(el, 'Diagram')).toBeDefined();
    await vi.waitFor(() =>
      expect(el.querySelector('.mermaid-diagram .mermaid-diagram__source')?.textContent).toBe('flowchart LR\n  A --> B'),
    );

    button(el, 'Raw')!.click();
    fixture.detectChanges();
    expect(el.querySelector('.mermaid-diagram')).toBeNull();
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe(source);
  });

  it('shows a CSV as a table with its header row', async () => {
    const el = await show(file({ name: 'scores.csv', file_type: 'text/csv' }), 'name,score\nAda,"9,5"\n');
    expect([...el.querySelectorAll('th')].map(th => th.textContent)).toEqual(['name', 'score']);
    expect([...el.querySelectorAll('td')].map(td => td.textContent)).toEqual(['Ada', '9,5']);
  });

  it('says so when a "text" file is really binary', async () => {
    const el = await show(file({ name: 'data.json', file_type: 'application/json' }), new Uint8Array([0x00, 0x01, 0x02, 0x00]));
    expect(el.textContent).toContain('does not look like text');
    expect(el.querySelector('pre.text-viewer__text')).toBeNull();
  });

  it('shows the newest bytes when the blob changes', async () => {
    await show(file(), 'first');
    const el = await show(file(), 'second');
    expect(el.querySelector('pre.text-viewer__text')?.textContent).toBe('second');
  });

  describe('comments', () => {
    const text = 'This is an inline comment in a text file';
    const txt = () =>
      ({ id: 'f-1', user_id: 'u', name: 'notes.txt', file_type: 'text/plain', created_at: '2026-11-01T00:00:00Z' }) as FileAttachment;

    it('shows the threads on the text, read-only without a saver', async () => {
      TestBed.inject(CommentsPanelState).open.set(null);
      textComments.state.stored = {
        contentVersion: 1,
        revision: 1,
        threads: [
          {
            id: 't',
            anchor: { start: 11, end: 25 },
            quote: 'inline comment',
            comments: [{ id: 't', authorId: 'author:Dana', authorName: 'Dana', createdAt: '2026-11-01T00:00:00Z', text: 'Hmm' }],
          },
        ],
      };
      const el = await show(txt(), text);
      await vi.waitFor(() => expect(fixture.componentInstance.comments.threads()).toHaveLength(1));
      fixture.detectChanges();
      expect(el.querySelector('app-comments-panel .thread__quote')?.textContent).toBe('inline comment');
      expect(fixture.componentInstance.canComment()).toBe(false);
      expect(el.querySelector('app-comments-panel .thread__reply')).toBeNull();
      expect(button(el, 'Comment')).toBeUndefined();
    });

    it('with a saver: comments on the selection and writes it straight away', async () => {
      saver.canComment.set(true);
      const el = await show(txt(), text);
      await vi.waitFor(() => expect(el.querySelector('pre.text-viewer__text')).not.toBeNull());
      const node = el.querySelector('pre.text-viewer__text')!.firstChild!;
      const range = document.createRange();
      range.setStart(node, 11);
      range.setEnd(node, 25);
      document.getSelection()!.removeAllRanges();
      document.getSelection()!.addRange(range);
      button(el, 'Comment')!.click();
      fixture.detectChanges();
      expect(el.querySelector('.thread--draft .thread__quote')?.textContent).toBe('inline comment');
      fixture.componentInstance.comments.create({ text: 'Rename?', mentions: [] });
      await vi.waitFor(() => expect(textComments.state.puts).toHaveLength(1));
      expect(textComments.state.puts[0]).toEqual(
        expect.objectContaining({ contentVersion: 1, threads: [expect.objectContaining({ anchor: { start: 11, end: 25 } })] }),
      );
    });
  });
  describe('a rendered page', () => {
    const page = () => file({ name: 'index.html', file_type: 'text/html', content_version: 3 });

    it('checks for its picture once it is ready, only for the page itself', async () => {
      const viewer = fixture.componentInstance;
      await show(page(), '<p>hi</p>');
      // The page gets a moment to settle first; on the real clock a busy machine can miss it.
      vi.useFakeTimers();
      try {
        viewer.onPageMessage({ type: 'ready', path: 'about.html', key: '' });
        viewer.onPageMessage({ type: 'ready', path: null, key: '' });
        expect(files.hasPreview).not.toHaveBeenCalled();
        await vi.advanceTimersByTimeAsync(1500);
      } finally {
        vi.useRealTimers();
      }
      expect(files.hasPreview).toHaveBeenCalledTimes(1);
      expect(files.hasPreview.mock.calls[0]![0]).toBe('f-1');
    });

    it('opens the menu of a mark it is right-clicked on, and replies or deletes there', async () => {
      saver.canComment.set(true);
      const viewer = fixture.componentInstance;
      await show(page(), '<p>hi</p>');
      const select = vi.spyOn(viewer.pageComments, 'select').mockImplementation(() => undefined);
      const remove = vi.spyOn(viewer.pageComments, 'remove').mockImplementation(() => undefined);

      viewer.onPageMessage({ type: 'menu', id: 't1', x: 10, y: 20 });
      expect(viewer.contextMenu()).toMatchObject({ threadId: 't1', range: null });
      viewer.menuReply();
      expect(select).toHaveBeenCalledWith('t1');
      expect(viewer.replyRequest()).toEqual({ threadId: 't1' });
      expect(viewer.contextMenu()).toBeNull();

      viewer.onPageMessage({ type: 'menu', id: 't2', x: 0, y: 0 });
      viewer.menuDelete();
      expect(remove).toHaveBeenCalledWith({ threadId: 't2', commentId: 't2' });

      // Without a way to write comments, there is no menu.
      saver.canComment.set(false);
      viewer.onPageMessage({ type: 'menu', id: 't3', x: 0, y: 0 });
      expect(viewer.contextMenu()).toBeNull();
    });

    it('comments on an element by picking it, and shows a chosen thread on the page', async () => {
      saver.canComment.set(true);
      const viewer = fixture.componentInstance;
      await show(page(), '<p>hi</p>');
      const pick = vi.spyOn(viewer.pageComments, 'togglePick').mockImplementation(() => undefined);
      const select = vi.spyOn(viewer.pageComments, 'select').mockImplementation(() => undefined);
      viewer.startComment();
      expect(pick).toHaveBeenCalled();
      viewer.selectThread('t9');
      expect(select).toHaveBeenCalledWith('t9');
    });
  });
});

import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterRenderEffect,
  computed,
  effect,
  inject,
  Injector,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { Router } from '@angular/router';
import { MarkdownModule } from 'ngx-markdown';

import { RemotePicturesDirective } from '../../../shared/ui/remote-pictures/remote-pictures.directive';
import { TableScrollDirective } from '../../../shared/ui/table-scroll/table-scroll.directive';
import { FileAttachment } from '../../../core/models/file-attachment.model';
import { renderLatexMath } from '../../../core/utils/latex-math.helpers';
import { ENTITY_LINKS, EntityLinkResolverService } from '../../../core/services/entity-link-resolver.service';
import { renderEntityLinks } from '../../../core/utils/entity-links';
import { asMermaidMarkdown, renderMermaid } from '../../../core/utils/mermaid.helpers';
import { CheckboxComponent } from '../../../shared/ui/checkbox/checkbox.component';
import { HtmlPreviewComponent } from '../../web-preview/html-preview.component';
import { PageComments } from '../../web-preview/page-comments';
import { PageBridgeEvent } from '../../web-preview/page-bridge';
import { PageSnapshot } from '../../web-preview/page-snapshot';
import { FileAttachmentService } from '../../../core/services/file-attachment.service';
import { FilePreview } from '../file-preview';
import { CommentAgentService, PageGrant } from '../../office/comments/comment-agent.service';
import { CommentPeopleService } from '../../office/comments/comment-people.service';
import { CommentsPanelComponent } from '../../office/comments/comments-panel.component';
import { CommentsPanelState } from '../../office/comments/comments-panel-state.service';
import { COMMENT_SAVER } from '../editors/file-editor';
import { TextCommentsState } from '../text-comments/text-comments-state';
import { TextCommentsService } from '../text-comments/text-comments.service';
import { RenderedTextMap } from '../text-comments/rendered-text-map';
import { CommentTextMap, TextDomMap } from '../text-comments/text-dom-map';
import { ViewerCommentSurface } from '../text-comments/viewer-comment-surface';
import { MONACO_LOADER, monacoLanguageFor } from '../editors/monaco/monaco-loader';
import { appTheme, monacoThemeFor } from '../editors/monaco/monaco-themes';
import {
  csvDelimiterFor,
  DecodedText,
  decodeTextPreview,
  FilePreviewKind,
  MAX_MARKDOWN_RENDER_CHARS,
  parseCsv,
  previewKindFor,
  rendersAsMarkdown,
} from '../../gallery/helpers/file-preview.helpers';

/** How long a page that loaded is given to draw itself before its picture is taken. */
const PAGE_PICTURE_DELAY_MS = 1500;

/** Code longer than this is shown plain: tokenizing it would stall the viewer. */
const MAX_HIGHLIGHT_CHARS = 200_000;

/**
 * Text, code, Markdown, CSV and HTML, read-only (ADR 0x043 §2): Markdown and CSV rendered, an HTML
 * page rendered in a sandboxed frame (ADR 0x050 §1), each with the raw text a click away; everything
 * else as text and never as markup.
 */
@Component({
  selector: 'app-text-viewer',
  standalone: true,
  imports: [MarkdownModule, RemotePicturesDirective, TableScrollDirective, CheckboxComponent, CommentsPanelComponent, HtmlPreviewComponent],
  templateUrl: './text-viewer.component.html',
  styleUrl: './text-viewer.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TextViewerComponent {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly document = inject(DOCUMENT);
  private readonly loadMonaco = inject(MONACO_LOADER);
  private readonly injector = inject(Injector);

  readonly file = input.required<FileAttachment>();
  readonly blob = input.required<Blob>();

  readonly kind = computed<FilePreviewKind>(() => previewKindFor(this.file()));
  readonly decoded = signal<DecodedText | null>(null);
  readonly failed = signal(false);
  /** Markdown, CSV and HTML: the rendered view (true) or the raw text. */
  readonly rendered = signal(true);
  readonly wrapLines = signal(true);

  readonly text = computed(() => this.decoded()?.text ?? '');
  /**
   * Code with a known language, highlighted by Monaco's tokenizer into static markup (ADR 0x043
   * §2): the phone's read-only view, and the raw view everywhere, without an editor instance.
   * Null until it is ready or when the language is unknown; the plain text shows meanwhile.
   */
  readonly highlighted = signal<string | null>(null);
  readonly markdownTooBig = computed(() => this.text().length > MAX_MARKDOWN_RENDER_CHARS);
  readonly csv = computed(() => (this.kind() === 'csv' && this.decoded() ? parseCsv(this.text(), csvDelimiterFor(this.file())) : null));
  readonly isHtml = computed(() => this.kind() === 'html');
  readonly canRender = computed(
    () => this.kind() === 'csv' || (this.isHtml() && this.text() !== '') || (rendersAsMarkdown(this.kind()) && !this.markdownTooBig()),
  );
  /** What the formatted view renders: the text, or a Mermaid file's source as a diagram fence. */
  readonly markdown = computed(() => (this.kind() === 'mermaid' ? asMermaidMarkdown(this.text()) : this.text()));
  readonly asMarkdown = computed(() => rendersAsMarkdown(this.kind()));
  readonly showRendered = computed(() => this.canRender() && this.rendered());

  private generation = 0;

  // --- comments (ADR 0x045): on the text, kept beside the file, written as they are made --------
  private readonly saver = inject(COMMENT_SAVER, { optional: true });
  readonly me = inject(CommentPeopleService).me;
  private readonly commentsApi = inject(TextCommentsService);
  private readonly commentAgent = inject(CommentAgentService);
  readonly comments = new TextCommentsState(
    this.commentsApi,
    this.me,
    () => this.comments.autosave(),
    () => this.saver?.showCurrentContent(),
    this.commentAgent.hooks(
      () => this.file(),
      () => this.pageGrant(),
    ),
  );
  private readonly panel = inject(CommentsPanelState);
  /** Text, Markdown and HTML carry comments; a file shown only in part (over 1 MB) does not. */
  readonly hasComments = computed(() => {
    const data = this.decoded();
    return (this.kind() === 'text' || this.isHtml() || rendersAsMarkdown(this.kind())) && !!data && !data.binary && !data.truncated;
  });
  /** Whether comments can be written here (the user may change the file), or only read. */
  /** Comments are shown once they have loaded: the server keeps none for some files it is shown (over 4 MB). */
  readonly showsComments = computed(() => this.hasComments() && this.comments.available());
  readonly canComment = computed(() => this.showsComments() && !!this.saver?.canComment());
  /** An HTML file shown as its page, whose comments are on its elements (ADR 0x050 §5). */
  readonly pageMode = computed(() => this.showRendered() && this.isHtml());
  readonly openCount = computed(() => (this.pageMode() ? this.pageComments.openCount() : this.comments.openCount()));
  readonly commentsOpen = computed(() => this.showsComments() && (this.panel.open() ?? this.openCount() > 0));
  readonly replyRequest = signal<{ threadId: string } | null>(null);
  /** The right-click menu over the text: where it opened, and on what. */
  readonly contextMenu = signal<{
    left: number;
    top: number;
    threadId: string | null;
    range: { start: number; end: number } | null;
  } | null>(null);
  private surface: ViewerCommentSurface | null = null;
  /** The rendered page, when an HTML file is shown as one. */
  private readonly preview = viewChild(HtmlPreviewComponent);
  /** Comments on the rendered page's elements (ADR 0x050 §5). */
  readonly pageComments = new PageComments(
    this.comments,
    action => this.preview()?.sendToPage(action),
    () => this.panel.open.set(true),
    () => this.canComment(),
    () => this.file(),
    () => this.preview()?.pageProject() ?? null,
    // A script's threads on the page's elements are kept with the script, saved as they change.
    file => {
      const state: TextCommentsState = new TextCommentsState(
        this.commentsApi,
        this.me,
        () => state.autosave(),
        // A save that finds the script changed since its comments were read reads it again.
        () => void this.pageComments.reload(file.id),
        this.commentAgent.hooks(
          () => file,
          () => this.pageGrant(),
        ),
      );
      return state;
    },
  );
  /** The page shown: its folder and the files it loaded, which a mention on one of its elements grants the agent. */
  private pageGrant(): PageGrant | null {
    const project = this.preview()?.pageProject();
    if (!project) return null;
    return { folder: project.folder, files: [...new Set([...project.servedFiles().values()].map(f => f.id))] };
  }
  private map: CommentTextMap | null = null;
  /** A thread chosen while the text was shown formatted, to show once the raw text is. */
  private revealAfterRender: string | null = null;

  constructor() {
    // The raw text's map is made whenever it is rendered; coloured text that does not line up
    // with the file falls back to the plain text, which always does.
    afterRenderEffect(() => {
      const html = this.highlighted();
      this.showRendered();
      this.text();
      this.commentsOpen();
      // Formatted Markdown is mapped once it has rendered (onMarkdownReady); a rendered page is in
      // its frame, where threads are not shown yet, so they are found in the source.
      if (this.showRendered()) {
        if (this.isHtml()) this.map = null;
        return;
      }
      const pre = this.host.nativeElement.querySelector<HTMLElement>('pre.text-viewer__text');
      this.map = pre && this.hasComments() ? TextDomMap.build(pre, this.text()) : null;
      if (pre && !this.map && html && this.hasComments()) {
        untracked(() => this.highlighted.set(null));
        return;
      }
      this.surface?.repaint();
      const pending = this.revealAfterRender;
      if (pending && this.map) {
        this.revealAfterRender = null;
        untracked(() => this.comments.select(pending));
      }
    });
    effect(() => {
      const state = this.comments.paintState();
      untracked(() => this.surface?.paint(state));
    });
    // The rendered page marks the threads' elements as they change.
    effect(() => {
      const marks = this.pageComments.marks();
      if (!this.showRendered() || !this.isHtml()) return;
      untracked(() => this.preview()?.sendToPage({ type: 'marks', marks }));
    });
    inject(DestroyRef).onDestroy(() => {
      this.surface?.dispose();
      if (this.pictureTimer) clearTimeout(this.pictureTimer);
    });
    // The viewer is reused from file to file: nothing of one page's comments carries over.
    effect(() => {
      this.file();
      untracked(() => this.pageComments.reset());
    });
    effect(() => {
      const blob = this.blob();
      const generation = ++this.generation;
      untracked(() => {
        this.decoded.set(null);
        this.failed.set(false);
        this.rendered.set(true);
      });
      void this.decode(blob, generation);
    });
  }

  onMarkdownReady(): void {
    void renderLatexMath(this.host.nativeElement);
    void renderMermaid(this.host.nativeElement);
    const markdown = this.host.nativeElement.querySelector<HTMLElement>('.text-viewer__markdown');
    // [[Name]] entity links (issue #431), before the comment map so it sees the shown text.
    if (markdown && this.injector.get(ENTITY_LINKS)) {
      renderEntityLinks(
        markdown,
        () => names => this.injector.get(EntityLinkResolverService).resolve(names),
        url => void this.injector.get(Router).navigateByUrl(url),
      );
    }
    // Comment anchors over the formatted text, found by their words.
    if (markdown && this.hasComments() && this.showRendered()) {
      this.map = new RenderedTextMap(markdown, this.text());
      this.surface?.repaint();
    }
  }

  private async decode(blob: Blob, generation: number): Promise<void> {
    try {
      const decoded = decodeTextPreview(new Uint8Array(await blob.arrayBuffer()));
      if (generation !== this.generation) return;
      this.decoded.set(decoded);
      this.highlighted.set(null);
      void this.loadComments(decoded.text, generation);
      if (
        (this.kind() === 'text' || this.isHtml()) &&
        !decoded.binary &&
        decoded.text.length > 0 &&
        decoded.text.length <= MAX_HIGHLIGHT_CHARS
      ) {
        void this.highlight(decoded.text, generation);
      }
    } catch {
      if (generation === this.generation) this.failed.set(true);
    }
  }

  private async loadComments(text: string, generation: number): Promise<void> {
    this.surface?.dispose();
    this.surface = null;
    if (!this.hasComments()) return;
    this.surface = new ViewerCommentSurface(text, () => this.map);
    this.comments.attach(this.surface);
    try {
      await this.comments.load(this.file().id);
    } catch {
      // A file the server cannot keep comments for (not text, too large) has none.
    }
    if (generation !== this.generation) return;
  }

  toggleComments(): void {
    this.panel.open.set(!this.commentsOpen());
  }

  closeComments(): void {
    this.panel.open.set(false);
  }

  /** The text selected in the raw view, or the word at the caret, as a range of the file's text. */
  private selectedRange(): { start: number; end: number } | null {
    const selection = this.document.getSelection();
    const map = this.map;
    if (!selection?.rangeCount || !map) return null;
    const range = selection.getRangeAt(0);
    const shown = this.host.nativeElement.querySelector(this.showRendered() ? '.text-viewer__markdown' : 'pre.text-viewer__text');
    if (!shown?.contains(range.commonAncestorContainer)) return null;
    if (!range.collapsed) return map.sourceRange(range);
    const at = map.offsetOf(range.startContainer, range.startOffset);
    return at === null ? null : this.wordAt(at);
  }

  private wordAt(offset: number): { start: number; end: number } | null {
    const text = this.text();
    const word = /[\p{L}\p{N}_]/u;
    let at = word.test(text[offset] ?? '') ? offset : word.test(text[offset - 1] ?? '') ? offset - 1 : -1;
    if (at < 0) return null;
    let start = at;
    while (start > 0 && word.test(text[start - 1])) start--;
    while (at < text.length && word.test(text[at])) at++;
    return { start, end: at };
  }

  /**
   * Starts a thread on the selection. In formatted Markdown the selection's words are found in the
   * source; when they cannot be, the raw text is shown to select in instead.
   */
  startComment(range = this.selectedRange()): void {
    if (!this.canComment()) return;
    // On a rendered page, a comment is on an element: pick it.
    if (this.showRendered() && this.isHtml()) {
      this.pageComments.togglePick();
      return;
    }
    this.panel.open.set(true);
    if (range) {
      this.comments.start(range);
      return;
    }
    if (this.showRendered()) this.rendered.set(false);
  }

  /** A thread chosen in the panel: shown where its words are, or in the raw text when the formatting hides them. */
  selectThread(threadId: string): void {
    if (this.pageMode()) {
      this.pageComments.select(threadId);
      return;
    }
    const at = this.comments.positions().get(threadId);
    if (this.showRendered() && at && !this.map?.range(at.start, at.end)) {
      this.revealAfterRender = threadId;
      this.rendered.set(false);
      return;
    }
    this.comments.select(threadId);
  }

  /** A click in the raw text: on commented text, its thread opens. */
  onTextClick(event: MouseEvent): void {
    const offset = this.offsetAt(event);
    if (offset !== null) this.comments.offsetChosen(offset);
  }

  onTextContextMenu(event: MouseEvent): void {
    if (!this.canComment() || !this.map) return;
    event.preventDefault();
    const box = this.host.nativeElement.getBoundingClientRect();
    const selected = this.selectedRange();
    const offset = this.offsetAt(event);
    const threadId = offset !== null && !selected ? this.comments.threadAt(offset) : null;
    const range = selected ?? (offset !== null ? this.wordAt(offset) : null);
    this.contextMenu.set({ left: event.clientX - box.left, top: event.clientY - box.top, threadId, range });
  }

  menuNewComment(): void {
    const menu = this.contextMenu();
    this.contextMenu.set(null);
    if (menu?.range) this.startComment(menu.range);
  }

  /** Pictures of the rendered page, stored as its preview for agents and the gallery (ADR 0x050 §8). */
  private pictureTimer: ReturnType<typeof setTimeout> | null = null;
  private readonly pageSnapshot = new PageSnapshot(action => this.preview()?.sendToPage(action));
  private readonly pagePreview = new FilePreview(
    inject(FileAttachmentService),
    () => this.pageSnapshot.draw(),
    // The files the page loaded besides itself, so a picture they left behind is known as such.
    () => {
      const page = this.file().id;
      const served = this.preview()?.pageProject()?.servedFiles() ?? new Map();
      return [...served.values()]
        .filter(f => f.id !== page && !!f.content_version)
        .map(f => ({ id: f.id, content_version: f.content_version! }))
        .slice(0, 100); // as many as the server keeps (storage.MaxPreviewSources)
    },
  );

  /** What the rendered page reports: its comments' events, a picture of it, and a mark's right-click menu. */
  onPageMessage(event: PageBridgeEvent): void {
    this.pageComments.handle(event);
    this.pageSnapshot.handle(event);
    // The stored page is shown: draw its preview if it has none of this version and of the files
    // it loaded, once its scripts had a moment to draw. A page that reloads because a file it
    // loads changed (an agent's edit) is drawn again the same way.
    // Only of the page itself, not one the user followed a link to in its frame.
    if (event.type === 'ready' && this.pageMode() && (event.path === null || event.path === this.file().name)) {
      const file = this.file();
      if (this.pictureTimer) clearTimeout(this.pictureTimer);
      this.pictureTimer = setTimeout(() => {
        this.pictureTimer = null;
        if (this.file() === file && this.pageMode()) void this.pagePreview.shown(file);
      }, PAGE_PICTURE_DELAY_MS);
    }
    if (event.type !== 'menu' || !this.canComment()) return;
    const frame = this.host.nativeElement.querySelector('app-html-preview')?.getBoundingClientRect();
    const box = this.host.nativeElement.getBoundingClientRect();
    if (!frame) return;
    this.contextMenu.set({ left: frame.left - box.left + event.x, top: frame.top - box.top + event.y, threadId: event.id, range: null });
  }

  menuReply(): void {
    const threadId = this.contextMenu()?.threadId;
    this.contextMenu.set(null);
    if (!threadId) return;
    if (this.pageMode()) this.pageComments.select(threadId);
    else this.comments.select(threadId);
    this.panel.open.set(true);
    this.replyRequest.set({ threadId });
  }

  menuDelete(): void {
    const threadId = this.contextMenu()?.threadId;
    this.contextMenu.set(null);
    if (!threadId) return;
    if (this.pageMode()) this.pageComments.remove({ threadId, commentId: threadId });
    else this.comments.remove({ threadId, commentId: threadId });
  }

  private offsetAt(event: MouseEvent): number | null {
    const doc = this.document as Document & { caretRangeFromPoint?(x: number, y: number): Range | null };
    const caret = doc.caretRangeFromPoint?.(event.clientX, event.clientY);
    return caret && this.map ? this.map.offsetOf(caret.startContainer, caret.startOffset) : null;
  }

  private async highlight(text: string, generation: number): Promise<void> {
    try {
      const monaco = await this.loadMonaco(this.document);
      const language = monacoLanguageFor(monaco, this.file().name);
      if (language === 'plaintext' || generation !== this.generation) return;
      // colorize paints with the active theme; follow the app's.
      monaco.editor.setTheme(monacoThemeFor(appTheme(this.document)));
      const html = await monaco.editor.colorize(text, language, { tabSize: 4 });
      // Monaco escapes the text and emits only spans with token classes; nothing from the file
      // reaches the DOM as markup.
      // Monaco's colorize output is spans with classes, which Angular's sanitizer keeps as they are,
      // so it goes through the sanitizer rather than around it.
      if (generation === this.generation) this.highlighted.set(html);
    } catch {
      // Highlighting is a nicety; the plain text is already shown.
    }
  }
}

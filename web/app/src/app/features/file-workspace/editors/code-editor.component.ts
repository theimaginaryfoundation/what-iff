import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  afterNextRender,
  computed,
  effect,
  inject,
  Injector,
  input,
  output,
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
import { previewKindFor, rendersAsMarkdown } from '../../gallery/helpers/file-preview.helpers';
import { FileEditor } from './file-editor';
import { CommentAgentService } from '../../office/comments/comment-agent.service';
import { CommentPeopleService } from '../../office/comments/comment-people.service';
import { CommentsPanelComponent } from '../../office/comments/comments-panel.component';
import { CommentsPanelState } from '../../office/comments/comments-panel-state.service';
import { MonacoCommentSurface } from '../text-comments/monaco-comment-surface';
import { PreviewCommentHighlights } from '../text-comments/preview-comment-highlights';
import { TextCommentsState } from '../text-comments/text-comments-state';
import { TextCommentThread, TextCommentsService } from '../text-comments/text-comments.service';
import { MONACO_LOADER, type Monaco, monacoLanguageFor, vfsUriFor } from './monaco/monaco-loader';
import { appTheme, followAppTheme, monacoThemeFor } from './monaco/monaco-themes';
import { HtmlPreviewComponent } from '../../web-preview/html-preview.component';
import { PageBridgeEvent } from '../../web-preview/page-bridge';
import { PageComments } from '../../web-preview/page-comments';

const PREVIEW_DEBOUNCE_MS = 250;
/** A page is rebuilt after a longer pause: each rebuild runs its scripts again. */
const PAGE_PREVIEW_DEBOUNCE_MS = 800;

/**
 * The code and Markdown editor (ADR 0x043 §2): Monaco over the file's text, with the language
 * picked from the file name and a rendered preview beside Markdown. The host owns saving; this
 * reports dirtiness, hands over the content, and asks to save on Ctrl+S.
 */
@Component({
  selector: 'app-code-editor',
  standalone: true,
  imports: [MarkdownModule, RemotePicturesDirective, TableScrollDirective, CommentsPanelComponent, HtmlPreviewComponent],
  templateUrl: './code-editor.component.html',
  styleUrl: './code-editor.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CodeEditorComponent implements FileEditor {
  private readonly document = inject(DOCUMENT);
  private readonly load = inject(MONACO_LOADER);
  private readonly injector = inject(Injector);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly editorHost = viewChild.required<ElementRef<HTMLElement>>('editor');

  readonly file = input.required<FileAttachment>();
  readonly blob = input.required<Blob>();
  readonly readOnly = input(false);
  /** Comments can be started where the text can be changed and the server keeps comments for the file. */
  readonly canStartComment = computed(() => !this.readOnly() && this.comments.available());

  readonly dirtyChange = output<boolean>();
  readonly saveRequested = output<void>();

  readonly dirty = signal(false);
  readonly state = signal<'loading' | 'ready' | 'error'>('loading');
  readonly language = signal('plaintext');
  /** Markdown, or a Mermaid file (drawn as a ```mermaid fence): both have a live preview. */
  readonly isMarkdown = computed(() => rendersAsMarkdown(previewKindFor(this.file())));
  /** An HTML page: rendered beside its source in a sandboxed frame (ADR 0x050 §1). */
  readonly isHtml = computed(() => previewKindFor(this.file()) === 'html');
  /** Only the code, as a read-only share shows it (ADR 0x051 §7): no preview beside it, no comments. */
  readonly codeOnly = input(false);
  readonly hasPreview = computed(() => !this.codeOnly() && (this.isMarkdown() || this.isHtml()));
  readonly showPreview = signal(true);

  // --- comments (ADR 0x045): kept beside the file, written once a save has stored the text ---------
  readonly me = inject(CommentPeopleService).me;
  private readonly commentsApi = inject(TextCommentsService);
  private readonly commentAgent = inject(CommentAgentService);
  readonly comments = new TextCommentsState(
    this.commentsApi,
    this.me,
    () => this.commentsChanged(),
    undefined,
    this.commentAgent.hooks(() => this.file()),
  );
  /** The page beside an HTML file's source. */
  private readonly preview = viewChild(HtmlPreviewComponent);
  /**
   * Comments on the page's elements (ADR 0x050 §5): the page file's own are this editor's, written
   * with the next save; a script's, on an element it made, are the script's, written at once.
   */
  readonly pageComments = new PageComments(
    this.comments,
    action => this.preview()?.sendToPage(action),
    () => this.panel.open.set(true),
    () => this.canStartComment(),
    () => this.file(),
    () => this.preview()?.pageProject() ?? null,
    file => {
      const state: TextCommentsState = new TextCommentsState(
        this.commentsApi,
        this.me,
        () => state.autosave(),
        // A save that finds the script changed since its comments were read reads it again.
        () => void this.pageComments.reload(file.id),
        this.commentAgent.hooks(() => file),
      );
      return state;
    },
  );
  private readonly panel = inject(CommentsPanelState);
  /** The panel opens by itself on a file with open threads, until the user opens or closes it. */
  readonly openCount = computed(() => (this.isHtml() ? this.pageComments.openCount() : this.comments.openCount()));
  readonly commentsOpen = computed(() => !this.codeOnly() && (this.panel.open() ?? this.openCount() > 0));
  /** Opens a thread's reply box in the panel (the right-click menu's "Reply to comment"). */
  readonly replyRequest = signal<{ threadId: string } | null>(null);
  /** Comments changed since they were last written. */
  private commentsDirty = false;
  private surface: MonacoCommentSurface | null = null;
  /** The threads shown over the Markdown preview, by their words. */
  private readonly previewComments = new PreviewCommentHighlights();
  /** The threads as they were when each blob handed to the host was made, anchored on its text. */
  private readonly handedOutComments = new WeakMap<Blob, TextCommentThread[]>();
  /** The comment mentions each blob content() handed out holds (TextCommentsState.mentionMark). */
  private readonly handedOutMentions = new WeakMap<Blob, number>();
  private refreshTimer: ReturnType<typeof setTimeout> | null = null;
  private onCommentKey: import('monaco-editor').editor.IContextKey<boolean> | null = null;
  readonly previewText = signal('');
  /** What the preview renders: the text, or a Mermaid file's source as a diagram fence. */
  readonly previewMarkdown = computed(() =>
    previewKindFor(this.file()) === 'mermaid' ? asMermaidMarkdown(this.previewText()) : this.previewText(),
  );

  private monaco: Monaco | null = null;
  private editor: import('monaco-editor').editor.IStandaloneCodeEditor | null = null;
  private model: import('monaco-editor').editor.ITextModel | null = null;
  private baseline = '';
  /** The text behind each blob handed to the host, and the latest one. */
  private readonly handedOut = new WeakMap<Blob, string>();
  private lastContent: Blob | null = null;
  private previewTimer: ReturnType<typeof setTimeout> | null = null;
  private rendered = false;
  private generation = 0;

  constructor() {
    afterNextRender(() => {
      this.rendered = true;
      void this.mount();
    });
    // The editor is reused from file to file: nothing of one page's comments carries over.
    effect(() => {
      this.file();
      untracked(() => this.pageComments.reset());
    });
    effect(() => {
      // Only new bytes reload the text. A rename or move changes file() and must not touch edits.
      const blob = this.blob();
      if (!this.rendered) return;
      // After a save the host hands back this editor's own bytes; reloading them would discard
      // what was typed since, and the undo history and cursor with it.
      if (blob === this.lastContent) return;
      untracked(() => void this.loadText(blob));
    });
    // The editor and the preview mark open threads' text, the active one more strongly.
    effect(() => {
      const state = this.comments.paintState();
      this.comments.positions();
      this.showPreview();
      untracked(() => {
        this.surface?.paint(state);
        this.paintPreview();
      });
    });
    // The page beside an HTML file's source marks the threads' elements as they change.
    effect(() => {
      const marks = this.pageComments.marks();
      if (!this.isHtml() || !this.showPreview()) return;
      untracked(() => this.preview()?.sendToPage({ type: 'marks', marks }));
    });
    const stopTheme = followAppTheme(this.document, theme => this.monaco?.editor.setTheme(theme));
    inject(DestroyRef).onDestroy(stopTheme);
    effect(() => {
      const readOnly = this.readOnly();
      untracked(() => this.editor?.updateOptions({ readOnly }));
    });
    inject(DestroyRef).onDestroy(() => this.teardown());
  }

  async content(): Promise<Blob> {
    const text = this.model?.getValue() ?? this.baseline;
    const blob = new Blob([text], { type: this.file().file_type || 'text/plain' });
    this.handedOut.set(blob, text);
    this.handedOutComments.set(blob, this.comments.snapshot());
    this.handedOutMentions.set(blob, this.comments.mentionMark());
    this.lastContent = blob;
    return blob;
  }

  markSaved(saved?: Blob): void {
    const current = this.model?.getValue() ?? this.baseline;
    // What was saved, which is not the current text if the user kept typing during the save.
    this.baseline = (saved && this.handedOut.get(saved)) ?? current;
    this.setDirty(current !== this.baseline || this.commentsDirty);
  }

  /** Writes the comments placed on what the save stored (FileEditor.saved). */
  async saved(file: FileAttachment, content: Blob): Promise<void> {
    const threads = this.handedOutComments.get(content) ?? this.comments.snapshot();
    // A file that never had comments has nothing to write.
    if (!threads.length && !this.hadComments) return;
    await this.comments.save(file.content_version ?? this.comments.placedOn, threads, this.handedOutMentions.get(content));
    this.hadComments = threads.length > 0;
    // Comments changed while the save ran (a reply posted meanwhile) are still unsaved.
    this.commentsDirty = this.comments.unsaved();
    this.setDirty((this.model?.getValue() ?? this.baseline) !== this.baseline || this.commentsDirty);
  }

  toggleComments(): void {
    this.panel.open.set(!this.commentsOpen());
  }

  closeComments(): void {
    this.panel.open.set(false);
  }

  /** Starts a thread on the selection (in the editor or the preview), or on the word at the caret. */
  startComment(): void {
    if (!this.canStartComment()) return;
    const range = this.previewSelection() ?? this.surface?.selectionOrWord();
    if (!range) return;
    this.comments.start(range);
    this.panel.open.set(true);
  }

  /** What the page beside the source reports; a mark's right-click opens its thread. */
  onPageMessage(event: PageBridgeEvent): void {
    this.pageComments.handle(event);
    if (event.type === 'menu') {
      this.pageComments.select(event.id);
      this.panel.open.set(true);
    }
  }

  selectThread(threadId: string): void {
    if (this.isHtml()) {
      this.pageComments.select(threadId);
      return;
    }
    this.comments.select(threadId);
    const at = this.comments.positions().get(threadId);
    if (at) this.previewComments.reveal(at);
  }

  /** A click in the preview on a thread's text makes it active, and shows it in the editor. */
  onPreviewClick(event: MouseEvent): void {
    const doc = this.document as Document & { caretRangeFromPoint?(x: number, y: number): Range | null };
    const caret = doc.caretRangeFromPoint?.(event.clientX, event.clientY);
    const offset = caret ? this.previewComments.offsetOf(caret.startContainer, caret.startOffset) : null;
    const threadId = offset !== null ? this.comments.threadAt(offset) : null;
    if (threadId) this.comments.select(threadId);
  }

  /** What is selected in the preview, as a range of the text. */
  private previewSelection(): { start: number; end: number } | null {
    const selection = this.document.getSelection();
    const preview = this.previewRoot();
    if (!selection?.rangeCount || selection.isCollapsed || !preview) return null;
    const range = selection.getRangeAt(0);
    if (!preview.contains(range.commonAncestorContainer)) return null;
    return this.previewComments.sourceRange(range);
  }

  private previewRoot(): HTMLElement | null {
    return this.isMarkdown() && this.showPreview() ? this.host.nativeElement.querySelector<HTMLElement>('.code-editor__markdown') : null;
  }

  private paintPreview(): void {
    this.previewComments.paint(this.previewRoot(), this.model?.getValue() ?? '', this.comments.positions(), this.comments.paintState());
  }

  private replyAtCaret(): void {
    const threadId = this.threadAtCaret();
    if (!threadId) return;
    this.comments.select(threadId);
    this.panel.open.set(true);
    this.replyRequest.set({ threadId });
  }

  private deleteAtCaret(): void {
    const threadId = this.threadAtCaret();
    if (threadId) this.comments.remove({ threadId, commentId: threadId });
  }

  private threadAtCaret(): string | null {
    const position = this.editor?.getPosition();
    if (!position || !this.model) return null;
    return this.comments.threadAt(this.model.getOffsetAt(position));
  }

  private commentsChanged(): void {
    this.commentsDirty = true;
    this.setDirty(true);
  }

  /** Whether the file has threads stored, so a save that removed the last one still writes. */
  private hadComments = false;

  /** Hooks comments up to the editor: marks, the caret, the right-click menu and Ctrl+Alt+M. */
  private attachComments(monaco: Monaco): void {
    const editor = this.editor;
    const model = this.model;
    if (!editor || !model) return;
    this.surface?.dispose();
    this.surface = new MonacoCommentSurface(monaco, editor, model);
    this.comments.attach(this.surface);
    if (this.onCommentKey) return;
    this.onCommentKey = editor.createContextKey('whatiffOnComment', false);
    editor.onDidChangeCursorSelection(event => {
      const offset = model.getOffsetAt(event.selection.getPosition());
      this.onCommentKey?.set(!!this.comments.threadAt(offset));
      // Only the user moving the caret picks a thread; edits and reveals move it too.
      if (event.source === 'mouse' || event.source === 'keyboard') this.comments.offsetChosen(offset);
    });
    editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyMod.Alt | monaco.KeyCode.KeyM, () => this.startComment());
    const menu = (id: string, label: string, order: number, precondition: string, run: () => void) =>
      editor.addAction({ id, label, contextMenuGroupId: '0_whatiff_comments', contextMenuOrder: order, precondition, run });
    menu('whatiff.text.comment.new', 'New comment', 1, '!whatiffOnComment', () => this.startComment());
    menu('whatiff.text.comment.reply', 'Reply to comment', 1, 'whatiffOnComment', () => this.replyAtCaret());
    menu('whatiff.text.comment.delete', 'Delete comment', 2, 'whatiffOnComment', () => this.deleteAtCaret());
  }

  togglePreview(): void {
    this.showPreview.update(v => !v);
  }

  onMarkdownReady(): void {
    void renderLatexMath(this.host.nativeElement);
    void renderMermaid(this.host.nativeElement);
    // [[Name]] entity links (issue #431), before the comments are painted over the shown text.
    const preview = this.previewRoot();
    if (preview && this.injector.get(ENTITY_LINKS)) {
      renderEntityLinks(
        preview,
        () => names => this.injector.get(EntityLinkResolverService).resolve(names),
        url => void this.injector.get(Router).navigateByUrl(url),
      );
    }
    this.paintPreview();
  }

  private async mount(): Promise<void> {
    try {
      this.monaco = await this.load(this.document);
    } catch {
      this.state.set('error');
      return;
    }
    await this.loadText(this.blob());
  }

  private async loadText(blob: Blob): Promise<void> {
    const generation = ++this.generation;
    const monaco = this.monaco;
    if (!monaco) return;
    let text: string;
    try {
      text = await blob.text();
    } catch {
      if (generation === this.generation) this.state.set('error');
      return;
    }
    if (generation !== this.generation) return;
    const file = this.file();
    const language = monacoLanguageFor(monaco, file.name);
    this.language.set(language);
    const uri = vfsUriFor(monaco, file);
    if (!this.model || this.model.uri.toString() !== uri.toString()) {
      this.model?.dispose();
      this.model = monaco.editor.getModel(uri) ?? monaco.editor.createModel(text, language, uri);
      this.model.setValue(text);
      this.model.onDidChangeContent(() => this.onContentChanged());
      if (!this.editor) {
        this.editor = monaco.editor.create(this.editorHost().nativeElement, {
          model: this.model,
          theme: monacoThemeFor(appTheme(this.document)),
          automaticLayout: true,
          readOnly: this.readOnly(),
          minimap: { enabled: false },
          wordWrap: language === 'markdown' || language === 'plaintext' ? 'on' : 'off',
          scrollBeyondLastLine: false,
        });
        this.editor.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => this.saveRequested.emit());
      } else {
        this.editor.setModel(this.model);
      }
    } else {
      this.model.setValue(text);
    }
    this.baseline = text;
    this.commentsDirty = false;
    this.setDirty(false);
    this.previewText.set(text);
    this.state.set('ready');
    this.attachComments(monaco);
    // Code only (a share) has no comments to show.
    if (this.codeOnly()) return;
    try {
      await this.comments.load(file.id);
      this.hadComments = this.comments.threads().length > 0;
    } catch {
      // A file the server cannot keep comments for (not text, too large) has none.
    }
  }

  private onContentChanged(): void {
    const value = this.model?.getValue() ?? '';
    this.setDirty(value !== this.baseline || this.commentsDirty);
    // Where the threads are is read once typing pauses.
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    this.refreshTimer = setTimeout(() => this.comments.refresh(), 150);
    if (this.hasPreview()) {
      if (this.previewTimer) clearTimeout(this.previewTimer);
      this.previewTimer = setTimeout(() => this.previewText.set(value), this.isHtml() ? PAGE_PREVIEW_DEBOUNCE_MS : PREVIEW_DEBOUNCE_MS);
    }
  }

  private setDirty(dirty: boolean): void {
    if (this.dirty() === dirty) return;
    this.dirty.set(dirty);
    this.dirtyChange.emit(dirty);
  }

  private teardown(): void {
    this.generation += 1;
    if (this.previewTimer) clearTimeout(this.previewTimer);
    if (this.refreshTimer) clearTimeout(this.refreshTimer);
    this.comments.attach(null);
    this.previewComments.dispose();
    this.surface = null;
    this.editor?.dispose();
    this.model?.dispose();
    this.editor = null;
    this.model = null;
  }
}

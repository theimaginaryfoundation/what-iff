import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, ElementRef, computed, inject, input } from '@angular/core';
import { MarkdownModule } from 'ngx-markdown';

import { FileAttachment, isImageAttachment } from '../../../../core/models/file-attachment.model';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { FileAttachmentService } from '../../../../core/services/file-attachment.service';
import { writeTextToClipboard } from '../../../../core/utils/clipboard.helpers';
import { renderLatexMath } from '../../../../core/utils/latex-math.helpers';
import { renderMermaid } from '../../../../core/utils/mermaid.helpers';
import { DIAGRAMS_URL } from '../../../diagrams/diagram-site.config';
import { FileWorkspaceService } from '../../../file-workspace/file-workspace.service';
import { previewKindFor } from '../../../gallery/helpers/file-preview.helpers';
import { DownloadIconComponent } from '../../../../shared/ui/icons/icons';
import { TableScrollDirective } from '../../../../shared/ui/table-scroll/table-scroll.directive';
import { TooltipDirective } from '../../../../shared/ui/tooltip/tooltip.directive';
import { addBlockCopyButtons } from '../../helpers/block-copy.helpers';
import { UNDESCRIBED_IMAGE_ALT, buildClipboardPayload } from '../../helpers/html-clipboard.helpers';
import { extractImages } from '../../helpers/message-content.helpers';
import { saveAttachment } from '../../helpers/attachment-download.helpers';
import { MessageImageAttachmentsComponent } from './message-image-attachments.component';

@Component({
  selector: 'app-message-content',
  standalone: true,
  imports: [MarkdownModule, MessageImageAttachmentsComponent, DownloadIconComponent, TableScrollDirective, TooltipDirective],
  template: `
    <markdown
      uiTableScroll
      class="message-content__markdown prose prose-sm max-w-none dark:prose-invert"
      [class.message-content__markdown--preserve-breaks]="preserveLineBreaks()"
      [data]="content()"
      (copy)="onCopy($event)"
      (ready)="onMarkdownReady()"
    ></markdown>

    @if (images().length) {
      <div class="mt-3 grid gap-2 sm:grid-cols-2">
        @for (image of images(); track image.src) {
          <img
            class="max-h-72 rounded-xl border border-border-base object-cover"
            [src]="image.src"
            [alt]="image.alt || undescribedImageAlt"
          />
        }
      </div>
    }

    @if (imageAttachments().length) {
      <app-message-image-attachments [attachments]="imageAttachments()" [size]="imageSize()" />
    }

    @if (diagramAttachments().length) {
      <app-message-image-attachments [attachments]="diagramAttachments()" kind="diagram" />
    }

    @if (nonImageAttachments().length) {
      <div class="mt-3 flex flex-wrap gap-2">
        @for (attachment of nonImageAttachments(); track attachment.id) {
          <span class="message-attachment" data-testid="message-attachment">
            <button
              type="button"
              class="message-attachment__open"
              [attr.aria-label]="'Open ' + attachment.name"
              (click)="openAttachment(attachment)"
            >
              {{ attachment.name }}
            </button>
            <button
              type="button"
              class="message-attachment__download"
              [attr.aria-label]="'Download ' + attachment.name"
              uiTooltip="Download"
              (click)="downloadAttachment(attachment)"
            >
              <ui-download-icon [size]="12" />
            </button>
          </span>
        }
      </div>
    }
  `,
  styles: [
    `
      :host {
        display: block;
        min-width: 0;
        max-width: 100%;
      }

      .message-attachment {
        align-items: stretch;
        border: 1px solid var(--color-border-base);
        border-radius: 9999px;
        display: inline-flex;
        overflow: hidden;
      }

      .message-attachment__open,
      .message-attachment__download {
        background: var(--color-surface-muted);
        border: 0;
        color: var(--color-text-secondary);
        cursor: pointer;
        font-size: 0.75rem;
      }

      .message-attachment__open {
        padding: 0.25rem 0.5rem 0.25rem 0.75rem;
      }

      .message-attachment__download {
        align-items: center;
        border-left: 1px solid var(--color-border-base);
        display: inline-flex;
        padding: 0 0.5rem;
      }

      .message-attachment__open:hover,
      .message-attachment__download:hover {
        color: var(--color-text-primary);
      }

      :host ::ng-deep .message-content__markdown {
        max-width: 100%;
        min-width: 0;
        overflow-wrap: anywhere;
        word-break: break-word;
      }

      :host ::ng-deep .message-content__markdown p,
      :host ::ng-deep .message-content__markdown li,
      :host ::ng-deep .message-content__markdown blockquote {
        overflow-wrap: anywhere;
        word-break: break-word;
      }

      :host ::ng-deep .message-content__markdown--preserve-breaks p {
        white-space: pre-wrap;
      }

      :host ::ng-deep pre {
        overflow-x: hidden;
        max-width: 100%;
        white-space: pre-wrap;
        overflow-wrap: anywhere;
        word-break: break-word;
      }

      /* KaTeX positions glyphs itself; the wrapping rules above would split formulas mid-symbol. */
      :host ::ng-deep .katex {
        overflow-wrap: normal;
        word-break: normal;
      }

      :host ::ng-deep code {
        white-space: pre-wrap;
        overflow-wrap: anywhere;
        word-break: break-word;
      }

      /* Per-block copy buttons (block-copy.helpers.ts): hover-revealed on desktop, always shown on touch. */
      :host ::ng-deep .md-copy-block {
        position: relative;
      }

      :host ::ng-deep .md-copy-block--code > pre,
      :host ::ng-deep .md-copy-block--blockquote > blockquote {
        padding-right: 2.5rem;
      }

      /* Tables get a gutter beside the header row rather than covering its last cell. */
      :host ::ng-deep .md-copy-block--table {
        padding-right: 2rem;
      }

      :host ::ng-deep .message-content__markdown > .md-copy-block:first-child > :first-child {
        margin-top: 0;
      }

      :host ::ng-deep .message-content__markdown > .md-copy-block:last-child > :first-child {
        margin-bottom: 0;
      }

      :host ::ng-deep .md-copy-block__button {
        align-items: center;
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.375rem;
        color: var(--color-text-secondary);
        cursor: pointer;
        display: inline-flex;
        gap: 0.25rem;
        line-height: 1;
        opacity: 0;
        padding: 0.3rem;
        position: absolute;
        right: 0.375rem;
        top: 0.375rem;
        transition: opacity 150ms ease;
        user-select: none;
        z-index: 1;
      }

      :host ::ng-deep .md-copy-block--table > .md-copy-block__button {
        right: 0;
        top: 0.25rem;
      }

      :host ::ng-deep .md-copy-block:hover > .md-copy-block__button,
      :host ::ng-deep .md-copy-block__button:focus-visible,
      :host ::ng-deep .md-copy-block__button--copied,
      :host ::ng-deep .md-copy-block__button--failed {
        opacity: 1;
      }

      :host ::ng-deep .md-copy-block__button:hover,
      :host ::ng-deep .md-copy-block__button:focus-visible {
        border-color: var(--color-text-secondary);
        color: var(--color-text-primary);
      }

      :host ::ng-deep .md-copy-block__button--copied {
        border-color: var(--color-accent);
        color: var(--color-accent);
      }

      :host ::ng-deep .md-copy-block__button--failed {
        border-color: var(--color-danger);
        color: var(--color-danger);
      }

      /* Drawn by CSS so the words never join a text selection of the message. */
      :host ::ng-deep .md-copy-block__button--copied::after {
        content: 'Copied!';
        font-size: 0.7rem;
        font-weight: 600;
      }

      :host ::ng-deep .md-copy-block__button--failed::after {
        content: 'Copy failed';
        font-size: 0.7rem;
        font-weight: 600;
      }

      @media (hover: none) {
        :host ::ng-deep .md-copy-block__button {
          opacity: 1;
        }
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageContentComponent {
  private readonly document = inject(DOCUMENT);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly files = inject(FileAttachmentService);
  private readonly confirmations = inject(ConfirmationService);
  private readonly workspace = inject(FileWorkspaceService);
  private readonly diagramsSite = inject(DIAGRAMS_URL);

  protected readonly undescribedImageAlt = UNDESCRIBED_IMAGE_ALT;
  readonly content = input('');
  readonly attachments = input<readonly FileAttachment[]>([]);
  readonly preserveLineBreaks = input(false);
  /** Variant used for image attachments; user turns pass 'full' so the picture isn't an upscaled thumbnail. */
  readonly imageSize = input<'thumbnail' | 'full'>('thumbnail');
  readonly images = computed(() => extractImages(this.content()));
  readonly imageAttachments = computed(() => this.attachments().filter(isImageAttachment));
  /** draw.io diagrams, shown by their picture as images are, where the app has a diagram editor (ADR 0x049 §8). */
  readonly diagramAttachments = computed(() => (this.diagramsSite ? this.attachments().filter(isDiagramAttachment) : []));
  readonly nonImageAttachments = computed(() =>
    this.attachments().filter(attachment => !isImageAttachment(attachment) && !this.diagramAttachments().includes(attachment)),
  );

  onMarkdownReady(): void {
    void renderLatexMath(this.host.nativeElement);
    void renderMermaid(this.host.nativeElement);
    const markdown = this.host.nativeElement.querySelector<HTMLElement>('.message-content__markdown');
    if (markdown) {
      addBlockCopyButtons(markdown, {
        markdown: () => this.content(),
        copy: text => writeTextToClipboard(this.document, text),
      });
    }
  }

  onCopy(event: ClipboardEvent): void {
    const selection = this.document.defaultView?.getSelection();
    if (!selection || selection.isCollapsed) {
      return;
    }
    const clipboard = event.clipboardData;
    if (!clipboard) {
      return;
    }
    const payload = buildClipboardPayload(this.document, selection);
    if (!payload.plainText.trim()) {
      return;
    }
    event.preventDefault();
    clipboard.setData('text/plain', payload.plainText);
    if (payload.html) {
      clipboard.setData('text/html', payload.html);
    }
  }

  /** Opens the file in the workspace beside the thread (ADR 0x043 §5), without leaving the message. */
  openAttachment(attachment: FileAttachment): void {
    this.workspace.requestOpen(attachment.id);
  }

  downloadAttachment(attachment: FileAttachment): void {
    const fileName = attachment.name || `attachment-${attachment.id}`;
    saveAttachment(this.files.downloadFileAttachment(attachment.id), fileName, this.confirmations);
  }
}

function isDiagramAttachment(attachment: FileAttachment): boolean {
  return !isImageAttachment(attachment) && previewKindFor(attachment) === 'diagram';
}

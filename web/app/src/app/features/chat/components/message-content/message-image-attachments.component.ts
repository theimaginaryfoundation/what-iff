import { CommonModule } from '@angular/common';
import { HttpClient } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';

import { FileAttachment } from '../../../../core/models/file-attachment.model';
import { AuthImagePipe } from '../../../../core/pipes/auth-image.pipe';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { FileAttachmentService } from '../../../../core/services/file-attachment.service';
import { ImageGalleryService } from '../../../../core/services/image-gallery.service';
import { DiagramPictures } from '../../../diagrams/diagram-pictures.service';
import { FileWorkspaceService } from '../../../file-workspace/file-workspace.service';
import { saveAttachment } from '../../helpers/attachment-download.helpers';
import { ImageIconComponent } from '../../../../shared/ui/icons/icons';

@Component({
  selector: 'app-message-image-attachments',
  standalone: true,
  imports: [CommonModule, AuthImagePipe, ImageIconComponent],
  template: `
    <div class="message-images" [class.message-images--full]="size() === 'full'" aria-label="Message images">
      @for (attachment of attachments(); track attachment.id) {
        <figure class="message-images__card">
          <button type="button" class="message-images__preview" [attr.aria-label]="'Open ' + attachment.name" (click)="open(attachment)">
            @if (kind() === 'diagram') {
              @if (diagramPictures.picture(attachment) | async; as src) {
                <img class="message-images__diagram" [src]="src" [alt]="attachment.name" loading="lazy" />
              }
            } @else if (previewUrl(attachment) | authImage | async; as src) {
              <img [src]="src" [alt]="attachment.name" loading="lazy" />
            }
          </button>
          <figcaption class="message-images__footer">
            <span class="message-images__name">
              <ui-image-icon [size]="14" />
              <span>{{ attachment.name }}</span>
            </span>
            <button type="button" class="message-images__download" (click)="download(attachment)">Download</button>
          </figcaption>
        </figure>
      }
    </div>
  `,
  styles: [
    `
      .message-images {
        display: grid;
        gap: 0.75rem;
        margin-top: 0.75rem;
      }

      .message-images__card {
        background: var(--color-surface-base);
        border: 1px solid var(--color-border-base);
        border-radius: 0.875rem;
        margin: 0;
        overflow: hidden;
        max-width: min(28rem, 100%);
      }

      .message-images__preview {
        align-items: center;
        background: var(--color-surface-muted);
        border: 0;
        cursor: zoom-in;
        display: flex;
        justify-content: center;
        max-height: 18rem;
        min-height: 8rem;
        overflow: hidden;
        padding: 0;
        width: 100%;
      }

      .message-images__preview img {
        display: block;
        max-height: 18rem;
        max-width: 100%;
        object-fit: contain;
        width: 100%;
      }

      /* Full-resolution images keep their natural size (never stretched), only shrinking to fit. */
      .message-images--full .message-images__preview img {
        height: auto;
        max-height: 18rem;
        max-width: 100%;
        width: auto;
      }

      /* A diagram's picture is drawn on white (ADR 0x049 §8), so it sits on white in both themes. */
      .message-images__preview:has(.message-images__diagram) {
        background: #ffffff;
        padding: 0.75rem;
      }

      .message-images__footer,
      .message-images__name {
        align-items: center;
        display: flex;
        min-width: 0;
      }

      .message-images__footer {
        gap: 0.625rem;
        justify-content: space-between;
        padding: 0.5rem 0.625rem;
      }

      .message-images__name {
        color: var(--color-text-secondary);
        flex: 1;
        font-size: 0.75rem;
        gap: 0.375rem;
      }

      .message-images__name span:last-child {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }

      .message-images__download {
        border: 1px solid var(--color-border-base);
        border-radius: 999px;
        color: var(--color-text-secondary);
        flex-shrink: 0;
        font-size: 0.6875rem;
        font-weight: 700;
        padding: 0.1875rem 0.5rem;
      }

      .message-images__download:hover,
      .message-images__download:focus-visible {
        color: var(--color-accent);
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MessageImageAttachmentsComponent {
  readonly attachments = input<readonly FileAttachment[]>([]);
  /**
   * Which stored variant to display. The thumbnail is a 256px JPEG, which looks soft once it fills
   * the card; user turns ask for 'full' (the upload-normalized original) instead.
   */
  readonly size = input<'thumbnail' | 'full'>('thumbnail');
  /** Images, or draw.io diagrams shown by their picture (DiagramPictures). */
  readonly kind = input<'image' | 'diagram'>('image');

  private readonly http = inject(HttpClient);
  private readonly imageGallery = inject(ImageGalleryService);
  private readonly workspace = inject(FileWorkspaceService);
  private readonly files = inject(FileAttachmentService);
  private readonly confirmations = inject(ConfirmationService);
  readonly diagramPictures = inject(DiagramPictures);

  previewUrl(attachment: FileAttachment): string {
    return this.imageGallery.getImageUrl(attachment.id, this.size());
  }

  /** Opens the image in the workspace beside the thread (ADR 0x043 §5). */
  open(attachment: FileAttachment): void {
    this.workspace.requestOpen(attachment.id);
  }

  download(attachment: FileAttachment): void {
    if (this.kind() === 'diagram') {
      const fileName = attachment.name || `diagram-${attachment.id}.drawio`;
      saveAttachment(this.files.downloadFileAttachment(attachment.id), fileName, this.confirmations);
      return;
    }
    const image$ = this.http.get(this.imageGallery.getImageUrl(attachment.id, 'full'), { responseType: 'blob' });
    saveAttachment(image$, attachment.name || `image-${attachment.id}`, this.confirmations);
  }
}

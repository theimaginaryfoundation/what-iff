import { DestroyRef, Directive, ElementRef, inject } from '@angular/core';
import { MarkdownComponent } from 'ngx-markdown';

import { REMOTE_PICTURE_CLASS } from '../../../core/utils/remote-media.helpers';

/**
 * Addresses of the pictures the reader has asked for since the page was opened. A reply is rendered
 * anew for every piece that streams in, and again in another element once it is finished.
 */
const shown = new Set<string>();

/**
 * Shows a picture from another site where rendered Markdown holds a link to it, once the reader
 * clicks that link. Without this directive the link opens the picture in a new tab.
 */
@Directive({ selector: 'markdown[uiRemotePictures]', standalone: true, host: { '(click)': 'onClick($event)' } })
export class RemotePicturesDirective {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;

  constructor() {
    const ready = inject(MarkdownComponent, { self: true }).ready.subscribe(() => this.restore());
    inject(DestroyRef).onDestroy(() => ready.unsubscribe());
  }

  onClick(event: MouseEvent): void {
    // With a modifier key the browser opens the link as usual.
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const link = (event.target as Element).closest<HTMLAnchorElement>(`a.${REMOTE_PICTURE_CLASS}`);
    if (!link) return;
    event.preventDefault();
    shown.add(link.href);
    show(link);
  }

  private restore(): void {
    for (const link of Array.from(this.host.querySelectorAll<HTMLAnchorElement>(`a.${REMOTE_PICTURE_CLASS}`))) {
      if (shown.has(link.href)) show(link);
    }
  }
}

function show(link: HTMLAnchorElement): void {
  const img = link.ownerDocument.createElement('img');
  img.referrerPolicy = 'no-referrer';
  img.alt = link.dataset['alt'] || 'Image';
  img.src = link.href;
  link.replaceWith(img);
}

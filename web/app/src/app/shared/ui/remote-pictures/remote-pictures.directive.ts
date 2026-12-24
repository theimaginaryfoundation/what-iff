import { DestroyRef, Directive, ElementRef, InjectionToken, inject } from '@angular/core';
import { MarkdownComponent } from 'ngx-markdown';

import { REMOTE_PICTURE_CLASS, UNDESCRIBED_IMAGE_ALT } from '../../../core/utils/remote-media.helpers';

/**
 * Whether a picture may be shown in the text. The share site sets it false (readOnlyViewerProviders):
 * its Content-Security-Policy allows no picture from another site, so the link opens a new tab there.
 */
export const REMOTE_PICTURES_IN_PLACE = new InjectionToken<boolean>('REMOTE_PICTURES_IN_PLACE', {
  providedIn: 'root',
  factory: () => true,
});

/**
 * Addresses of the pictures the reader has asked for since the page was opened. A reply is rendered
 * anew for every piece that streams in, and again in another element once it is finished.
 */
const shown = new Set<string>();

/** Addresses that did not load as a picture: their links open a new tab. */
const failed = new Set<string>();

/**
 * Shows a picture from another site where rendered Markdown holds a link to it, once the reader
 * clicks that link. Without this directive the link opens the picture in a new tab, as it does once
 * the picture has failed to load.
 */
@Directive({ selector: 'markdown[uiRemotePictures]', standalone: true, host: { '(click)': 'onClick($event)' } })
export class RemotePicturesDirective {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef).nativeElement;

  private readonly inPlace = inject(REMOTE_PICTURES_IN_PLACE);

  constructor() {
    const ready = inject(MarkdownComponent, { self: true }).ready.subscribe(() => this.restore());
    inject(DestroyRef).onDestroy(() => ready.unsubscribe());
  }

  onClick(event: MouseEvent): void {
    if (!this.inPlace) return;
    // With a modifier key the browser opens the link as usual.
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    const link = (event.target as Element).closest<HTMLAnchorElement>(`a.${REMOTE_PICTURE_CLASS}`);
    if (!link || failed.has(link.href)) return;
    event.preventDefault();
    shown.add(link.href);
    show(link);
  }

  private restore(): void {
    for (const link of Array.from(this.host.querySelectorAll<HTMLAnchorElement>(`a.${REMOTE_PICTURE_CLASS}`))) {
      if (failed.has(link.href)) offerToOpen(link);
      else if (shown.has(link.href)) show(link);
    }
  }
}

function show(link: HTMLAnchorElement): void {
  const img = link.ownerDocument.createElement('img');
  img.referrerPolicy = 'no-referrer';
  img.alt = link.dataset['alt'] || UNDESCRIBED_IMAGE_ALT;
  img.addEventListener('error', () => {
    failed.add(link.href);
    offerToOpen(link);
    img.replaceWith(link);
  });
  img.src = link.href;
  link.replaceWith(img);
}

function offerToOpen(link: HTMLAnchorElement): void {
  link.textContent = (link.textContent ?? '').replace(/^Show/, 'Open');
}

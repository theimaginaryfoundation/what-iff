import { SecurityContext, inject } from '@angular/core';
import { DomSanitizer } from '@angular/platform-browser';

import { isOwnUrl } from './request-origin.helpers';

/** A link standing in for a picture on another site; RemotePicturesDirective shows the picture on a click. */
export const REMOTE_PICTURE_CLASS = 'remote-picture';

/** The alt text of a shown picture that has no description of its own; it is not worth copying. */
export const UNDESCRIBED_IMAGE_ALT = 'Image';

/** What the sanitizer lets through that a browser requests by itself. */
const LOADS_MEDIA = /<(?:img|picture|video|audio|source|track)\b|\sbackground=/i;

/**
 * The sanitizer for rendered Markdown (ngx-markdown's `SANITIZE`): Angular's HTML sanitizer, then
 * nothing that loads from another site by itself. Markdown here is written by models, files and
 * other people, and a picture's address reaches its host as soon as the text is shown, so the
 * reader decides. It works on the finished HTML, so Markdown images, reference images and HTML
 * tags are all covered.
 */
export function markdownSanitizer(): (html: string) => string {
  const sanitizer = inject(DomSanitizer);
  return html => withoutRemoteMedia(sanitizer.sanitize(SecurityContext.HTML, html) ?? '');
}

/** Sanitized HTML with links in place of the pictures, video and audio that another site serves. */
function withoutRemoteMedia(html: string): string {
  if (!LOADS_MEDIA.test(html)) return html;
  // A parsed document that is never shown loads nothing.
  const { body } = new DOMParser().parseFromString(html, 'text/html');

  for (const media of Array.from(body.querySelectorAll('video, audio'))) {
    const parts = [media, ...Array.from(media.querySelectorAll('source, track'))];
    const urls = parts.flatMap(part => ['src', 'poster'].map(name => part.getAttribute(name))).filter(url => url !== null);
    const remote = urls.find(url => !isOwnUrl(url));
    if (remote) replaceWithLink(media, remote, `Open ${media.localName} from ${hostOf(remote)}`);
  }
  // A picture's other sizes and formats: its img is enough, and is checked below.
  for (const source of Array.from(body.querySelectorAll('picture > source'))) source.remove();
  for (const el of Array.from(body.querySelectorAll('[srcset]'))) el.removeAttribute('srcset');
  for (const el of Array.from(body.querySelectorAll('[background]'))) el.removeAttribute('background');

  for (const img of Array.from(body.querySelectorAll('img'))) {
    const src = img.getAttribute('src');
    if (!src || isOwnUrl(src)) continue;
    const alt = img.alt.trim();
    const link = replaceWithLink(img, src, `Show image from ${hostOf(src)}${alt ? `: ${alt}` : ''}`);
    link.className = REMOTE_PICTURE_CLASS;
    link.dataset['alt'] = alt;
  }
  return body.innerHTML;
}

/** Puts a link to `url` in place of `el`. Links do not nest, so in a link it goes before that link, which keeps its text. */
function replaceWithLink(el: Element, url: string, label: string): HTMLAnchorElement {
  const link = el.ownerDocument.createElement('a');
  link.href = url;
  link.title = url;
  link.target = '_blank';
  link.rel = 'noopener noreferrer';
  link.textContent = label;
  const outer = el.closest('a');
  if (!outer) {
    el.replaceWith(link);
    return link;
  }
  outer.before(link, ' ');
  el.replaceWith(el.getAttribute('alt')?.trim() || outer.getAttribute('href') || '');
  return link;
}

/** The host a URL names, for a label. */
export function hostOf(url: string): string {
  try {
    return new URL(url, document.baseURI).host || 'another site';
  } catch {
    return 'another site';
  }
}

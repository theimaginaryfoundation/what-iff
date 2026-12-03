import { DOCUMENT } from '@angular/common';
import { InjectionToken, inject } from '@angular/core';

import { environment } from '../../../environments/environment';
import { apartFrom, usableOtherSite } from '../../core/utils/own-origin-site.helpers';

/**
 * Where the preview site lives (ADR 0x050 §3), or null when projects cannot be served here: a site
 * on a domain of its own (usableOtherSite: the app's cookies on its domain never reach it), and on
 * an origin no other framed site uses (apartFrom). Without it an `.html` file still renders on its
 * own, with the files beside it (§1).
 */
export const PREVIEW_URL = new InjectionToken<string | null>('PREVIEW_URL', {
  providedIn: 'root',
  factory: () => {
    const env = environment as { previewUrl?: string; diagramsUrl?: string; jupyterliteUrl?: string };
    const site = usableOtherSite(env.previewUrl, inject(DOCUMENT).location.origin, 'The preview site');
    return apartFrom(site, [env.diagramsUrl, env.jupyterliteUrl], 'The preview site');
  },
});

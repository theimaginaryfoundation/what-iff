import { Injectable } from '@angular/core';

/** A guide as the build publishes it (scripts/guides/build.mjs). */
export interface GuideInfo {
  readonly slug: string;
  /** Short name, for navigation. */
  readonly title: string;
  /** Page heading. */
  readonly heading: string;
  readonly summary: string;
  readonly intro: string;
  readonly section: string;
  /** The body's file, named after its content. */
  readonly file: string;
}

export interface GuideManifest {
  readonly sections: readonly { readonly id: string; readonly title: string }[];
  readonly guides: readonly GuideInfo[];
  readonly redirects: readonly { readonly from: string; readonly to: string; readonly anchor?: string }[];
}

const BASE = '/assets/guides';

/**
 * Reads the guides that ship with this build. They are static files, so this uses fetch rather
 * than HttpClient: the interceptors would attach the user's token to requests that need none.
 */
@Injectable({ providedIn: 'root' })
export class GuidesService {
  private manifestRequest: Promise<GuideManifest> | null = null;

  manifest(): Promise<GuideManifest> {
    this.manifestRequest ??= this.fetchManifest().catch(err => {
      this.manifestRequest = null;
      throw err;
    });
    return this.manifestRequest;
  }

  /** A guide's HTML. A deploy removes the files a tab opened before it knows about, so a miss re-reads the manifest once. */
  async body(guide: GuideInfo): Promise<string> {
    try {
      return await this.fetchBody(guide.file);
    } catch (err) {
      this.manifestRequest = null;
      const current = (await this.manifest()).guides.find(g => g.slug === guide.slug);
      if (!current || current.file === guide.file) throw err;
      return this.fetchBody(current.file);
    }
  }

  private async fetchManifest(): Promise<GuideManifest> {
    const response = await fetch(`${BASE}/manifest.json`, { cache: 'no-cache' });
    if (!response.ok) throw new Error(`guides manifest: ${response.status}`);
    return response.json() as Promise<GuideManifest>;
  }

  private async fetchBody(file: string): Promise<string> {
    const response = await fetch(`${BASE}/${file}`);
    const html = response.ok ? await response.text() : '';
    // A host that answers unknown paths with the app itself says 200 for a missing file.
    if (!html || /^\s*<!doctype/i.test(html)) throw new Error(`guide ${file}: not found`);
    return html;
  }
}

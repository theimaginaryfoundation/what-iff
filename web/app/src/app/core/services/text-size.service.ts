import { Injectable, effect, inject, signal } from '@angular/core';
import { DOCUMENT } from '@angular/common';

import { TextSize, applyTextSizeAttribute, readStoredTextSize, writeStoredTextSize } from './text-size.helpers';

export type { TextSize };

/**
 * TextSizeService owns the per-device text size preference and applies it to
 * <html data-text-size="...">. See `text-size.helpers.ts` for why it scales the
 * root font size rather than zooming, and why it is not synced to the backend.
 */
@Injectable({
  providedIn: 'root',
})
export class TextSizeService {
  private document = inject(DOCUMENT);

  readonly size = signal<TextSize>(readStoredTextSize(getStorage()) ?? 'default');

  constructor() {
    effect(() => applyTextSizeAttribute(this.document, this.size()));
  }

  setSize(size: TextSize): void {
    this.size.set(size);
    writeStoredTextSize(getStorage(), size);
  }

  /** Pre-bootstrap entry point invoked from `main.ts`, so the first paint is already at the right size. */
  static initializeEarly(): void {
    if (typeof window === 'undefined' || !window.document) {
      return;
    }
    applyTextSizeAttribute(window.document, readStoredTextSize(getStorage()) ?? 'default');
  }
}

function getStorage(): Storage | null {
  try {
    return typeof window === 'undefined' ? null : (window.localStorage ?? null);
  } catch {
    return null;
  }
}

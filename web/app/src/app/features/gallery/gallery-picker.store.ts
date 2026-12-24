import { DestroyRef, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Subscription } from 'rxjs';

import { FileAttachment } from '../../core/models/file-attachment.model';
import { ImageGalleryService } from '../../core/services/image-gallery.service';

type GalleryPickerFilters = Parameters<ImageGalleryService['listImages']>[2];

/**
 * The gallery files a picker offers, newest first, one page at a time. Made in a component's field
 * initializer, whose lifetime it follows.
 */
export class GalleryPickerStore {
  private readonly gallery = inject(ImageGalleryService);
  private readonly destroyRef = inject(DestroyRef);

  readonly images = signal<FileAttachment[]>([]);
  /** Loading the first page: there is nothing to show yet. */
  readonly loading = signal(false);
  readonly loadingMore = signal(false);
  readonly failed = signal(false);
  /** The last page loaded; 0 before the first. */
  private readonly page = signal(0);
  private readonly total = signal(0);
  readonly hasMore = computed(() => this.page() * this.pageSize < this.total());

  private filters: GalleryPickerFilters;
  private load?: Subscription;

  constructor(private readonly pageSize: number) {}

  /** Starts over with these filters. An older load still running is dropped. */
  reset(filters?: GalleryPickerFilters): void {
    this.filters = filters;
    this.images.set([]);
    this.page.set(0);
    this.total.set(0);
    this.loadMore();
  }

  /** Adds the next page, or asks again for one that failed. A failed page leaves the ones already shown. */
  loadMore(): void {
    const page = this.page() + 1;
    this.load?.unsubscribe();
    this.failed.set(false);
    this.loading.set(page === 1);
    this.loadingMore.set(page > 1);
    this.load = this.gallery
      .listImages(page, this.pageSize, this.filters)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: response => {
          // An upload since the last page shifts the rest along, so an image can come back twice.
          const shown = new Set(this.images().map(image => image.id));
          this.images.update(images => [...images, ...(response.results ?? []).filter(image => !shown.has(image.id))]);
          this.total.set(response.total_count ?? 0);
          this.page.set(page);
          this.loading.set(false);
          this.loadingMore.set(false);
        },
        error: () => {
          this.failed.set(true);
          this.loading.set(false);
          this.loadingMore.set(false);
        },
      });
  }
}

import { ChangeDetectionStrategy, Component, input } from '@angular/core';

import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { GalleryPickerStore } from '../gallery-picker.store';

/** The end of a gallery picker's list: "Load more", or why loading failed with a way to try again. */
@Component({
  selector: 'app-gallery-picker-more',
  standalone: true,
  imports: [ButtonComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (picker().failed()) {
      <p class="mt-2 text-xs text-danger" role="alert">Could not load your gallery images.</p>
    }
    @if (picker().failed() || picker().hasMore()) {
      <div class="mt-3 flex justify-center">
        <ui-button size="xs" [disabled]="picker().loadingMore()" (activate)="picker().loadMore()">
          {{ picker().loadingMore() ? 'Loading…' : picker().failed() ? 'Try again' : 'Load more' }}
        </ui-button>
      </div>
    }
  `,
})
export class GalleryPickerMoreComponent {
  readonly picker = input.required<GalleryPickerStore>();
}

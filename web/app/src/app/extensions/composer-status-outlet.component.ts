import { ChangeDetectionStrategy, Component, input } from '@angular/core';

/**
 * Mount point in the composer's controls row, just before the voice buttons, for a small status
 * indicator about the open thread. Empty in the default build; another build replaces this file
 * to render its own. Keep whatever goes here icon-sized: the row is shared with the composer's
 * own controls and wraps on narrow screens.
 */
@Component({
  selector: 'app-composer-status-outlet',
  standalone: true,
  template: '',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ComposerStatusOutletComponent {
  /** The open thread (null on a new, unsaved thread). Unused by the default build. */
  readonly chatId = input<string | null>(null);
  /** The open thread's personality. Unused by the default build. */
  readonly personalityId = input<string | null>(null);
}

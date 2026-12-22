import { Injectable } from '@angular/core';
import { GUIDES_PATH } from '../core/constants/guides.constants';

/**
 * The help-button action — the frontend swap-point for the help/feedback
 * feature. The open-source build opens the guides that ship with the app; a
 * private build replaces this file (via the overlay) to open the in-app
 * help/feedback modal instead. Nothing else references the modal directly, so
 * swapping this one file changes the button's behavior wholesale.
 */
@Injectable({ providedIn: 'root' })
export class HelpActionService {
  trigger(): void {
    window.open(GUIDES_PATH, '_blank', 'noopener');
  }
}

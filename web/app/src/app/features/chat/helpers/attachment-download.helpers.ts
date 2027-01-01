import { Observable } from 'rxjs';

import { ConfirmationService } from '../../../core/services/confirmation.service';
import { saveBlobAsFile } from '../../../core/utils/download.helpers';

/** Saves a message's attachment to the person's device, and tells them when it can't be fetched. */
export function saveAttachment(file$: Observable<Blob>, fileName: string, confirmations: ConfirmationService): void {
  file$.subscribe({
    next: blob => saveBlobAsFile(blob, fileName),
    error: () => {
      void confirmations.alert({
        title: 'Download failed',
        message: 'Could not download this file. Please try again.',
        type: 'danger',
      });
    },
  });
}

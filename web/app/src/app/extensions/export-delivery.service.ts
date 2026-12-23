import { Injectable } from '@angular/core';

export interface ExportDeliveryCopy {
  description: string;
  confirmation: string;
  completed: string;
  /**
   * Copy for the separate files export (the bytes of the user's files, in ZIP parts). Optional: an
   * overlay copy without it still builds, and the files export card falls back to delivery-neutral
   * copy (see files-export-card.component.ts).
   */
  files?: {
    description: string;
    confirmation: string;
    completed: string;
  };
}

/**
 * Build swap-point for account-export delivery copy.
 *
 * The open-source/local build stores exports on the API host and logs a file URL.
 * A private overlay replaces this service with copy for its configured email transport.
 */
@Injectable({ providedIn: 'root' })
export class ExportDeliveryService {
  readonly copy: ExportDeliveryCopy = {
    description:
      'We build a ZIP of your conversations, personalities, memories, entities, skills, modes, and jobs and save it to local storage. When it is ready, find its file link in the API logs. Files are stored under LOCAL_FILE_STORE_DIR (default: /tmp/chat-app-files inside the API container).',
    confirmation:
      'Your account details, conversations, personalities, memories, entities, skills, modes, and jobs will be included in the export. Connectors, API keys, and share links are not.\n\nWe’ll save the ZIP to local storage. When it is ready, find its file link in the API logs. Files are stored under LOCAL_FILE_STORE_DIR (default: /tmp/chat-app-files inside the API container).\n\nPreparing your export may take some time.\n\nTo proceed, click “Confirm export” below.',
    completed: 'Your export is ready. Find its file link in the API logs.',
    files: {
      description:
        'Download the files stored in your account — uploaded and generated images, chat attachments, gallery files, and agent and skill files — as ZIP archives. Large collections are split into parts of up to 2 GB, each with a manifest. The parts are saved to local storage; find their file links in the API logs.',
      confirmation:
        'Your uploaded and generated images, chat attachments, gallery files, and agent and skill files will be included. Thumbnails and read-aloud audio are not.\n\nWe’ll save the ZIP part(s) to local storage. When they are ready, find their file links in the API logs. Files are stored under LOCAL_FILE_STORE_DIR (default: /tmp/chat-app-files inside the API container).\n\nPreparing your files may take a while for a large account. You can request one files export per hour.\n\nTo proceed, click “Export files” below.',
      completed: 'Your files export is ready. Find its file link(s) in the API logs.',
    },
  };
}

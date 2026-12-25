import type { FileAttachment } from '../../../../core/models/file-attachment.model';
import { FILES } from '../cast';
import { ago } from '../sample-route';
import { DRAFT } from './files.data';

/** Comments as the API sends them; `text-comments.service.ts` turns them into the app's own shape. */
interface FileComments {
  threads: {
    id: string;
    anchor: { start: number; end: number } | null;
    quote: string;
    resolved: boolean;
    comments: { id: string; author_id: string; author_name: string; created_at: string; text: string }[];
  }[];
  revision: number;
}

const QUOTE = 'She did not put it in the log.';
const start = DRAFT.indexOf(QUOTE);

const comments: Record<string, FileComments> = {
  [FILES.draft]: {
    revision: 1,
    threads: [
      {
        id: 'sample-comment',
        anchor: { start, end: start + QUOTE.length },
        quote: QUOTE,
        resolved: false,
        comments: [
          {
            id: 'sample-comment',
            author_id: 'user:sample-robin',
            author_name: 'Robin',
            created_at: ago(1, 4),
            text: 'Marlow, does she keep it to herself because she is afraid, or because it is hers? I change my mind every night.',
          },
        ],
      },
    ],
  },
};

export function commentsOn(file: FileAttachment): FileComments & { content_version: number } {
  return { ...(comments[file.id] ?? { threads: [], revision: 0 }), content_version: file.content_version ?? 1 };
}

export function saveComments(file: FileAttachment, body: Readonly<Record<string, unknown>>): ReturnType<typeof commentsOn> {
  comments[file.id] = { threads: body['threads'] as FileComments['threads'], revision: Number(body['revision']) + 1 };
  return commentsOn(file);
}

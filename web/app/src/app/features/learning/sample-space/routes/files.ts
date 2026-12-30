import type { ChatContextFile, ChatContextFilesResponse, FileAttachment } from '../../../../core/models/file-attachment.model';
import type { AccountActivityEntry } from '../../../../core/services/account-export.service';
import type { GalleryDeleteResult } from '../../../../core/services/image-gallery.service';
import type { GalleryFolder } from '../../../gallery/helpers/gallery-folder.helpers';
import { SampleCall, SampleError, SampleRoute, ago, find, notFound, paged, remove } from '../sample-route';
import { commentsOn, saveComments } from './file-comments.data';
import { contentOf, contents, files, reasonFor } from './files.data';

const isPicture = (file: FileAttachment) => file.file_type.startsWith('image/');
const belongsTo = (file: FileAttachment, personalityId: string) =>
  file.personality_id === personalityId || !!file.personalities?.some(p => p.id === personalityId);

function inGallery({ query }: SampleCall): FileAttachment[] {
  const name = (query.get('name') ?? '').toLowerCase();
  const personality = query.get('personality_id');
  const folder = query.get('folder');
  return ofKind(query.get('kind')).filter(
    file =>
      (file.name.toLowerCase().includes(name) || !!file.description?.toLowerCase().includes(name)) &&
      (!personality || belongsTo(file, personality)) &&
      (query.get('global_only') !== 'true' || !file.personalities?.length) &&
      (folder === null || (file.folder ?? '') === folder),
  );
}

/** Pictures are what the gallery lists unless asked for more. */
function ofKind(kind: string | null): FileAttachment[] {
  return kind === 'all' ? files : files.filter(file => isPicture(file) === (kind !== 'files'));
}

function folders(kind: string | null): GalleryFolder[] {
  const counts = new Map<string, number>();
  for (const { folder } of ofKind(kind)) if (folder) counts.set(folder, (counts.get(folder) ?? 0) + 1);
  return [...counts].map(([path, count]) => ({ path, count }));
}

function move(ids: readonly string[], folder: string): { moved: number } {
  const moved = files.filter(file => ids.includes(file.id));
  for (const file of moved) file.folder = folder || undefined;
  return { moved: moved.length };
}

function moveFolder(from: string, to: string): { moved: number } {
  const moved = files.filter(file => file.folder === from || file.folder?.startsWith(`${from}/`));
  for (const file of moved) file.folder = to + file.folder!.slice(from.length);
  return { moved: moved.length };
}

function bytes(id: string): Blob {
  const blob = contentOf(id);
  if (!blob) throw notFound('File');
  return blob;
}

/** A save, an upload: `content` is the body the app sent. */
function write(file: FileAttachment, content: Blob): FileAttachment {
  contents.set(file.id, content);
  return Object.assign(file, { content_version: (file.content_version ?? 0) + 1, size_bytes: content.size, updated_at: ago(0) });
}

/** Keeps an uploaded file in this tab, so markup, imports and attachments work as they do for real. */
function upload(call: SampleCall, extra: Partial<FileAttachment>): FileAttachment {
  const form = call.body as unknown as FormData;
  const sent = form.get('attachment');
  if (!(sent instanceof File)) throw new SampleError(400, 'No file came along.');
  const said = (field: string) => form.get(field)?.toString() || undefined;
  const file: FileAttachment = {
    id: crypto.randomUUID(),
    user_id: 'sample-robin',
    name: said('title') ?? sent.name,
    file_type: sent.type || 'application/octet-stream',
    description: said('description'),
    folder: said('folder'),
    source: 'imported',
    created_at: ago(0),
    ...extra,
  };
  files.unshift(file);
  return write(file, sent);
}

function inThread(chatId: string): ChatContextFilesResponse {
  const rows: ChatContextFile[] = files
    .filter(file => file.chat_id === chatId)
    .map(file => ({ file, workspace_path: file.name, reasons: [reasonFor(file)] }));
  return { files: rows };
}

const one = (id: string) => find(files, id, 'File');

const activity: AccountActivityEntry[] = [
  {
    occurred_at: ago(117),
    category: 'chat_import',
    action: 'import',
    message: 'Imported from ChatGPT',
    metadata: { imported: 4, skipped: 0 },
  },
];

export const FILE_ROUTES: readonly SampleRoute[] = [
  ['GET /image-gallery', call => paged(inGallery(call), call.query)],
  ['GET /image-gallery/folders', ({ query }) => ({ folders: folders(query.get('kind')) })],
  ['POST /image-gallery/folders/move', ({ body }) => moveFolder(String(body['from']), String(body['to']))],
  ['POST /image-gallery/move', ({ body }) => move(body['ids'] as string[], String(body['folder']))],
  [
    'POST /image-gallery/delete',
    ({ body }): GalleryDeleteResult => {
      const deleted = body['ids'] as string[];
      for (const id of deleted) remove(files, id);
      return { deleted, failed: [] };
    },
  ],
  ['POST /image-gallery/import', call => upload(call, {})],
  ['GET /image-gallery/:id', ({ params }) => bytes(params['id'])],
  ['PATCH /image-gallery/:id', ({ params, body }) => Object.assign(one(params['id']), { name: String(body['name']) })],
  ['DELETE /image-gallery/:id', ({ params }) => remove(files, params['id'])],
  ['GET /image-gallery/:id/info', ({ params }) => one(params['id'])],
  ['POST /image-gallery/:id/reference', ({ params }) => one(params['id'])],

  [
    'GET /file-attachment',
    ({ query }) => {
      const personality = query.get('personality_id');
      // A personality's documents are the files pinned to it; the samples have none.
      const rows = files.filter(f => (!personality || f.personality_id === personality) && (!query.has('docs_only') || !isPicture(f)));
      return paged(rows, query);
    },
  ],
  ['GET /file-attachment/:id', ({ params }) => bytes(params['id'])],
  ['DELETE /file-attachment/:id', ({ params }) => remove(files, params['id'])],
  ['PUT /file-attachment/:id/content', ({ params, body }) => write(one(params['id']), body as unknown as Blob)],
  ['GET /file-attachment/:id/comments', ({ params }) => commentsOn(one(params['id']))],
  ['PUT /file-attachment/:id/comments', ({ params, body }) => saveComments(one(params['id']), body)],

  ['POST /personality/:id/file-attachment', call => upload(call, { personality_id: call.params['id'] })],
  ['POST /chat/:id/file-attachment', call => upload(call, { chat_id: call.params['id'] })],
  ['GET /chat/:id/context-files', ({ params }) => inThread(params['id'])],
  ['GET /chat/:id/file-edit-grants/:file', () => ({ granted: false })],
  ['GET /chat/:id/expression-runs', () => []],
  ['GET /account/activity', () => activity],
];

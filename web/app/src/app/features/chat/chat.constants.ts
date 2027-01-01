// Scroll behavior constants
export const SCROLL_BUTTON_THRESHOLD_PX = 20;
/** When within this many px of the top of the thread, fetch the next older page of messages. */
export const SCROLL_LOAD_OLDER_THRESHOLD_PX = 120;
/** Must match the limit used for initial chat load and message list refreshes. */
export const MESSAGE_LIST_PAGE_SIZE = 50;

/**
 * Larger batch used when walking older messages to reach a jump target (e.g. a bookmark far back
 * in a long thread). Keyset pagination lets us request a big batch without offset math, so a
 * far-back target resolves in a few roundtrips instead of dozens of 50-message pages.
 */
export const MESSAGE_JUMP_PAGE_SIZE = 200;

// Textarea configuration
export const TEXTAREA_MAX_ROWS = 10;
export const TEXTAREA_LINE_HEIGHT_PX = 24;

// Streaming animation constants
/**
 * How often an in-flight chat turn's job is polled. Tighter than the JobService default so the
 * live tool timeline can show a call as running before it finishes, and draft text arrives in
 * smaller steps. One small GET per second, for the active thread's turn only.
 */
export const CHAT_JOB_POLL_INTERVAL_MS = 1000;
/**
 * How often an open, idle thread asks the server whether a turn started there without this tab:
 * a scheduled job's run, a webhook, another tab (ADR 0x039). One small GET, while the tab is
 * visible and no reply is landing; nothing else pushes a new turn to the client.
 */
export const CHAT_ACTIVE_TURN_WATCH_INTERVAL_MS = 5000;
export const STREAMING_INTERVAL_MS = 25;
export const STREAMING_SCROLL_CHECK_INTERVAL = 10;
export const CODE_BLOCK_CHUNK_SIZE = 30;

// Draft autosave configuration
export const AUTOSAVE_DEBOUNCE_MS = 500;

// File upload validation
export const MAX_FILE_SIZE_BYTES = 10 * 1024 * 1024; // 10MB

/** Client-only synthetic assistant row while waiting on a chat job (never returned by the API). */
export const CHAT_PENDING_ASSISTANT_MESSAGE_ID = '00000000-0000-4000-8000-000000000001';

export const ALLOWED_FILE_TYPES = [
  // Images
  'image/png',
  'image/jpeg',
  'image/jpg',
  'image/gif',
  'image/webp',
  // Documents
  'application/pdf',
  'text/plain',
  'text/csv',
  'text/markdown',
  'text/vnd.mermaid',
  'application/msword',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  'application/vnd.ms-excel',
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
] as const;

export type AllowedFileType = (typeof ALLOWED_FILE_TYPES)[number];

/**
 * Extensions accepted by the API (`internal/utils/fileutils.go` fileTypes map), plus `.vsdx`: a
 * Visio drawing is converted to a .drawio diagram before it is uploaded (DiagramUploads, ADR 0x049 §7).
 * Browsers often omit or misreport `File.type`; we fall back to the filename suffix.
 */
export const ALLOWED_UPLOAD_EXTENSIONS = [
  '.c',
  '.cpp',
  '.cs',
  '.css',
  '.csv',
  '.doc',
  '.docx',
  '.drawio',
  '.gif',
  '.go',
  '.html',
  '.ipynb',
  '.java',
  '.jpeg',
  '.jpg',
  '.js',
  '.json',
  '.jsonl',
  '.jsx',
  '.md',
  '.mermaid',
  '.mjs',
  '.mmd',
  '.mts',
  '.pdf',
  '.php',
  '.png',
  '.pptx',
  '.py',
  '.rb',
  '.sass',
  '.scss',
  '.sh',
  '.tar',
  '.tex',
  '.tgz',
  '.ts',
  '.tsv',
  '.tsx',
  '.txt',
  '.vsdx',
  '.webp',
  '.xlsx',
  '.xml',
  '.yaml',
  '.yml',
  '.zip',
] as const;

const ALLOWED_UPLOAD_EXT_SET = new Set<string>(ALLOWED_UPLOAD_EXTENSIONS);

/** Last path segment, then suffix from last '.' (handles unicode in basename). */
export function getUploadFilenameExtension(fileName: string): string {
  const base = fileName.split(/[/\\]/).pop() ?? fileName;
  const i = base.lastIndexOf('.');
  if (i <= 0 || i === base.length - 1) {
    return '';
  }
  return base.slice(i).toLowerCase();
}

export function isExtensionAllowedForChatUpload(fileName: string): boolean {
  const ext = getUploadFilenameExtension(fileName);
  return ext !== '' && ALLOWED_UPLOAD_EXT_SET.has(ext);
}

/** True if browser MIME is allowlisted or filename extension is API-supported. */
export function isMimeOrExtensionAllowedForChatUpload(file: File): boolean {
  const mime = (file.type || '').trim();
  if (mime && (ALLOWED_FILE_TYPES as readonly string[]).includes(mime)) {
    return true;
  }
  return isExtensionAllowedForChatUpload(file.name);
}

/** Why a file cannot be attached to a chat, in words for the user; null when it can. */
export function chatUploadRejection(file: File): string | null {
  if (!isMimeOrExtensionAllowedForChatUpload(file)) return `"${file.name}" is not a supported file type.`;
  if (file.size > MAX_FILE_SIZE_BYTES) return `"${file.name}" is over the ${Math.round(MAX_FILE_SIZE_BYTES / (1024 * 1024))} MB limit.`;
  return null;
}

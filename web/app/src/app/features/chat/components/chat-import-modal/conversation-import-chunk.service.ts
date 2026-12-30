import { Injectable } from '@angular/core';

/** Per-upload cap — mirrors the backend's ~60 MB import limit. */
export const CHAT_IMPORT_CHUNK_BYTES = 60 * 1024 * 1024;

/** Sanity cap for parsing a full export in-browser before chunking. */
export const MAX_EXPORT_BYTES = 500 * 1024 * 1024;

type ExportShape = 'array' | 'openai-wrapped';

interface ParsedExport {
  shape: ExportShape;
  conversations: unknown[];
}

export interface SplitExportOptions {
  /** Override per-chunk byte cap (tests); production uses CHAT_IMPORT_CHUNK_BYTES. */
  maxChunkBytes?: number;
}

/** Splits a ChatGPT/Claude conversations.json export into <=60 MB chunks at conversation boundaries. */
@Injectable({ providedIn: 'root' })
export class ConversationImportChunkService {
  /**
   * Returns upload-ready blobs. Files within the chunk cap pass through as a single element.
   * Always reports {@link totalConversations} (including the under-cap pass-through path) so the
   * modal can show accurate totals before the backend's first progress tick.
   */
  async splitExport(blob: Blob, options?: SplitExportOptions): Promise<{ chunks: Blob[]; totalConversations: number }> {
    const maxChunkBytes = options?.maxChunkBytes ?? CHAT_IMPORT_CHUNK_BYTES;
    if (blob.size <= maxChunkBytes) {
      let totalConversations = 0;
      try {
        totalConversations = parseConversationsExport(await blob.text()).conversations.length;
      } catch {
        // Malformed JSON: still hand the blob to the backend so it can return a proper error.
      }
      return { chunks: [blob], totalConversations };
    }
    if (blob.size > MAX_EXPORT_BYTES) {
      throw new Error(
        `That export is ${formatMb(blob.size)}. Please split conversations.json manually — imports above ${formatMb(MAX_EXPORT_BYTES)} are not supported in the browser.`,
      );
    }

    const parsed = parseConversationsExport(await blob.text());
    if (parsed.conversations.length === 0) {
      throw new Error('That export contains no conversations.');
    }

    return {
      chunks: packConversations(parsed, maxChunkBytes),
      totalConversations: parsed.conversations.length,
    };
  }
}

export function parseConversationsExport(text: string): ParsedExport {
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error('Could not read conversations.json — invalid JSON.');
  }

  if (Array.isArray(data)) {
    return { shape: 'array', conversations: data };
  }
  if (data && typeof data === 'object') {
    const conversations = (data as Record<string, unknown>)['conversations'];
    if (Array.isArray(conversations)) {
      return { shape: 'openai-wrapped', conversations };
    }
  }
  throw new Error('Unrecognized export format. Upload conversations.json from a ChatGPT or Claude export.');
}

/** The text around a chunk's conversations, which are joined by commas. */
function chunkEnvelope(shape: ExportShape): { open: string; close: string } {
  return shape === 'array' ? { open: '[', close: ']' } : { open: '{"conversations":[', close: ']}' };
}

function byteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

/**
 * Fills each chunk up to the cap. Every conversation is serialized once and the chunk's size is kept
 * as a running total: an export here is tens or hundreds of megabytes, so measuring the growing
 * chunk again for each conversation would freeze the page.
 */
function packConversations(parsed: ParsedExport, maxChunkBytes: number): Blob[] {
  const { open, close } = chunkEnvelope(parsed.shape);
  const envelopeBytes = open.length + close.length;
  const chunks: Blob[] = [];
  let batch: string[] = [];
  let batchBytes = envelopeBytes;
  const flush = () => chunks.push(new Blob([open, batch.join(','), close], { type: 'application/json' }));

  for (const conversation of parsed.conversations) {
    const text = JSON.stringify(conversation);
    const bytes = byteLength(text);
    if (envelopeBytes + bytes > maxChunkBytes) {
      throw new Error(
        'One conversation in that export is larger than 60MB and cannot be imported. Try exporting fewer chats or trimming very large threads first.',
      );
    }

    // The comma before it counts too.
    if (batch.length > 0 && batchBytes + 1 + bytes > maxChunkBytes) {
      flush();
      batch = [];
      batchBytes = envelopeBytes;
    }
    batchBytes += (batch.length > 0 ? 1 : 0) + bytes;
    batch.push(text);
  }

  if (batch.length > 0) flush();
  return chunks;
}

function formatMb(bytes: number): string {
  return `${(bytes / (1024 * 1024)).toFixed(0)}MB`;
}

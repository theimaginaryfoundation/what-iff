export interface InlineCodePart {
  readonly kind: 'text' | 'code';
  readonly value: string;
}

/** Code (fenced and inline), and Markdown images, which the Markdown renderer draws itself. */
const NOT_BARE_RE = /(`{3,}|~{3,})[\s\S]*?(?:\1|$)|`[^`\n]*`|!\[[^\]]*\]\([^)]*\)/g;
const IMAGE_URL_RE = /https?:\/\/[^\s)]+?\.(?:png|jpe?g|gif|webp|svg)(?:\?[^\s)]*)?/gi;

/** The image addresses written out in a message's text, each once. */
export function bareImageUrls(content: string): string[] {
  return [...new Set(content.replace(NOT_BARE_RE, ' ').match(IMAGE_URL_RE) ?? [])];
}

export function splitInlineCode(text: string): InlineCodePart[] {
  if (!text) return [];
  const parts: InlineCodePart[] = [];
  const segments = text.split(/(`[^`]+`)/g);

  for (const segment of segments) {
    if (!segment) continue;
    if (segment.startsWith('`') && segment.endsWith('`') && segment.length > 1) {
      parts.push({ kind: 'code', value: segment.slice(1, -1) });
      continue;
    }
    parts.push({ kind: 'text', value: segment });
  }

  return parts;
}

export function detectModelChange(previous?: string | null, current?: string | null): boolean {
  const prev = previous?.trim();
  const next = current?.trim();
  return Boolean(prev && next && prev !== next);
}

export interface InlineCodePart {
  readonly kind: 'text' | 'code';
  readonly value: string;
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

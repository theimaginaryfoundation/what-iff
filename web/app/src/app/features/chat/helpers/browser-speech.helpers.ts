/** Turns a markdown reply into plain text for the browser's speech synthesis. */
export function toSpokenText(markdown: string): string {
  return markdown
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/<[^>]+>/g, ' ')
    .replace(/^\s{0,3}(?:#{1,6}|>|[-*+]|\d+\.)\s+/gm, '')
    .replace(/[`*_~#>|]/g, '')
    .replace(/\s+/g, ' ')
    .trim();
}

/**
 * Splits text into sentence-sized pieces. Chrome stops reading an utterance after about 15 seconds,
 * so a long reply is spoken as a queue of short ones.
 */
export function speechChunks(text: string, maxLength = 200): string[] {
  const chunks: string[] = [];
  for (const sentence of text.match(/[^.!?。]+[.!?。]*\s*/g) ?? []) {
    let rest = sentence.trim();
    while (rest.length > maxLength) {
      const cut = rest.lastIndexOf(' ', maxLength);
      const at = cut > 0 ? cut : maxLength;
      chunks.push(rest.slice(0, at).trim());
      rest = rest.slice(at).trim();
    }
    if (rest) chunks.push(rest);
  }
  return chunks;
}

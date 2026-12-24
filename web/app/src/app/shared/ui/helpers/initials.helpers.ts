/** First letters of a name's words, for an avatar without a picture; `maxLetters` keeps the first few. */
export function initials(name: string | null | undefined, maxLetters = Infinity): string {
  const trimmed = (name ?? '').trim();

  if (!trimmed) {
    return '?';
  }

  return (
    trimmed
      .split(/\s+/)
      .slice(0, maxLetters)
      // By code point: an emoji is two UTF-16 units, and half of one shows as a broken character.
      .map(part => Array.from(part)[0] ?? '')
      .join('')
      .toUpperCase()
  );
}

export function shortName(name: string | null | undefined): string {
  const trimmed = (name ?? '').trim();

  if (!trimmed) {
    return '';
  }

  const parts = trimmed.split(/\s+/);

  if (parts.length <= 1) {
    return trimmed;
  }

  const [first, ...rest] = parts;
  return `${first} ${rest.map(part => `${Array.from(part)[0] ?? ''}.`).join(' ')}`;
}

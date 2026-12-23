/** One line of a line diff: kept, removed (only in the old text) or added (only in the new). */
export interface DiffLine {
  kind: 'same' | 'removed' | 'added';
  text: string;
  /** For a line that was reworded rather than replaced: its text in order, with the changed words marked. */
  parts?: DiffPart[];
}

export interface DiffPart {
  text: string;
  changed: boolean;
}

/** What a diff shows in order: a line, or a run of unchanged lines folded away. */
export type DiffRow = { kind: 'line'; line: DiffLine } | { kind: 'fold'; lines: DiffLine[] };

/** Unchanged lines kept on each side of a change, and the fewest worth folding. */
const CONTEXT_LINES = 2;
const MIN_FOLD = 3;

/** How much of two lines (by characters, ignoring spaces) must match for one to count as a rewording of the other. */
const MIN_REWORD_SHARE = 0.4;

/**
 * Above this many line pairs the diff gives up on finding common lines and shows the old text
 * removed and the new text added. It keeps the work bounded (a prompt is at most 25k characters,
 * so this is only reached by prompts of thousands of short lines).
 */
const MAX_DIFF_CELLS = 4_000_000;

/**
 * Line diff of two texts (longest common subsequence), for showing a proposed prompt change. The
 * common prefix and suffix are matched first, so the table only covers the changed middle.
 */
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = splitLines(before);
  const b = splitLines(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const head = a.slice(0, start).map(text => ({ kind: 'same' as const, text }));
  const tail = a.slice(endA).map(text => ({ kind: 'same' as const, text }));
  const midA = a.slice(start, endA);
  const midB = b.slice(start, endB);
  return [...head, ...diffMiddle(midA, midB), ...tail];
}

/**
 * Folds the unchanged lines away from a change, so a one-line edit to a long text is what the reader
 * sees first. A run shorter than MIN_FOLD stays, even away from any change: a "Show 1 line" button
 * takes as much room as the line. A diff with no change is left whole.
 */
export function foldUnchanged(lines: DiffLine[]): DiffRow[] {
  const keep = new Array<boolean>(lines.length).fill(false);
  lines.forEach((line, i) => {
    if (line.kind === 'same') return;
    for (let k = Math.max(0, i - CONTEXT_LINES); k <= Math.min(lines.length - 1, i + CONTEXT_LINES); k++) keep[k] = true;
  });
  if (!keep.includes(true)) return lines.map(line => ({ kind: 'line', line }));
  const rows: DiffRow[] = [];
  for (let i = 0; i < lines.length; ) {
    let end = i;
    while (end < lines.length && !keep[end]) end++;
    if (end - i >= MIN_FOLD) {
      rows.push({ kind: 'fold', lines: lines.slice(i, end) });
      i = end;
    } else {
      for (end = Math.max(end, i + 1); i < end; i++) rows.push({ kind: 'line', line: lines[i] });
    }
  }
  return rows;
}

/**
 * Marks the changed words in reworded lines. Prompts are often one long line per paragraph, where a
 * line diff alone shows the whole paragraph twice. Within each block of changes the removed and added
 * lines are paired in order; a pair with too little in common is left as a plain replacement.
 */
export function markChangedWords(lines: DiffLine[]): DiffLine[] {
  const out = [...lines];
  for (let i = 0; i < out.length; ) {
    if (out[i].kind === 'same') {
      i++;
      continue;
    }
    const removed: number[] = [];
    const added: number[] = [];
    for (; i < out.length && out[i].kind !== 'same'; i++) (out[i].kind === 'removed' ? removed : added).push(i);
    for (let k = 0; k < Math.min(removed.length, added.length); k++) {
      const pair = wordParts(out[removed[k]].text, out[added[k]].text);
      if (!pair) continue;
      out[removed[k]] = { ...out[removed[k]], parts: pair.before };
      out[added[k]] = { ...out[added[k]], parts: pair.after };
    }
  }
  return out;
}

/**
 * One line pair's word diff, as each side's text in order. Tokens are words and the runs of spaces
 * between them, punctuation staying on its word, so joining a side's parts gives back its line. Null
 * when the lines share too little (MIN_REWORD_SHARE) for marked words to help.
 */
function wordParts(before: string, after: string): { before: DiffPart[]; after: DiffPart[] } | null {
  const a = before.match(/\s+|[^\s]+/g) ?? [];
  const b = after.match(/\s+|[^\s]+/g) ?? [];
  const diff = diffMiddle(a, b);
  const size = (text: string) => text.replace(/\s/g, '').length;
  const common = diff.reduce((n, t) => n + (t.kind === 'same' ? size(t.text) : 0), 0);
  if (common < MIN_REWORD_SHARE * Math.max(size(before), size(after), 1)) return null;
  const side = (kind: 'removed' | 'added') => {
    const parts: DiffPart[] = [];
    for (const token of diff) {
      if (token.kind !== 'same' && token.kind !== kind) continue;
      const changed = token.kind === kind;
      const last = parts.at(-1);
      if (last?.changed === changed) last.text += token.text;
      else parts.push({ text: token.text, changed });
    }
    return parts;
  };
  return { before: side('removed'), after: side('added') };
}

function diffMiddle(a: string[], b: string[]): DiffLine[] {
  if ((a.length + 1) * (b.length + 1) > MAX_DIFF_CELLS) {
    return [...a.map(text => ({ kind: 'removed' as const, text })), ...b.map(text => ({ kind: 'added' as const, text }))];
  }
  // lcs[i][j] is the common-line count of a[i..] and b[j..].
  const cols = b.length + 1;
  const lcs = new Uint32Array((a.length + 1) * cols);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      lcs[i * cols + j] = a[i] === b[j] ? lcs[(i + 1) * cols + j + 1] + 1 : Math.max(lcs[(i + 1) * cols + j], lcs[i * cols + j + 1]);
    }
  }
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < a.length && j < b.length) {
    if (a[i] === b[j]) {
      out.push({ kind: 'same', text: a[i] });
      i++;
      j++;
    } else if (lcs[(i + 1) * cols + j] >= lcs[i * cols + j + 1]) {
      out.push({ kind: 'removed', text: a[i++] });
    } else {
      out.push({ kind: 'added', text: b[j++] });
    }
  }
  while (i < a.length) out.push({ kind: 'removed', text: a[i++] });
  while (j < b.length) out.push({ kind: 'added', text: b[j++] });
  return out;
}

function splitLines(text: string): string[] {
  return text === '' ? [] : text.replace(/\r\n?/g, '\n').split('\n');
}

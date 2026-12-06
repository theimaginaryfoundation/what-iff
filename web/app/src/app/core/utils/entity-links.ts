/**
 * [[Name]] links to entity wiki pages (ADR 0x034, issue #431). Agents write them in entity pages,
 * memories and Markdown files; the UI shows each as a link to the entity it names, matched the way
 * the server matches entity names (case-insensitive, extra spaces ignored), and as plain text
 * marked "no entity" when there is none.
 *
 * `[[Name|shown text]]` names the entity Name and shows "shown text" instead.
 */

/** A [[link]]: up to 200 characters, no brackets or line breaks inside (the server's pattern). */
const ENTITY_LINK = /\[\[([^[\]\n]{1,200})\]\]/g;

/** Fenced code blocks and inline code spans, where [[...]] is code, not a link. */
const CODE = /^ {0,3}(`{3,}|~{3,})[^\n]*\n[\s\S]*?(?:^ {0,3}\1[ \t]*$|(?![\s\S]))|(`+)(?!`)[\s\S]*?[^`]\2(?!`)/gm;

/** Elements whose text is never searched for links in rendered Markdown. */
const SKIP_ELEMENTS = 'a, code, pre, kbd, samp, script, style, textarea, .katex, .latex-math, .mermaid-diagram, .entity-link';

/** The server's entity key normalization (models.NormalizeEntityKey): lowercase, single spaces. */
export function normalizeEntityName(name: string): string {
  return name.trim().replace(/\s+/g, ' ').toLowerCase();
}

/** The display form of a name: trimmed, inner whitespace collapsed, case kept (models.EntityTitle). */
function tidy(text: string): string {
  return text.trim().replace(/\s+/g, ' ');
}

export interface EntityLinkParts {
  /** The entity's name as written, tidied. */
  name: string;
  /** The normalized key the name matches. */
  key: string;
  /** What the reader sees: the shown text of [[Name|shown text]], else the name. */
  display: string;
}

/** The parts of a [[link]]'s inner text, or null when it names nothing (e.g. "[[|x]]" or "[[ ]]"). */
export function parseEntityLink(inner: string): EntityLinkParts | null {
  const bar = inner.indexOf('|');
  const name = tidy(bar >= 0 ? inner.slice(0, bar) : inner);
  if (!name) return null;
  const shown = bar >= 0 ? tidy(inner.slice(bar + 1)) : '';
  return { name, key: name.toLowerCase(), display: shown || name };
}

export type EntityTextSegment = { kind: 'text'; text: string } | ({ kind: 'link'; raw: string } & EntityLinkParts);

export interface EntitySegmentOptions {
  /** Leave [[...]] inside Markdown code (fenced blocks and `inline code`) as text. Default true. */
  skipCode?: boolean;
}

/** The [start, end) ranges of code in text. */
function codeRanges(text: string): Array<[number, number]> {
  const ranges: Array<[number, number]> = [];
  for (const m of text.matchAll(CODE)) {
    const start = m.index ?? 0;
    ranges.push([start, start + m[0].length]);
  }
  return ranges;
}

/** Splits text into plain runs and [[links]], in order. Text without links is one text segment. */
export function entityTextSegments(text: string, options: EntitySegmentOptions = {}): EntityTextSegment[] {
  if (!text.includes('[[')) return text ? [{ kind: 'text', text }] : [];
  const code = options.skipCode === false ? [] : codeRanges(text);
  const out: EntityTextSegment[] = [];
  let last = 0;
  for (const m of text.matchAll(ENTITY_LINK)) {
    const start = m.index ?? 0;
    const end = start + m[0].length;
    if (code.some(([from, to]) => start < to && end > from)) continue;
    const parts = parseEntityLink(m[1]);
    if (!parts) continue;
    if (start > last) out.push({ kind: 'text', text: text.slice(last, start) });
    out.push({ kind: 'link', raw: m[0], ...parts });
    last = end;
  }
  if (last < text.length) out.push({ kind: 'text', text: text.slice(last) });
  return out;
}

/** The distinct names linked in segments, first spelling of each key. */
export function linkedEntityNames(segments: readonly EntityTextSegment[]): string[] {
  const seen = new Set<string>();
  const names: string[] = [];
  for (const segment of segments) {
    if (segment.kind !== 'link' || seen.has(segment.key)) continue;
    seen.add(segment.key);
    names.push(segment.name);
  }
  return names;
}

/** Query params of an entity's page: Memories > Entities, searched for the name (exact match first). */
export function entityPageQueryParams(name: string): { status: 'entities'; entity: string } {
  return { status: 'entities', entity: name };
}

/** The app URL of an entity's page, for links made outside a template. */
export function entityPageUrl(name: string): string {
  const params = new URLSearchParams(entityPageQueryParams(name));
  return `/memories?${params.toString()}`;
}

/** What is known about a linked name: still being looked up, an entity, none, or the lookup failed. */
export type EntityLinkState =
  | { status: 'pending' }
  | { status: 'found'; title: string; preview: string }
  | { status: 'missing' }
  | { status: 'unknown' };

/** The tooltip of a link in state. */
export function entityLinkTooltip(name: string, state: EntityLinkState): string {
  switch (state.status) {
    case 'found':
      return state.preview ? `${state.title}: ${state.preview}` : state.title;
    case 'missing':
      return `No entity named ${name}`;
    default:
      return `Find ${name} in Entities`;
  }
}

/** Looks up linked names; resolves to each key's state. */
export type EntityLinkLookup = (names: string[]) => Promise<ReadonlyMap<string, EntityLinkState>>;

/**
 * Turns [[links]] in the text of rendered Markdown under root into entity links. Code, existing
 * links, math and diagrams are left alone. The text of each link is replaced at once (so a map of
 * the rendered text built afterwards sees the final text); whether it is a link or an unresolved
 * name is filled in when lookup answers, without changing the text nodes. Returns the number of
 * links found.
 */
export function renderEntityLinks(root: HTMLElement, lookup: () => EntityLinkLookup, navigate: (url: string) => void): number {
  const doc = root.ownerDocument;
  const pending: Array<{ span: HTMLSpanElement; parts: EntityLinkParts }> = [];
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: node =>
      node.nodeValue?.includes('[[') && !node.parentElement?.closest(SKIP_ELEMENTS) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT,
  });
  const nodes: Text[] = [];
  for (let node = walker.nextNode(); node; node = walker.nextNode()) nodes.push(node as Text);
  for (const node of nodes) {
    const segments = entityTextSegments(node.data, { skipCode: false });
    if (!segments.some(s => s.kind === 'link')) continue;
    const fragment = doc.createDocumentFragment();
    for (const segment of segments) {
      if (segment.kind === 'text') {
        fragment.append(doc.createTextNode(segment.text));
        continue;
      }
      const span = doc.createElement('span');
      span.className = 'entity-link entity-link--pending';
      span.textContent = segment.display;
      span.dataset['entity'] = segment.name;
      fragment.append(span);
      pending.push({ span, parts: segment });
    }
    node.replaceWith(fragment);
  }
  if (pending.length === 0) return 0;
  const names = [...new Map(pending.map(p => [p.parts.key, p.parts.name])).values()];
  void lookup()(names)
    .then(states => {
      for (const { span, parts } of pending) {
        if (span.isConnected) applyLinkState(span, parts, states.get(parts.key) ?? { status: 'unknown' }, navigate);
      }
    })
    .catch(() => {
      for (const { span, parts } of pending) {
        if (span.isConnected) applyLinkState(span, parts, { status: 'unknown' }, navigate);
      }
    });
  return pending.length;
}

/**
 * Shows a link span in its final state. A name with an entity, or one whose lookup failed (the
 * page search still works), becomes an anchor holding the same text node; a name with no entity
 * stays a span, marked.
 */
function applyLinkState(span: HTMLSpanElement, parts: EntityLinkParts, state: EntityLinkState, navigate: (url: string) => void): void {
  const tooltip = entityLinkTooltip(parts.name, state);
  if (state.status === 'missing' || state.status === 'pending') {
    span.className = `entity-link entity-link--${state.status}`;
    span.title = tooltip;
    return;
  }
  const doc = span.ownerDocument;
  const anchor = doc.createElement('a');
  const url = entityPageUrl(parts.name);
  anchor.className = 'entity-link';
  anchor.href = url;
  anchor.title = tooltip;
  anchor.dataset['entity'] = parts.name;
  anchor.append(...Array.from(span.childNodes));
  anchor.addEventListener('click', event => {
    // A modified or middle click opens the page as the browser would (a new tab).
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    event.stopPropagation();
    navigate(url);
  });
  span.replaceWith(anchor);
}

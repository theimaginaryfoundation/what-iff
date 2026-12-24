import { NS, attr, child, num, toggle, twipsToPx } from '../shared/ooxml';
import { parseFragment, splitExtras } from './docx-styles';
import { DocPageSetup, DocSectionBreak } from './univer-doc-types';

/**
 * Section properties (w:sectPr) to and from Univer's page setup. The setup holds what Univer lays
 * out; the elements themselves are kept beside it (docxSectPr) and go back as they were unless the
 * setup they describe was edited, so a gutter, a page number format or uneven columns survive.
 */
export type SectionSetup = DocPageSetup & Partial<Pick<DocSectionBreak, 'sectionType' | 'columnProperties' | 'columnSeparatorType'>>;

/** The properties written from the setup alone. Header and footer references need new relationship ids. */
export const REBUILT_SECTPR = new Set(['headerReference', 'footerReference', 'titlePg']);

/** The setup fields each kept element describes. */
const DESCRIBES: Record<string, (keyof SectionSetup)[]> = {
  type: ['sectionType'],
  pgSz: ['pageSize', 'pageOrient'],
  pgMar: ['marginTop', 'marginBottom', 'marginLeft', 'marginRight', 'marginHeader', 'marginFooter'],
  pgNumType: ['pageNumberStart'],
  cols: ['columnProperties', 'columnSeparatorType'],
};

const HEADER_FOOTER_KEYS = [
  'defaultHeaderId',
  'defaultFooterId',
  'firstPageHeaderId',
  'firstPageFooterId',
  'evenPageHeaderId',
  'evenPageFooterId',
  'useFirstPageHeaderFooter',
] as const;

/** Everything w:sectPr says about the page, except which headers and footers it has. */
export function readSectionSetup(sectPr: Element): SectionSetup {
  const out: SectionSetup = {};
  const pgSz = child(sectPr, NS.w, 'pgSz');
  const w = num(attr(pgSz, NS.w, 'w'));
  const h = num(attr(pgSz, NS.w, 'h'));
  if (w && h) out.pageSize = { width: twipsToPx(w), height: twipsToPx(h) };
  if (attr(pgSz, NS.w, 'orient') === 'landscape') out.pageOrient = 1;
  const pgMar = child(sectPr, NS.w, 'pgMar');
  if (pgMar) {
    const m = (name: string) => num(attr(pgMar, NS.w, name));
    const top = m('top'),
      bottom = m('bottom'),
      left = m('left'),
      right = m('right'),
      header = m('header'),
      footer = m('footer');
    if (top !== undefined) out.marginTop = twipsToPx(Math.abs(top));
    if (bottom !== undefined) out.marginBottom = twipsToPx(Math.abs(bottom));
    if (left !== undefined) out.marginLeft = twipsToPx(left);
    if (right !== undefined) out.marginRight = twipsToPx(right);
    if (header !== undefined) out.marginHeader = twipsToPx(header);
    if (footer !== undefined) out.marginFooter = twipsToPx(footer);
  }
  const start = num(attr(child(sectPr, NS.w, 'pgNumType'), NS.w, 'start'));
  if (start !== undefined) out.pageNumberStart = start;
  const type = attr(child(sectPr, NS.w, 'type'), NS.w, 'val');
  out.sectionType = type === 'continuous' ? 1 : type === 'evenPage' ? 4 : type === 'oddPage' ? 5 : 3;
  const cols = child(sectPr, NS.w, 'cols');
  const colCount = num(attr(cols, NS.w, 'num')) ?? 1;
  if (colCount > 1) {
    const space = twipsToPx(num(attr(cols, NS.w, 'space')) ?? 720);
    out.columnProperties = Array.from({ length: colCount }, () => ({ width: 0, paddingEnd: space }));
    out.columnSeparatorType = attr(cols, NS.w, 'sep') === '1' ? 2 : 1;
  }
  if (toggle(child(sectPr, NS.w, 'titlePg'))) out.useFirstPageHeaderFooter = 1;
  return out;
}

/**
 * The properties of a section: each one built from the setup, unless the file had it and what it
 * says still holds, in which case the file's own is used.
 */
export function mergeKeptSection(built: { name: string; xml: string }[], setup: SectionSetup): { name: string; xml: string }[] {
  const wrapper = parseFragment(`<w:sectPr>${setup.docxSectPr ?? ''}</w:sectPr>`)[0];
  if (!setup.docxSectPr || !wrapper) return built;
  const original = readSectionSetup(wrapper);
  // A field the editor's setup leaves out was not edited: the last section has no type or columns there.
  const holds = (name: string) =>
    (DESCRIBES[name] ?? []).every(key => setup[key] === undefined || JSON.stringify(setup[key]) === JSON.stringify(original[key]));
  const kept = splitExtras(setup.docxSectPr).filter(p => holds(p.name));
  const names = new Set(kept.map(p => p.name));
  const gutter = attr(child(wrapper, NS.w, 'pgMar'), NS.w, 'gutter');
  return [
    ...built
      .filter(p => !names.has(p.name))
      .map(p => (p.name === 'pgMar' && gutter ? { ...p, xml: p.xml.replace('w:gutter="0"', `w:gutter="${Number(gutter) || 0}"`) } : p)),
    ...kept,
  ];
}

/** Which headers and footers a section has. */
export function headerFooterSetup(setup: DocPageSetup | undefined): Partial<Pick<DocPageSetup, (typeof HEADER_FOOTER_KEYS)[number]>> {
  return Object.fromEntries(HEADER_FOOTER_KEYS.filter(key => setup?.[key] !== undefined).map(key => [key, setup![key]]));
}

export function withoutHeaderFooter<T extends DocPageSetup>(setup: T): T {
  const out = { ...setup };
  for (const key of HEADER_FOOTER_KEYS) delete out[key];
  return out;
}

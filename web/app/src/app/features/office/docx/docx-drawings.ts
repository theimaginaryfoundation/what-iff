import { NS, Relationship, child, children, elementChildren, emuToPx, num, pxToEmu, resolveTarget, serializeXml } from '../shared/ooxml';
import { parseFragment, stripRootNamespaces } from './docx-styles';
import { DocDrawing, KeptDrawing, LAYOUT } from './univer-doc-types';

/**
 * A picture's own w:drawing, kept from the file and written back with only what was edited changed.
 * Univer has a place for a picture's size and position; the crop, rotation, shape, outline, effects
 * and click link are in the XML alone.
 */

const H_RELATIVE: Record<string, number> = {
  page: 0,
  column: 1,
  character: 2,
  margin: 3,
  insideMargin: 4,
  outsideMargin: 5,
  leftMargin: 6,
  rightMargin: 7,
};
const V_RELATIVE: Record<string, number> = {
  page: 0,
  paragraph: 1,
  line: 2,
  margin: 3,
  topMargin: 4,
  bottomMargin: 5,
  insideMargin: 6,
  outsideMargin: 7,
};
const H_ALIGN: Record<string, number> = { center: 0, inside: 1, left: 2, outside: 3, right: 4 };
const V_ALIGN: Record<string, number> = { bottom: 0, center: 1, inside: 2, outside: 3, top: 4 };

function objectPosition(
  el: Element | null,
  relatives: Record<string, number>,
  aligns: Record<string, number>,
): { relativeFrom: number; posOffset?: number; align?: number } {
  const relativeFrom = relatives[el?.getAttribute('relativeFrom') ?? ''] ?? 1;
  const offset = child(el, NS.wp, 'posOffset');
  const align = child(el, NS.wp, 'align');
  if (align?.textContent && aligns[align.textContent] !== undefined) return { relativeFrom, align: aligns[align.textContent] };
  return { relativeFrom, posOffset: emuToPx(num(offset?.textContent) ?? 0) };
}

function anchorLayout(anchor: Element): number {
  if (child(anchor, NS.wp, 'wrapNone')) return LAYOUT.none;
  if (child(anchor, NS.wp, 'wrapSquare')) return LAYOUT.square;
  if (child(anchor, NS.wp, 'wrapTight')) return LAYOUT.tight;
  if (child(anchor, NS.wp, 'wrapThrough')) return LAYOUT.through;
  if (child(anchor, NS.wp, 'wrapTopAndBottom')) return LAYOUT.topAndBottom;
  return LAYOUT.square;
}

type DrawingGeometry = Required<
  Pick<DocDrawing, 'layoutType' | 'behindDoc' | 'wrapText' | 'distT' | 'distB' | 'distL' | 'distR'> &
    Pick<DocDrawing['docTransform'], 'positionH' | 'positionV'>
> & { width: number; height: number };

/** The size of a wp:inline or wp:anchor and how it sits in the text. */
export function drawingGeometry(holder: Element): DrawingGeometry {
  const extent = child(holder, NS.wp, 'extent');
  const size = {
    width: emuToPx(num(extent?.getAttribute('cx')) ?? 914400),
    height: emuToPx(num(extent?.getAttribute('cy')) ?? 914400),
  };
  if (holder.localName === 'inline')
    return {
      ...size,
      positionH: { relativeFrom: 1, posOffset: 0 },
      positionV: { relativeFrom: 1, posOffset: 0 },
      layoutType: LAYOUT.inline,
      behindDoc: 0,
      wrapText: 0,
      distT: 0,
      distB: 0,
      distL: 0,
      distR: 0,
    };
  const dist = (name: string) => emuToPx(num(holder.getAttribute(name)) ?? 0);
  const wrap =
    children(holder, NS.wp, 'wrapSquare')[0] ?? children(holder, NS.wp, 'wrapTight')[0] ?? children(holder, NS.wp, 'wrapThrough')[0];
  const wrapText = wrap?.getAttribute('wrapText');
  return {
    ...size,
    positionH: objectPosition(child(holder, NS.wp, 'positionH'), H_RELATIVE, H_ALIGN),
    positionV: objectPosition(child(holder, NS.wp, 'positionV'), V_RELATIVE, V_ALIGN),
    layoutType: anchorLayout(holder),
    behindDoc: holder.getAttribute('behindDoc') === '1' ? 1 : 0,
    wrapText: wrapText === 'left' ? 1 : wrapText === 'right' ? 2 : wrapText === 'largest' ? 3 : 0,
    distT: dist('distT'),
    distB: dist('distB'),
    distL: dist('distL'),
    distR: dist('distR'),
  };
}

export function positionXml(tag: 'positionH' | 'positionV', p: { relativeFrom: number; posOffset?: number; align?: number }): string {
  const [relatives, aligns] = tag === 'positionH' ? [H_RELATIVE, H_ALIGN] : [V_RELATIVE, V_ALIGN];
  const rel = Object.entries(relatives).find(([, v]) => v === p.relativeFrom)?.[0] ?? (tag === 'positionH' ? 'column' : 'paragraph');
  const align = p.align !== undefined ? Object.entries(aligns).find(([, v]) => v === p.align)?.[0] : undefined;
  const place = align ? `<wp:align>${align}</wp:align>` : `<wp:posOffset>${pxToEmu(p.posOffset ?? 0)}</wp:posOffset>`;
  return `<wp:${tag} relativeFrom="${rel}">${place}</wp:${tag}>`;
}

/** Every element of a drawing, itself first. */
const withDescendants = (el: Element): Element[] => [el, ...Array.from(el.getElementsByTagName('*'))];

const relationshipAttributes = (el: Element): Attr[] => Array.from(el.attributes).filter(a => a.namespaceURI === NS.r);

export function keepDrawing(el: Element, rels: Map<string, Relationship>, partPath: string): KeptDrawing {
  const used: KeptDrawing['rels'] = {};
  for (const a of withDescendants(el).flatMap(relationshipAttributes)) {
    const rel = rels.get(a.value);
    if (rel)
      used[a.value] = { type: rel.type, target: rel.external ? rel.target : resolveTarget(partPath, rel.target), external: rel.external };
  }
  return { xml: xmlOf(el), rels: used };
}

/** An element as XML with the prefixes a part's root declares, which a serialiser may otherwise rename on attributes. */
function xmlOf(el: Element): string {
  const copy = el.cloneNode(true) as Element;
  copy.setAttributeNS('http://www.w3.org/2000/xmlns/', 'xmlns:r', NS.r);
  return stripRootNamespaces(serializeXml(copy));
}

/** Whether a picture has formatting the page does not show. */
export function hasHiddenFormatting(el: Element): boolean {
  const all = withDescendants(el);
  const named = (name: string) => all.filter(e => e.namespaceURI === NS.a && e.localName === name);
  return (
    named('srcRect').some(e => e.attributes.length > 0) ||
    named('xfrm').some(e => !!num(e.getAttribute('rot')) || toggleAttribute(e, 'flipH') || toggleAttribute(e, 'flipV')) ||
    named('prstGeom').some(e => e.getAttribute('prst') !== 'rect')
  );
}

const toggleAttribute = (el: Element, name: string): boolean => ['1', 'true'].includes(el.getAttribute(name) ?? '');

interface DrawingWriter {
  /** The id in the part being written for a relationship of the kept XML, or null when its target is gone. */
  relationshipId(rel: KeptDrawing['rels'][string]): string | null;
  /** The relationship id of the picture itself. */
  pictureId: string;
  /** The picture's id in the document: `own` unless another picture has it. */
  drawingId(own: string | null): string;
}

export interface WrittenDrawing {
  /** The whole w:drawing, or null when the picture's place in the text changed kind (inline, wrapped) and needs a new frame. */
  whole: string | null;
  /** The parts a new frame goes around. */
  docPr: string;
  graphic: string;
  relativeHeight: string | null;
}

/** The kept drawing with the edits applied; null when it cannot be used. */
export function writeKeptDrawing(drawing: DocDrawing, writer: DrawingWriter): WrittenDrawing | null {
  const kept = drawing.docxDrawing;
  const el = parseFragment(kept?.xml)[0];
  const holder = child(el, NS.wp, 'inline') ?? child(el, NS.wp, 'anchor');
  const docPr = child(holder, NS.wp, 'docPr');
  const graphic = child(holder, NS.a, 'graphic');
  if (!kept || !holder || !docPr || !graphic) return null;
  const blip = holder.getElementsByTagNameNS(NS.a, 'blip')[0];
  for (const e of withDescendants(el)) {
    for (const a of relationshipAttributes(e)) {
      // A click action can have an empty id: it links to nothing.
      if (!a.value) continue;
      const rel = kept.rels[a.value];
      const id = e === blip && a.localName === 'embed' ? writer.pictureId : rel && writer.relationshipId(rel);
      if (!id) return null;
      a.value = id;
    }
  }
  docPr.setAttribute('id', writer.drawingId(docPr.getAttribute('id')));
  if ((docPr.getAttribute('name') ?? '') !== (drawing.title ?? '')) docPr.setAttribute('name', drawing.title ?? '');
  if ((docPr.getAttribute('descr') ?? '') !== (drawing.description ?? '')) docPr.setAttribute('descr', drawing.description ?? '');
  const original = drawingGeometry(holder);
  resize(holder, graphic, original, drawing.docTransform.size);
  let whole: string | null = null;
  if (sameFrame(original, drawing)) {
    for (const tag of ['positionH', 'positionV'] as const) {
      const position = drawing.docTransform[tag];
      const own = child(holder, NS.wp, tag);
      if (!own || JSON.stringify(position) === JSON.stringify(original[tag])) continue;
      holder.replaceChild(holder.ownerDocument.importNode(parseFragment(positionXml(tag, position))[0], true), own);
    }
    whole = xmlOf(el);
  }
  return { whole, docPr: xmlOf(docPr), graphic: xmlOf(graphic), relativeHeight: holder.getAttribute('relativeHeight') };
}

/** Whether the picture sits in the text as it did, wherever it has been moved to. */
function sameFrame(original: DrawingGeometry, drawing: DocDrawing): boolean {
  const keys = ['behindDoc', 'wrapText', 'distT', 'distB', 'distL', 'distR'] as const;
  return original.layoutType === drawing.layoutType && keys.every(key => original[key] === (drawing[key] ?? 0));
}

function resize(holder: Element, graphic: Element, original: DrawingGeometry, size: { width: number; height: number }): void {
  if (size.width === original.width && size.height === original.height) return;
  const extent = child(holder, NS.wp, 'extent');
  extent?.setAttribute('cx', String(pxToEmu(size.width)));
  extent?.setAttribute('cy', String(pxToEmu(size.height)));
  // The shape's own size follows in proportion: it can differ from the frame's, as in a group.
  const content = elementChildren(child(graphic, NS.a, 'graphicData'))[0];
  const shape = elementChildren(content).find(e => e.localName === 'spPr' || e.localName === 'grpSpPr');
  const ext = child(child(shape, NS.a, 'xfrm'), NS.a, 'ext');
  const scale = (name: 'cx' | 'cy', by: number) =>
    ext?.setAttribute(name, String(Math.round((num(ext.getAttribute(name)) ?? 0) * (Number.isFinite(by) ? by : 1))));
  scale('cx', size.width / original.width);
  scale('cy', size.height / original.height);
}

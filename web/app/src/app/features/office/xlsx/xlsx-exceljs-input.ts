import { NS, OoxmlPackage, Relationship, parseXml, relsPathFor, resolveTarget } from '../shared/ooxml';
import { XDR, drawingXml, emptyDrawingXml } from './xlsx-drawing-patch';
import { XLSX_MIME, relative, relsXml } from './xlsx-preserve';

/**
 * The copy of a workbook that ExcelJS reads. ExcelJS matches element names with their prefixes and
 * finds parts by the names Excel gives them, so files from other writers (openpyxl above all) that
 * are valid but spelled differently make it throw. The copy says the same things the way ExcelJS
 * expects. Only ExcelJS sees it: what is kept for saving comes from the file as it was.
 */
export async function packageForExcelJs(bytes: ArrayBuffer | Uint8Array): Promise<ArrayBuffer | Uint8Array> {
  let pkg: OoxmlPackage;
  try {
    pkg = await OoxmlPackage.open(bytes);
  } catch {
    return bytes; // Not a package we can read; ExcelJS reports it.
  }
  const changes = [
    await stripDataValidations(pkg),
    await usePlainDrawings(pkg),
    await useCommentRuns(pkg),
    await useExpectedPartNames(pkg),
  ];
  return changes.some(Boolean) ? pkg.save(XLSX_MIME) : bytes;
}

/**
 * Removes each sheet's <dataValidations>. ExcelJS expands every validation range into one entry per
 * cell, so a rule on whole columns takes minutes and gigabytes to load; validation is read from the
 * package itself (xlsx-dv.ts), so ExcelJS never needs it.
 */
async function stripDataValidations(pkg: OoxmlPackage): Promise<boolean> {
  let changed = false;
  for (const path of pkg.paths()) {
    if (!/^xl\/worksheets\/[^/]+\.xml$/.test(path)) continue;
    const xml = await pkg.text(path);
    if (!xml || !xml.includes('dataValidations')) continue;
    const stripped = xml.replace(/<dataValidations\b[^>]*?(?:\/>|>[\s\S]*?<\/dataValidations>)/g, '');
    if (stripped !== xml) {
      pkg.put(path, stripped);
      changed = true;
    }
  }
  return changed;
}

/** ExcelJS only knows a drawing whose root is written `xdr:wsDr`; openpyxl makes that namespace the default one. */
async function usePlainDrawings(pkg: OoxmlPackage): Promise<boolean> {
  let changed = false;
  for (const path of pkg.paths()) {
    if (!/^xl\/drawings\/[^/]+\.xml$/.test(path)) continue;
    const xml = await pkg.text(path);
    if (!xml || xml.includes('<xdr:wsDr')) continue;
    pkg.put(path, withExcelPrefixes(parseXml(xml).documentElement));
    changed = true;
  }
  return changed;
}

const PREFIXES: Record<string, string> = { [XDR]: 'xdr', [NS.a]: 'a', [NS.r]: 'r' };

function withExcelPrefixes(root: Element): string {
  const doc = parseXml(emptyDrawingXml());
  // Declared up front, or the serializer may make up a prefix for r:embed.
  doc.documentElement.setAttributeNS('http://www.w3.org/2000/xmlns/', 'xmlns:r', NS.r);
  // A part of another kind, such as the shapes drawn inside a chart, holds nothing ExcelJS reads.
  if (root.namespaceURI === XDR && root.localName === 'wsDr') copyChildren(root, doc.documentElement, doc);
  return drawingXml(doc);
}

function copyChildren(from: Element, to: Element, doc: Document): void {
  const named = (node: Element | Attr) => {
    const prefix = PREFIXES[node.namespaceURI ?? ''];
    return prefix ? `${prefix}:${node.localName}` : node.nodeName;
  };
  for (const node of Array.from(from.childNodes)) {
    if (node.nodeType !== 1) {
      to.appendChild(doc.importNode(node, true));
      continue;
    }
    const source = node as Element;
    const copy = doc.createElementNS(source.namespaceURI, named(source));
    for (const attribute of Array.from(source.attributes)) {
      if (attribute.name === 'xmlns' || attribute.name.startsWith('xmlns:')) continue;
      copy.setAttributeNS(attribute.namespaceURI, named(attribute), attribute.value);
    }
    copyChildren(source, copy, doc);
    to.appendChild(copy);
  }
}

/** ExcelJS reads a comment's text only from formatted runs; a comment written as plain text would come out empty. */
async function useCommentRuns(pkg: OoxmlPackage): Promise<boolean> {
  let changed = false;
  for (const path of pkg.paths()) {
    if (!/^xl\/(?:comments\/)?comments?\d*\.xml$/.test(path)) continue;
    const xml = (await pkg.text(path)) ?? '';
    const next = xml.replace(/(<text>\s*)(<t(?:\s[^>]*)?(?<!\/)>[^<]*<\/t>)/g, '$1<r>$2</r>');
    if (next === xml) continue;
    pkg.put(path, next);
    changed = true;
  }
  return changed;
}

/** The parts ExcelJS looks up by the exact target Excel writes in the sheet's relationships. */
const EXPECTED_PARTS: { type: string; pattern: RegExp; path: (n: number) => string }[] = [
  { type: 'comments', pattern: /^\.\.\/comments\d+\.xml$/, path: n => `xl/comments${n}.xml` },
  { type: 'vmlDrawing', pattern: /^\.\.\/drawings\/vmlDrawing\d+\.vml$/, path: n => `xl/drawings/vmlDrawing${n}.vml` },
  { type: 'table', pattern: /^\.\.\/tables\/table\d+\.xml$/, path: n => `xl/tables/table${n}.xml` },
];

async function useExpectedPartNames(pkg: OoxmlPackage): Promise<boolean> {
  let changed = false;
  for (const sheetPath of pkg.paths()) {
    if (!/^xl\/worksheets\/[^/]+\.xml$/.test(sheetPath)) continue;
    const rels = [...(await pkg.rels(sheetPath)).values()];
    let sheetChanged = false;
    for (const rel of rels) if (await useExpectedPartName(pkg, sheetPath, rel)) sheetChanged = true;
    if (!sheetChanged) continue;
    pkg.put(relsPathFor(sheetPath), relsXml(rels));
    changed = true;
  }
  return changed;
}

async function useExpectedPartName(pkg: OoxmlPackage, sheetPath: string, rel: Relationship): Promise<boolean> {
  const expected = EXPECTED_PARTS.find(part => rel.type === `${NS.r}/${part.type}`);
  if (!expected || rel.external || expected.pattern.test(rel.target)) return false;
  const path = resolveTarget(sheetPath, rel.target);
  const sameName = relative(sheetPath, path);
  if (expected.pattern.test(sameName)) {
    rel.target = sameName;
    return true;
  }
  const content = await pkg.bytes(path);
  if (!content) return false;
  let n = 1;
  while (pkg.has(expected.path(n))) n++;
  pkg.put(expected.path(n), content);
  rel.target = relative(sheetPath, expected.path(n));
  return true;
}

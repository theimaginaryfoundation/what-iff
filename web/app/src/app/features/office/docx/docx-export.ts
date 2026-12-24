import { savedLinkUrl } from '../shared/safe-link';
import { FidelityCollector, FidelityReport } from '../shared/fidelity';
import {
  NS,
  OoxmlPackage,
  REL_TYPE,
  colorHex,
  escapeXml,
  extensionForMime,
  parseDataUrl,
  pxToEighths,
  pxToEmu,
  pxToTwips,
} from '../shared/ooxml';
import { paragraphSegments, sdtTags, withRunExtras } from './docx-revisions';
import { notesPartXml, wordNoteIds } from './docx-notes';
import {
  COMMENT_PARTS,
  CommentWritePlan,
  DocxCommentThread,
  WordComments,
  planCommentParts,
  readWordComments,
  wordThreads,
} from './docx-comments';
import { WrittenDrawing, positionXml, writeKeptDrawing } from './docx-drawings';
import { PartRels, PatchSource, SourceNumbering, readSourceNumbering } from './docx-patch';
import { SectionSetup, headerFooterSetup, mergeKeptSection, withoutHeaderFooter } from './docx-sections';
import {
  SECTPR_ORDER,
  TCPR_ORDER,
  TRPR_ORDER,
  defaultNamedStyles,
  diffTextStyle,
  numberingXml,
  orderedProperties,
  pPrXml,
  rPrXml,
  resolveTextStyle,
  stylesXml,
} from './docx-styles';
import {
  CUSTOM_DECORATION_COMMENT,
  CUSTOM_RANGE,
  DocBody,
  DocCustomRange,
  DocDocument,
  DocDrawing,
  DocHeaderFooter,
  DocParagraph,
  DocSectionBreak,
  DocTable,
  DocTableCell,
  DocTableCellBorder,
  DocTextRun,
  DocTextStyle,
  LAYOUT,
  TOKEN,
  isNoBorder,
} from './univer-doc-types';

export interface DocxExportOptions {
  /**
   * The comment threads to save (ADR 0x045), each placed by the comment decoration with its id.
   * Left out, the file's own comments are kept as they were.
   */
  comments?: readonly DocxCommentThread[];
  /** Threads of the file's that are not shown, kept as they are (DocxImportResult.unplacedComments). */
  keepComments?: readonly string[];
}

export interface DocxExportResult {
  bytes: Uint8Array;
  report: FidelityReport;
}

const DOCX_MIME = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
const CT_NUMBERING = 'application/vnd.openxmlformats-officedocument.wordprocessingml.numbering+xml';

/**
 * Writes a Univer document snapshot as a .docx; the mirror of docxToDocument. With the original
 * file's bytes it works in patch mode (docx-patch.ts): the original package is the base and only
 * the edited parts are regenerated, so nothing the editor does not model is lost.
 */
export async function documentToDocx(
  document: DocDocument,
  original?: ArrayBuffer | Uint8Array,
  opts: DocxExportOptions = {},
): Promise<DocxExportResult> {
  const fidelity = new FidelityCollector();
  const source = original ? await PatchSource.open(original) : null;
  const pkg = source ? source.pkg : OoxmlPackage.empty();
  const writer = new DocxWriter(document, fidelity, source, opts.comments, opts.keepComments);
  await writer.write(pkg);
  return { bytes: await pkg.save(DOCX_MIME), report: fidelity.report() };
}

/** How list types map to numIds: the original part's ids for lists that came from it, fresh ones for the rest. */
interface NumberingPlan {
  numIdFor(listType: string): string;
  /** The whole part to write (from scratch), or the definitions to append to the original. */
  xml: string | null;
  append: boolean;
}

class DocxWriter {
  private readonly styles: NonNullable<DocDocument['styles']>;
  private numbering: NumberingPlan | null = null;
  private readonly overrides: { partName: string; contentType: string }[] = [];
  private readonly defaults: { extension: string; contentType: string }[] = [];
  private readonly mediaCount = { n: 0 };
  private mediaNames = new Set<string>();
  private headerCount = 0;
  private footerCount = 0;
  private bookmarkCount = 0;
  /** Note ids referenced from the body, by kind, in reference order; only these stories are written. */
  private readonly referencedNotes: Record<'footnote' | 'endnote', string[]> = { footnote: [], endnote: [] };
  private noteWordIds = new Map<string, string>();
  /** Word ids of each thread's comments, first comment first, by thread id. */
  private commentWordIds = new Map<string, string[]>();

  constructor(
    private readonly doc: DocDocument,
    private readonly fidelity: FidelityCollector,
    private readonly source: PatchSource | null,
    private readonly comments?: readonly DocxCommentThread[],
    private readonly keepComments?: readonly string[],
  ) {
    const defaults = defaultNamedStyles();
    this.styles = { ...defaults, ...(doc.styles ?? {}) };
    this.fileDrawingIds = Object.values(doc.drawings ?? {}).map(d =>
      Number(/<wp:docPr\b[^>]*?\sid="(\d+)"/.exec(d.docxDrawing?.xml ?? '')?.[1] ?? 0),
    );
  }

  async write(pkg: OoxmlPackage): Promise<void> {
    const addRel = (rels: PartRels, type: string, target: string, external = false) => {
      const same = rels.entries.find(r => r.type === type && r.target === target && !!r.external === external);
      if (same) return same.id;
      const id = `rId${rels.next++}`;
      rels.entries.push({ id, type, target, external });
      return id;
    };
    const mainPath = this.source?.mainPath ?? 'word/document.xml';
    const docRels: PartRels = this.source ? await this.source.partRels(mainPath) : { entries: [], next: 1 };
    if (this.source) {
      await this.source.indexMedia();
      this.mediaNames = this.source.mediaNames();
    } else {
      addRel(docRels, REL_TYPE.styles, 'styles.xml');
      addRel(docRels, REL_TYPE.settings, 'settings.xml');
    }
    this.numbering = await this.planNumbering();
    if (this.numbering?.xml) {
      const path = (this.source && this.source.partFor(REL_TYPE.numbering)) ?? 'word/numbering.xml';
      if (this.numbering.append) {
        pkg.put(path, appendNumbering((await pkg.text(path)) ?? '', this.numbering.xml));
      } else {
        pkg.put(path, this.numbering.xml);
        addRel(docRels, REL_TYPE.numbering, relativeTo(mainPath, path));
        this.overrides.push({ partName: `/${path}`, contentType: CT_NUMBERING });
      }
    }
    this.noteWordIds = wordNoteIds(Object.keys(this.doc.notes ?? {}));
    const commentParts = await this.planComments(mainPath);
    if (this.source) {
      for (const part of [...Object.values(this.doc.headers ?? {}), ...Object.values(this.doc.footers ?? {})]) {
        if (part.docxPath && this.source.pkg.has(part.docxPath)) {
          this.preloadedRels.set(part.docxPath, await this.source.partRels(part.docxPath));
          this.preloadedXml.set(part.docxPath, await this.source.pkg.text(part.docxPath));
        }
      }
    }
    // Sections share headers and footers, and each part is written once.
    const refs = new Map<string, string | null>();
    this.headerFooterRef = (kind, id) => {
      const key = `${kind}:${id}`;
      if (!refs.has(key)) refs.set(key, this.headerFooterPart(pkg, docRels, addRel, kind, id));
      return refs.get(key)!;
    };
    const sectPr = this.sectPrXml(this.lastSection());
    const bodyXml = this.bodyXml(this.doc.body, this.doc, pkg, docRels, addRel, mainPath, sectPr);
    const mainRoot = rootNamespaces(this.source ? await this.source.pkg.text(mainPath) : null);
    pkg.put(
      mainPath,
      `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
        `<w:document ${mainRoot}><w:body>${bodyXml}${sectPr}</w:body></w:document>`,
    );
    await this.notesParts(pkg, docRels, addRel, mainPath);
    for (const part of COMMENT_PARTS) {
      const xml = commentParts.parts?.[part.key];
      if (xml === undefined) continue;
      const path = commentParts.paths[part.key] ?? `${dirOf(mainPath)}${part.file}`;
      pkg.put(path, xml);
      addRel(docRels, part.rel, relativeTo(mainPath, path));
      if (!this.source?.hasOverride(`/${path}`)) this.overrides.push({ partName: `/${path}`, contentType: part.contentType });
    }
    if (this.source) {
      pkg.put(`${dirOf(mainPath)}_rels/${baseOf(mainPath)}.rels`, relsXml(docRels));
      pkg.put('[Content_Types].xml', this.source.contentTypesXml(this.defaults, this.overrides));
      return;
    }
    pkg.put('word/styles.xml', stylesXml(this.styles, this.doc.documentStyle.textStyle, this.doc.documentStyle.defaultParagraphStyle));
    pkg.put('word/settings.xml', this.settingsXml());
    pkg.put('word/_rels/document.xml.rels', relsXml(docRels));
    pkg.put(
      '_rels/.rels',
      relsXml({
        entries: [
          { id: 'rId1', type: REL_TYPE.officeDocument, target: 'word/document.xml' },
          { id: 'rId2', type: REL_TYPE.coreProperties, target: 'docProps/core.xml' },
          { id: 'rId3', type: REL_TYPE.extendedProperties, target: 'docProps/app.xml' },
        ],
        next: 4,
      }),
    );
    pkg.put('docProps/core.xml', coreXml(this.doc.title ?? ''));
    pkg.put(
      'docProps/app.xml',
      `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties" xmlns:vt="http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"><Application>WhatIff</Application></Properties>`,
    );
    pkg.put(
      '[Content_Types].xml',
      `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="${NS.ct}">` +
        `<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
        `<Default Extension="png" ContentType="image/png"/><Default Extension="jpeg" ContentType="image/jpeg"/><Default Extension="gif" ContentType="image/gif"/><Default Extension="bmp" ContentType="image/bmp"/><Default Extension="svg" ContentType="image/svg+xml"/><Default Extension="webp" ContentType="image/webp"/>` +
        override('/word/document.xml', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml') +
        override('/word/styles.xml', 'application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml') +
        override('/word/settings.xml', 'application/vnd.openxmlformats-officedocument.wordprocessingml.settings+xml') +
        override('/docProps/core.xml', 'application/vnd.openxmlformats-package.core-properties+xml') +
        override('/docProps/app.xml', 'application/vnd.openxmlformats-officedocument.extended-properties+xml') +
        this.overrides.map(o => override(o.partName, o.contentType)).join('') +
        `</Types>`,
    );
  }

  /**
   * Which Word ids each thread's comments get, and the comment parts to write: none when the
   * threads are the file's own, unchanged (docx-comments.ts).
   */
  private async planComments(mainPath: string): Promise<CommentWritePlan & { paths: WordComments['paths'] }> {
    const original = this.source ? await readWordComments(this.source.pkg, mainPath, await this.source.pkg.rels(mainPath)) : null;
    const threads =
      this.comments ?? [...(original ? wordThreads(original).threads.values() : [])].map(t => ({ ...t, anchor: { segmentId: '' } }));
    // A thread is written only where its decoration still marks the text.
    const marked = new Set(
      [this.doc.body, ...Object.values(this.doc.headers ?? {}).map(h => h.body), ...Object.values(this.doc.footers ?? {}).map(f => f.body)]
        .flatMap(b => b.customDecorations ?? [])
        .filter(d => d.type === CUSTOM_DECORATION_COMMENT)
        .map(d => d.id),
    );
    const plan = planCommentParts(
      threads.filter(t => marked.has(t.id)),
      original,
      {
        styles: { commentText: !!this.styles['CommentText'], commentReference: !!this.styles['CommentReference'] },
        keep: this.keepComments,
      },
    );
    this.commentWordIds = plan.wordIds;
    return { ...plan, paths: original?.paths ?? {} };
  }

  /** Lists from the original keep their numIds; lists the editor made are appended after them. */
  private async planNumbering(): Promise<NumberingPlan | null> {
    const lists = this.doc.lists ?? {};
    const original: SourceNumbering | null = this.source ? await readSourceNumbering(this.source) : null;
    if (!original) {
      const fresh = numberingXml(lists);
      return fresh ? { numIdFor: fresh.numIdFor, xml: fresh.xml, append: false } : null;
    }
    const added: Record<string, NonNullable<DocDocument['lists']>[string]> = {};
    for (const [type, list] of Object.entries(lists)) {
      const m = /^num(\d+)$/.exec(type);
      if (m && original.numIds.has(m[1])) continue;
      added[type] = list;
    }
    const fragment = numberingXml(added, { firstNumId: original.nextNumId, firstAbstractId: original.nextAbstractId, fragment: true });
    return {
      numIdFor: (listType: string) => {
        const m = /^num(\d+)$/.exec(listType);
        if (m && original.numIds.has(m[1])) return m[1];
        return fragment ? fragment.numIdFor(listType) : ([...original.numIds][0] ?? '1');
      },
      xml: fragment?.xml ?? null,
      append: true,
    };
  }

  /** Footnote and endnote stories the body refers to, as parts; in patch mode at their original paths. */
  private async notesParts(
    pkg: OoxmlPackage,
    docRels: PartRels,
    addRel: (rels: PartRels, type: string, target: string, external?: boolean) => string,
    mainPath: string,
  ): Promise<void> {
    for (const kind of ['footnote', 'endnote'] as const) {
      const ids = this.referencedNotes[kind];
      if (!ids.length) continue;
      const relType = kind === 'footnote' ? REL_TYPE.footnotes : REL_TYPE.endnotes;
      const path = (this.source && this.source.partFor(relType)) ?? `word/${kind}s.xml`;
      const partRels: PartRels = this.source ? await this.source.partRels(path) : { entries: [], next: 1 };
      const refStyle = this.styles[kind === 'footnote' ? 'FootnoteReference' : 'EndnoteReference']
        ? `<w:rStyle w:val="${kind === 'footnote' ? 'FootnoteReference' : 'EndnoteReference'}"/>`
        : '<w:vertAlign w:val="superscript"/>';
      const stories = ids.map(noteId => {
        const note = this.doc.notes![noteId];
        const scope: DocDocument = {
          ...this.doc,
          tableSource: note.tableSource ?? {},
          drawings: { ...(this.doc.drawings ?? {}), ...(note.drawings ?? {}) },
        };
        let xml = this.bodyXml(note.body, scope, pkg, partRels, addRel, path);
        // Word draws the note's number from a reference run at the start of its first paragraph.
        const mark = `<w:r><w:rPr>${refStyle}</w:rPr><w:${kind}Ref/></w:r>`;
        const pPrEnd = xml.indexOf('</w:pPr>');
        const pStart = xml.indexOf('<w:p>');
        if (pPrEnd !== -1 && (pStart === -1 || pPrEnd < xml.indexOf('</w:p>')))
          xml = xml.slice(0, pPrEnd + 8) + mark + xml.slice(pPrEnd + 8);
        else if (pStart !== -1) xml = xml.slice(0, pStart + 5) + mark + xml.slice(pStart + 5);
        return { wordId: this.noteWordIds.get(noteId) ?? '1', xml };
      });
      pkg.put(path, notesPartXml(kind, stories, NAMESPACES));
      if (partRels.entries.length) pkg.put(`${dirOf(path)}_rels/${baseOf(path)}.rels`, relsXml(partRels));
      addRel(docRels, relType, relativeTo(mainPath, path));
      const contentType = `application/vnd.openxmlformats-officedocument.wordprocessingml.${kind}s+xml`;
      if (!this.source?.hasOverride(`/${path}`)) this.overrides.push({ partName: `/${path}`, contentType });
    }
  }

  private headerFooterPart(
    pkg: OoxmlPackage,
    docRels: PartRels,
    addRel: (rels: PartRels, type: string, target: string, external?: boolean) => string,
    kind: 'header' | 'footer',
    id: string,
  ): string | null {
    const source: (DocHeaderFooter & { docxPath?: string }) | undefined =
      kind === 'header' ? this.doc.headers?.[id] : this.doc.footers?.[id];
    if (!source) return null;
    const mainPath = this.source?.mainPath ?? 'word/document.xml';
    // In patch mode a header goes back to the part it came from, with that part's relationships kept.
    const original = this.source && source.docxPath && this.source.pkg.has(source.docxPath) ? source.docxPath : null;
    let path = original;
    if (!path) {
      let n = kind === 'header' ? ++this.headerCount : ++this.footerCount;
      while (this.source?.pkg.has(`${dirOf(mainPath)}${kind}${n}.xml`)) n = kind === 'header' ? ++this.headerCount : ++this.footerCount;
      path = `${dirOf(mainPath)}${kind}${n}.xml`;
    }
    const partRels: PartRels = original && this.source ? this.partRelsSync(original) : { entries: [], next: 1 };
    const scope: DocDocument = {
      ...this.doc,
      tableSource: source.tableSource ?? {},
      drawings: { ...(this.doc.drawings ?? {}), ...(source.drawings ?? {}) },
    };
    const xml = this.bodyXml(source.body, scope, pkg, partRels, addRel, path);
    const tag = kind === 'header' ? 'w:hdr' : 'w:ftr';
    const root = rootNamespaces(this.preloadedXml.get(path));
    pkg.put(path, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><${tag} ${root}>${xml}</${tag}>`);
    if (partRels.entries.length) pkg.put(`${dirOf(path)}_rels/${baseOf(path)}.rels`, relsXml(partRels));
    if (!this.source?.hasOverride(`/${path}`))
      this.overrides.push({
        partName: `/${path}`,
        contentType: `application/vnd.openxmlformats-officedocument.wordprocessingml.${kind}+xml`,
      });
    return addRel(docRels, kind === 'header' ? REL_TYPE.header : REL_TYPE.footer, relativeTo(mainPath, path));
  }

  /** Header and footer rels were read ahead of time (sectPrXml is synchronous). */
  private readonly preloadedRels = new Map<string, PartRels>();
  /** The original header and footer parts, for their root namespaces. */
  private readonly preloadedXml = new Map<string, string | null>();
  private partRelsSync(path: string): PartRels {
    return this.preloadedRels.get(path) ?? { entries: [], next: 1 };
  }

  // --- body ----------------------------------------------------------------------------------

  private bodyXml(
    body: DocBody,
    scope: DocDocument,
    pkg: OoxmlPackage,
    rels: PartRels,
    addRel: (rels: PartRels, type: string, target: string, external?: boolean) => string,
    partPath: string,
    finalSectPr = '',
  ): string {
    const ctx: WriteContext = {
      body,
      scope,
      pkg,
      rels,
      addRel,
      partPath,
      paragraphAt: new Map(),
      tableAt: new Map(),
      blockAt: new Map(),
      rawAt: new Map(),
      rawRunAt: new Map(),
      noteAt: new Map(),
      before: new Map(),
      after: new Map(),
      outerOpen: new Map(),
      outerClose: new Map(),
      characterAt: new Map(),
      rPrChanges: [],
      blockSdts: [],
      rowSdts: [],
      cellSdts: [],
    };
    for (const p of body.paragraphs ?? []) ctx.paragraphAt.set(p.startIndex, p);
    for (const t of body.tables ?? []) ctx.tableAt.set(t.startIndex, t);
    for (const b of body.customBlocks ?? []) {
      if (b.docxRawXml) ctx.rawRunAt.set(b.startIndex, b.docxRawXml);
      else ctx.blockAt.set(b.startIndex, b.blockId);
    }
    for (const b of body.docxRawCustomBlocks ?? []) if (b.docxRawXml) ctx.rawRunAt.set(b.startIndex, b.docxRawXml);
    dropBrokenFields(ctx.rawRunAt);
    for (const r of body.docxRawBlocks ?? []) ctx.rawAt.set(r.startIndex, [...(ctx.rawAt.get(r.startIndex) ?? []), r.xml]);
    this.planMarkers(ctx, body, partPath === (this.source?.mainPath ?? 'word/document.xml'));
    const out: string[] = [];
    const sections = (body.sectionBreaks ?? []).slice().sort((a, b) => a.startIndex - b.startIndex);
    const end = body.dataStream.length;
    this.blocksXml(ctx, 0, end, out, sections, finalSectPr !== '');
    return out.join('');
  }

  /** Emits the blocks of [from, to): paragraphs, tables and raw XML, in stream order. */
  private blocksXml(
    ctx: WriteContext,
    from: number,
    to: number,
    out: string[],
    sections: DocSectionBreak[],
    hasFinalSectPr: boolean,
  ): void {
    const stream = ctx.body.dataStream;
    let i = from;
    let paragraphStart = from;
    const emitRaw = (at: number) => {
      const raw = ctx.rawAt.get(at);
      if (raw) out.push(...raw);
    };
    // Controls around whole blocks open with the first block that holds their start, and close after
    // the block that holds their end, so an edit that moves either end still leaves them balanced.
    const pending = ctx.blockSdts
      .filter(r => r.startIndex >= from && r.startIndex <= to)
      .sort((a, b) => a.startIndex - b.startIndex || b.endIndex - a.endIndex);
    const open: { end: number; close: string }[] = [];
    const openFor = (first: number, last: number) => {
      // Those before this block lie inside a table already written, whose cells opened their own.
      while (pending.length && pending[0].startIndex < first) pending.shift();
      while (pending.length && pending[0].startIndex >= first && pending[0].startIndex <= last) {
        const range = pending.shift()!;
        const tags = sdtTags(stream, range);
        out.push(tags.open);
        open.push({ end: range.endIndex, close: tags.close });
      }
    };
    const closeThrough = (last: number) => {
      while (open.length && open[open.length - 1].end <= last) out.push(open.pop()!.close);
    };
    while (i < to) {
      emitRaw(i);
      const ch = stream[i];
      if (ch === TOKEN.TABLE_START) {
        const table = ctx.tableAt.get(i);
        if (!table) {
          i++;
          continue;
        }
        openFor(i, i);
        out.push(this.tableXml(ctx, table.startIndex, table.endIndex, table.tableId));
        closeThrough(table.endIndex - 1);
        i = table.endIndex;
        paragraphStart = i;
        continue;
      }
      if (ch === TOKEN.PARAGRAPH) {
        const paragraph = ctx.paragraphAt.get(i);
        // A section break right after this paragraph ends a section: its sectPr goes in the pPr.
        const next = stream[i + 1];
        const section = next === TOKEN.SECTION_BREAK ? sections.find(s => s.startIndex === i + 1) : undefined;
        const isFinal = section && i + 2 >= to && hasFinalSectPr;
        const sectXml = section && !isFinal && i + 2 < to ? this.sectPrXml(this.midSection(section)) : '';
        openFor(paragraphStart, i);
        out.push(this.paragraphXml(ctx, paragraphStart, i, paragraph, sectXml));
        closeThrough(i);
        i += section ? 2 : 1;
        paragraphStart = i;
        continue;
      }
      if (ch === TOKEN.SECTION_BREAK) {
        i++;
        paragraphStart = i;
        continue;
      }
      i++;
    }
    emitRaw(to);
    while (open.length) out.push(open.pop()!.close);
  }

  private paragraphXml(ctx: WriteContext, from: number, to: number, paragraph: DocParagraph | undefined, sectPrXml: string): string {
    const style = paragraph?.paragraphStyle ? { ...paragraph.paragraphStyle } : undefined;
    const styleId = this.namedStyleOf(paragraph) ?? (paragraph?.styleId && this.styles[paragraph.styleId] ? paragraph.styleId : undefined);
    const namedBase = resolveTextStyle(this.styles, styleId);
    // The baked named-style text formatting comes back out of the paragraph; what remains is direct.
    const paragraphDirectTs = diffTextStyle(style?.textStyle, namedBase);
    if (style) {
      delete style.textStyle;
      delete style.paragraphMarkTextStyle;
      delete style.namedStyleType;
    }
    let numbering: { numId: string; level: number } | undefined;
    if (paragraph?.bullet && this.numbering)
      numbering = { numId: this.numbering.numIdFor(paragraph.bullet.listType), level: paragraph.bullet.nestingLevel };
    const pPr = pPrXml(style, {
      styleId,
      numbering,
      markTextStyle: paragraph?.paragraphStyle?.paragraphMarkTextStyle,
      sectPrXml,
      extras: paragraph?.docxPPr,
      markExtras: paragraph?.docxMarkRPr,
    });
    const runs = this.runsXml(ctx, from, to, { ...namedBase, ...(paragraphDirectTs ?? {}) }, paragraphDirectTs);
    return `<w:p>${pPr}${runs}</w:p>`;
  }

  /**
   * The style for a heading applied in the editor, which sets `namedStyleType` and leaves `styleId`
   * alone. In patch mode only styles the document has count: its styles.xml is kept as it was.
   */
  private namedStyleOf(paragraph: DocParagraph | undefined): string | undefined {
    const named = paragraph?.paragraphStyle?.namedStyleType;
    if (named === undefined) return undefined;
    if (paragraph?.styleId && this.styles[paragraph.styleId]?.paragraphStyle?.namedStyleType === named) return undefined;
    const known = this.source ? (this.doc.styles ?? {}) : this.styles;
    return Object.entries(known).find(([, s]) => s.type === 1 && s.paragraphStyle?.namedStyleType === named)?.[0];
  }

  /** The runs of one paragraph: text split by run style, hyperlinks, fields and special characters. */
  private runsXml(ctx: WriteContext, from: number, to: number, baseTs: DocTextStyle, paragraphDirectTs: DocTextStyle | undefined): string {
    const stream = ctx.body.dataStream;
    const runs = (ctx.body.textRuns ?? []).filter(r => r.ed > from && r.st < to).sort((a, b) => a.st - b.st);
    const flows = flowRanges(ctx.body).filter(r => r.endIndex >= from && r.startIndex < to);
    const out: string[] = [];
    const runAt = (pos: number): DocTextRun | undefined => runs.find(r => r.st <= pos && pos < r.ed);
    const flush = <K>(map: Map<K, string[]>, at: K) => {
      const marks = map.get(at);
      if (marks) {
        out.push(...marks);
        map.delete(at);
      }
    };
    // Bookmark and comment marks sit between runs: a run is cut where one falls.
    const nextMark = (p: number, end: number): number => {
      let q = end;
      for (const k of ctx.before.keys()) if (k > p && k < q) q = k;
      for (const k of ctx.after.keys()) if (k + 1 > p && k + 1 < q) q = k + 1;
      return q;
    };
    const rPrChangeAt = (pos: number): string =>
      String(ctx.rPrChanges.find(r => r.startIndex <= pos && pos <= r.endIndex)?.properties?.['docxRPrChange'] ?? '');
    const emitText = (start: number, end: number, open: (ts: string, text: string, at: number) => string) => {
      let p = start;
      while (p < end) {
        flush(ctx.before, p);
        const run = runAt(p);
        const runEnd = Math.min(end, run ? run.ed : (runs.find(r => r.st > p)?.st ?? end), nextMark(p, end));
        const text = stream.slice(p, runEnd);
        const direct = this.directTs(run, baseTs, paragraphDirectTs);
        const rPr = rPrXml(direct, run?.sId && this.styles[run.sId] ? run.sId : undefined, run?.ts);
        out.push(open(withRunExtras(rPr, '', rPrChangeAt(p)), text, p));
        flush(ctx.after, runEnd - 1);
        p = runEnd;
      }
    };
    const runXml = (rPr: string, text: string, at: number): string => {
      const pieces: string[] = [];
      let buf = '';
      const flush = () => {
        if (buf) pieces.push(`<w:t xml:space="preserve">${escapeXml(buf)}</w:t>`);
        buf = '';
      };
      let pos = at - 1;
      for (const ch of text) {
        pos += ch.length;
        const special = ctx.characterAt.get(pos - ch.length + 1);
        if (special?.shown === ch) {
          flush();
          pieces.push(special.xml);
        } else if (ch === TOKEN.TAB) {
          flush();
          pieces.push('<w:tab/>');
        } else if (ch === TOKEN.PAGE_BREAK) {
          flush();
          pieces.push('<w:br w:type="page"/>');
        } else if (ch === TOKEN.COLUMN_BREAK) {
          flush();
          // A bare \\v is a soft line break; see BodyBuilder.lineOrColumnBreak.
          pieces.push('<w:br/>');
        } else if (
          ch === TOKEN.CUSTOM_RANGE_START ||
          ch === TOKEN.CUSTOM_RANGE_END ||
          ch === TOKEN.SECTION_BREAK ||
          ch === TOKEN.PARAGRAPH
        ) {
          // Structural tokens never reach a run.
        } else if (ch.charCodeAt(0) < 0x20 && ch !== '\t') {
          // Other control characters are not valid XML.
        } else buf += ch;
      }
      flush();
      return pieces.length ? `<w:r>${rPr}${pieces.join('')}</w:r>` : '';
    };
    /** The content of [start, end). `inside` holds the links and fields already opened around it. */
    const emitContent = (start: number, end: number, inside: DocCustomRange[]) => {
      let i = start;
      while (i < end) {
        const range = flows.find(r => r.startIndex === i && !inside.includes(r));
        if (range) {
          const rangeEnd = Math.min(end, range.endIndex + 1);
          flush(ctx.outerOpen, range);
          const at = out.length;
          emitContent(i, rangeEnd, [...inside, range]);
          const inner = out.splice(at).join('');
          out.push(range.rangeType === CUSTOM_RANGE.HYPERLINK ? this.hyperlinkXml(ctx, range, inner) : fieldXml(range, inner));
          flush(ctx.outerClose, range);
          i = rangeEnd;
          continue;
        }
        const note = ctx.noteAt.get(i);
        if (note || stream[i] === TOKEN.CUSTOM_BLOCK) {
          flush(ctx.before, i);
          out.push(note ?? this.customBlockXml(ctx, i));
          flush(ctx.after, i);
          i++;
          continue;
        }
        const block = stream.indexOf(TOKEN.CUSTOM_BLOCK, i);
        const nextStop = Math.min(
          end,
          block === -1 ? end : block,
          ...flows.filter(r => r.startIndex > i).map(r => r.startIndex),
          ...[...ctx.noteAt.keys()].filter(k => k > i),
        );
        emitText(i, nextStop, runXml);
        i = nextStop;
      }
    };
    emitContent(from, to, []);
    // Marks on the paragraph mark itself (a collapsed bookmark at the end of a paragraph).
    flush(ctx.before, to);
    flush(ctx.after, to);
    return out.join('');
  }

  /** What a custom-block sentinel stands for: a run kept from the original, or a picture. */
  private customBlockXml(ctx: WriteContext, at: number): string {
    const raw = ctx.rawRunAt.get(at);
    if (raw !== undefined) return raw;
    const blockId = ctx.blockAt.get(at);
    const drawing = blockId ? ctx.scope.drawings?.[blockId] : undefined;
    if (drawing) return this.drawingRunXml(ctx, drawing);
    this.fidelity.drop('Blocks without a drawing');
    return '';
  }

  private hyperlinkXml(ctx: WriteContext, range: DocCustomRange, inner: string): string {
    const url = savedLinkUrl(range.properties);
    const tooltip = range.properties?.['tooltip'] ? ` w:tooltip="${escapeXml(String(range.properties['tooltip']))}"` : '';
    const target = url.startsWith('#')
      ? `w:anchor="${escapeXml(url.slice(1))}"`
      : `r:id="${ctx.addRel(ctx.rels, REL_TYPE.hyperlink, url, true)}"`;
    return `<w:hyperlink ${target}${tooltip}>${inner}</w:hyperlink>`;
  }

  /**
   * Bookmarks, comments and note references have no run of their own: they are marks emitted
   * before or after the character they sit on. Comments need the package's comments part, which
   * only patch mode keeps; a fresh file drops them.
   */
  private planMarkers(ctx: WriteContext, body: DocBody, isMain: boolean): void {
    const push = <K>(map: Map<K, string[]>, at: K, xml: string) => map.set(at, [...(map.get(at) ?? []), xml]);
    const pushFirst = <K>(map: Map<K, string[]>, at: K, xml: string) => map.set(at, [xml, ...(map.get(at) ?? [])]);
    const flows = flowRanges(body);
    // Where two links or fields cross, runsXml ends the later one with the earlier.
    const cutShort = (f: DocCustomRange) =>
      flows.some(o => o.startIndex < f.startIndex && f.startIndex <= o.endIndex && o.endIndex < f.endIndex);
    /** Wraps run-level content, staying outside a hyperlink or field it holds whole so the XML nests. */
    const wrap = (start: number, end: number, open: string, close: string) => {
      const first = flows.find(h => h.startIndex === start && h.endIndex <= end);
      if (first) push(ctx.outerOpen, first, open);
      else push(ctx.before, start, open);
      const last = flows.find(h => h.endIndex === end && h.startIndex >= start && !cutShort(h));
      if (last) pushFirst(ctx.outerClose, last, close);
      else pushFirst(ctx.after, end, close);
    };
    /** The stretches of a range that wrap() can go around: one that a link or field covers in part is cut at its edge. */
    const segments = (range: DocCustomRange) =>
      paragraphSegments(body.dataStream, range.startIndex, range.endIndex).flatMap(({ start, end }) => {
        const cuts = flows.flatMap(f => [
          ...(start < f.startIndex && f.startIndex <= end && end < f.endIndex ? [f.startIndex] : []),
          ...(f.startIndex < start && start <= f.endIndex && f.endIndex < end ? [f.endIndex + 1] : []),
        ]);
        const starts = [...new Set([start, ...cuts])].sort((a, b) => a - b);
        return starts.map((from, i) => ({ start: from, end: (starts[i + 1] ?? end + 1) - 1 }));
      });
    // A comment thread: every comment in it is marked over the same text, as Word marks replies.
    for (const decoration of body.customDecorations ?? []) {
      const wordIds = decoration.type === CUSTOM_DECORATION_COMMENT ? this.commentWordIds.get(decoration.id) : undefined;
      if (!wordIds?.length) continue;
      const reference = this.styles['CommentReference'] ? '<w:rPr><w:rStyle w:val="CommentReference"/></w:rPr>' : '';
      for (const id of wordIds) push(ctx.before, decoration.startIndex, `<w:commentRangeStart w:id="${id}"/>`);
      for (const id of wordIds)
        push(ctx.after, decoration.endIndex, `<w:commentRangeEnd w:id="${id}"/><w:r>${reference}<w:commentReference w:id="${id}"/></w:r>`);
    }
    const sorted = (body.customRanges ?? []).slice().sort((a, b) => a.startIndex - b.startIndex || b.endIndex - a.endIndex);
    for (const range of sorted) {
      const collapsed = !!range.properties?.['collapsed'];
      switch (range.rangeType) {
        case CUSTOM_RANGE.SDT: {
          const placement = range.properties?.['placement'];
          if (placement === 'block') ctx.blockSdts.push(range);
          else if (placement === 'row') ctx.rowSdts.push(range);
          else if (placement === 'cell') ctx.cellSdts.push(range);
          else {
            segments(range).forEach((segment, n) => {
              const tags = sdtTags(body.dataStream, range, n === 0);
              wrap(segment.start, segment.end, tags.open, tags.close);
            });
          }
          break;
        }
        case CUSTOM_RANGE.CUSTOM: {
          const props = range.properties ?? {};
          if (props['docxRevisionOpen']) {
            for (const segment of segments(range))
              wrap(segment.start, segment.end, String(props['docxRevisionOpen']), String(props['docxRevisionClose']));
          } else if (props['docxRPrChange']) {
            ctx.rPrChanges.push(range);
            // A run is cut where the change's formatting starts and stops.
            push(ctx.before, range.startIndex, '');
            push(ctx.after, range.endIndex, '');
          } else if (props['breakType'] === 'column')
            ctx.characterAt.set(range.startIndex, { shown: TOKEN.COLUMN_BREAK, xml: '<w:br w:type="column"/>' });
          else if (props['docxCharacterXml'])
            ctx.characterAt.set(range.startIndex, { shown: String(props['docxCharacter']), xml: String(props['docxCharacterXml']) });
          break;
        }
        case CUSTOM_RANGE.BOOKMARK: {
          const id = this.bookmarkCount++;
          const name = escapeXml(String(range.properties?.['name'] ?? `bm${id}`));
          push(ctx.before, range.startIndex, `<w:bookmarkStart w:id="${id}" w:name="${name}"/>`);
          if (collapsed) push(ctx.before, range.startIndex, `<w:bookmarkEnd w:id="${id}"/>`);
          else push(ctx.after, range.endIndex, `<w:bookmarkEnd w:id="${id}"/>`);
          break;
        }
        case CUSTOM_RANGE.FOOTNOTE:
        case CUSTOM_RANGE.ENDNOTE: {
          const kind = range.rangeType === CUSTOM_RANGE.FOOTNOTE ? 'footnote' : 'endnote';
          const noteId = String(range.properties?.['noteId'] ?? '');
          if (!isMain || !this.doc.notes?.[noteId]) {
            this.fidelity.drop('Footnotes and endnotes');
            break;
          }
          if (!this.referencedNotes[kind].includes(noteId)) this.referencedNotes[kind].push(noteId);
          const wordId = this.noteWordIds.get(noteId) ?? '1';
          const styleId = kind === 'footnote' ? 'FootnoteReference' : 'EndnoteReference';
          const rPr = this.styles[styleId]
            ? `<w:rPr><w:rStyle w:val="${styleId}"/></w:rPr>`
            : '<w:rPr><w:vertAlign w:val="superscript"/></w:rPr>';
          ctx.noteAt.set(range.startIndex, `<w:r>${rPr}<w:${kind}Reference w:id="${wordId}"/></w:r>`);
          break;
        }
      }
    }
  }

  /** A run's own formatting, relative to the paragraph's named style plus direct paragraph text style. */
  private directTs(
    run: DocTextRun | undefined,
    baseTs: DocTextStyle,
    paragraphDirectTs: DocTextStyle | undefined,
  ): DocTextStyle | undefined {
    const charBase = run?.sId ? resolveTextStyle(this.styles, run.sId) : {};
    const base: DocTextStyle = { ...baseTs, ...charBase };
    const diff = diffTextStyle(run?.ts, base) ?? {};
    // Direct paragraph text formatting has no OOXML home; it rides on every run.
    return Object.keys({ ...(paragraphDirectTs ?? {}), ...diff }).length ? { ...(paragraphDirectTs ?? {}), ...diff } : undefined;
  }

  // --- drawings ------------------------------------------------------------------------------

  private drawingRunXml(ctx: WriteContext, drawing: DocDrawing): string {
    const parsed = drawing.imageSourceType === 'BASE64' ? parseDataUrl(drawing.source) : null;
    if (!parsed) {
      this.fidelity.drop('Linked images');
      return '';
    }
    const ext = extensionForMime(parsed.mime);
    if (ext === 'bin') {
      this.fidelity.drop('Images of an unsupported type');
      return '';
    }
    const n = ++this.mediaCount.n;
    const drawingId = () => String((this.drawingIdCount = Math.max(this.drawingIdCount, ...this.fileDrawingIds) + 1));
    const existing = this.source?.mediaPathFor(drawing.source) ?? null;
    let relId: string;
    if (existing) {
      relId = ctx.addRel(ctx.rels, REL_TYPE.image, relativeTo(ctx.partPath, existing));
    } else {
      let name = `image${n}.${ext}`;
      for (let k = n; this.mediaNames.has(name); k++) name = `image${k + 1}.${ext}`;
      this.mediaNames.add(name);
      const dir = `${dirOf(ctx.partPath)}media/`;
      ctx.pkg.put(`${dir}${name}`, parsed.bytes);
      relId = ctx.addRel(ctx.rels, REL_TYPE.image, `media/${name}`);
      if (this.source && !this.source.hasDefault(ext)) this.defaults.push({ extension: ext, contentType: parsed.mime });
    }
    const kept = this.keptDrawing(ctx, drawing, relId, drawingId);
    if (kept?.whole) return `<w:r>${kept.whole}</w:r>`;
    const { width, height } = drawing.docTransform.size;
    const cx = pxToEmu(width);
    const cy = pxToEmu(height);
    const name = escapeXml(drawing.title || `Picture ${n}`);
    const descr = escapeXml(drawing.description ?? '');
    const id = kept ? '' : drawingId();
    const graphic =
      kept?.graphic ??
      `<a:graphic xmlns:a="${NS.a}"><a:graphicData uri="${NS.pic}"><pic:pic xmlns:pic="${NS.pic}">` +
        `<pic:nvPicPr><pic:cNvPr id="${id}" name="${name}" descr="${descr}"/><pic:cNvPicPr/></pic:nvPicPr>` +
        `<pic:blipFill><a:blip r:embed="${relId}"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
        `<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="${cx}" cy="${cy}"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr>` +
        `</pic:pic></a:graphicData></a:graphic>`;
    const docPr = kept?.docPr ?? `<wp:docPr id="${id}" name="${name}" descr="${descr}"/>`;
    if (drawing.layoutType === LAYOUT.inline) {
      return `<w:r><w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="${cx}" cy="${cy}"/><wp:effectExtent l="0" t="0" r="0" b="0"/>${docPr}<wp:cNvGraphicFramePr/>${graphic}</wp:inline></w:drawing></w:r>`;
    }
    const wrapText = drawing.wrapText === 1 ? 'left' : drawing.wrapText === 2 ? 'right' : drawing.wrapText === 3 ? 'largest' : 'bothSides';
    const wrap =
      drawing.layoutType === LAYOUT.none
        ? '<wp:wrapNone/>'
        : drawing.layoutType === LAYOUT.topAndBottom
          ? '<wp:wrapTopAndBottom/>'
          : drawing.layoutType === LAYOUT.tight
            ? `<wp:wrapTight wrapText="${wrapText}"><wp:wrapPolygon edited="0"><wp:start x="0" y="0"/><wp:lineTo x="0" y="21600"/><wp:lineTo x="21600" y="21600"/><wp:lineTo x="21600" y="0"/><wp:lineTo x="0" y="0"/></wp:wrapPolygon></wp:wrapTight>`
            : `<wp:wrapSquare wrapText="${wrapText}"/>`;
    return (
      `<w:r><w:drawing><wp:anchor distT="${pxToEmu(drawing.distT ?? 0)}" distB="${pxToEmu(drawing.distB ?? 0)}" distL="${pxToEmu(drawing.distL ?? 0)}" distR="${pxToEmu(drawing.distR ?? 0)}" simplePos="0" relativeHeight="${kept?.relativeHeight ?? 251658240 + n}" behindDoc="${drawing.behindDoc ?? 0}" locked="0" layoutInCell="1" allowOverlap="1">` +
      `<wp:simplePos x="0" y="0"/>${positionXml('positionH', drawing.docTransform.positionH)}${positionXml('positionV', drawing.docTransform.positionV)}` +
      `<wp:extent cx="${cx}" cy="${cy}"/><wp:effectExtent l="0" t="0" r="0" b="0"/>${wrap}${docPr}<wp:cNvGraphicFramePr/>${graphic}</wp:anchor></w:drawing></w:r>`
    );
  }

  /** The ids of the file's own pictures, which new ones must not take. */
  private readonly fileDrawingIds: number[];
  private readonly usedDrawingIds = new Set<string>();
  private drawingIdCount = 0;

  /** The picture's own w:drawing from the file, unless it was replaced or something it links to is missing. */
  private keptDrawing(ctx: WriteContext, drawing: DocDrawing, pictureId: string, newId: () => string): WrittenDrawing | null {
    const kept = drawing.docxDrawing;
    if (!kept) return null;
    const holdsPicture = Object.values(kept.rels).some(rel => !rel.external && this.source?.isMedia(rel.target, drawing.source));
    if (this.source && !holdsPicture) return null;
    const written = writeKeptDrawing(drawing, {
      pictureId,
      relationshipId: rel => {
        if (rel.external) return ctx.addRel(ctx.rels, rel.type, rel.target, true);
        return this.source?.pkg.has(rel.target) ? ctx.addRel(ctx.rels, rel.type, relativeTo(ctx.partPath, rel.target)) : null;
      },
      // A copied picture has the id of the one it was copied from.
      drawingId: own => {
        const id = own && !this.usedDrawingIds.has(own) ? own : newId();
        this.usedDrawingIds.add(id);
        return id;
      },
    });
    if (!written) this.fidelity.drop('Picture cropping, effects and links');
    return written;
  }

  // --- tables --------------------------------------------------------------------------------

  private tableXml(ctx: WriteContext, from: number, to: number, tableId: string): string {
    const table = ctx.scope.tableSource?.[tableId];
    const stream = ctx.body.dataStream;
    if (!table) {
      this.fidelity.drop('Tables without a definition');
      return '';
    }
    const widths = table.tableColumns.map(c => pxToTwips(c.size.width.v));
    const tblW =
      table.size.type === 1
        ? table.size.width.u === 4
          ? `<w:tblW w:w="${Math.round(table.size.width.v * 50)}" w:type="pct"/>`
          : `<w:tblW w:w="${pxToTwips(table.size.width.v)}" w:type="dxa"/>`
        : '<w:tblW w:w="0" w:type="auto"/>';
    const jc = table.align === 1 ? '<w:jc w:val="center"/>' : table.align === 2 ? '<w:jc w:val="right"/>' : '';
    const ind = table.indent?.v ? `<w:tblInd w:w="${pxToTwips(table.indent.v)}" w:type="dxa"/>` : '';
    const layout = table.layout === 1 ? '<w:tblLayout w:type="fixed"/>' : '';
    const mar = table.cellMargin
      ? `<w:tblCellMar><w:top w:w="${pxToTwips(table.cellMargin.top.v)}" w:type="dxa"/><w:left w:w="${pxToTwips(table.cellMargin.start.v)}" w:type="dxa"/><w:bottom w:w="${pxToTwips(table.cellMargin.bottom.v)}" w:type="dxa"/><w:right w:w="${pxToTwips(table.cellMargin.end.v)}" w:type="dxa"/></w:tblCellMar>`
      : '';
    const caption = table.description ? `<w:tblCaption w:val="${escapeXml(table.description)}"/>` : '';
    // A table from a file keeps its own properties (style, look, borders); the editor cannot change them.
    const tblPr = table.docxTblPr ?? `<w:tblPr>${tblW}${jc}${ind}${layout}${mar}${caption}</w:tblPr>`;
    const grid = `<w:tblGrid>${widths.map(w => `<w:gridCol w:w="${w}"/>`).join('')}</w:tblGrid>`;
    // Walk the stream row by row, cell by cell, in step with tableRows/tableCells.
    const rows: { xml: string; start: number; end: number }[] = [];
    let i = from + 1; // past TABLE_START
    let rowIndex = 0;
    // A row holds one cell per grid column, covered ones included, so a cell's index is its column.
    // Vertical merges: Word has a cell in every row of the merge, so the cells below one with
    // rowSpan > 1 are written as continuations of it, as wide as it is.
    const continues = new Map<string, DocTableCell>();
    while (i < to && stream[i] === TOKEN.TABLE_ROW_START) {
      const row = table.tableRows[rowIndex];
      i++;
      const rowStart = i - 1;
      const cells: { xml: string; start: number; end: number }[] = [];
      let cellIndex = 0;
      // Columns the row leaves empty at its start and end (an indented row): no cell stands there.
      let gridBefore = 0;
      let gridAfter = 0;
      let spanEnd = 0;
      while (i < to && stream[i] === TOKEN.TABLE_CELL_START) {
        const cellStart = i + 1;
        let depth = 0;
        let j = cellStart;
        // Find the matching cell end, skipping nested tables.
        while (j < to) {
          const c = stream[j];
          if (c === TOKEN.TABLE_START) depth++;
          else if (c === TOKEN.TABLE_END) depth--;
          else if (c === TOKEN.TABLE_CELL_END && depth === 0) break;
          j++;
        }
        const cell = row?.tableCells[cellIndex];
        const covered = cell && (cell.rowSpan === 0 || cell.columnSpan === 0);
        const owner = continues.get(`${rowIndex}:${cellIndex}`);
        if (!covered || owner) {
          const merged = !!cell?.rowSpan && cell.rowSpan > 1;
          const shown = owner || merged ? { ...(owner ?? cell), ...cell?.docxMergedBorders } : cell;
          const span = shown?.columnSpan ?? 1;
          const width = widths.slice(cellIndex, cellIndex + span).reduce((a, b) => a + b, 0);
          if (cell && merged) for (let r = 1; r < cell.rowSpan!; r++) continues.set(`${rowIndex + r}:${cellIndex}`, cell);
          cells.push({
            start: cellStart - 1,
            end: j,
            xml: this.cellXml(ctx, cellStart, owner ? cellStart : j - 1, shown, width, owner ? 'continue' : merged ? 'restart' : null),
          });
          spanEnd = cellIndex + span;
          gridAfter = 0;
        } else if (cellIndex >= spanEnd) {
          if (cells.length) gridAfter++;
          else gridBefore++;
        }
        cellIndex++;
        i = j + 1;
      }
      const rowEnd = i;
      if (stream[i] === TOKEN.TABLE_ROW_END) i++;
      const trPr: { name: string; xml: string }[] = [];
      if (row?.trHeight && row.trHeight.hRule !== 0)
        trPr.push({
          name: 'trHeight',
          xml: `<w:trHeight w:val="${pxToTwips(row.trHeight.val.v)}" w:hRule="${row.trHeight.hRule === 2 ? 'exact' : 'atLeast'}"/>`,
        });
      if (gridBefore) trPr.push({ name: 'gridBefore', xml: `<w:gridBefore w:val="${gridBefore}"/>` });
      if (gridAfter) trPr.push({ name: 'gridAfter', xml: `<w:gridAfter w:val="${gridAfter}"/>` });
      if (row?.cantSplit) trPr.push({ name: 'cantSplit', xml: '<w:cantSplit/>' });
      if (row?.repeatHeaderRow) trPr.push({ name: 'tblHeader', xml: '<w:tblHeader/>' });
      const trPrXml = orderedProperties(trPr, row?.docxTrPr, TRPR_ORDER);
      wrapControls(stream, cells, ctx.cellSdts);
      rows.push({
        start: rowStart,
        end: rowEnd,
        xml: `<w:tr>${trPrXml ? `<w:trPr>${trPrXml}</w:trPr>` : ''}${cells.map(c => c.xml).join('')}</w:tr>`,
      });
      rowIndex++;
    }
    wrapControls(stream, rows, ctx.rowSdts);
    return `<w:tbl>${tblPr}${grid}${rows.map(r => r.xml).join('')}</w:tbl>`;
  }

  private cellXml(
    ctx: WriteContext,
    from: number,
    to: number,
    cell: DocTableCell | undefined,
    widthTwips: number,
    vMerge: 'restart' | 'continue' | null,
  ): string {
    const tcPr: { name: string; xml: string }[] = [];
    const add = (name: string, xml: string) => tcPr.push({ name, xml });
    add('tcW', `<w:tcW w:w="${widthTwips}" w:type="dxa"/>`);
    if (cell?.columnSpan && cell.columnSpan > 1) add('gridSpan', `<w:gridSpan w:val="${cell.columnSpan}"/>`);
    if (vMerge === 'restart') add('vMerge', '<w:vMerge w:val="restart"/>');
    else if (vMerge === 'continue') add('vMerge', '<w:vMerge/>');
    const borders = [
      cellBorderXml('top', cell?.borderTop),
      cellBorderXml('left', cell?.borderLeft),
      cellBorderXml('bottom', cell?.borderBottom),
      cellBorderXml('right', cell?.borderRight),
    ].join('');
    if (borders) add('tcBorders', `<w:tcBorders>${borders}</w:tcBorders>`);
    const fill = colorHex(cell?.backgroundColor?.rgb);
    if (fill) add('shd', `<w:shd w:val="clear" w:color="auto" w:fill="${fill}"/>`);
    if (cell?.margin)
      add(
        'tcMar',
        `<w:tcMar><w:top w:w="${pxToTwips(cell.margin.top.v)}" w:type="dxa"/><w:left w:w="${pxToTwips(cell.margin.start.v)}" w:type="dxa"/><w:bottom w:w="${pxToTwips(cell.margin.bottom.v)}" w:type="dxa"/><w:right w:w="${pxToTwips(cell.margin.end.v)}" w:type="dxa"/></w:tcMar>`,
      );
    if (cell?.vAlign === 3) add('vAlign', '<w:vAlign w:val="center"/>');
    else if (cell?.vAlign === 4) add('vAlign', '<w:vAlign w:val="bottom"/>');
    const out: string[] = [];
    if (to > from) {
      const sections = (ctx.body.sectionBreaks ?? []).filter(s => s.startIndex >= from && s.startIndex <= to);
      this.blocksXml(ctx, from, to, out, sections, false);
    }
    if (!out.length) out.push('<w:p/>');
    return `<w:tc><w:tcPr>${orderedProperties(tcPr, cell?.docxTcPr, TCPR_ORDER)}</w:tcPr>${out.join('')}</w:tc>`;
  }

  // --- sections ------------------------------------------------------------------------------

  /** The relationship id of a header or footer part, written on first use. */
  private headerFooterRef: (kind: 'header' | 'footer', id: string) => string | null = () => null;

  /** The breaks between the document's sections, in order; the last section has none, and a table cell's are not sections. */
  private sectionsBeforeLast(): DocSectionBreak[] {
    const { sectionBreaks = [], dataStream } = this.doc.body;
    return sectionBreaks
      .filter(s => s.startIndex < dataStream.length - 1 && dataStream[s.startIndex + 1] !== TOKEN.TABLE_CELL_END)
      .sort((a, b) => a.startIndex - b.startIndex);
  }

  /** The headers and footers on the document style are the first section's (docx-import.ts). */
  private midSection(section: DocSectionBreak): SectionSetup {
    return section === this.sectionsBeforeLast()[0] ? { ...headerFooterSetup(this.doc.documentStyle), ...section } : section;
  }

  private lastSection(): SectionSetup {
    const { documentStyle, body } = this.doc;
    const end = (body.sectionBreaks ?? []).find(s => s.startIndex === body.dataStream.length - 1);
    const own = headerFooterSetup(end);
    return this.sectionsBeforeLast().length ? { ...withoutHeaderFooter(documentStyle), ...own } : { ...documentStyle, ...own };
  }

  private sectPrXml(setup: SectionSetup): string {
    const parts: string[] = [];
    const ref = (kind: 'header' | 'footer', type: 'default' | 'first' | 'even', id: string | undefined) => {
      if (!id) return;
      const relId = this.headerFooterRef(kind, id);
      if (relId) parts.push(`<w:${kind}Reference w:type="${type}" r:id="${relId}"/>`);
    };
    ref('header', 'default', setup.defaultHeaderId);
    ref('header', 'first', setup.firstPageHeaderId);
    ref('header', 'even', setup.evenPageHeaderId);
    ref('footer', 'default', setup.defaultFooterId);
    ref('footer', 'first', setup.firstPageFooterId);
    ref('footer', 'even', setup.evenPageFooterId);
    if (setup.sectionType !== undefined && setup.sectionType !== 3)
      parts.push(
        `<w:type w:val="${setup.sectionType === 1 ? 'continuous' : setup.sectionType === 4 ? 'evenPage' : setup.sectionType === 5 ? 'oddPage' : 'nextPage'}"/>`,
      );
    const size = setup.pageSize ?? { width: 794, height: 1123 };
    parts.push(
      `<w:pgSz w:w="${pxToTwips(size.width)}" w:h="${pxToTwips(size.height)}"${setup.pageOrient === 1 ? ' w:orient="landscape"' : ''}/>`,
    );
    parts.push(
      `<w:pgMar w:top="${pxToTwips(setup.marginTop ?? 96)}" w:right="${pxToTwips(setup.marginRight ?? 96)}" w:bottom="${pxToTwips(setup.marginBottom ?? 96)}" w:left="${pxToTwips(setup.marginLeft ?? 96)}" w:header="${pxToTwips(setup.marginHeader ?? 48)}" w:footer="${pxToTwips(setup.marginFooter ?? 48)}" w:gutter="0"/>`,
    );
    if (setup.pageNumberStart !== undefined) parts.push(`<w:pgNumType w:start="${setup.pageNumberStart}"/>`);
    if (setup.columnProperties && setup.columnProperties.length > 1)
      parts.push(
        `<w:cols w:num="${setup.columnProperties.length}" w:space="${pxToTwips(setup.columnProperties[0].paddingEnd)}"${setup.columnSeparatorType === 2 ? ' w:sep="1"' : ''}/>`,
      );
    if (setup.useFirstPageHeaderFooter) parts.push('<w:titlePg/>');
    return `<w:sectPr>${orderedProperties(mergeKeptSection(splitTop(parts.join('')), setup), undefined, SECTPR_ORDER)}</w:sectPr>`;
  }

  private settingsXml(): string {
    const parts: string[] = [];
    if (this.doc.documentStyle.defaultTabStop !== undefined)
      parts.push(`<w:defaultTabStop w:val="${pxToTwips(this.doc.documentStyle.defaultTabStop)}"/>`);
    if (this.doc.documentStyle.evenAndOddHeaders) parts.push('<w:evenAndOddHeaders/>');
    parts.push(
      '<w:compat><w:compatSetting w:name="compatibilityMode" w:uri="http://schemas.microsoft.com/office/word" w:val="15"/></w:compat>',
    );
    return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:settings xmlns:w="${NS.w}">${parts.join('')}</w:settings>`;
  }
}

/**
 * Wraps the rows or cells a content control spans. One whose ends no longer fall on a row or cell
 * (an edit took them away) is left out: the content stays, the control goes.
 */
function wrapControls(stream: string, items: { xml: string; start: number; end: number }[], controls: DocCustomRange[]): void {
  // Innermost first; of two around the same items, the outer one comes first in `controls`.
  const here = controls
    .slice()
    .reverse()
    .filter(r => items.some(it => it.start === r.startIndex) && items.some(it => it.end === r.endIndex))
    .sort((a, b) => a.endIndex - a.startIndex - (b.endIndex - b.startIndex));
  for (const range of here) {
    const first = items.find(it => it.start === range.startIndex)!;
    const last = items.find(it => it.end === range.endIndex)!;
    const tags = sdtTags(stream, range);
    first.xml = tags.open + first.xml;
    last.xml += tags.close;
  }
}

interface WriteContext {
  body: DocBody;
  scope: DocDocument;
  pkg: OoxmlPackage;
  rels: PartRels;
  addRel: (rels: PartRels, type: string, target: string, external?: boolean) => string;
  partPath: string;
  paragraphAt: Map<number, DocParagraph>;
  tableAt: Map<number, { startIndex: number; endIndex: number; tableId: string }>;
  blockAt: Map<number, string>;
  rawAt: Map<number, string[]>;
  /** Opaque runs kept from the original, by the sentinel they sit on. */
  rawRunAt: Map<number, string>;
  /** Footnote and endnote reference runs, by the object character they replace. */
  noteAt: Map<number, string>;
  /** Marks (bookmarks, comment ranges) emitted before the character at a position, and after it. */
  before: Map<number, string[]>;
  after: Map<number, string[]>;
  /** Tags that go around a hyperlink or field, by its range. */
  outerOpen: Map<DocCustomRange, string[]>;
  outerClose: Map<DocCustomRange, string[]>;
  /** Characters that stand for an element of their own (a column break, a symbol, an alignment tab). */
  characterAt: Map<number, { shown: string; xml: string }>;
  rPrChanges: DocCustomRange[];
  blockSdts: DocCustomRange[];
  rowSdts: DocCustomRange[];
  cellSdts: DocCustomRange[];
}

/**
 * The hyperlinks and fields of a body, outermost first where several start together. A link inside
 * a link is left out: Word follows only the outer one.
 */
function flowRanges(body: DocBody): DocCustomRange[] {
  const isLink = (r: DocCustomRange) => r.rangeType === CUSTOM_RANGE.HYPERLINK;
  const flows = (body.customRanges ?? [])
    .filter(r => isLink(r) || r.rangeType === CUSTOM_RANGE.FIELD)
    .sort((a, b) => a.startIndex - b.startIndex || b.endIndex - a.endIndex || a.rangeType - b.rangeType);
  let linkEnd = -1;
  return flows.filter(r => {
    if (!isLink(r)) return true;
    if (r.startIndex <= linkEnd) return false;
    linkEnd = r.endIndex;
    return true;
  });
}

/**
 * Blanks field markup that an edit left without its other end. A field with a start and no end would
 * take in the rest of the document in Word; its result is ordinary text and stays.
 */
function dropBrokenFields(runs: Map<number, string>): void {
  const count = (xml: string, type: string) => xml.split(`w:fldCharType="${type}"`).length - 1;
  const open: number[][] = [];
  for (const at of [...runs.keys()].sort((a, b) => a - b)) {
    const xml = runs.get(at)!;
    if (!/^<w:r\b/.test(xml)) continue;
    const begins = count(xml, 'begin');
    const ends = count(xml, 'end');
    if (begins > ends) open.push([at]);
    else if (ends > begins) {
      if (!open.pop()) runs.set(at, '');
    } else if (!begins && /<w:(?:fldChar|instrText)\b/.test(xml)) {
      // An instruction that runs on into another paragraph.
      if (open.length) open[open.length - 1].push(at);
      else runs.set(at, '');
    }
  }
  for (const at of open.flat()) runs.set(at, '');
}

function fieldXml(range: DocCustomRange, inner: string): string {
  const instruction = String(range.properties?.['instruction'] ?? 'PAGE');
  const mark = (type: string) => `<w:r><w:fldChar w:fldCharType="${type}"/></w:r>`;
  return `${mark('begin')}<w:r><w:instrText xml:space="preserve"> ${escapeXml(instruction)} </w:instrText></w:r>${mark('separate')}${inner}${mark('end')}`;
}

function dirOf(path: string): string {
  return path.slice(0, path.lastIndexOf('/') + 1);
}

function baseOf(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1);
}

/** A relationship target from one part to another (both package-absolute, no leading slash). */
function relativeTo(fromPart: string, toPart: string): string {
  const fromDir = dirOf(fromPart).split('/').filter(Boolean);
  const to = toPart.split('/');
  let i = 0;
  while (i < fromDir.length && i < to.length - 1 && fromDir[i] === to[i]) i++;
  return [...Array(fromDir.length - i).fill('..'), ...to.slice(i)].join('/');
}

/** Appends new abstract numbering definitions before the first w:num and the new nums before the end. */
function appendNumbering(original: string, fragment: string): string {
  const split = fragment.indexOf('<w:num ');
  const abstracts = split === -1 ? fragment : fragment.slice(0, split);
  const nums = split === -1 ? '' : fragment.slice(split);
  let xml = original;
  const firstNum = xml.search(/<w:num[\s>]/);
  const end = xml.lastIndexOf('</w:numbering>');
  if (end === -1) return original;
  if (firstNum !== -1) xml = xml.slice(0, firstNum) + abstracts + xml.slice(firstNum);
  const end2 = xml.lastIndexOf('</w:numbering>');
  return xml.slice(0, end2) + (firstNum === -1 ? abstracts : '') + nums + xml.slice(end2);
}

/** The top-level elements of a fragment we built, named, for ordering with kept extras. */
function splitTop(xml: string): { name: string; xml: string }[] {
  const out: { name: string; xml: string }[] = [];
  const re = /<w:(\w+)\b[^>]*?(?:\/>|>[\s\S]*?<\/w:\1>)/g;
  for (const m of xml.matchAll(re)) out.push({ name: m[1], xml: m[0] });
  return out;
}

const NAMESPACES = `xmlns:w="${NS.w}" xmlns:r="${NS.r}" xmlns:wp="${NS.wp}" xmlns:a="${NS.a}" xmlns:pic="${NS.pic}" xmlns:mc="${NS.mc}" xmlns:v="${NS.v}"`;

/**
 * The root element's namespace declarations: ours, plus every one the original part declared and
 * its mc:Ignorable list. Kept content (text boxes as mc:Choice Requires="wps", w14 attributes)
 * names those prefixes, and Markup Compatibility requires them declared on the root.
 */
export function rootNamespaces(originalXml: string | null | undefined): string {
  const attrs = new Map<string, string>();
  const start = originalXml ? (/<(?:\w+:)?(?:document|hdr|ftr)\b([^>]*)>/.exec(originalXml)?.[1] ?? '') : '';
  for (const m of start.matchAll(/\s(xmlns:\w+|mc:Ignorable)="([^"]*)"/g)) attrs.set(m[1], m[2]);
  for (const m of NAMESPACES.matchAll(/(xmlns:\w+)="([^"]*)"/g)) attrs.set(m[1], m[2]);
  return [...attrs].map(([name, value]) => `${name}="${escapeXml(value)}"`).join(' ');
}

function cellBorderXml(name: string, b: DocTableCellBorder | undefined): string {
  // Unset is a table made in the editor, which Univer draws with its default line: say so, so the
  // saved file looks the same in Word, where an unset side has none.
  if (!b) return `<w:${name} w:val="single" w:sz="4" w:space="0" w:color="C7C9CC"/>`;
  if (isNoBorder(b)) return `<w:${name} w:val="nil"/>`;
  const val = escapeXml(b.docxVal ?? '') || (b.dashStyle === 2 ? 'dotted' : b.dashStyle === 3 ? 'dashed' : 'single');
  return `<w:${name} w:val="${val}" w:sz="${pxToEighths(b.width?.v ?? 0.5)}" w:space="0" w:color="${colorHex(b.color.rgb) ?? 'auto'}"/>`;
}

function override(partName: string, contentType: string): string {
  return `<Override PartName="${partName}" ContentType="${contentType}"/>`;
}

function relsXml(rels: PartRels): string {
  const entries = rels.entries
    .map(r => `<Relationship Id="${r.id}" Type="${r.type}" Target="${escapeXml(r.target)}"${r.external ? ' TargetMode="External"' : ''}/>`)
    .join('');
  return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="${NS.rel}">${entries}</Relationships>`;
}

function coreXml(title: string): string {
  const now = new Date().toISOString();
  return (
    `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
    `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:dcmitype="http://purl.org/dc/dcmitype/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` +
    `<dc:title>${escapeXml(title)}</dc:title><dcterms:created xsi:type="dcterms:W3CDTF">${now}</dcterms:created><dcterms:modified xsi:type="dcterms:W3CDTF">${now}</dcterms:modified></cp:coreProperties>`
  );
}

export { DOCX_MIME };
export type { DocTable };

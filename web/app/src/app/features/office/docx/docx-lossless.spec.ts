import { OoxmlPackage, base64ToBytes } from '../shared/ooxml';
import { documentToDocx } from './docx-export';
import { docxToDocument } from './docx-import';
import { CUSTOM_RANGE, DocDocument, DocDrawing, LAYOUT, TOKEN } from './univer-doc-types';

/**
 * Saving never loses what the editor does not model (ADR 0x043 section 6). Each fixture is a small
 * piece of Word content that is opened and saved with no edit: every element and attribute in it
 * must still be in the saved file, as often as before. Add a fixture for any content found to be lost.
 */

const W = 'http://schemas.openxmlformats.org/wordprocessingml/2006/main';
const R = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';
const PKG = 'http://schemas.openxmlformats.org/package/2006/relationships';
const CT = 'http://schemas.openxmlformats.org/package/2006/content-types';
const HEAD = '<?xml version="1.0" encoding="UTF-8" standalone="yes"?>';
const ROOT =
  `xmlns:w="${W}" xmlns:r="${R}" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
  `xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
  `xmlns:pic="http://schemas.openxmlformats.org/drawingml/2006/picture" xmlns:v="urn:schemas-microsoft-com:vml" ` +
  `xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml" mc:Ignorable="w14"`;
const PNG_BASE64 =
  'iVBORw0KGgoAAAANSUhEUgAAAEAAAAAgCAYAAACinX6EAAAAQklEQVR42u3OMQEAAAgDoNm/9Cz4E4kwQ6ZJkyZNmjRp0qRJkyZNmjRp0qRJkyZNmjRp0qRJkyZNmjRp0qRJkyZN2uUBZl0AoYzvRCEAAAAASUVORK5CYII=';

const PAGE = '<w:pgSz w:w="12240" w:h="15840"/>';
const MARGINS =
  '<w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="720" w:footer="720" w:gutter="0"/><w:cols w:space="720"/>';
const SECT = `<w:sectPr>${PAGE}${MARGINS}</w:sectPr>`;

const NUMBERING =
  `${HEAD}<w:numbering xmlns:w="${W}"><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1."/><w:lvlJc w:val="left"/></w:lvl></w:abstractNum>` +
  `<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`;
const STYLES =
  `${HEAD}<w:styles xmlns:w="${W}"><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
  `<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr><w:rPr><w:b/><w:color w:val="2E74B5"/></w:rPr></w:style>` +
  `<w:style w:type="paragraph" w:styleId="Unnumbered"><w:name w:val="Unnumbered"/><w:basedOn w:val="Heading1"/><w:pPr><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr></w:style></w:styles>`;
const FOOTNOTES = `${HEAD}<w:footnotes xmlns:w="${W}"><w:footnote w:id="1"><w:p><w:r><w:footnoteRef/></w:r><w:r><w:t>Note</w:t></w:r></w:p></w:footnote></w:footnotes>`;

const RELS: [string, string, string, boolean?][] = [
  ['rId1', 'styles', 'styles.xml'],
  ['rId2', 'numbering', 'numbering.xml'],
  ['rId3', 'image', 'media/image1.png'],
  ['rId4', 'hyperlink', 'https://example.com/', true],
  ['rId5', 'header', 'header1.xml'],
  ['rId6', 'footer', 'footer1.xml'],
  ['rId7', 'footnotes', 'footnotes.xml'],
  ['rId8', 'hyperlink', 'https://example.com/picture', true],
  ['rId9', 'header', 'header2.xml'],
];

async function packageOf(body: string, sectPr = SECT): Promise<Uint8Array> {
  const pkg = OoxmlPackage.empty();
  const override = (part: string, type: string) =>
    `<Override PartName="/word/${part}.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.${type}+xml"/>`;
  pkg.put(
    '[Content_Types].xml',
    `${HEAD}<Types xmlns="${CT}"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Default Extension="png" ContentType="image/png"/>` +
      `${override('document', 'document.main')}${override('styles', 'styles')}${override('numbering', 'numbering')}${override('header1', 'header')}${override('header2', 'header')}${override('footer1', 'footer')}${override('footnotes', 'footnotes')}</Types>`,
  );
  pkg.put(
    '_rels/.rels',
    `${HEAD}<Relationships xmlns="${PKG}"><Relationship Id="rId1" Type="${R}/officeDocument" Target="word/document.xml"/></Relationships>`,
  );
  pkg.put(
    'word/_rels/document.xml.rels',
    `${HEAD}<Relationships xmlns="${PKG}">${RELS.map(([id, type, target, external]) => `<Relationship Id="${id}" Type="${R}/${type}" Target="${target}"${external ? ' TargetMode="External"' : ''}/>`).join('')}</Relationships>`,
  );
  pkg.put('word/styles.xml', STYLES);
  pkg.put('word/numbering.xml', NUMBERING);
  pkg.put('word/footnotes.xml', FOOTNOTES);
  for (const [part, tag, text] of [
    ['header1', 'hdr', 'First header'],
    ['header2', 'hdr', 'Second header'],
    ['footer1', 'ftr', 'A footer'],
  ])
    pkg.put(`word/${part}.xml`, `${HEAD}<w:${tag} ${ROOT}><w:p><w:r><w:t>${text}</w:t></w:r></w:p></w:${tag}>`);
  pkg.put('word/media/image1.png', base64ToBytes(PNG_BASE64));
  pkg.put('word/document.xml', `${HEAD}<w:document ${ROOT}><w:body>${body}${sectPr}</w:body></w:document>`);
  return pkg.save('application/zip');
}

async function save(body: string, opts: { sectPr?: string; edit?: (doc: DocDocument) => void } = {}) {
  const bytes = await packageOf(body, opts.sectPr);
  const opened = await docxToDocument(bytes, { id: 'd', name: 'a.docx' });
  opts.edit?.(opened.document);
  const saved = await documentToDocx(opened.document, bytes);
  const pkg = await OoxmlPackage.open(saved.bytes);
  const xml = (await pkg.text('word/document.xml')) ?? '';
  const again = await docxToDocument(saved.bytes, { id: 'd', name: 'a.docx' });
  return {
    document: opened.document,
    report: opened.report,
    saved: saved.report,
    xml,
    pkg,
    again: again.document,
    before: bodyOf(await OoxmlPackage.open(bytes)),
    after: bodyOf(pkg),
  };
}

const bodyOf = async (pkg: OoxmlPackage) => (await pkg.xml('word/document.xml'))!.documentElement.firstElementChild!;

/** Elements that carry nothing a reader or Word needs, or that text is regrouped under. */
const REWRITTEN = new Set(['proofErr', 'lastRenderedPageBreak', 'body', 'p', 'r', 't']);
/** Relationship ids may be renumbered; that they still resolve is checked where it matters. */
const isRelationship = (name: string) => name.startsWith('r:');

/** Every element and attribute under `root`, as text such as `a:srcRect@l=25000`, with how often it is there. */
function facts(root: Element): Map<string, number> {
  const out = new Map<string, number>();
  const add = (fact: string) => out.set(fact, (out.get(fact) ?? 0) + 1);
  for (const el of Array.from(root.getElementsByTagName('*'))) {
    if (!REWRITTEN.has(el.localName)) add(el.tagName);
    for (const a of Array.from(el.attributes)) {
      if (a.name.startsWith('xmlns') || a.name.startsWith('xml:') || a.localName.startsWith('rsid')) continue;
      add(isRelationship(a.name) ? `${el.tagName}@${a.name}` : `${el.tagName}@${a.name}=${a.value}`);
    }
  }
  return out;
}

const P = (inner: string) => `<w:p>${inner}</w:p>`;
const T = (text: string, rPr = '') => `<w:r>${rPr && `<w:rPr>${rPr}</w:rPr>`}<w:t xml:space="preserve">${text}</w:t></w:r>`;
const LINK = (inner: string) => `<w:hyperlink r:id="rId4">${inner}</w:hyperlink>`;
const FLD = (type: string) => `<w:r><w:fldChar w:fldCharType="${type}"/></w:r>`;
const INSTR = (text: string) => `<w:r><w:instrText xml:space="preserve"> ${text} </w:instrText></w:r>`;
const FIELD = (instruction: string, result: string) => `${FLD('begin')}${INSTR(instruction)}${FLD('separate')}${result}${FLD('end')}`;
const PICT = '<w:r><w:pict><v:rect id="r1" style="width:10pt"/></w:pict></w:r>';
const NOTE = '<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:footnoteReference w:id="1"/></w:r>';

function picture(opts: { crop?: string; xfrm?: string; geom?: string; line?: string; docPr?: string } = {}): string {
  return (
    `<w:r><w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="914400" cy="457200"/><wp:effectExtent l="0" t="0" r="0" b="0"/>` +
    `<wp:docPr id="7" name="Photo" descr="A photo">${opts.docPr ?? ''}</wp:docPr><wp:cNvGraphicFramePr><a:graphicFrameLocks noChangeAspect="1"/></wp:cNvGraphicFramePr>` +
    `<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/picture"><pic:pic><pic:nvPicPr><pic:cNvPr id="7" name="Photo"/><pic:cNvPicPr/></pic:nvPicPr>` +
    `<pic:blipFill><a:blip r:embed="rId3"/>${opts.crop ?? ''}<a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
    `<pic:spPr><a:xfrm${opts.xfrm ?? ''}><a:off x="0" y="0"/><a:ext cx="914400" cy="457200"/></a:xfrm><a:prstGeom prst="${opts.geom ?? 'rect'}"><a:avLst/></a:prstGeom>${opts.line ?? ''}</pic:spPr>` +
    `</pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`
  );
}
const STYLED_PICTURE = picture({
  crop: '<a:srcRect l="50000" b="10000"/>',
  xfrm: ' rot="5400000"',
  geom: 'ellipse',
  line: '<a:ln w="38100"><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></a:ln>',
  docPr: '<a:hlinkClick r:id="rId8"/>',
});

const TC = (text: string, tcPr = '', width = 1000) =>
  `<w:tc><w:tcPr><w:tcW w:w="${width}" w:type="dxa"/>${tcPr}</w:tcPr>${P(text ? T(text) : '')}</w:tc>`;
const TABLE = (rows: string[]) =>
  `<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/></w:tblPr><w:tblGrid><w:gridCol w:w="1000"/><w:gridCol w:w="2000"/><w:gridCol w:w="3000"/></w:tblGrid>${rows.map(r => `<w:tr>${r}</w:tr>`).join('')}</w:tbl>`;

const TOC =
  P(
    `${FLD('begin')}${INSTR('TOC \\o "1-3" \\h \\z \\u')}${FLD('separate')}<w:hyperlink w:anchor="_Toc1">${T('Intro')}<w:r><w:tab/></w:r>${FIELD('PAGEREF _Toc1 \\h', T('4'))}</w:hyperlink>`,
  ) +
  P(`<w:hyperlink w:anchor="_Toc2">${T('Body')}<w:r><w:tab/></w:r>${FIELD('PAGEREF _Toc2 \\h', T('9'))}</w:hyperlink>`) +
  P(FLD('end'));

const FIXTURES: { name: string; body: string; sectPr?: string }[] = [
  { name: 'text and a picture in one link', body: P(LINK(T('see ') + picture())) },
  { name: 'a picture first in a link', body: P(LINK(picture() + T(' then text')) + T(' after')) },
  { name: 'a link around a picture only', body: P(T('Before ') + LINK(picture())) },
  { name: 'a legacy drawing in a link', body: P(LINK(T('see ') + PICT + T(' it'))) },
  { name: 'a note reference in a link', body: P(LINK(T('see') + NOTE + T(' it'))) },
  { name: 'a field in a link', body: P(LINK(T('page ') + FIELD('PAGEREF there \\h', T('4')))) },
  { name: 'a picture in a field', body: P(FIELD('INCLUDEPICTURE "x.png"', picture())) },
  { name: 'a cropped, rotated, round, outlined, linked picture', body: P(STYLED_PICTURE) },
  {
    name: 'a cropped picture with an action that links nowhere',
    body: P(picture({ crop: '<a:srcRect l="50000"/>', docPr: '<a:hlinkClick r:id="" action="ppaction://noaction"/>' })),
  },
  {
    name: 'headers, footers and page numbers of each section',
    body:
      P(
        `<w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rId5"/><w:footerReference w:type="default" r:id="rId6"/><w:type w:val="oddPage"/>${PAGE}` +
          `<w:pgMar w:top="-1440" w:right="720" w:bottom="1440" w:left="720" w:header="720" w:footer="720" w:gutter="360"/><w:pgNumType w:fmt="lowerRoman" w:start="1"/><w:titlePg/></w:sectPr></w:pPr>${T('Front matter')}`,
      ) + P(T('Body')),
    sectPr: `<w:sectPr><w:headerReference w:type="default" r:id="rId9"/><w:type w:val="continuous"/>${PAGE}${MARGINS}<w:pgNumType w:fmt="upperLetter" w:chapStyle="1"/></w:sectPr>`,
  },
  {
    name: 'columns, the gutter and the number format of the only section',
    body: P(T('Text')),
    sectPr:
      `<w:sectPr><w:type w:val="continuous"/><w:pgSz w:w="12240" w:h="15840" w:code="1"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="720" w:footer="720" w:gutter="360"/>` +
      `<w:pgNumType w:fmt="lowerRoman"/><w:cols w:num="2" w:space="720" w:equalWidth="0"><w:col w:w="2000" w:space="720"/><w:col w:w="6640"/></w:cols></w:sectPr>`,
  },
  {
    name: 'a cell merged across rows and columns',
    body: TABLE([
      TC('A', '<w:gridSpan w:val="2"/><w:vMerge w:val="restart"/>', 3000) + TC('B', '', 3000),
      TC('', '<w:gridSpan w:val="2"/><w:vMerge/>', 3000) + TC('C', '', 3000),
    ]),
  },
  {
    name: 'a row indented in the grid',
    body: TABLE([
      TC('A') + TC('B', '', 2000) + TC('C', '', 3000),
      `<w:trPr><w:gridBefore w:val="1"/><w:gridAfter w:val="1"/></w:trPr>${TC('D', '', 2000)}`,
    ]),
  },
  {
    name: 'numbering switched off',
    body: P(`<w:pPr><w:pStyle w:val="Heading1"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="0"/></w:numPr></w:pPr>${T('Abstract')}`),
  },
  { name: 'a table of contents', body: TOC },
  {
    name: 'a conditional field with a field in its instruction',
    body: P(`${FLD('begin')}${INSTR('IF ')}${FIELD('PAGE', T('1'))}${INSTR('= 1 "a" "b"')}${FLD('separate')}${T('a')}${FLD('end')}`),
  },
  {
    name: 'a form field',
    body: P(
      `<w:r><w:fldChar w:fldCharType="begin"><w:ffData><w:name w:val="Check1"/><w:checkBox><w:default w:val="1"/></w:checkBox></w:ffData></w:fldChar></w:r>${INSTR('FORMCHECKBOX')}${FLD('end')}`,
    ),
  },
  {
    name: 'a locked field',
    body: P(`<w:r><w:fldChar w:fldCharType="begin" w:fldLock="1"/></w:r>${INSTR('PAGE')}${FLD('separate')}${T('3')}${FLD('end')}`),
  },
  { name: 'an index entry', body: P(`${T('Term')}${FLD('begin')}${INSTR('XE "Term"')}${FLD('end')}${T(' here')}`) },
  { name: 'symbols', body: P(`<w:r><w:sym w:font="Wingdings" w:char="F0FE"/><w:t xml:space="preserve"> done</w:t></w:r>`) },
  {
    name: 'alignment tabs',
    body: P(`${T('Left')}<w:r><w:ptab w:relativeTo="margin" w:alignment="right" w:leader="none"/></w:r>${T('Right')}`),
  },
  {
    name: 'run properties the editor does not model',
    body: P(
      T(
        'mixed',
        '<w:rFonts w:ascii="Arial" w:eastAsia="MS Mincho" w:hAnsi="Arial" w:cs="Arial"/><w:position w:val="6"/><w:lang w:val="ja-JP"/>',
      ) +
        T(
          'rtl',
          '<w:bCs/><w:color w:val="4472C4" w:themeColor="accent1"/><w:sz w:val="24"/><w:szCs w:val="28"/><w:rtl/><w:lang w:bidi="ar-SA"/>',
        ) +
        T('theme', '<w:rFonts w:asciiTheme="minorHAnsi" w:hAnsiTheme="minorHAnsi"/><w:dstrike/><w:u w:val="single" w:color="FF0000"/>'),
    ),
  },
  {
    name: 'an automatic colour in a coloured style',
    body: P(
      `<w:pPr><w:pStyle w:val="Unnumbered"/><w:rPr><w:rFonts w:eastAsia="MS Mincho"/></w:rPr></w:pPr>${T('Plain', '<w:color w:val="auto"/>')}`,
    ),
  },
];

describe('saving a Word file with no edit', () => {
  for (const { name, body, sectPr } of FIXTURES) {
    it(`keeps ${name}`, async () => {
      const { before, after, report, saved, again, document, pkg } = await save(body, { sectPr });
      const kept = facts(await after);
      expect([...facts(await before)].filter(([fact, times]) => (kept.get(fact) ?? 0) < times)).toEqual([]);
      expect((await after).textContent).toBe((await before).textContent);
      expect(again.body.dataStream).toBe(document.body.dataStream);
      expect(report.dropped).toEqual([]);
      expect(saved.dropped).toEqual([]);
      const rels = await pkg.rels('word/document.xml');
      for (const el of Array.from((await after).getElementsByTagName('*')))
        for (const a of Array.from(el.attributes))
          if (a.namespaceURI === R && a.value) expect(rels.has(a.value), `${el.tagName} ${a.value}`).toBe(true);
    });
  }
});

const within = (root: Element, tag: string) => Array.from(root.getElementsByTagName(tag));
const rowsOf = (root: Element) =>
  within(root, 'w:tr').map(tr =>
    within(tr, 'w:tc').map(tc => ({
      text: tc.textContent,
      width: within(tc, 'w:tcW')[0].getAttribute('w:w'),
      span: within(tc, 'w:gridSpan')[0]?.getAttribute('w:val') ?? '1',
      merge: within(tc, 'w:vMerge').length ? (within(tc, 'w:vMerge')[0].getAttribute('w:val') ?? 'continue') : null,
    })),
  );
const styleRun = (doc: DocDocument, text: string, style: object) => {
  const st = doc.body.dataStream.indexOf(text);
  const run = doc.body.textRuns!.find(r => r.st === st)!;
  run.ts = { ...run.ts, ...style };
};
const runProperties = (root: Element, text: string) =>
  within(root, 'w:r')
    .find(r => r.textContent === text)!
    .getElementsByTagName('w:rPr')[0];

describe('links and fields in a saved Word file', () => {
  it('hold everything that was in them', async () => {
    const link = async (body: string) => {
      const saved = await save(P(T('Before ') + LINK(body) + T(' after')));
      const links = within(await saved.after, 'w:hyperlink');
      expect(links).toHaveLength(1);
      expect((await saved.after).textContent).toMatch(/^Before .* after$/);
      return links[0];
    };
    const first = await link(picture() + T('text'));
    expect(within(first, 'w:drawing')).toHaveLength(1);
    expect(first.textContent).toBe('text');
    expect(within(await link(T('text') + picture()), 'w:drawing')).toHaveLength(1);
    expect(within(await link(picture()), 'w:drawing')).toHaveLength(1);
    expect(within(await link(T('text') + PICT), 'w:pict')).toHaveLength(1);
    expect(within(await link(T('text') + NOTE), 'w:footnoteReference')).toHaveLength(1);
    expect(within(await link(FIELD('PAGEREF there', T('4'))), 'w:fldChar')).toHaveLength(3);
  });

  it('nest with a tracked insertion that covers part of them', async () => {
    const ins = (inner: string) => `<w:ins w:id="5" w:author="A">${inner}</w:ins>`;
    const { after } = await save(P(LINK(T('page ') + ins(FIELD('PAGEREF there', T('4'))))));
    const inserted = within(await after, 'w:ins');
    expect(inserted).toHaveLength(1);
    expect(inserted[0].parentElement?.tagName).toBe('w:hyperlink');
    expect(within(inserted[0], 'w:fldChar')).toHaveLength(3);
  });

  it('nest with a tracked insertion or a content control that they cover in part', async () => {
    const ins = `<w:ins w:id="5" w:author="A">${T('bbbb')}</w:ins>`;
    const sdt = `<w:sdt><w:sdtPr><w:id w:val="9"/><w:text/></w:sdtPr><w:sdtContent>${T('bbbb')}</w:sdtContent></w:sdt>`;
    for (const [wrapped, tag] of [
      [ins, 'w:ins'],
      [sdt, 'w:sdt'],
    ])
      for (const [startIndex, endIndex, linked] of [
        [4, 7, 'bbcc'],
        [0, 3, 'aabb'],
        [3, 4, 'bb'],
      ] as [number, number, string][]) {
        const { after, again, document } = await save(P(T('aa') + wrapped + T('cc')), {
          edit: doc =>
            doc.body.customRanges!.push({
              startIndex,
              endIndex,
              rangeId: 'new',
              rangeType: CUSTOM_RANGE.HYPERLINK,
              properties: { url: 'https://example.com/' },
            }),
        });
        const root = await after;
        expect(root.textContent).toBe('aabbbbcc');
        expect(within(root, 'w:hyperlink').map(link => link.textContent)).toEqual([linked]);
        const covered = within(root, tag);
        expect(covered.map(el => el.textContent).join('')).toBe('bbbb');
        expect(within(root, 'w:id').length).toBeLessThan(2);
        expect(again.body.dataStream).toBe(document.body.dataStream);
      }
  });

  it('nest when a link is added over part of a field in a tracked insertion', async () => {
    const { after } = await save(P(`<w:ins w:id="5" w:author="A">${T('aa') + FIELD('REF there', T('bbbb'))}</w:ins>`), {
      edit: doc =>
        doc.body.customRanges!.push({
          startIndex: 1,
          endIndex: 3,
          rangeId: 'new',
          rangeType: CUSTOM_RANGE.HYPERLINK,
          properties: { url: 'https://example.com/' },
        }),
    });
    const root = await after;
    expect(
      within(root, 'w:hyperlink').map(link =>
        within(link, 'w:t')
          .map(t => t.textContent)
          .join(''),
      ),
    ).toEqual(['abb']);
    expect(
      within(root, 'w:ins').map(el =>
        within(el, 'w:t')
          .map(t => t.textContent)
          .join(''),
      ),
    ).toEqual(['aabbbb']);
  });

  it('stay inside one another in the same order when they cover the same text', async () => {
    const { after } = await save(P(FIELD('REF outer', FIELD('REF middle', FIELD('REF inner', T('x'))))));
    expect(within(await after, 'w:instrText').map(el => el.textContent?.trim())).toEqual(['REF outer', 'REF middle', 'REF inner']);
    const control = (id: string, inner: string) =>
      `<w:sdt><w:sdtPr><w:id w:val="${id}"/></w:sdtPr><w:sdtContent>${inner}</w:sdtContent></w:sdt>`;
    const row = `<w:tr>${TC('A') + TC('B', '', 2000) + TC('C', '', 3000)}</w:tr>`;
    for (const body of [
      P(control('1', control('2', T('x')))),
      control('1', control('2', P(T('x')))),
      TABLE([]).replace('</w:tbl>', `${control('1', control('2', row))}</w:tbl>`),
    ])
      expect(within(await (await save(body)).after, 'w:id').map(el => el.getAttribute('w:val'))).toEqual(['1', '2']);
  });

  it('read a HYPERLINK field to a bookmark, with its tip', async () => {
    const { document, after, report } = await save(P(FIELD('HYPERLINK \\l "chapter two" \\o "Go there"', T('Chapter 2'))));
    expect(document.body.customRanges![0]).toMatchObject({
      rangeType: CUSTOM_RANGE.HYPERLINK,
      properties: { url: '#chapter two', tooltip: 'Go there' },
    });
    expect(within(await after, 'w:hyperlink')[0].getAttribute('w:anchor')).toBe('chapter two');
    expect(report).toEqual({ dropped: [], warnings: [] });
  });

  it('do not leave half a table of contents field when an edit removes its end', async () => {
    const { xml } = await save(TOC + P(T('Chapter')), {
      edit: doc => {
        const last = doc.body.docxRawCustomBlocks!.pop()!;
        const cut = (n: number) => (n > last.startIndex ? n - 1 : n);
        doc.body.dataStream = doc.body.dataStream.slice(0, last.startIndex) + doc.body.dataStream.slice(last.startIndex + 1);
        for (const p of [...doc.body.paragraphs!, ...doc.body.sectionBreaks!]) p.startIndex = cut(p.startIndex);
      },
    });
    expect(xml).not.toContain('TOC \\o');
    expect(xml).toContain('PAGEREF _Toc2');
    const count = (type: string) => xml.split(`w:fldCharType="${type}"`).length - 1;
    expect([count('begin'), count('separate'), count('end')]).toEqual([2, 2, 2]);
  });
});

describe('tables in a saved Word file', () => {
  it('give every cell its own columns under and beside merged cells', async () => {
    const block = '<w:gridSpan w:val="2"/><w:vMerge w:val="restart"/>';
    const square = await save(
      TABLE([TC('A', block, 3000) + TC('B', '', 3000), TC('', '<w:gridSpan w:val="2"/><w:vMerge/>', 3000) + TC('C', '', 3000)]),
    );
    expect(rowsOf(await square.after)).toEqual([
      [
        { text: 'A', width: '3000', span: '2', merge: 'restart' },
        { text: 'B', width: '3000', span: '1', merge: null },
      ],
      [
        { text: '', width: '3000', span: '2', merge: 'continue' },
        { text: 'C', width: '3000', span: '1', merge: null },
      ],
    ]);
    const beside = await save(
      TABLE([
        TC('A') + TC('B', '', 2000) + TC('C', '<w:vMerge w:val="restart"/>', 3000),
        TC('Wide', '<w:gridSpan w:val="2"/>', 3000) + TC('', '<w:vMerge/>', 3000),
      ]),
    );
    expect(rowsOf(await beside.after)[1]).toEqual([
      { text: 'Wide', width: '3000', span: '2', merge: null },
      { text: '', width: '3000', span: '1', merge: 'continue' },
    ]);
  });

  it('continue a merged cell with its own shading and lines', async () => {
    const { after } = await save(
      TABLE([
        TC('A', '<w:vMerge w:val="restart"/><w:shd w:val="clear" w:color="auto" w:fill="FFEE00"/>') + TC('B', '', 2000) + TC('C', '', 3000),
        TC('', '<w:vMerge/>') + TC('D', '', 2000) + TC('E', '', 3000),
      ]),
    );
    const continued = within(within(await after, 'w:tr')[1], 'w:tc')[0];
    expect(within(continued, 'w:shd')[0].getAttribute('w:fill')).toBe('FFEE00');
    expect(within(continued, 'w:top')[0].getAttribute('w:val')).toBe('nil');
  });
});

describe('lines around merged cells in a saved Word file', () => {
  const line = (side: string, val = 'single') => `<w:${side} w:val="${val}" w:sz="12" w:space="0" w:color="FF0000"/>`;
  const RULED = (rows: string[]) =>
    TABLE(rows).replace('</w:tblPr>', `<w:tblBorders>${line('top')}${line('bottom')}</w:tblBorders></w:tblPr>`);
  const column = (own: string[]) =>
    own.map(
      (tcPr, i) => TC(i ? '' : 'A', `<w:vMerge${i ? '' : ' w:val="restart"'}/>${tcPr}`) + TC(`B${i}`, '', 2000) + TC(`C${i}`, '', 3000),
    );
  const linesOf = (root: Element, side: string) =>
    within(root, 'w:tr').map(tr => within(tr, 'w:tc').map(tc => within(tc, `w:${side}`)[0].getAttribute('w:val')));

  it('keep the bottom rule of the table under a cell merged down to it', async () => {
    const { after, document } = await save(RULED(column(['', '', ''])));
    expect(linesOf(await after, 'bottom')).toEqual([
      ['nil', 'nil', 'nil'],
      ['nil', 'nil', 'nil'],
      ['single', 'single', 'single'],
    ]);
    // Univer draws the line of the first cell of the merge.
    expect(Object.values(document.tableSource!)[0].tableRows[0].tableCells[0].borderBottom?.color.rgb).toBe('#FF0000');
  });

  it('keep the lines each merged cell has of its own', async () => {
    const own = (inner: string) => `<w:tcBorders>${inner}</w:tcBorders>`;
    const { after } = await save(
      RULED(column([own(line('bottom', 'dotted')), own(line('right', 'dashed')), own(line('bottom', 'double'))])),
    );
    const first = (rows: (string | null)[][]) => rows.map(row => row[0]);
    expect(first(linesOf(await after, 'bottom'))).toEqual(['dotted', 'nil', 'double']);
    expect(first(linesOf(await after, 'right'))).toEqual(['nil', 'dashed', 'nil']);
  });

  it('keep the line shown when only the first row of the merge is left', async () => {
    const { after } = await save(RULED(column(['', ''])), {
      edit: doc => (Object.values(doc.tableSource!)[0].tableRows[0].tableCells[0].rowSpan = 1),
    });
    expect(linesOf(await after, 'bottom')[0]).toEqual(['single', 'nil', 'nil']);
  });
});

describe('sections in a saved Word file', () => {
  const section = (refs: string, text: string) => P(`<w:pPr><w:sectPr>${refs}${PAGE}${MARGINS}</w:sectPr></w:pPr>${T(text)}`);
  const header = (id: string) => `<w:headerReference w:type="default" r:id="${id}"/>`;
  const headersOf = async (saved: Awaited<ReturnType<typeof save>>) => {
    const rels = await saved.pkg.rels('word/document.xml');
    return within(await saved.after, 'w:sectPr').map(s =>
      within(s, 'w:headerReference').map(h => rels.get(h.getAttribute('r:id')!)?.target),
    );
  };

  it('each keep their headers, and later ones go on following the one before', async () => {
    const saved = await save(section(header('rId5'), 'One') + section('', 'Two') + section(header('rId9'), 'Three') + P(T('Four')));
    expect(await headersOf(saved)).toEqual([['header1.xml'], [], ['header2.xml'], []]);
    expect(await saved.pkg.text('word/header1.xml')).toContain('First header');
    // Univer gives the document style's headers to the first section, so the last section's are on its own break.
    expect(saved.document.documentStyle.defaultHeaderId).toBeUndefined();
    const own = await save(section('', 'One') + P(T('Two')), { sectPr: `<w:sectPr>${header('rId5')}${PAGE}${MARGINS}</w:sectPr>` });
    expect(own.document.body.sectionBreaks!.map(s => s.defaultHeaderId)).toEqual([undefined, 'h1']);
    expect(await headersOf(own)).toEqual([[], ['header1.xml']]);
  });

  it('take the document headers for the first section when a break is added in the editor', async () => {
    const saved = await save(P(T('One')) + P(T('Two')), {
      sectPr: `<w:sectPr>${header('rId5')}${PAGE}${MARGINS}</w:sectPr>`,
      edit: doc => {
        const at = doc.body.dataStream.indexOf('\r') + 1;
        doc.body.dataStream = `${doc.body.dataStream.slice(0, at)}\n${doc.body.dataStream.slice(at)}`;
        for (const p of [...doc.body.paragraphs!, ...doc.body.sectionBreaks!]) if (p.startIndex >= at) p.startIndex++;
        doc.body.sectionBreaks!.push({ sectionId: 'new', startIndex: at });
      },
    });
    expect(await headersOf(saved)).toEqual([['header1.xml'], []]);
  });

  it('keep the gutter when the margins are edited here', async () => {
    const { xml } = await save(P(T('Text')), {
      sectPr: `<w:sectPr>${PAGE}${MARGINS.replace('w:gutter="0"', 'w:gutter="360"')}</w:sectPr>`,
      edit: doc => (doc.documentStyle.marginLeft = 48),
    });
    expect(xml).toMatch(/<w:pgMar [^>]*w:left="720"[^>]*w:gutter="360"\/>/);
    expect(xml.match(/<w:pgMar/g)).toHaveLength(1);
  });
});

describe('formatting in a saved Word file', () => {
  const MIXED = T(
    'mixed',
    '<w:rFonts w:ascii="Arial" w:hAnsi="Arial" w:eastAsia="MS Mincho" w:cs="Arial"/><w:color w:val="4472C4" w:themeColor="accent1"/><w:sz w:val="24"/><w:szCs w:val="28"/>',
  );

  it('changes only what was edited in a run', async () => {
    const { after } = await save(P(MIXED), { edit: doc => styleRun(doc, 'mixed', { bl: 1, cl: { rgb: '#FF0000' } }) });
    const rPr = runProperties(await after, 'mixed');
    expect(Array.from(rPr.children).map(c => c.localName)).toEqual(['rFonts', 'b', 'bCs', 'color', 'sz', 'szCs']);
    expect(within(rPr, 'w:color')[0].getAttribute('w:val')).toBe('FF0000');
    expect(within(rPr, 'w:color')[0].hasAttribute('w:themeColor')).toBe(false);
    expect(within(rPr, 'w:szCs')[0].getAttribute('w:val')).toBe('28');
  });

  it('keeps the East Asian font when another font is chosen', async () => {
    const { after } = await save(P(MIXED), { edit: doc => styleRun(doc, 'mixed', { ff: 'Georgia' }) });
    const fonts = within(runProperties(await after, 'mixed'), 'w:rFonts')[0];
    expect(fonts.getAttribute('w:ascii')).toBe('Georgia');
    expect(fonts.getAttribute('w:eastAsia')).toBe('MS Mincho');
  });

  it('shows a ticked box for its Wingdings symbol', async () => {
    const { document } = await save(P('<w:r><w:sym w:font="Wingdings" w:char="F0FE"/></w:r>'));
    expect(document.body.dataStream).toBe('☑\r\n');
  });

  it('leaves a paragraph out of its style numbering, until a list is applied', async () => {
    const off = P(`<w:pPr><w:pStyle w:val="Heading1"/><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr>${T('Abstract')}`);
    expect((await save(off)).document.body.paragraphs![0].bullet).toBeUndefined();
    expect(
      (await save(P(`<w:pPr><w:pStyle w:val="Unnumbered"/></w:pPr>${T('Appendix')}`))).document.body.paragraphs![0].bullet,
    ).toBeUndefined();
    const { xml } = await save(off, {
      edit: doc => (doc.body.paragraphs![0].bullet = { listType: 'num1', listId: 'num1', nestingLevel: 0 }),
    });
    expect(xml.match(/<w:numId [^>]*>/g)).toEqual(['<w:numId w:val="1"/>']);
  });
});

describe('pictures in a saved Word file', () => {
  const editPicture = (change: (drawing: DocDrawing) => void) => (doc: DocDocument) => change(Object.values(doc.drawings!)[0]);

  it('keep their crop, shape and link when resized', async () => {
    const { after, pkg } = await save(P(STYLED_PICTURE), {
      edit: editPicture(d => (d.docTransform.size = { width: 192, height: 48 })),
    });
    const root = await after;
    expect(within(root, 'wp:extent')[0].getAttribute('cx')).toBe('1828800');
    expect(within(root, 'a:ext')[0].getAttribute('cx')).toBe('1828800');
    expect(within(root, 'a:ext')[0].getAttribute('cy')).toBe('457200');
    expect(within(root, 'a:srcRect')[0].getAttribute('l')).toBe('50000');
    const link = within(root, 'a:hlinkClick')[0].getAttribute('r:id')!;
    expect((await pkg.rels('word/document.xml')).get(link)?.target).toBe('https://example.com/picture');
  });

  it('keep them when text is made to wrap around them', async () => {
    const { after } = await save(P(STYLED_PICTURE), { edit: editPicture(d => (d.layoutType = LAYOUT.square)) });
    expect(within(await after, 'wp:anchor')).toHaveLength(1);
    expect(within(await after, 'wp:wrapSquare')).toHaveLength(1);
    expect(within(await after, 'a:srcRect')[0].getAttribute('l')).toBe('50000');
  });

  it('get an id of their own when copied', async () => {
    const { after } = await save(P(STYLED_PICTURE), {
      edit: doc => {
        const [drawing] = Object.values(doc.drawings!);
        doc.drawings!['copy'] = { ...drawing, drawingId: 'copy' };
        doc.body.dataStream = `${TOKEN.CUSTOM_BLOCK}${doc.body.dataStream}`;
        for (const p of [...doc.body.paragraphs!, ...doc.body.sectionBreaks!, ...doc.body.customBlocks!]) p.startIndex++;
        doc.body.customBlocks!.unshift({ startIndex: 0, blockId: 'copy', blockType: 0 });
      },
    });
    expect(within(await after, 'a:srcRect')).toHaveLength(2);
    expect(new Set(within(await after, 'wp:docPr').map(d => d.getAttribute('id'))).size).toBe(2);
  });

  it('are written plain when the picture itself was replaced', async () => {
    const { after } = await save(P(STYLED_PICTURE), { edit: editPicture(d => (d.source = 'data:image/png;base64,iVBORw0KGgo=')) });
    expect(within(await after, 'a:blip')).toHaveLength(1);
    expect(within(await after, 'a:srcRect')).toHaveLength(0);
  });
});

describe('Univer', () => {
  it('carries what is kept beside its own fields through an edit', async () => {
    const { DocumentDataModel, JSONX, TextX, TextXActionType } = await import('@univerjs/presets');
    const symbol = '<w:r><w:sym w:font="Wingdings" w:char="F0FE"/></w:r>';
    const { after } = await save(P(T('mixed', '<w:rtl/>') + symbol + STYLED_PICTURE) + TOC, {
      edit: doc => {
        const model = new DocumentDataModel(doc as never);
        const text = new TextX();
        text.push({ t: TextXActionType.INSERT, body: { dataStream: 'New ' }, len: 4 });
        text.push({ t: TextXActionType.RETAIN, body: { dataStream: '', textRuns: [{ st: 0, ed: 5, ts: { bl: 1 } }] }, len: 5 });
        model.apply(JSONX.getInstance().editOp(text.serialize(), ['body']));
        Object.assign(doc, model.getSnapshot());
      },
    });
    const root = await after;
    expect(root.textContent).toMatch(/^New mixed/);
    expect(Array.from(runProperties(root, 'mixed').children).map(c => c.localName)).toEqual(['b', 'bCs', 'rtl']);
    expect(within(root, 'w:sym')[0].getAttribute('w:char')).toBe('F0FE');
    expect(within(root, 'a:srcRect')[0].getAttribute('l')).toBe('50000');
    expect(within(root, 'w:instrText')[0].textContent).toContain('TOC');
    // Loading Univer is slow on a busy machine.
  }, 60_000);
});

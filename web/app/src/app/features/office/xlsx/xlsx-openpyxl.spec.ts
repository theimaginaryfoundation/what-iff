import ExcelJS from 'exceljs';
import JSZip from 'jszip';
import { describe, expect, it } from 'vitest';

import { OoxmlPackage } from '../shared/ooxml';
import { RESOURCE_DRAWINGS, RESOURCE_NOTES, UniverDrawingsForSheet, UniverNote, readResource } from './univer-sheet-types';
import { applyChartChanges, drawingBaseline } from './xlsx-chart-save';
import { packageForExcelJs } from './xlsx-exceljs-input';
import { workbookToXlsx } from './xlsx-export';
import { xlsxToWorkbook } from './xlsx-import';

/**
 * Workbooks as openpyxl writes them (issue 494): valid, but with the drawing namespace as the
 * default one, targets from the package root, and part names Excel does not use.
 */

const R = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';
const MAIN = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main';
const PNG = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

interface Contents {
  chart?: boolean | string;
  /** Writes this many of the Revenue cells as formulas without results. */
  formulas?: 1 | 2;
  /** Writes the heading Revenue (B1) and the first region (A2) as formulas without results. */
  textFormulas?: boolean;
  image?: 'oneCell' | 'absolute';
  comment?: boolean;
  table?: boolean;
  chartSheet?: boolean;
}

const rels = (entries: [id: string, type: string, target: string][]) =>
  `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">${entries.map(([id, type, target]) => `<Relationship Type="${R}/${type}" Target="${target}" Id="${id}" />`).join('')}</Relationships>`;

const chartXml = `<chartSpace xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns="http://schemas.openxmlformats.org/drawingml/2006/chart"><chart><plotArea><barChart><barDir val="col" /><grouping val="clustered" /><ser><idx val="0" /><order val="0" /><tx><strRef><f>'Data'!B1</f></strRef></tx><val><numRef><f>'Data'!$B$2:$B$3</f></numRef></val></ser><axId val="10" /><axId val="100" /></barChart><catAx><axId val="10" /><crossAx val="100" /></catAx><valAx><axId val="100" /><crossAx val="10" /></valAx></plotArea></chart></chartSpace>`;

const chartFrame = `<graphicFrame><nvGraphicFramePr><cNvPr id="1" name="Chart 1" /><cNvGraphicFramePr /></nvGraphicFramePr><xfrm /><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart r:id="rId1" /></a:graphicData></a:graphic></graphicFrame><clientData />`;
const picture = `<pic><nvPicPr><cNvPr id="2" name="Image 2" descr="Picture" /><cNvPicPr /></nvPicPr><blipFill><a:blip cstate="print" r:embed="rId2" /><a:stretch><a:fillRect /></a:stretch></blipFill><spPr><a:prstGeom prst="rect" /></spPr></pic><clientData />`;
const drawingXml = (anchors: string) =>
  `<wsDr xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:r="${R}" xmlns="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing">${anchors}</wsDr>`;
const oneCell = (row: number, cx: number, cy: number, content: string) =>
  `<oneCellAnchor><from><col>3</col><colOff>0</colOff><row>${row}</row><rowOff>0</rowOff></from><ext cx="${cx}" cy="${cy}" />${content}</oneCellAnchor>`;

async function openpyxlWorkbook(contents: Contents): Promise<ArrayBuffer> {
  const wb = new ExcelJS.Workbook();
  wb.addWorksheet('Data').addRows([
    ['Region', 'Revenue'],
    ['North', 12400],
    ['South', 9800],
  ]);
  const zip = await JSZip.loadAsync(await wb.xlsx.writeBuffer());
  const edit = async (path: string, from: string, to: string) => zip.file(path, (await zip.file(path)!.async('string')).replace(from, to));
  if (contents.formulas) {
    await edit('xl/worksheets/sheet1.xml', '<v>12400</v>', '<f>6200*2</f>');
    if (contents.formulas === 2) await edit('xl/worksheets/sheet1.xml', '<v>9800</v>', '<f>4900*2</f>');
  }
  if (contents.textFormulas) {
    const sheet = await zip.file('xl/worksheets/sheet1.xml')!.async('string');
    const written = sheet.replace(/<c r="(B1|A2)" t="s"><v>\d+<\/v><\/c>/g, '<c r="$1"><f>UPPER("a")</f></c>');
    expect(written.match(/<f>/g)).toHaveLength(2);
    zip.file('xl/worksheets/sheet1.xml', written);
  }
  const sheetRels: [string, string, string][] = [];
  let references = '';
  const anchors: string[] = [];
  if (contents.chart) {
    zip.file('xl/charts/chart1.xml', typeof contents.chart === 'string' ? contents.chart : chartXml);
    anchors.push(oneCell(1, 5400000, 2700000, chartFrame));
  }
  if (contents.image) {
    zip.file('xl/media/image1.png', PNG, { base64: true });
    anchors.push(
      contents.image === 'oneCell'
        ? oneCell(19, 381000, 190500, picture)
        : `<absoluteAnchor><pos x="0" y="0" /><ext cx="381000" cy="190500" />${picture}</absoluteAnchor>`,
    );
  }
  if (anchors.length) {
    zip.file('xl/drawings/drawing1.xml', drawingXml(anchors.join('')));
    zip.file(
      'xl/drawings/_rels/drawing1.xml.rels',
      rels([
        ['rId1', 'chart', '/xl/charts/chart1.xml'],
        ['rId2', 'image', '/xl/media/image1.png'],
      ]),
    );
    sheetRels.push(['rId1', 'drawing', '/xl/drawings/drawing1.xml']);
    references += '<drawing r:id="rId1" />';
  }
  if (contents.comment) {
    zip.file(
      'xl/comments/comment1.xml',
      `<comments xmlns="${MAIN}"><authors><author>Pat</author></authors><commentList><comment ref="A1" authorId="0" shapeId="0"><text><t>Check &amp; confirm</t></text></comment></commentList></comments>`,
    );
    zip.file('xl/drawings/commentsDrawing1.vml', '<xml xmlns:ns1="urn:schemas-microsoft-com:vml"><ns1:shape type="#_x0000_t202" /></xml>');
    sheetRels.push(['comments', 'comments', '/xl/comments/comment1.xml'], ['anysvml', 'vmlDrawing', '/xl/drawings/commentsDrawing1.vml']);
    references += '<legacyDrawing r:id="anysvml" />';
  }
  if (contents.table) {
    zip.file(
      'xl/tables/table1.xml',
      `<table xmlns="${MAIN}" id="1" name="T1" displayName="T1" ref="A1:B3"><autoFilter ref="A1:B3" /><tableColumns count="2"><tableColumn id="1" name="Region" /><tableColumn id="2" name="Revenue" /></tableColumns></table>`,
    );
    sheetRels.push(['rId9', 'table', '/xl/tables/table1.xml']);
    references += '<tableParts count="1"><tablePart r:id="rId9" /></tableParts>';
  }
  if (sheetRels.length) zip.file('xl/worksheets/_rels/sheet1.xml.rels', rels(sheetRels));
  await edit('xl/worksheets/sheet1.xml', '</worksheet>', `${references}</worksheet>`);
  if (contents.chartSheet) {
    zip.file(
      'xl/chartsheets/sheet1.xml',
      `<chartsheet xmlns="${MAIN}" xmlns:r="${R}"><sheetViews><sheetView workbookViewId="0" /></sheetViews><drawing r:id="rId1" /></chartsheet>`,
    );
    zip.file('xl/chartsheets/_rels/sheet1.xml.rels', rels([['rId1', 'drawing', '/xl/drawings/drawing2.xml']]));
    zip.file(
      'xl/drawings/drawing2.xml',
      drawingXml(`<absoluteAnchor><pos x="0" y="0" /><ext cx="1" cy="1" />${chartFrame}</absoluteAnchor>`),
    );
    zip.file('xl/drawings/_rels/drawing2.xml.rels', rels([['rId1', 'chart', '/xl/charts/chart2.xml']]));
    zip.file('xl/charts/chart2.xml', chartXml);
    await edit('xl/workbook.xml', '</sheets>', '<sheet name="Big chart" sheetId="2" state="visible" r:id="rId99"/></sheets>');
    await edit(
      'xl/_rels/workbook.xml.rels',
      '</Relationships>',
      `<Relationship Id="rId99" Type="${R}/chartsheet" Target="/xl/chartsheets/sheet1.xml"/></Relationships>`,
    );
  }
  return zip.generateAsync({ type: 'arraybuffer' });
}

const open = (bytes: ArrayBuffer | Uint8Array) => xlsxToWorkbook(bytes, { id: 'wb', name: 'made.xlsx' });
type Opened = Awaited<ReturnType<typeof open>>;
const drawingsOf = ({ workbook }: Opened) =>
  readResource<Record<string, UniverDrawingsForSheet>>(workbook, RESOURCE_DRAWINGS)?.['sheet-1']?.data ?? {};
const notesOf = ({ workbook }: Opened) =>
  readResource<Record<string, Record<number, Record<number, UniverNote>>>>(workbook, RESOURCE_NOTES)?.['sheet-1'];

describe('workbooks written by openpyxl', () => {
  it('opens a sheet with a chart, at the size the file gives it', async () => {
    const opened = await open(await openpyxlWorkbook({ chart: true }));
    expect(opened.workbook.sheets['sheet-1'].cellData[1][1]).toMatchObject({ v: 12400 });
    expect(opened.report.dropped).toEqual([]);
    const chart = drawingsOf(opened)['chart-sheet-1-0'];
    expect(chart.transform.width).toBeCloseTo(566.93, 1);
    expect(chart.transform.height).toBeCloseTo(283.46, 1);
  });

  const drawn = (opened: Opened) => decodeURIComponent(drawingsOf(opened)['chart-sheet-1-0'].source);
  const withoutValues = chartXml.replace(`'Data'!$B$2:$B$3`, `'Data'!$F$2:$F$3`);

  it('draws a chart from the cells, as the file holds no values for it', async () => {
    // The value axis goes up to the largest cell's round number.
    expect(drawn(await open(await openpyxlWorkbook({ chart: true })))).toContain('>15k<');
  });

  it('draws a kind of chart it cannot edit from the cells too', async () => {
    const svg = drawn(await open(await openpyxlWorkbook({ chart: chartXml.replace(/barChart/g, 'bar3DChart') })));
    expect(svg).toContain('>15k<');
  });

  it('leaves out the rows past the end of the sheet when a chart takes a whole column', async () => {
    const whole = chartXml.replace(`$B$2:$B$3`, `$B$2:$B$1048576`);
    expect(drawn(await open(await openpyxlWorkbook({ chart: whole })))).toContain('>15k<');
  });

  it('says a chart has no values rather than drawing it empty', async () => {
    expect(drawn(await open(await openpyxlWorkbook({ chart: true, formulas: 2 })))).toContain('Chart 1: no saved values to draw');
    expect(drawn(await open(await openpyxlWorkbook({ chart: withoutValues })))).toContain('no saved values to draw');
  });

  it('says so too when only some of its formulas have no result', async () => {
    const svg = drawn(await open(await openpyxlWorkbook({ chart: true, formulas: 1 })));
    expect(svg).toContain('Chart 1: some formulas have no saved result to draw');
  });

  const cache = (...points: string[]) =>
    chartXml.replace('</f></numRef></val>', `</f><numCache><ptCount val="2" />${points.join('')}</numCache></numRef></val>`);
  const MISSING = 'Some values are missing from a chart, as their formulas have no saved result';
  const warnings = (opened: Opened) => opened.report.warnings.map(w => w.feature);

  it('says a chart is missing values when what it holds leaves out a formula with no result', async () => {
    const opened = await open(await openpyxlWorkbook({ chart: cache('<pt idx="1"><v>9800</v></pt>'), formulas: 1 }));
    expect(drawn(opened)).toContain('>10k<');
    expect(warnings(opened)).toContain(MISSING);
  });

  it('draws a chart from all the values it holds without that notice, though the formulas have no result', async () => {
    const opened = await open(
      await openpyxlWorkbook({ chart: cache('<pt idx="0"><v>12400</v></pt>', '<pt idx="1"><v>9800</v></pt>'), formulas: 2 }),
    );
    expect(drawn(opened)).toContain('>15k<');
    expect(warnings(opened)).not.toContain(MISSING);
  });

  const categories = `<cat><strRef><f>'Data'!$A$2:$A$3</f></strRef></cat>`;
  const labelled = chartXml
    .replace('<val>', `${categories}<val>`)
    .replace(/<ser>.*<\/ser>/, series => series + series)
    .replace('</plotArea>', '</plotArea><legend><legendPos val="b" /></legend>');

  it('draws a chart whose names or categories have no result, with stand-ins for those', async () => {
    const svg = drawn(await open(await openpyxlWorkbook({ chart: labelled, textFormulas: true })));
    expect(svg).toContain('>15k<');
    expect(svg).toContain('>Series 1<');
    expect(svg).toContain('>Series 2<');
    expect(svg).toContain('>1<');
    expect(svg).toContain('>South<');
  });

  it('does not draw a scatter chart whose horizontal positions have no result', async () => {
    const scatter = labelled
      .replace(/barChart/g, 'scatterChart')
      .replace(/<(\/?)cat>/g, '<$1xVal>')
      .replace(/<(\/?)val>/g, '<$1yVal>');
    const svg = drawn(await open(await openpyxlWorkbook({ chart: scatter, textFormulas: true })));
    expect(svg).toContain('Chart 1: some formulas have no saved result to draw');
  });

  it('keeps every block of validation rules from ExcelJS', async () => {
    const zip = await JSZip.loadAsync(await openpyxlWorkbook({}));
    const path = 'xl/worksheets/sheet1.xml';
    const block =
      '<dataValidations count="1"><dataValidation type="whole" sqref="C1:C1048576"><formula1>1</formula1></dataValidation></dataValidations>';
    zip.file(path, (await zip.file(path)!.async('string')).replace('</sheetData>', `</sheetData>${block}${block}`));
    const read = await OoxmlPackage.open(await packageForExcelJs(await zip.generateAsync({ type: 'arraybuffer' })));
    expect(await read.text(path)).not.toContain('dataValidation');
  });

  it('saves the chart and its anchor as they were, beside an edited cell', async () => {
    const original = await openpyxlWorkbook({ chart: true, image: 'oneCell' });
    const opened = await open(original);
    expect(Object.keys(drawingsOf(opened)).sort()).toEqual(['chart-sheet-1-0', 'image-sheet-1-0']);
    opened.workbook.sheets['sheet-1'].cellData[1][1] = { v: 1, t: 2 };
    const saved = await workbookToXlsx(opened.workbook, opened.preserved);
    expect(saved.report.dropped).toEqual([]);
    const before = await OoxmlPackage.open(original);
    const after = await OoxmlPackage.open(saved.bytes);
    expect(await after.text('xl/charts/chart1.xml')).toBe(await before.text('xl/charts/chart1.xml'));
    expect(await after.text('xl/drawings/drawingP1.xml')).toBe(await before.text('xl/drawings/drawing1.xml'));
    expect([...(await after.rels('xl/drawings/drawingP1.xml')).values()].map(r => r.target)).toEqual([
      '../charts/chart1.xml',
      '../media/imageP1.png',
    ]);
    const again = await open(saved.bytes);
    expect(Object.keys(drawingsOf(again)).sort()).toEqual(['chart-sheet-1-0', 'image-sheet-1-0']);
    expect(again.workbook.sheets['sheet-1'].cellData[1][1]).toMatchObject({ v: 1 });
  });

  it('reads pictures, and keeps them on save', async () => {
    const opened = await open(await openpyxlWorkbook({ image: 'oneCell' }));
    expect(drawingsOf(opened)['image-sheet-1-0'].source).toBe(`data:image/png;base64,${PNG}`);
    const again = await open((await workbookToXlsx(opened.workbook, opened.preserved)).bytes);
    expect(drawingsOf(again)['image-sheet-1-0'].source).toBe(`data:image/png;base64,${PNG}`);
  });

  it('keeps a picture placed by absolute position, which the editor does not show', async () => {
    const opened = await open(await openpyxlWorkbook({ image: 'absolute' }));
    expect(drawingsOf(opened)).toEqual({});
    expect(opened.report.warnings.map(w => w.feature)).toEqual([expect.stringContaining('kept in the file but not shown')]);
    const preserved = applyChartChanges(opened.preserved!, opened.workbook, {
      originals: [],
      current: [],
      live: () => [],
      baseline: drawingBaseline(opened.workbook),
    });
    const after = await OoxmlPackage.open((await workbookToXlsx(opened.workbook, preserved)).bytes);
    expect(await after.text('xl/drawings/drawingP1.xml')).toContain('<absoluteAnchor>');
    expect(after.has('xl/media/imageP1.png')).toBe(true);
  });

  it('reads comments and tables', async () => {
    const opened = await open(await openpyxlWorkbook({ chart: true, comment: true, table: true }));
    expect(notesOf(opened)?.[0][0].note).toBe('Check & confirm');
    expect(opened.preserved?.bySheet['Data'].tables).toEqual(['xl/tables/table1.xml']);
    const again = await open((await workbookToXlsx(opened.workbook, opened.preserved)).bytes);
    expect(notesOf(again)?.[0][0].note).toBe('Check & confirm');
    expect(again.preserved?.bySheet['Data'].tables).toEqual(['xl/tables/table1.xml']);
    expect(again.preserved?.bySheet['Data'].drawing?.charts).toHaveLength(1);
  });

  it('opens the grid of a workbook with a chart sheet, and says the chart sheet would be lost', async () => {
    const opened = await open(await openpyxlWorkbook({ chart: true, chartSheet: true }));
    expect(opened.workbook.sheetOrder).toEqual(['sheet-1']);
    expect(opened.report.dropped).toEqual([{ feature: 'Chart sheets', where: 'Big chart', count: 1 }]);
    const after = await OoxmlPackage.open((await workbookToXlsx(opened.workbook, opened.preserved)).bytes);
    expect(after.paths().filter(p => p.startsWith('xl/charts/'))).toEqual(['xl/charts/chart1.xml']);
  });

  it('says on save that a renamed sheet loses its chart', async () => {
    const opened = await open(await openpyxlWorkbook({ chart: true }));
    opened.workbook.sheets['sheet-1'].name = 'Sales';
    const saved = await workbookToXlsx(opened.workbook, opened.preserved);
    expect(saved.report.dropped).toEqual([{ feature: 'Charts, tables and other objects on a renamed sheet', where: 'Sales', count: 1 }]);
  });
});

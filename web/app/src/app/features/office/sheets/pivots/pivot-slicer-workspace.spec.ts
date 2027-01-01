import ExcelJS from 'exceljs';
import { existsSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

import { FidelityReport } from '../../shared/fidelity';
import { OoxmlPackage, parseXml } from '../../shared/ooxml';
import { RESOURCE_DRAWINGS, UniverCell, UniverDrawingsForSheet, UniverWorkbook, readResource } from '../../xlsx/univer-sheet-types';
import { workbookToXlsx } from '../../xlsx/xlsx-export';
import { xlsxToWorkbook } from '../../xlsx/xlsx-import';
import { parsePivotTable, parsePivotCache } from '../../xlsx/xlsx-pivot-xml';
import { FakeSheetGrid } from '../fake-sheet-grid.spec-helper';
import { GridValue } from '../sheet-grid';
import { SOURCE_ROWS, slicerWorkbook } from '../slicers/slicer-fixture.spec-helper';
import { SlicerPictures, SlicerWorkspace } from '../slicers/slicer-workspace';
import { PivotWorkspace } from './pivot-workspace';

const samplesDir = process.env['OFFICE_SAMPLES_DIR'];

/** The fixture opened with its grid; `filterColumns` and `hidden` are a filter the file already has on its table. */
async function open(opts: { filterColumns?: string; hidden?: number[]; slicersOn?: Record<string, string[]> } = {}) {
  const { workbook, preserved, report } = await xlsxToWorkbook(await slicerWorkbook(), { id: 'wb', name: 's.xlsx' });
  if (opts.filterColumns) {
    const part = preserved!.parts['xl/tables/table1.xml'];
    const xml = new TextDecoder().decode(part.bytes);
    const filtered = xml.replace('<autoFilter ref="A1:C5"/>', `<autoFilter ref="A1:C5">${opts.filterColumns}</autoFilter>`);
    preserved!.parts['xl/tables/table1.xml'] = { ...part, bytes: new Uint8Array(new TextEncoder().encode(filtered)) };
  }
  if (opts.slicersOn) preserved!.slicers!.sheetSlicers = opts.slicersOn;
  const pivotCells: GridValue[][] = [[], [], ['Row Labels', 'Sum of Qty'], ['East', 15], ['North', 15], ['South', 25], ['Grand Total', 55]];
  const grid = new FakeSheetGrid({ Data: SOURCE_ROWS.map(r => [...r]), Pivot: pivotCells });
  if (opts.hidden) grid.hiddenRows.set('Data', new Set(opts.hidden));
  const pivots = new PivotWorkspace(preserved!);
  pivots.attach(grid);
  const calls: string[] = [];
  const pictures: SlicerPictures = {
    update: (e, items) => calls.push(`update ${e.name} ${items.filter(i => i.selected).map(i => i.label)}`),
    add: e => calls.push(`add ${e.name}`),
    remove: e => calls.push(`remove ${e.name}`),
  };
  const slicers = new SlicerWorkspace(preserved!, pivots);
  slicers.attach(grid, pictures);
  return { workbook, preserved: preserved!, report, grid, pivots, slicers, calls };
}

/** The grid's cells into the snapshot, as Univer's would be. */
function syncCells(workbook: UniverWorkbook, grid: FakeSheetGrid): void {
  for (const sheet of Object.values(workbook.sheets)) {
    const rows = grid.sheets[sheet.name];
    if (!rows) continue;
    sheet.cellData = {};
    rows.forEach((row, r) => {
      (row ?? []).forEach((value, c) => {
        if (value === null || value === undefined) return;
        const cell: UniverCell = typeof value === 'number' ? { v: value, t: 2 } : { v: String(value), t: 1 };
        (sheet.cellData[r] ??= {})[c] = cell;
      });
    });
    const hidden = grid.hiddenRows.get(sheet.name);
    for (const r of hidden ?? []) sheet.rowData[r] = { ...(sheet.rowData[r] ?? {}), hd: 1 };
  }
}

async function save(ctx: Awaited<ReturnType<typeof open>>): Promise<{ pkg: OoxmlPackage; bytes: Uint8Array; report: FidelityReport }> {
  ctx.pivots.flush();
  ctx.slicers.flush();
  syncCells(ctx.workbook, ctx.grid);
  const { bytes, report } = await workbookToXlsx(ctx.workbook, ctx.preserved);
  return { pkg: await OoxmlPackage.open(new Uint8Array(bytes)), bytes, report };
}

/** Every relationship target exists, and every part has a declared content type. */
async function expectConsistent(pkg: OoxmlPackage): Promise<void> {
  const types = (await pkg.text('[Content_Types].xml')) ?? '';
  for (const path of pkg.paths()) {
    if (path.endsWith('.rels') || path === '[Content_Types].xml') {
      if (path.endsWith('.rels')) {
        const owner = path.replace('_rels/', '').replace(/\.rels$/, '');
        for (const rel of (await pkg.rels(owner)).values()) {
          if (rel.external) continue;
          const dir = owner.includes('/') ? owner.slice(0, owner.lastIndexOf('/') + 1) : '';
          const parts: string[] = [];
          for (const s of (rel.target.startsWith('/') ? rel.target.slice(1) : dir + rel.target).split('/')) {
            if (s === '..') parts.pop();
            else parts.push(s);
          }
          expect(pkg.has(parts.join('/')), `${owner} -> ${rel.target}`).toBe(true);
        }
      }
      continue;
    }
    const ext = path.slice(path.lastIndexOf('.') + 1);
    expect(types.includes(`PartName="/${path}"`) || types.includes(`Extension="${ext}"`), `content type of ${path}`).toBe(true);
    if (path.endsWith('.xml')) parseXml((await pkg.text(path)) ?? '');
  }
}

describe('pivots and slicers, opened and saved', () => {
  it('reads both slicers and keeps everything through a save nobody changed', async () => {
    const ctx = await open();
    expect(ctx.report.dropped).toEqual([]);
    expect(ctx.pivots.entries().map(e => [e.name, e.sheet, e.limits])).toEqual([['Sales', 'Pivot', []]]);
    expect(ctx.slicers.entries().map(e => [e.name, e.kind, e.sheet, e.field, e.excluded])).toEqual(
      expect.arrayContaining([
        ['Region', 'pivot', 'Pivot', 'Region', []],
        ['Year', 'table', 'Data', 'Year', []],
      ]),
    );
    const before = await OoxmlPackage.open(await slicerWorkbook());
    const { pkg } = await save(ctx);
    await expectConsistent(pkg);
    for (const path of [
      'xl/pivotTables/pivotTable1.xml',
      'xl/pivotCache/pivotCacheDefinition1.xml',
      'xl/pivotCache/pivotCacheRecords1.xml',
      'xl/tables/table1.xml',
      'xl/slicers/slicer1.xml',
      'xl/slicers/slicer2.xml',
    ]) {
      expect(await pkg.text(path), path).toBe(await before.text(path));
    }
    // ExcelJS numbers sheets afresh; the pivot slicer's address follows.
    const book = (await pkg.text('xl/workbook.xml')) ?? '';
    const pivotId = /sheetId="(\d+)"/.exec(/<sheet [^>]*name="Pivot"[^>]*>/.exec(book)?.[0] ?? '')?.[1];
    expect(await pkg.text('xl/slicerCaches/slicerCache1.xml')).toContain(`tabId="${pivotId}"`);
    expect(book).toContain('{BBE1A952-AA13-448e-AADC-164F8A28A991}');
    expect(book).toContain('{46BE6895-7355-4a93-B00E-2C351335B9C9}');
    expect(book).toMatch(/<definedName name="Slicer_Region">#N\/A<\/definedName>/);
    const paths = pkg.paths();
    const dataSheet = (await pkg.text('xl/worksheets/sheet1.xml')) ?? '';
    const pivotSheet = (await pkg.text('xl/worksheets/sheet2.xml')) ?? '';
    expect(dataSheet).toContain('{3A4CF648-6AED-40f4-86FF-DC5316D8AED3}');
    expect(pivotSheet).toContain('{A8765BA9-456A-4dab-B4F3-ACF838C121DE}');
    const ids = [...pivotSheet.matchAll(/<x14:slicer r:id="([^"]+)"/g)].map(m => m[1]);
    const rels = await pkg.rels('xl/worksheets/sheet2.xml');
    expect(rels.get(ids[0])?.target).toContain('slicers/slicer1.xml');
    expect(paths.some(p => /drawing.*\.xml$/.test(p) && !p.endsWith('.rels'))).toBe(true);
    await new ExcelJS.Workbook().xlsx.load(new Uint8Array((await save(ctx)).bytes) as never);
    // Reopens: both slicers still there.
    const again = await xlsxToWorkbook((await save(ctx)).bytes, { id: 'wb2', name: 's.xlsx' });
    expect(Object.keys(again.preserved!.slicers!.sheetSlicers).sort()).toEqual(['Data', 'Pivot']);
  });

  it('draws slicers at their anchors, leaving them out of the pictures it saves', async () => {
    const ctx = await open();
    const drawings = readResource<Record<string, UniverDrawingsForSheet>>(ctx.workbook, RESOURCE_DRAWINGS)!;
    const ids = Object.values(drawings).flatMap(d => d.order);
    expect(ids).toEqual(expect.arrayContaining(['slicer-Region', 'slicer-Year']));
    const image = Object.values(drawings)
      .flatMap(d => Object.values(d.data))
      .find(i => i.drawingId === 'slicer-Region')!;
    expect(image.sheetTransform.from.column).toBe(3);
    expect(decodeURIComponent(image.source)).toContain('North');
    const { pkg } = await save(ctx);
    expect(pkg.paths().filter(p => /xl\/media/.test(p))).toEqual([]);
  });

  it('filters a pivot from its slicer and writes both states', async () => {
    const ctx = await open();
    ctx.slicers.click('Region', 'North', false);
    expect(ctx.grid.sheets['Pivot'].slice(2, 6).map(r => r.slice(0, 2))).toEqual([
      ['Row Labels', 'Sum of Qty'],
      ['North', 15],
      ['Grand Total', 15],
      [null, null],
    ]);
    ctx.slicers.click('Region', 'South', true);
    expect(ctx.grid.sheets['Pivot'][4]).toEqual(['South', 25]);
    expect(ctx.calls.at(-1)).toBe('update Region North,South');
    const { pkg } = await save(ctx);
    await expectConsistent(pkg);
    const slicerXml = (await pkg.text('xl/slicerCaches/slicerCache1.xml')) ?? '';
    expect(slicerXml).toContain('<i x="2"/>');
    expect(slicerXml).toContain('<i x="0" s="1"/>');
    const pivotXml = (await pkg.text('xl/pivotTables/pivotTable1.xml')) ?? '';
    const cache = parsePivotCache((await pkg.text('xl/pivotCache/pivotCacheDefinition1.xml')) ?? '', 'c');
    expect(parsePivotTable(pivotXml, 'p', cache).config.hidden).toEqual({ Region: ['East'] });
    expect((await pkg.text('xl/pivotCache/pivotCacheDefinition1.xml')) ?? '').toContain('refreshOnLoad="1"');
    expect(cache.pivotCacheId).toBe('77');
    ctx.slicers.clearFilter('Region');
    expect(ctx.grid.sheets['Pivot'][3][0]).toBe('East');
  });

  it('leaves the pivot and the slicer as they were when the pivot would grow over other cells', async () => {
    const ctx = await open();
    ctx.slicers.click('Region', 'North', false);
    const before = ctx.grid.sheets['Pivot'].map(r => [...r]);
    ctx.grid.sheets['Pivot'][5] = ['keep me'];
    ctx.slicers.click('Region', 'South', true);
    expect(ctx.slicers.notice()).toContain('A6');
    expect(ctx.grid.sheets['Pivot'][5]).toEqual(['keep me']);
    expect(ctx.grid.sheets['Pivot'].slice(2, 5)).toEqual(before.slice(2, 5));
    expect(ctx.slicers.entries().find(e => e.name === 'Region')!.excluded).toEqual(['East', 'South']);
  });

  it('filters a table from its slicer, hiding rows and writing the filter', async () => {
    const ctx = await open();
    ctx.slicers.click('Year', '2025', false);
    expect([...ctx.grid.hiddenRows.get('Data')!].sort()).toEqual([1, 2]);
    const { pkg } = await save(ctx);
    const table = (await pkg.text('xl/tables/table1.xml')) ?? '';
    expect(table).toContain('<filterColumn colId="1"><filters><filter val="2025"/></filters></filterColumn>');
    const sheet = (await pkg.text('xl/worksheets/sheet1.xml')) ?? '';
    expect(sheet).toMatch(/<row r="2"[^>]*hidden="1"/);
    ctx.slicers.clearFilter('Year');
    expect(ctx.grid.hiddenRows.get('Data')!.size).toBe(0);
  });

  describe('in a table with a filter of its own', () => {
    const CUSTOM = '<filterColumn colId="2"><customFilters><customFilter operator="greaterThan" val="10"/></customFilters></filterColumn>';
    const hidden = (ctx: Awaited<ReturnType<typeof open>>) => [...ctx.grid.hiddenRows.get('Data')!].sort();
    const filterColumns = async (ctx: Awaited<ReturnType<typeof open>>) => {
      const xml = (await (await save(ctx)).pkg.text('xl/tables/table1.xml')) ?? '';
      return /<autoFilter [^>]*?(?:\/>|>(.*)<\/autoFilter>)/.exec(xml)?.[1] ?? '';
    };

    it.each([
      ['a condition', CUSTOM],
      ['chosen dates', '<filterColumn colId="2"><filters><dateGroupItem year="2024" dateTimeGrouping="year"/></filters></filterColumn>'],
      ['formatted values', '<filterColumn colId="2"><filters><filter val="$25"/><filter val="$15"/></filters></filterColumn>'],
    ])('keeps the rows %s hides hidden, and keeps that filter in the file', async (_name, column) => {
      const ctx = await open({ filterColumns: column, hidden: [1, 4] });
      ctx.slicers.click('Year', '2025', false);
      expect(hidden(ctx)).toEqual([1, 2, 4]);
      expect(await filterColumns(ctx)).toBe(`<filterColumn colId="1"><filters><filter val="2025"/></filters></filterColumn>${column}`);
      ctx.slicers.clearFilter('Year');
      expect(hidden(ctx)).toEqual([1, 4]);
      expect(await filterColumns(ctx)).toBe(column);
    });

    it('works out the rows a list of values hides, also where a slicer hid them too', async () => {
      const column = '<filterColumn colId="0"><filters><filter val="North"/></filters></filterColumn>';
      const year = '<filterColumn colId="1"><filters><filter val="2024"/></filters></filterColumn>';
      const ctx = await open({ filterColumns: column + year, hidden: [2, 3, 4] });
      ctx.slicers.clearFilter('Year');
      expect(hidden(ctx)).toEqual([2, 3]);
      expect(await filterColumns(ctx)).toBe(column);
    });

    it("takes over a column's filter with a slicer added on it", async () => {
      const column = '<filterColumn colId="0"><filters><filter val="North"/></filters></filterColumn>';
      const ctx = await open({ filterColumns: column + CUSTOM, hidden: [1, 2, 3, 4] });
      const added = ctx.slicers.add('xl/tables/table1.xml', 'Region')!;
      expect(added.excluded).toEqual(['East', 'South']);
      ctx.slicers.clearFilter(added.name);
      // South and East show again; the North rows are the condition's.
      expect(hidden(ctx)).toEqual([1, 4]);
      expect(await filterColumns(ctx)).toBe(CUSTOM);
    });

    const YEAR = '<filterColumn colId="1"><customFilters><customFilter operator="greaterThan" val="2024"/></customFilters></filterColumn>';

    it('replaces a condition on its own column when an item is chosen', async () => {
      const ctx = await open({ filterColumns: YEAR, hidden: [1, 2] });
      ctx.slicers.click('Year', '2024', false);
      expect(hidden(ctx)).toEqual([3, 4]);
      expect(await filterColumns(ctx)).toBe('<filterColumn colId="1"><filters><filter val="2024"/></filters></filterColumn>');
    });

    it('shows the rows a replaced condition may have hidden when another one is left', async () => {
      const ctx = await open({ filterColumns: YEAR + CUSTOM, hidden: [1, 2, 4] });
      ctx.slicers.click('Year', '2024', false);
      // Row 2 passes both filters. Row 1 fails the one on Qty, which cannot be worked out here.
      expect(hidden(ctx)).toEqual([3, 4]);
      ctx.slicers.clearFilter('Year');
      expect(hidden(ctx)).toEqual([]);
      expect(await filterColumns(ctx)).toBe(CUSTOM);
    });

    it('still hides what a list of values leaves out when a slicer replaces a condition', async () => {
      const region = '<filterColumn colId="0"><filters><filter val="North"/></filters></filterColumn>';
      const ctx = await open({ filterColumns: region + YEAR + CUSTOM, hidden: [1, 2, 3, 4] });
      ctx.slicers.click('Year', '2024', false);
      expect(hidden(ctx)).toEqual([2, 3, 4]);
    });

    it('keeps a condition nobody replaced when the slicer on its column is removed', async () => {
      const ctx = await open({ filterColumns: YEAR, hidden: [1, 2] });
      ctx.slicers.remove('Year');
      expect(hidden(ctx)).toEqual([1, 2]);
      expect(await filterColumns(ctx)).toBe(YEAR);
    });
  });

  it("leaves no filter behind when a table's slicer is removed", async () => {
    const ctx = await open({
      filterColumns: '<filterColumn colId="1"><filters><filter val="2024"/></filters></filterColumn>',
      hidden: [3, 4],
    });
    ctx.slicers.remove('Year');
    expect(ctx.grid.hiddenRows.get('Data')!.size).toBe(0);
    expect((await (await save(ctx)).pkg.text('xl/tables/table1.xml')) ?? '').not.toContain('filterColumn');
  });

  it("filters the table's own sheet from a slicer on another one", async () => {
    const ctx = await open({ slicersOn: { Pivot: ['xl/slicers/slicer1.xml', 'xl/slicers/slicer2.xml'] } });
    const year = ctx.slicers.entries().find(e => e.name === 'Year')!;
    expect(year.sheet).toBe('Pivot');
    expect(ctx.slicers.labels(year)).toEqual(['2024', '2025']);
    ctx.slicers.click('Year', '2025', false);
    expect([...ctx.grid.hiddenRows.get('Data')!].sort()).toEqual([1, 2]);
    expect(ctx.grid.hiddenRows.has('Pivot')).toBe(false);
  });

  it('reads back a filter a table already has', async () => {
    const first = await open();
    first.slicers.click('Year', '2024', false);
    const { bytes } = await save(first);
    const { workbook, preserved } = await xlsxToWorkbook(bytes, { id: 'x', name: 's.xlsx' });
    const grid = new FakeSheetGrid({ Data: SOURCE_ROWS.map(r => [...r]), Pivot: [] });
    const pivots = new PivotWorkspace(preserved!);
    pivots.attach(grid);
    const slicers = new SlicerWorkspace(preserved!, pivots);
    slicers.attach(grid, null);
    expect(slicers.entries().find(e => e.name === 'Year')?.excluded).toEqual(['2025']);
    expect(workbook.sheetOrder).toHaveLength(2);
  });

  it('adds a pivot-backed and a table-backed slicer, with all their parts', async () => {
    const ctx = await open();
    expect(ctx.slicers.targets().map(t => t.label)).toEqual(['Pivot: Sales', 'Table: SalesTable']);
    const pivotSlicer = ctx.slicers.add('xl/pivotTables/pivotTable1.xml', 'Year');
    const tableSlicer = ctx.slicers.add('xl/tables/table1.xml', 'Region');
    expect(pivotSlicer?.cacheName).toBe('Slicer_Year1');
    expect(tableSlicer?.name).toBe('Region 1');
    expect(ctx.calls).toEqual(['add Year 1', 'add Region 1']);
    const { pkg } = await save(ctx);
    await expectConsistent(pkg);
    const book = (await pkg.text('xl/workbook.xml')) ?? '';
    expect(book).toContain('<definedName name="Slicer_Year1">#N/A</definedName>');
    expect(book).toContain('<definedName name="Slicer_Region1">#N/A</definedName>');
    const pivotSlicerXml = (await pkg.text('xl/slicerCaches/slicerCache3.xml')) ?? '';
    expect(pivotSlicerXml).toContain('sourceName="Year"');
    expect(pivotSlicerXml).toContain('pivotCacheId="77"');
    const tableSlicerXml = (await pkg.text('xl/slicerCaches/slicerCache4.xml')) ?? '';
    expect(tableSlicerXml).toContain('tableId="5"');
    expect(tableSlicerXml).toContain('column="1"');
    const drawings = await Promise.all(
      pkg
        .paths()
        .filter(p => /^xl\/drawings\/[^/]+\.xml$/.test(p))
        .map(p => pkg.text(p)),
    );
    const frames = drawings.join('');
    expect(frames).toContain('name="Year 1"');
    expect(frames).toContain('Requires="sle15"');
    expect(frames).toContain('mc:Fallback');
    // A pivot field a slicer filters needs an item list even off the axes.
    const pivotXml = (await pkg.text('xl/pivotTables/pivotTable1.xml')) ?? '';
    expect(parseXml(pivotXml).getElementsByTagName('pivotField')[1].getElementsByTagName('item').length).toBe(3);
    if (samplesDir && existsSync(samplesDir)) writeFileSync(join(samplesDir, 'objects-out.xlsx'), (await save(ctx)).bytes);
  });

  it('removes a slicer from every place it is written', async () => {
    const ctx = await open();
    ctx.slicers.remove('Region');
    const { pkg } = await save(ctx);
    await expectConsistent(pkg);
    expect(pkg.has('xl/slicers/slicer1.xml')).toBe(false);
    expect(pkg.has('xl/slicerCaches/slicerCache1.xml')).toBe(false);
    const book = (await pkg.text('xl/workbook.xml')) ?? '';
    expect(book).not.toContain('Slicer_Region');
    expect(book).not.toContain('{BBE1A952-AA13-448e-AADC-164F8A28A991}');
    const drawings = await Promise.all(
      pkg
        .paths()
        .filter(p => /^xl\/drawings\/[^/]+\.xml$/.test(p))
        .map(p => pkg.text(p)),
    );
    expect(drawings.join('')).not.toContain('name="Region"');
    expect(ctx.calls).toEqual(['remove Region']);
  });

  it('changes a pivot, offers a refresh when the source moves, and asks before overwriting', async () => {
    const ctx = await open();
    const id = ctx.pivots.entries()[0].id;
    const entry = ctx.pivots.entries()[0];
    expect(ctx.pivots.fieldsOf(entry)).toEqual(['Region', 'Year', 'Qty']);
    ctx.grid.sheets['Pivot'][9] = ['keep me'];
    expect(ctx.pivots.apply(id, { ...entry.config, columns: ['Year'] })).toEqual({ kind: 'ok' });
    expect(ctx.grid.sheets['Pivot'][2].slice(0, 2)).toEqual(['Sum of Qty', 'Column Labels']);
    expect(ctx.grid.sheets['Pivot'][3]).toEqual(['Row Labels', '2024', '2025', 'Grand Total']);
    expect(ctx.pivots.entries()[0].location.range.endColumn).toBe(3);

    ctx.grid.sheets['Pivot'][5][5] = 'neighbour';
    const wider = {
      ...ctx.pivots.entries()[0].config,
      rows: ['Region', 'Year'],
      columns: [],
      values: [
        { field: 'Qty', aggregate: 'sum' as const },
        { field: 'Qty', aggregate: 'max' as const },
        { field: 'Qty', aggregate: 'min' as const },
        { field: 'Qty', aggregate: 'count' as const },
        { field: 'Qty', aggregate: 'average' as const },
      ],
    };
    expect(ctx.pivots.apply(id, wider)).toEqual({ kind: 'conflict', where: expect.stringMatching(/^F6/) });
    expect(ctx.pivots.apply(id, wider, { force: true })).toEqual({ kind: 'ok' });

    expect(ctx.pivots.sourceChanged()).toBe(false);
    ctx.grid.sheets['Data'][1][2] = 100;
    ctx.grid.changed();
    expect(ctx.pivots.sourceChanged()).toBe(true);
    ctx.pivots.refreshAll();
    expect(ctx.pivots.sourceChanged()).toBe(false);
  });

  it('refuses to lay a pivot over its own source', async () => {
    const ctx = await open();
    const made = ctx.pivots.create(
      { sheet: 'Data', range: { startRow: 0, startColumn: 0, endRow: 4, endColumn: 2 } },
      { sheet: 'Data', row: 2, column: 1 },
    );
    if ('error' in made) throw new Error(made.error);
    expect(ctx.pivots.apply(made.entry.id, { ...made.entry.config, rows: ['Region'] })).toMatchObject({
      kind: 'error',
      message: expect.stringContaining('own source'),
    });
  });

  it('creates a new pivot with every part, and removes one', async () => {
    const ctx = await open();
    const made = ctx.pivots.create(
      { sheet: 'Data', range: { startRow: 0, startColumn: 0, endRow: 4, endColumn: 2 } },
      { sheet: 'Pivot', row: 10, column: 0 },
    );
    if ('error' in made) throw new Error(made.error);
    expect(made.entry.name).toBe('PivotTable1');
    expect(ctx.pivots.apply(made.entry.id, { ...made.entry.config, rows: ['Year'], values: [{ field: 'Qty', aggregate: 'sum' }] })).toEqual(
      { kind: 'ok' },
    );
    expect(ctx.grid.sheets['Pivot'][11]).toEqual(['2024', 35]);
    const { pkg, bytes } = await save(ctx);
    await expectConsistent(pkg);
    const book = (await pkg.text('xl/workbook.xml')) ?? '';
    expect(book.match(/<pivotCache /g)).toHaveLength(2);
    expect(pkg.has('xl/pivotTables/pivotTable2.xml')).toBe(true);
    const records = (await pkg.text('xl/pivotCache/pivotCacheRecords2.xml')) ?? '';
    expect(records).toContain('count="4"');
    if (samplesDir && existsSync(samplesDir)) writeFileSync(join(samplesDir, 'pivot-out.xlsx'), bytes);
    const again = await xlsxToWorkbook(bytes, { id: 'x', name: 's.xlsx' });
    expect(again.preserved!.bySheet['Pivot'].pivotTables).toHaveLength(2);

    ctx.pivots.remove(made.entry.id);
    expect(ctx.grid.sheets['Pivot'][11]).toEqual([null, null]);
    const after = await save(ctx);
    await expectConsistent(after.pkg);
    expect(after.pkg.has('xl/pivotTables/pivotTable2.xml')).toBe(false);
    expect(((await after.pkg.text('xl/workbook.xml')) ?? '').match(/<pivotCache /g)).toHaveLength(1);
  });

  it('removes the records of a pivot whose file names them from the package root', async () => {
    const ctx = await open();
    const records = 'xl/pivotCache/pivotCacheRecords1.xml';
    const [link] = ctx.preserved.rels['xl/pivotCache/pivotCacheDefinition1.xml'];
    link.target = `/${records}`;
    expect(Object.keys(ctx.preserved.parts)).toContain(records);
    ctx.pivots.remove(ctx.pivots.entries()[0].id);
    expect(Object.keys(ctx.preserved.parts)).not.toContain(records);
  });

  it('keeps the records of a removed pivot while another cache uses them', async () => {
    const ctx = await open();
    const records = 'xl/pivotCache/pivotCacheRecords1.xml';
    const other = 'xl/pivotCache/pivotCacheDefinition9.xml';
    const [link] = ctx.preserved.rels['xl/pivotCache/pivotCacheDefinition1.xml'];
    ctx.preserved.pivotCaches.push({ cacheId: '99', path: other });
    ctx.preserved.rels[other] = [{ ...link, target: `/${records}` }];
    ctx.pivots.remove(ctx.pivots.entries()[0].id);
    expect(Object.keys(ctx.preserved.parts)).toContain(records);
  });

  it('leaves a new pivot without fields out of the file, says so, and writes it once it has some', async () => {
    const ctx = await open();
    const made = ctx.pivots.create(
      { sheet: 'Data', range: { startRow: 0, startColumn: 0, endRow: 4, endColumn: 2 } },
      { sheet: 'Pivot', row: 10, column: 0 },
    );
    if ('error' in made) throw new Error(made.error);
    // Nor can a slicer be put on it yet.
    expect(ctx.slicers.targets().map(t => t.label)).toEqual(['Pivot: Sales', 'Table: SalesTable']);
    const first = await save(ctx);
    await expectConsistent(first.pkg);
    expect(first.pkg.paths().filter(p => /pivotTable2|pivotCacheDefinition2/.test(p))).toEqual([]);
    expect(((await first.pkg.text('xl/workbook.xml')) ?? '').match(/<pivotCache /g)).toHaveLength(1);
    expect(first.report.dropped).toEqual([{ feature: 'New pivot tables with no fields chosen', where: 'Pivot', count: 1 }]);

    ctx.pivots.apply(made.entry.id, { ...made.entry.config, rows: ['Year'], values: [{ field: 'Qty', aggregate: 'sum' }] });
    const second = await save(ctx);
    await expectConsistent(second.pkg);
    expect(second.pkg.has('xl/pivotTables/pivotTable2.xml')).toBe(true);
    expect(second.report.dropped).toEqual([]);
    expect(ctx.slicers.targets().map(t => t.label)).toContain(`Pivot: ${made.entry.name}`);
  });

  it('refuses a source without proper headers', async () => {
    const ctx = await open();
    ctx.grid.sheets['Data'][0][1] = null;
    const made = ctx.pivots.create(
      { sheet: 'Data', range: { startRow: 0, startColumn: 0, endRow: 4, endColumn: 2 } },
      { sheet: 'Pivot', row: 10, column: 0 },
    );
    expect(made).toEqual({ error: expect.stringContaining('needs a name') });
  });
});

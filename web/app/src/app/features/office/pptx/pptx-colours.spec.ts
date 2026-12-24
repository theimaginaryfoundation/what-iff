import PptxGenJS from 'pptxgenjs';
import { parse } from 'pptxtojson';
import { describe, expect, it } from 'vitest';

import { OoxmlPackage } from '../shared/ooxml';
import { fillCss } from '../slides/slide-canvas.component';
import { ShapeElement, TableElement } from './deck-model';
import { pptxToDeck } from './pptx-import';

const PPTX = 'application/vnd.openxmlformats-officedocument.presentationml.presentation';

/** A slide with a table cell and a gradient shape, whose colour is written as `value` in the file. */
async function deckWithColour(value: string) {
  const pptx = new PptxGenJS();
  const slide = pptx.addSlide();
  slide.addTable([[{ text: 'Cell', options: { fill: { color: 'ABCDEF' } } }]], { x: 1, y: 1, w: 3 });
  slide.addShape(pptx.ShapeType.rect, { x: 1, y: 3, w: 3, h: 1, fill: { color: '123456' } });
  const pkg = await OoxmlPackage.open((await pptx.write({ outputType: 'arraybuffer' })) as ArrayBuffer);
  const path = 'ppt/slides/slide1.xml';
  const xml = (await pkg.text(path))!
    .replace(/ABCDEF/g, value)
    .replace(
      /<a:solidFill><a:srgbClr val="123456"\s*(?:\/>|><\/a:srgbClr>)<\/a:solidFill>/,
      `<a:gradFill><a:gsLst><a:gs pos="0"><a:srgbClr val="${value}"/></a:gs><a:gs pos="100000"><a:srgbClr val="FFFFFF"/></a:gs></a:gsLst><a:lin ang="0"/></a:gradFill>`,
    );
  pkg.put(path, xml);
  const { deck } = await pptxToDeck(await pkg.save(PPTX), { id: 'd', name: 'd' }, parse);
  const elements = deck.slides[0].elements;
  const table = elements.find((e): e is TableElement => e.kind === 'table')!;
  const shape = elements.find((e): e is ShapeElement => e.kind === 'shape')!;
  return { cell: fillCss(table.rows[0][0].fill), shape: fillCss(shape.fill) };
}

describe('colours read from a .pptx', () => {
  it('fill a table cell and a gradient', async () => {
    const { cell, shape } = await deckWithColour('00FF00');
    expect(cell).toBe('#00FF00');
    expect(shape).toContain('linear-gradient(');
    expect(shape).toContain('#00FF00 0%');
  });

  it('are left out when they are not a plain colour', async () => {
    const { cell, shape } = await deckWithColour('fff 0%), url(//other.test/x), linear-gradient(#000');
    expect(cell).not.toContain('url(');
    expect(shape).not.toContain('url(');
  });
});

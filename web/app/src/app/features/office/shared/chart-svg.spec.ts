import { ChartData, chartSvg, chartSvgDataUrl } from './chart-svg';

const series = [
  { name: 'North', labels: ['Q1', 'Q2', 'Q3'], values: [3, 5, 2] },
  { name: 'South', labels: ['Q1', 'Q2', 'Q3'], values: [1, 4, 6] },
];
const opts = { width: 400, height: 300 };

function chart(type: ChartData['type'], extra: Partial<ChartData> = {}): ChartData {
  return { type, series, colors: ['#112233', '#445566'], ...extra };
}

describe('chartSvg', () => {
  it.each(['bar', 'line', 'pie', 'doughnut', 'area', 'scatter', 'radar', 'bubble'] as const)(
    'draws a %s chart in the requested size and in well-formed XML',
    type => {
      const svg = chartSvg(chart(type), opts);
      const doc = new DOMParser().parseFromString(svg, 'image/svg+xml');
      expect(doc.querySelector('parsererror')).toBeNull();
      expect(doc.documentElement.getAttribute('width')).toBe('400');
      expect(doc.documentElement.children.length).toBeGreaterThan(1);
    },
  );

  it('uses the chart colors for its series', () => {
    const svg = chartSvg(chart('bar'), opts);
    expect(svg).toContain('#112233');
    expect(svg).toContain('#445566');
  });

  it('escapes text taken from the workbook', () => {
    const svg = chartSvg(chart('bar', { title: '<script>a&b</script>' }), opts);
    expect(svg).not.toContain('<script>');
    expect(svg).toContain('&lt;script&gt;a&amp;b');
  });

  it('shows axis titles and a legend, and hides the legend when told to', () => {
    const svg = chartSvg(chart('bar', { categoryAxisTitle: 'Quarter', valueAxisTitle: 'Units' }), opts);
    for (const text of ['Quarter', 'Units', 'North', 'South']) expect(svg).toContain(text);
    expect(chartSvg(chart('bar', { legend: false }), opts)).not.toContain('>South<');
  });

  const parsed = (data: ChartData) => new DOMParser().parseFromString(chartSvg(data, opts), 'image/svg+xml');
  const of = (type: ChartData['type'], values: number[][], extra: Partial<ChartData> = {}): ChartData => ({
    type,
    series: values.map((v, i) => ({ name: `S${i}`, labels: v.map((_, n) => String(n + 1)), values: v })),
    colors: ['#112233', '#445566'],
    ...extra,
  });
  const num = (el: Element, name: string) => Number(el.getAttribute(name));

  it.each([
    ['pie', [5]],
    ['doughnut', [5]],
    ['pie', [0, 5, 0]],
    ['pie', [1e9, 1]],
  ] as const)('draws the only slice of a %s chart as a whole ring: %j', (type, values) => {
    const slice = [...parsed(of(type, [[...values]])).querySelectorAll('path')][values.indexOf(Math.max(...values) as never)];
    // Two half turns each way round, since an arc that ends where it starts is not drawn.
    expect(slice.getAttribute('d')!.match(/a/gi)).toHaveLength(type === 'doughnut' ? 4 : 2);
  });

  describe('with negative values', () => {
    /** The line the values are measured from. */
    const zeroLine = (doc: Document) => [...doc.querySelectorAll('line[stroke="#808080"]')];

    it('draws columns below the zero line and labels the axis down to them', () => {
      const doc = parsed(of('bar', [[10, -5]]));
      const [up, down] = [...doc.querySelectorAll('rect')];
      const zero = num(zeroLine(doc)[1], 'y1');
      expect(num(up, 'y') + num(up, 'height')).toBeCloseTo(zero, 1);
      expect(num(down, 'y')).toBeCloseTo(zero, 1);
      expect(num(up, 'height')).toBeCloseTo(2 * num(down, 'height'), 1);
      expect([...doc.querySelectorAll('text')].map(t => t.textContent)).toEqual(expect.arrayContaining(['-5', '0', '10']));
    });

    it('draws horizontal bars to the left of the zero line, in a chart of losses only', () => {
      const doc = parsed(of('bar', [[-5, -3]], { barDirection: 'bar' }));
      const bars = [...doc.querySelectorAll('rect')];
      const zero = num(zeroLine(doc)[0], 'x1');
      for (const bar of bars) {
        expect(num(bar, 'width')).toBeGreaterThan(0);
        expect(num(bar, 'x') + num(bar, 'width')).toBeCloseTo(zero, 1);
      }
    });

    it('stacks losses and gains apart from each other', () => {
      const doc = parsed(of('bar', [[4], [-2], [6], [-3]], { grouping: 'stacked', legend: false }));
      const [a, b, c, d] = [...doc.querySelectorAll('rect')];
      const zero = num(zeroLine(doc)[1], 'y1');
      expect(num(a, 'y') + num(a, 'height')).toBeCloseTo(zero, 1);
      expect(num(c, 'y') + num(c, 'height')).toBeCloseTo(num(a, 'y'), 1);
      expect(num(b, 'y')).toBeCloseTo(zero, 1);
      expect(num(d, 'y')).toBeCloseTo(num(b, 'y') + num(b, 'height'), 1);
    });

    it.each(['line', 'area', 'scatter'] as const)('puts the points of a %s chart on both sides of zero, inside the plot', type => {
      const doc = parsed(of(type, [[4, -4]]));
      const [up, down] = [...doc.querySelectorAll('circle')].map(c => num(c, 'cy'));
      const zero = num(zeroLine(doc)[1], 'y1');
      expect(up).toBeLessThan(zero);
      expect(down).toBeGreaterThan(zero);
      expect(down).toBeLessThanOrEqual(num(zeroLine(doc)[0], 'y2'));
      if (type === 'area') expect(doc.querySelector('path')!.getAttribute('d')).toContain(`,${zeroLine(doc)[1].getAttribute('y1')}Z`);
    });
  });

  it.each(['line', 'scatter', 'radar'] as const)('draws a %s chart of more values than a call takes arguments', type => {
    const values = Array.from({ length: 200_000 }, (_, i) => i % 100);
    const labels = type === 'scatter' ? values.map(String) : [];
    const svg = chartSvg({ type, series: [{ name: 'S', labels, values }], colors: [] }, opts);
    expect(svg.endsWith('</svg>')).toBe(true);
  });

  it('survives a chart with no data', () => {
    const svg = chartSvg({ type: 'bar', series: [], colors: [] }, opts);
    expect(new DOMParser().parseFromString(svg, 'image/svg+xml').querySelector('parsererror')).toBeNull();
  });

  it('wraps the drawing in a data URL', () => {
    expect(chartSvgDataUrl(chart('line'), opts)).toMatch(/^data:image\/svg\+xml/);
  });
});

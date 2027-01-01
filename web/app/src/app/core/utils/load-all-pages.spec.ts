import { firstValueFrom, of, throwError } from 'rxjs';

import { loadAllPages } from './load-all-pages';

const rows = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => ({ id: `r-${from + i}` }));

describe('loadAllPages', () => {
  it('reads every page and emits the rows in order', async () => {
    const all = rows(0, 250);
    const fetchPage = vi.fn((page: number, limit: number) =>
      of({ results: all.slice((page - 1) * limit, page * limit), total_count: all.length, page }),
    );

    expect(await firstValueFrom(loadAllPages(fetchPage))).toEqual(all);
    expect(fetchPage.mock.calls).toEqual([
      [1, 100],
      [2, 100],
      [3, 100],
    ]);
  });

  it('keeps a row that shifted onto the next page once', async () => {
    const pages = [rows(0, 100), rows(99, 150)];
    const result = await firstValueFrom(loadAllPages(page => of({ results: pages[page - 1], total_count: 150, page })));
    expect(result).toEqual(rows(0, 150));
  });

  it('stops when a page adds nothing, whatever the total says', async () => {
    const fetchPage = vi.fn((page: number) => of({ results: page === 1 ? rows(0, 100) : [], total_count: 500, page }));
    expect(await firstValueFrom(loadAllPages(fetchPage))).toHaveLength(100);
    expect(fetchPage).toHaveBeenCalledTimes(2);
  });

  it('stops at the page limit, and says so, if the list never ends', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const fetchPage = vi.fn((page: number) => of({ results: rows(page * 100, page * 100 + 100), total_count: 1e9, page }));
    expect(await firstValueFrom(loadAllPages(fetchPage))).toHaveLength(2000);
    expect(warn).toHaveBeenCalledWith('Loaded 2000 of 1000000000 rows; the rest are left out');
    warn.mockRestore();
  });

  it('fails as a whole when a later page fails', async () => {
    const load = loadAllPages(page =>
      page === 1 ? of({ results: rows(0, 100), total_count: 150, page }) : throwError(() => new Error('offline')),
    );
    await expect(firstValueFrom(load)).rejects.toThrow('offline');
  });
});

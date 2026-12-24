import { Observable, concatMap, defer, of } from 'rxjs';

import { PaginatedResponse } from '../models/common.model';

/** The most rows one page of a list endpoint returns. */
const PAGE_SIZE = 100;
/** Keeps a list that never ends from being read forever; 2,000 rows is far more than these lists hold. */
const MAX_PAGES = 20;

/**
 * Reads every page of a list, one after another, and emits all the rows once. For lists the browser
 * searches or filters itself, where a row left on an unread page could not be found at all. A row
 * that moved to the next page while loading (something was added) is kept once. Any page failing
 * fails the whole load. A list longer than {@link MAX_PAGES} pages is cut there, with a warning in
 * the console.
 */
export function loadAllPages<T extends { id: string }>(
  fetchPage: (page: number, limit: number) => Observable<PaginatedResponse<T>>,
): Observable<T[]> {
  const readFrom = (page: number, byId: Map<string, T>): Observable<T[]> =>
    fetchPage(page, PAGE_SIZE).pipe(
      concatMap(({ results, total_count }) => {
        const before = byId.size;
        for (const row of results ?? []) byId.set(row.id, row);
        const complete = byId.size === before || byId.size >= (total_count ?? 0);
        if (!complete && page >= MAX_PAGES) console.warn(`Loaded ${byId.size} of ${total_count} rows; the rest are left out`);
        return complete || page >= MAX_PAGES ? of([...byId.values()]) : readFrom(page + 1, byId);
      }),
    );
  return defer(() => readFrom(1, new Map()));
}

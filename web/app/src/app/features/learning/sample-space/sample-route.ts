/** One call to the API, as the sample data sees it. */
export interface SampleCall {
  /** The `:name` parts of the route's path. */
  readonly params: Readonly<Record<string, string>>;
  readonly query: URLSearchParams;
  readonly body: Readonly<Record<string, unknown>>;
}

/** The body of the answer. `undefined` answers 204 with no body; throw a `SampleError` to refuse. */
export type SampleHandler = (call: SampleCall) => unknown;

/** A method and path, like `GET /chat/:id/context`, and what answers it. */
export type SampleRoute = readonly [route: string, handler: SampleHandler];

export class SampleError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export const notFound = (what: string): SampleError => new SampleError(404, `${what} not found`);

/** The item with this id, or a 404 the way the API answers. */
export function find<T extends { id: string }>(items: readonly T[], id: string, what: string): T {
  const item = items.find(i => i.id === id);
  if (!item) throw notFound(what);
  return item;
}

/** A page of a list, the way the API pages: `page` counts from 1. */
export function paged<T>(items: readonly T[], query: URLSearchParams): { results: T[]; total_count: number; page: number } {
  const page = Number(query.get('page')) || 1;
  const limit = Number(query.get('limit')) || items.length || 1;
  return { results: items.slice((page - 1) * limit, page * limit), total_count: items.length, page };
}

export function remove<T extends { id: string }>(items: T[], id: string): void {
  const index = items.findIndex(i => i.id === id);
  if (index >= 0) items.splice(index, 1);
}

const DAY_MS = 86_400_000;

/** A time in the past, so the samples never look old. */
export function ago(days: number, hours = 0, minutes = 0): string {
  return new Date(Date.now() - days * DAY_MS - hours * 3_600_000 - minutes * 60_000).toISOString();
}

export function ahead(days: number, hours = 0): string {
  return ago(-days, -hours);
}

import { isDevMode } from '@angular/core';

import { SAMPLE_ROUTES } from './routes';
import { SampleCall, SampleError, SampleHandler } from './sample-route';

interface Compiled {
  readonly method: string;
  readonly path: RegExp;
  readonly handler: SampleHandler;
}

const routes: readonly Compiled[] = SAMPLE_ROUTES.map(([route, handler]) => {
  const [method, path] = route.split(' ');
  return { method, path: new RegExp(`^${path.replace(/:(\w+)/g, '(?<$1>[^/]+)')}/?$`), handler };
});

/** Answers one API call. The data lives in memory, so a reload puts every sample back. */
export function answer(method: string, pathWithQuery: string, body: unknown): { status: number; body: unknown } {
  const [path, search = ''] = pathWithQuery.split('?');
  for (const route of routes) {
    const match = route.method === method ? route.path.exec(path) : null;
    if (!match) continue;
    const call: SampleCall = {
      params: Object.fromEntries(Object.entries(match.groups ?? {}).map(([k, v]) => [k, decodeURIComponent(v)])),
      query: new URLSearchParams(search),
      body: received(body) as Record<string, unknown>,
    };
    try {
      const result = route.handler(call);
      // A copy, as from a server: the screens must not hold on to the samples themselves.
      return result === undefined ? { status: 204, body: null } : { status: 200, body: copy(result) };
    } catch (error) {
      if (error instanceof SampleError) return refusal(error.status, error.message);
      throw error;
    }
  }
  if (isDevMode()) console.warn(`Sample space: no answer for ${method} ${path}`);
  return method === 'GET'
    ? refusal(404, 'Not part of the sample space.')
    : refusal(409, 'This is the sample space, so that part is switched off. It works in your own account.');
}

/** JSON as it would arrive: a copy, and without the fields left `undefined`. Forms and files stay as they are. */
function received(body: unknown): unknown {
  return body instanceof FormData || body instanceof Blob ? body : JSON.parse(JSON.stringify(body ?? {}));
}

function copy(value: unknown): unknown {
  return value instanceof Blob || value instanceof ArrayBuffer ? value : structuredClone(value);
}

function refusal(status: number, message: string): { status: number; body: unknown } {
  return { status, body: { error: message, message } };
}

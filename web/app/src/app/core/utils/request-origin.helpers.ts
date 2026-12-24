import { environment } from '../../../environments/environment';

/**
 * Whether a request goes to this app's API. Only those carry the session token: a URL can come from
 * a message, a file or a connector, and the token must not follow it to another host. Parsed origins
 * are compared, so neither a longer host name that starts like the API's nor a `//host` URL passes.
 */
export function isApiUrl(url: string): boolean {
  const origin = originOf(url);
  return origin !== null && origin === originOf(environment.apiUrl);
}

/** Whether a URL is served by this app: its API, the page's own origin, or data already in the page. */
export function isOwnUrl(url: string): boolean {
  if (/^\s*(?:data|blob):/i.test(url)) return true;
  return isApiUrl(url) || originOf(url) === window.location.origin;
}

/** The origin a URL resolves to from this page; null when it is not a URL. */
function originOf(url: string): string | null {
  try {
    return new URL(url, document.baseURI).origin;
  } catch {
    return null;
  }
}

import { MCPCustomHeaderInput } from '../../core/models/mcp-server.model';

/** The server's limits on a connector's custom headers (ADR 0x061). */
export const MAX_CUSTOM_HEADERS = 10;
export const MAX_CUSTOM_HEADER_VALUE_BYTES = 4096;

/**
 * Headers the connector sets itself, which the server refuses as custom headers. Mirrors
 * `reservedMCPHeaders` in internal/models/mcpserver_settings.go; change both together.
 */
const RESERVED_HEADERS = new Set([
  'authorization',
  'content-type',
  'accept',
  'content-length',
  'host',
  'mcp-session-id',
  'mcp-protocol-version',
  'last-event-id',
  'accept-encoding',
]);

const HEADER_NAME = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;

/**
 * One header row in the connector form. Saved values never reach the browser: a row loaded from
 * the connector has `savedName` and an empty value, which means "keep the saved value", but only
 * while its name still matches.
 */
export interface CustomHeaderRow {
  name: string;
  value: string;
  savedName?: string;
}

/** Rows for a connector's saved headers, which come back as names only. */
export function rowsFromSavedNames(names: string[] | undefined): CustomHeaderRow[] {
  return (names ?? []).map(name => ({ name, value: '', savedName: name }));
}

function keepsSavedValue(row: CustomHeaderRow): boolean {
  return row.value.trim() === '' && !!row.savedName && row.savedName.toLowerCase() === row.name.trim().toLowerCase();
}

/**
 * Why the rows can't be saved, or empty when they can. This mirrors the server's rules in
 * `ResolveMCPCustomHeaders` (internal/models/mcpserver_settings.go), which stays the authority:
 * change a limit, a reserved name or a character rule there and here together.
 */
export function customHeadersError(rows: CustomHeaderRow[]): string {
  if (rows.length > MAX_CUSTOM_HEADERS) return `At most ${MAX_CUSTOM_HEADERS} headers.`;
  const seen = new Set<string>();
  for (const row of rows) {
    const name = row.name.trim();
    if (name === '') return 'Every header needs a name.';
    if (!HEADER_NAME.test(name)) return `"${name}" isn't a valid header name (no spaces, colons, quotes or other separators).`;
    const lower = name.toLowerCase();
    if (RESERVED_HEADERS.has(lower)) {
      return lower === 'authorization'
        ? 'Authorization is set by the authentication token above.'
        : `${name} is set by the connector itself.`;
    }
    if (seen.has(lower)) return `${name} is listed twice.`;
    seen.add(lower);
    if (keepsSavedValue(row)) continue;
    const value = row.value.trim();
    if (value === '') return `${name} needs a value.`;
    if (new TextEncoder().encode(value).length > MAX_CUSTOM_HEADER_VALUE_BYTES) {
      return `${name} must be at most ${MAX_CUSTOM_HEADER_VALUE_BYTES} bytes.`;
    }
    if (/[\u0000-\u0008\u000a-\u001f\u007f]/.test(value)) return `${name} contains characters a header can't carry.`;
  }
  return '';
}

/**
 * The rows as the API takes them: a row keeping its saved value is sent without one. Call it only
 * when `customHeadersError(rows)` is empty; it doesn't validate, and the server refuses what's left.
 */
export function customHeadersPayload(rows: CustomHeaderRow[]): MCPCustomHeaderInput[] {
  return rows.map(row => (keepsSavedValue(row) ? { name: row.name.trim() } : { name: row.name.trim(), value: row.value.trim() }));
}

/**
 * Minimal RFC 4180 CSV reading and writing, for small user-edited files (spreadsheet exports).
 *
 * Parsing handles quoted fields with commas, doubled quotes and line breaks, CRLF or LF line
 * endings, and a leading UTF-8 byte order mark (Excel writes one). It does not guess other
 * delimiters: a file saved with semicolons comes back as one column per row.
 */

/** Splits CSV text into records of raw (untrimmed) fields. A trailing line break adds no record. */
export function parseCsv(text: string): string[][] {
  const source = text.startsWith('﻿') ? text.slice(1) : text;
  const records: string[][] = [];
  let record: string[] = [];
  let field = '';
  let inQuotes = false;
  let i = 0;

  const endField = () => {
    record.push(field);
    field = '';
  };
  const endRecord = () => {
    endField();
    records.push(record);
    record = [];
  };

  while (i < source.length) {
    const ch = source[i];
    if (inQuotes) {
      if (ch === '"') {
        if (source[i + 1] === '"') {
          field += '"';
          i += 2;
          continue;
        }
        inQuotes = false;
        i++;
        continue;
      }
      field += ch;
      i++;
      continue;
    }
    if (ch === '"' && field === '') {
      inQuotes = true;
      i++;
      continue;
    }
    if (ch === ',') {
      endField();
      i++;
      continue;
    }
    if (ch === '\r' || ch === '\n') {
      endRecord();
      i += ch === '\r' && source[i + 1] === '\n' ? 2 : 1;
      continue;
    }
    field += ch;
    i++;
  }

  // The last record, unless the text ended with a line break (or was empty).
  if (field !== '' || record.length > 0 || inQuotes) {
    endRecord();
  }
  return records;
}

/** Quotes a field when it holds a comma, quote or line break (or edge whitespace), doubling inner quotes. */
export function escapeCsvField(value: string): string {
  if (/[",\r\n]/.test(value) || value !== value.trim()) {
    return `"${value.replace(/"/g, '""')}"`;
  }
  return value;
}

/** Joins records into CSV text with CRLF line endings, as RFC 4180 and spreadsheets expect. */
export function toCsv(records: ReadonlyArray<ReadonlyArray<string>>): string {
  return records.map(record => record.map(escapeCsvField).join(',')).join('\r\n') + '\r\n';
}

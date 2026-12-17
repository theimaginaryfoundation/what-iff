import { escapeCsvField, parseCsv, toCsv } from './csv.helpers';

describe('csv.helpers', () => {
  describe('parseCsv', () => {
    it('splits plain records on commas and LF or CRLF line breaks', () => {
      expect(parseCsv('a,b,c\n1,2,3\r\n4,5,6')).toEqual([
        ['a', 'b', 'c'],
        ['1', '2', '3'],
        ['4', '5', '6'],
      ]);
    });

    it('does not add a record for a trailing line break', () => {
      expect(parseCsv('a,b\r\n1,2\r\n')).toEqual([
        ['a', 'b'],
        ['1', '2'],
      ]);
    });

    it('keeps commas, doubled quotes and line breaks inside quoted fields', () => {
      expect(parseCsv('content,level\n"Likes tea, not coffee",user\n"Said ""hi""\nthen left",thread\n')).toEqual([
        ['content', 'level'],
        ['Likes tea, not coffee', 'user'],
        ['Said "hi"\nthen left', 'thread'],
      ]);
    });

    it('keeps empty fields, including trailing ones', () => {
      expect(parseCsv('a,,c,\n')).toEqual([['a', '', 'c', '']]);
    });

    it('strips a leading UTF-8 byte order mark', () => {
      expect(parseCsv('﻿content\nx')).toEqual([['content'], ['x']]);
    });

    it('returns blank lines as single empty-field records', () => {
      expect(parseCsv('a\n\nb')).toEqual([['a'], [''], ['b']]);
    });

    it('returns nothing for empty text', () => {
      expect(parseCsv('')).toEqual([]);
    });

    it('closes an unterminated quoted field at the end of the text', () => {
      expect(parseCsv('"open')).toEqual([['open']]);
    });
  });

  describe('escapeCsvField / toCsv', () => {
    it('quotes only fields that need it', () => {
      expect(escapeCsvField('plain')).toBe('plain');
      expect(escapeCsvField('a, b')).toBe('"a, b"');
      expect(escapeCsvField('say "hi"')).toBe('"say ""hi"""');
      expect(escapeCsvField('two\nlines')).toBe('"two\nlines"');
      expect(escapeCsvField(' padded ')).toBe('" padded "');
    });

    it('round-trips through parseCsv', () => {
      const records = [
        ['content', 'level'],
        ['Likes tea, not coffee', 'user'],
        ['Said "hi"\nthen left', ''],
      ];
      expect(parseCsv(toCsv(records))).toEqual(records);
    });

    it('ends every record with CRLF', () => {
      expect(toCsv([['a'], ['b']])).toBe('a\r\nb\r\n');
    });
  });
});

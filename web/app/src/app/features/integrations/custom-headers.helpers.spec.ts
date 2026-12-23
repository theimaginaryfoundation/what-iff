import { customHeadersError, customHeadersPayload, rowsFromSavedNames, MAX_CUSTOM_HEADERS } from './custom-headers.helpers';

describe('custom header helpers', () => {
  it('loads saved headers as names with an empty value that keeps the saved one', () => {
    const rows = rowsFromSavedNames(['X-Api-Key']);
    expect(rows).toEqual([{ name: 'X-Api-Key', value: '', savedName: 'X-Api-Key' }]);
    expect(customHeadersError(rows)).toBe('');
    expect(customHeadersPayload(rows)).toEqual([{ name: 'X-Api-Key' }]);
  });

  it('sends a typed value, and needs one once a saved header is renamed', () => {
    expect(customHeadersPayload([{ name: 'X-Api-Key', value: ' new ', savedName: 'X-Api-Key' }])).toEqual([
      { name: 'X-Api-Key', value: 'new' },
    ]);
    const renamed = [{ name: 'X-Key', value: '', savedName: 'X-Api-Key' }];
    expect(customHeadersError(renamed)).toBe('X-Key needs a value.');
  });

  it('applies the server rules', () => {
    expect(customHeadersError([{ name: '', value: 'v' }])).toContain('needs a name');
    expect(customHeadersError([{ name: 'X Api', value: 'v' }])).toContain('valid header name');
    expect(customHeadersError([{ name: 'authorization', value: 'v' }])).toContain('authentication token');
    expect(customHeadersError([{ name: 'Mcp-Session-Id', value: 'v' }])).toContain('set by the connector');
    expect(
      customHeadersError([
        { name: 'X-A', value: '1' },
        { name: 'x-a', value: '2' },
      ]),
    ).toContain('listed twice');
    expect(customHeadersError([{ name: 'X-A', value: ' ' }])).toBe('X-A needs a value.');
    expect(customHeadersError([{ name: 'X-A', value: 'a\nb' }])).toContain("can't carry");
    expect(customHeadersError([{ name: 'X-A', value: 'v'.repeat(4097) }])).toContain('4096 bytes');
    const tooMany = Array.from({ length: MAX_CUSTOM_HEADERS + 1 }, (_, i) => ({ name: `X-${i}`, value: 'v' }));
    expect(customHeadersError(tooMany)).toContain(`At most ${MAX_CUSTOM_HEADERS}`);
  });
});

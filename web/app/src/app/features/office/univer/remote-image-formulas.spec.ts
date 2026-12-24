import { describe, expect, it } from 'vitest';

import { labelRemoteImageFormulas } from './remote-image-formulas';

const ID = 'formula.mutation.set-image-formula-data';

/** The sources left once the listener has seen a mutation carrying `sources`. */
function after(sources: string[], id = ID): string[] {
  let listener: (command: { id: string; params?: object }) => void = () => undefined;
  labelRemoteImageFormulas({ beforeCommandExecuted: fn => (listener = fn) }, ID);
  const params = { imageFormulaData: sources.map(source => ({ source, row: 0, column: 0 })) };
  listener({ id, params });
  return params.imageFormulaData.map(image => image.source);
}

describe('labelRemoteImageFormulas', () => {
  it.each(['https://other.test/a.png?q=1', '//other.test/a.png', 'http:\\\\other.test/a.png'])('puts a label in place of %s', source => {
    const [shown] = after([source]);
    expect(shown).toMatch(/^data:image\/svg\+xml/);
    expect(decodeURIComponent(shown)).toContain('Image from other.test<');
  });

  it('leaves a picture in the page or on this site, and other commands, alone', () => {
    const own = ['data:image/png;base64,AAAA', `${location.origin}/a.png`];
    expect(after(own)).toEqual(own);
    expect(after(['https://other.test/a.png'], 'another.mutation')).toEqual(['https://other.test/a.png']);
  });

  it('takes a command without parameters', () => {
    labelRemoteImageFormulas({ beforeCommandExecuted: fn => fn({ id: ID }) }, ID);
  });
});

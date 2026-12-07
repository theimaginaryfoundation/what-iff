import { entitySegments, normalizeEntityName } from './entity.helpers';

describe('entitySegments', () => {
  it('splits text around [[links]] and tidies link names', () => {
    expect(entitySegments('Works with [[Dana  Lee]] on [[Project Orchard]].')).toEqual([
      { text: 'Works with ', link: false },
      { text: 'Dana Lee', link: true, name: 'Dana Lee' },
      { text: ' on ', link: false },
      { text: 'Project Orchard', link: true, name: 'Project Orchard' },
      { text: '.', link: false },
    ]);
  });

  it('shows a [[Name|shown text]] link by its shown text and follows it by name', () => {
    expect(entitySegments('Lunch with [[Dana Lee|Dana]].')).toEqual([
      { text: 'Lunch with ', link: false },
      { text: 'Dana', link: true, name: 'Dana Lee' },
      { text: '.', link: false },
    ]);
  });

  it('leaves text without links, and unclosed brackets, as plain text', () => {
    expect(entitySegments('Just [[text')).toEqual([{ text: 'Just [[text', link: false }]);
    expect(entitySegments('')).toEqual([]);
  });
});

describe('normalizeEntityName', () => {
  it('matches the server key normalization', () => {
    expect(normalizeEntityName('  Alex   RIVERA ')).toBe('alex rivera');
  });
});

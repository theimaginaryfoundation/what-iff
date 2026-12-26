import { slugifySkillName } from './ritual.model';

describe('ritual model helpers', () => {
  it('slugifies a display name', () => {
    expect(slugifySkillName('  PDF Forms! ')).toBe('pdf-forms');
  });
});

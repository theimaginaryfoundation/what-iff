import { formatGracePeriod } from './account-deletion.model';

describe('formatGracePeriod', () => {
  it('words each unit', () => {
    expect(formatGracePeriod(14 * 86400)).toBe('14 days');
    expect(formatGracePeriod(86400)).toBe('1 day');
    expect(formatGracePeriod(2 * 3600 + 5)).toBe('2 hours');
    expect(formatGracePeriod(180)).toBe('3 minutes');
    expect(formatGracePeriod(30)).toBe('30 seconds');
  });
});

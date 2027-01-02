import { defaultYear, isSoFar, yearOnOffer, yearToOpen } from './year-dates';

describe('year dates', () => {
  it('offers the year from 15 December to 31 January, and in January means the one that ended', () => {
    expect(yearOnOffer(new Date(2026, 11, 14, 23, 59))).toBeNull();
    expect(yearOnOffer(new Date(2026, 11, 15))).toBe(2026);
    expect(yearOnOffer(new Date(2027, 0, 1))).toBe(2026);
    expect(yearOnOffer(new Date(2027, 0, 31, 23, 59))).toBe(2026);
    expect(yearOnOffer(new Date(2027, 1, 1))).toBeNull();
  });

  it('opens the running year, except in January', () => {
    expect(defaultYear(new Date(2027, 0, 5))).toBe(2026);
    expect(defaultYear(new Date(2027, 1, 5))).toBe(2027);
  });

  it('never opens a year from before the account', () => {
    expect(yearToOpen(new Date(2027, 0, 20), '2027-01-10T12:00:00Z')).toBe(2027);
    expect(yearToOpen(new Date(2027, 0, 20), '2024-06-10T12:00:00Z')).toBe(2026);
    expect(yearToOpen(new Date(2027, 0, 20))).toBe(2026);
  });

  it('says "so far" only for the running year, before December', () => {
    expect(isSoFar(2026, new Date(2026, 10, 30))).toBe(true);
    expect(isSoFar(2026, new Date(2026, 11, 1))).toBe(false);
    expect(isSoFar(2025, new Date(2026, 5, 1))).toBe(false);
  });
});

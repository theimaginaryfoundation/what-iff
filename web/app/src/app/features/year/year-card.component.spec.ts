import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { AuthService } from '../../core/services/auth.service';
import { YearCardComponent } from './year-card.component';

describe('YearCardComponent', () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => vi.useRealTimers());

  function render(now: Date, joined = '2024-05-01T00:00:00Z') {
    vi.useFakeTimers({ now, toFake: ['Date'] });
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      imports: [YearCardComponent],
      providers: [provideRouter([]), { provide: AuthService, useValue: { currentUser: signal({ created_at: joined }) } }],
    });
    const fixture = TestBed.createComponent(YearCardComponent);
    fixture.detectChanges();
    return { fixture, card: () => (fixture.nativeElement as HTMLElement).querySelector('[data-testid="year-card"]') };
  }

  it('shows around New Year only, and links to the year', () => {
    expect(render(new Date(2026, 11, 14)).card()).toBeNull();
    expect(
      render(new Date(2026, 11, 15))
        .card()!
        .querySelector('a')!
        .getAttribute('href'),
    ).toBe('/year/2026');
    expect(
      render(new Date(2027, 0, 31))
        .card()!
        .querySelector('a')!
        .getAttribute('href'),
    ).toBe('/year/2026');
    expect(render(new Date(2027, 1, 1)).card()).toBeNull();
  });

  it('stays away once dismissed, until the next year', () => {
    const { fixture, card } = render(new Date(2026, 11, 20));
    card()!.querySelector('button')!.click();
    fixture.detectChanges();
    expect(card()).toBeNull();
    expect(render(new Date(2027, 0, 5)).card()).toBeNull();
    expect(render(new Date(2027, 11, 20)).card()).not.toBeNull();
  });

  it('does not offer a year from before the account', () => {
    expect(render(new Date(2027, 0, 20), '2027-01-10T12:00:00Z').card()).toBeNull();
  });
});

import { TestBed } from '@angular/core/testing';

import { YearCalendarComponent, levels } from './year-calendar.component';

describe('YearCalendarComponent', () => {
  function render(days: { date: string; messages: number }[], today = '2026-12-23') {
    const fixture = TestBed.createComponent(YearCalendarComponent);
    fixture.componentRef.setInput('year', 2026);
    fixture.componentRef.setInput('days', days);
    fixture.componentRef.setInput('today', today);
    fixture.detectChanges();
    const el = fixture.nativeElement as HTMLElement;
    const calendar = el.querySelector<HTMLElement>('.calendar')!;
    const press = (key: string) => {
      const event = new KeyboardEvent('keydown', { key, cancelable: true });
      calendar.dispatchEvent(event);
      fixture.detectChanges();
      return event;
    };
    return { fixture, el, calendar, press, spoken: () => el.querySelector('[aria-live]')!.textContent };
  }

  const days = [
    { date: '2026-10-05', messages: 1 },
    { date: '2026-12-02', messages: 1200 },
  ];

  it('starts at the month of the first message and marks days still to come', () => {
    const { el } = render(days);
    expect(el.querySelectorAll('.calendar__month').length).toBe(3);
    expect(el.querySelectorAll('[data-date]').length).toBe(31 + 30 + 31);
    expect(el.querySelectorAll('.calendar__day--ahead').length).toBe(8);
  });

  it('stops at the current month of the running year', () => {
    const { el } = render([{ date: '2026-10-05', messages: 1 }], '2026-11-10');
    expect(el.querySelectorAll('.calendar__month').length).toBe(2);
  });

  it('tells days without messages apart from the quietest day', () => {
    const { el } = render(days);
    expect(el.querySelector('[data-date="2026-10-04"]')!.classList).toContain('calendar__day--0');
    expect(el.querySelector('[data-date="2026-10-05"]')!.classList).not.toContain('calendar__day--0');
    expect(el.querySelector('[data-date="2026-12-02"]')!.classList).toContain('calendar__day--5');
  });

  it('is one tab stop, moved through with the arrow keys, that speaks each day', () => {
    const { calendar, press, spoken, fixture } = render(days);
    calendar.dispatchEvent(new FocusEvent('focus'));
    fixture.detectChanges();
    expect(spoken()).toContain('1 message');
    expect(press('ArrowRight').defaultPrevented).toBe(true);
    expect(spoken()).toContain('no messages');
    press('End');
    expect(calendar.querySelector('.calendar__day--active')!.getAttribute('data-date')).toBe('2026-12-23');
    press('ArrowDown');
    expect(calendar.querySelector('.calendar__day--active')!.getAttribute('data-date')).toBe('2026-12-23');
    expect(press('Tab').defaultPrevented).toBe(false);
    press('Escape');
    expect(calendar.querySelector('.calendar__day--active')).toBeNull();
  });

  it('keeps a tapped day after the finger lifts, but not after a scroll or a mouse leaving', () => {
    const { calendar, fixture } = render(days);
    const send = (type: string, pointerType: string, on: Element = calendar) => {
      on.dispatchEvent(Object.assign(new Event(type, { bubbles: type === 'pointerdown' }), { pointerType }));
      fixture.detectChanges();
    };
    const day = calendar.querySelector('[data-date="2026-12-02"]')!;
    const active = () => calendar.querySelector('.calendar__day--active')?.getAttribute('data-date');

    // The order a browser sends for a tap: the focus comes last.
    send('pointerdown', 'touch', day);
    send('pointerleave', 'touch');
    calendar.dispatchEvent(new FocusEvent('focus'));
    fixture.detectChanges();
    expect(active()).toBe('2026-12-02');

    send('pointercancel', 'touch');
    expect(active()).toBeUndefined();

    send('pointerdown', 'mouse', day);
    send('pointerleave', 'mouse');
    expect(active()).toBeUndefined();
  });

  it('lets go of a tapped day on a tap outside, but not on one inside', () => {
    const { calendar, fixture } = render(days);
    document.body.append(fixture.nativeElement);
    const press = (on: Element) => {
      on.dispatchEvent(Object.assign(new Event('pointerdown', { bubbles: true, composed: true }), { pointerType: 'touch' }));
      fixture.detectChanges();
    };
    const active = () => calendar.querySelector('.calendar__day--active')?.getAttribute('data-date');
    press(calendar.querySelector('[data-date="2026-12-02"]')!);
    expect(active()).toBe('2026-12-02');
    press(calendar.querySelector('[data-date="2026-12-03"]')!);
    expect(active()).toBe('2026-12-03');
    press(document.body);
    expect(active()).toBeUndefined();
  });

  it('has the same numbers as a table', () => {
    const { el } = render(days);
    const rows = [...el.querySelectorAll('tbody tr')].map(row => [...row.querySelectorAll('td')].map(td => td.textContent));
    expect(rows).toEqual([
      ['1', '1'],
      ['0', '0'],
      ['1', (1200).toLocaleString()],
    ]);
  });
});

describe('levels', () => {
  it('shades by rank, so one long day does not leave the rest pale', () => {
    const level = levels([1, 2, 3, 4, 1000]);
    expect([1, 2, 3, 4, 1000].map(level)).toEqual([1, 2, 3, 4, 5]);
  });
});

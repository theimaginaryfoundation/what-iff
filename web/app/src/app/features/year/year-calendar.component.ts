import { ChangeDetectionStrategy, Component, ElementRef, computed, inject, input, signal, viewChild } from '@angular/core';

import { YearDay } from '../../core/models/year-review.model';
import { fullDay, messages, num, weekdayName } from './year-copy';
import { dayKey, parseDay } from './year-dates';

const STEPS = 5;
const DAY_MS = 24 * 60 * 60 * 1000;

interface Cell {
  date: string;
  /** 0 for a day without messages, else 1 (fewest) to 5 (most). */
  level: number;
  /** Still to come. */
  ahead: boolean;
}

interface Month {
  name: string;
  /** Empty cells before the 1st, so days line up under their weekday. */
  offset: number;
  cells: Cell[];
  daysTalked: number;
  messages: number;
}

/**
 * A year of days, one block per month, shaded by how much was said. Months before the first message
 * are left out, so a year that began in December is one month rather than eleven empty ones.
 *
 * The days are not controls: the calendar is one tab stop, and the arrow keys move through them.
 */
@Component({
  selector: 'app-year-calendar',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  host: { '(document:pointerdown)': 'onPressAnywhere($event)' },
  styleUrl: './year-calendar.component.scss',
  template: `
    <div
      #calendar
      class="calendar"
      [class.calendar--short]="months().length < 4"
      role="application"
      tabindex="0"
      aria-roledescription="calendar"
      [attr.aria-label]="summary()"
      (focus)="onFocus()"
      (blur)="active.set(null)"
      (keydown)="onKeydown($event)"
      (pointerover)="onPointer($event)"
      (pointerdown)="onPointer($event)"
      (pointerleave)="onPointerLeave($event)"
      (pointercancel)="active.set(null)"
    >
      @for (month of months(); track month.name) {
        <div class="calendar__month" aria-hidden="true">
          <span class="calendar__month-name">{{ month.name }}</span>
          <div class="calendar__days">
            @for (name of weekdays; track $index) {
              <span class="calendar__weekday">{{ name }}</span>
            }
            @for (cell of month.cells; track cell.date) {
              <span
                class="calendar__day"
                [class]="'calendar__day--' + cell.level"
                [class.calendar__day--ahead]="cell.ahead"
                [class.calendar__day--active]="cell.date === active()"
                [style.grid-column-start]="$first ? month.offset + 1 : null"
                [attr.data-date]="cell.date"
              ></span>
            }
          </div>
        </div>
      }
      @if (tip(); as t) {
        <div class="calendar__tip" [style.left.px]="t.x" [style.top.px]="t.y" aria-hidden="true">{{ t.text }}</div>
      }
      <span class="calendar__sr" aria-live="polite">{{ tip()?.text }}</span>
    </div>

    <div class="legend" aria-hidden="true">
      <span class="legend__item"><span class="calendar__day calendar__day--0"></span> No messages</span>
      <span class="legend__item">
        Fewer
        @for (step of steps; track step) {
          <span class="calendar__day" [class]="'calendar__day--' + step"></span>
        }
        More
      </span>
    </div>

    <details class="as-table">
      <summary>Read it month by month</summary>
      <table>
        <thead>
          <tr>
            <th scope="col">Month</th>
            <th scope="col">Days</th>
            <th scope="col">Messages</th>
          </tr>
        </thead>
        <tbody>
          @for (month of months(); track month.name) {
            <tr>
              <th scope="row">{{ month.name }}</th>
              <td>{{ num(month.daysTalked) }}</td>
              <td>{{ num(month.messages) }}</td>
            </tr>
          }
        </tbody>
      </table>
    </details>
  `,
})
export class YearCalendarComponent {
  readonly year = input.required<number>();
  readonly days = input.required<YearDay[]>();
  /** Today, YYYY-MM-DD: days after it are shown as still to come. */
  readonly today = input.required<string>();

  private readonly calendar = viewChild.required<ElementRef<HTMLElement>>('calendar');
  protected readonly num = num;
  protected readonly steps = Array.from({ length: STEPS }, (_, i) => i + 1);
  private readonly weekStart = firstWeekday();
  protected readonly weekdays = Array.from({ length: 7 }, (_, i) => weekdayName((i + this.weekStart) % 7, 'narrow'));

  private readonly counts = computed(() => new Map(this.days().map(d => [d.date, d.messages])));
  /** The day being pointed at or moved to. */
  protected readonly active = signal<string | null>(null);

  protected readonly months = computed<Month[]>(() => {
    const days = this.days();
    if (days.length === 0) return [];
    const counts = this.counts();
    const level = levels(days.map(d => d.messages));
    const name = new Intl.DateTimeFormat(undefined, { month: 'long', timeZone: 'UTC' });
    const out: Month[] = [];
    for (let m = parseDay(days[0].date).getUTCMonth(); m < 12; m++) {
      const first = new Date(Date.UTC(this.year(), m, 1));
      const month: Month = {
        name: name.format(first),
        offset: (first.getUTCDay() - this.weekStart + 7) % 7,
        cells: [],
        daysTalked: 0,
        messages: 0,
      };
      for (let d = first; d.getUTCMonth() === m; d = new Date(d.getTime() + DAY_MS)) {
        const date = dayKey(d);
        const n = counts.get(date) ?? 0;
        month.cells.push({ date, level: n ? level(n) : 0, ahead: date > this.today() });
        if (n) month.daysTalked++;
        month.messages += n;
      }
      // The running year stops at this month.
      if (month.cells[0].ahead) break;
      out.push(month);
    }
    return out;
  });

  protected readonly summary = computed(() => {
    const n = this.days().length;
    return `Calendar of ${this.year()}: messages on ${num(n)} ${n === 1 ? 'day' : 'days'}. Use the arrow keys to move through the days.`;
  });

  protected readonly tip = computed(() => {
    const date = this.active();
    if (!date) return null;
    const host = this.calendar().nativeElement;
    const cell = host.querySelector<HTMLElement>(`[data-date="${date}"]`);
    if (!cell) return null;
    const box = host.getBoundingClientRect();
    const at = cell.getBoundingClientRect();
    const n = this.counts().get(date) ?? 0;
    // Kept off the edges, where a tip centred on its day would be cut off or widen the page.
    const half = Math.min(120, box.width / 2);
    const x = Math.min(Math.max(at.left + at.width / 2 - box.left, half), box.width - half);
    return { text: `${fullDay(date)}: ${n ? messages(n) : 'no messages'}`, x, y: at.top - box.top };
  });

  protected onPointer(event: Event): void {
    const date = (event.target as HTMLElement).closest<HTMLElement>('[data-date]')?.dataset['date'];
    this.active.set(date && date <= this.today() ? date : null);
  }

  /**
   * A finger "leaves" the moment it lifts, so a tapped day stays until another tap or a tap elsewhere.
   * A touch that turns into a scroll is cancelled instead, and clears the day.
   */
  protected onPointerLeave(event: PointerEvent): void {
    if (event.pointerType !== 'touch') this.active.set(null);
  }

  /** A press outside lets go of the day. Most things on the page take no focus, so blur may never come. */
  protected onPressAnywhere(event: Event): void {
    if (this.active() && !event.composedPath().includes(this.calendar().nativeElement)) this.active.set(null);
  }

  /** Focus starts on the first day with messages. A click focuses too, and has chosen its own day. */
  protected onFocus(): void {
    if (!this.active()) this.active.set(this.days()[0]?.date ?? null);
  }

  protected onKeydown(event: KeyboardEvent): void {
    const { first, last } = this.range();
    const from = this.active() ?? first;
    const step: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };
    let to: string;
    if (event.key === 'Home') to = first;
    else if (event.key === 'End') to = last;
    else if (event.key === 'Escape') {
      this.active.set(null);
      return;
    } else if (step[event.key]) to = dayKey(new Date(parseDay(from).getTime() + step[event.key] * DAY_MS));
    else return;
    event.preventDefault();
    to = to < first ? first : to > last ? last : to;
    this.active.set(to);
    // The calendar is taller than a phone, so follow the day.
    this.calendar().nativeElement.querySelector(`[data-date="${to}"]`)?.scrollIntoView?.({ block: 'nearest' });
  }

  private range(): { first: string; last: string } {
    const months = this.months();
    const last = months
      .at(-1)!
      .cells.filter(c => !c.ahead)
      .at(-1)!.date;
    return { first: months[0].cells[0].date, last };
  }
}

/**
 * Shades a count by where it falls among the year's days, in fifths, so one very long day does not
 * leave every other day pale.
 */
export function levels(counts: number[]): (n: number) => number {
  const sorted = [...counts].sort((a, b) => a - b);
  return n => {
    const upTo = sorted.filter(c => c <= n).length;
    return Math.max(1, Math.ceil((upTo / sorted.length) * STEPS));
  };
}

/** The day weeks start on where the person is (0 is Sunday); Sunday when the browser cannot say. */
function firstWeekday(): number {
  try {
    const locale = new Intl.Locale(navigator.language) as Intl.Locale & {
      getWeekInfo?: () => { firstDay: number };
      weekInfo?: { firstDay: number };
    };
    return ((locale.getWeekInfo?.() ?? locale.weekInfo)?.firstDay ?? 0) % 7;
  } catch {
    return 0;
  }
}

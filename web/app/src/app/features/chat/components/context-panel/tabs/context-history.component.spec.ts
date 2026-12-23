import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ContextTurn } from '../../../helpers/context-history.helpers';
import { ContextHistoryComponent } from './context-history.component';

const turn = (id: string, history: number, summary: number): ContextTurn => ({
  id,
  breakdown: {
    segments: [
      { kind: 'checkpoint_summary', tokens: summary, segments: 1, cacheable: false },
      { kind: 'history_turn', tokens: history, segments: 1, cacheable: false },
    ],
    total_tokens: history + summary,
    budget_tokens: 10000,
    captured_at: '2026-12-23T09:00:00Z',
  },
});

describe('ContextHistoryComponent', () => {
  let fixture: ComponentFixture<ContextHistoryComponent>;
  let host: HTMLElement;
  const columns = () => Array.from(host.querySelectorAll<HTMLButtonElement>('.column'));
  const readout = () => host.querySelector('[data-testid=context-history-readout]')?.textContent ?? '';

  function render(turns: ContextTurn[], selectedId: string | null = null): void {
    fixture.componentRef.setInput('turns', turns);
    fixture.componentRef.setInput('selectedId', selectedId);
    fixture.detectChanges();
  }

  beforeEach(() => {
    TestBed.configureTestingModule({ imports: [ContextHistoryComponent], providers: [provideZonelessChangeDetection()] });
    fixture = TestBed.createComponent(ContextHistoryComponent);
    host = fixture.nativeElement;
  });

  const turns = [turn('a', 4000, 100), turn('b', 9000, 100), turn('c', 1000, 300)];

  it('stays out of the way until there are a few replies', () => {
    render(turns.slice(0, 2));
    expect(host.querySelector('[data-testid=context-history]')).toBeNull();
  });

  it('draws a column per reply, reads out the shown one, and says where a checkpoint fell', () => {
    render(turns, 'c');
    expect(columns().map(c => c.getAttribute('aria-pressed'))).toEqual(['false', 'false', 'true']);
    expect(columns()[2].classList).toContain('column--checkpoint');
    expect(readout()).toContain('1,300 tokens');
    expect(readout()).toContain('Older turns were summarized');
    expect(host.querySelector('.ceiling')?.textContent).toContain('10,000');
  });

  it('reads out the column under the pointer and shows the one chosen', () => {
    const chosen: string[] = [];
    fixture.componentInstance.choose.subscribe(p => chosen.push(p.id));
    render(turns, 'c');
    columns()[1].dispatchEvent(new Event('pointerenter'));
    fixture.detectChanges();
    expect(readout()).toContain('9,100 tokens');
    columns()[1].click();
    expect(chosen).toEqual(['b']);
    host.querySelector('.plot')!.dispatchEvent(new Event('pointerleave'));
    fixture.detectChanges();
    expect(readout()).toContain('1,300 tokens');
  });

  it('is one tab stop, with arrow keys between columns', () => {
    document.body.appendChild(host);
    render(turns, 'b');
    expect(columns().map(c => c.tabIndex)).toEqual([-1, 0, -1]);
    columns()[1].focus();
    columns()[1].dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
    expect(document.activeElement).toBe(columns()[2]);
    columns()[2].dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }));
    expect(document.activeElement).toBe(columns()[0]);
  });
});

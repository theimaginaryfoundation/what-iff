import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { Subject, of, throwError } from 'rxjs';

import { CompactionEvent, ExtractionLog, PaginatedCompactionEventResponse } from '../../../../core/models/memory.model';
import { MemoryService } from '../../../../core/services/memory.service';
import { CheckpointDetailsComponent } from './checkpoint-details.component';
import { checkpointNotes, checkpointTextChanges, checkpointUnchanged } from './checkpoint-details.helpers';

const at = '2026-08-11T12:00:00Z';
const snapshot = (kind: 'summary' | 'scratchpad', content: string) => ({ id: `${kind}-${content}`, kind, content, created_at: at });
const extraction = (status: ExtractionLog['status']): ExtractionLog => ({ mode: 'loop', status, rounds: 1, started_at: at });
const full: CompactionEvent = {
  id: 'event-1',
  chat_id: 'chat-1',
  personality_id: 'p-1',
  assistant_message_id: 'msg-1',
  old_summary: snapshot('summary', 'Old summary line'),
  new_summary: snapshot('summary', 'New summary line'),
  old_scratchpad: snapshot('scratchpad', 'Likes tea'),
  new_scratchpad: snapshot('scratchpad', 'Likes tea'),
  created_memories: Array.from({ length: 6 }, (_, i) => ({ memory_id: `mem-${i}`, content: `Memory number ${i}`, scope: 'User' })),
  extraction_log: extraction('done'),
  created_at: at,
  updated_at: at,
};
const page = (...results: CompactionEvent[]): PaginatedCompactionEventResponse => ({ results, total_count: results.length, page: 1 });

describe('CheckpointDetailsComponent', () => {
  let fixture: ComponentFixture<CheckpointDetailsComponent>;
  const list = vi.fn();

  async function render(): Promise<void> {
    fixture = TestBed.createComponent(CheckpointDetailsComponent);
    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.componentRef.setInput('messageId', 'msg-1');
    await fixture.whenStable();
  }

  const text = () => (fixture.nativeElement as HTMLElement).textContent!.replace(/\s+/g, ' ');
  const button = (label: string) =>
    [...(fixture.nativeElement as HTMLElement).querySelectorAll('button')].find(b => b.textContent!.trim() === label)!;

  beforeEach(() => {
    list.mockReset();
    TestBed.configureTestingModule({
      imports: [CheckpointDetailsComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        { provide: MemoryService, useValue: { listCompactionEvents: list } },
      ],
    });
  });

  it('asks for the record of its own message, and says it is loading', async () => {
    const pending = new Subject<PaginatedCompactionEventResponse>();
    list.mockReturnValue(pending);
    await render();
    expect(list).toHaveBeenCalledExactlyOnceWith(1, 1, { chat_id: 'chat-1', assistant_message_id: 'msg-1' });
    expect(fixture.nativeElement.querySelector('[role="status"]').textContent).toContain('Loading');

    pending.next(page(full));
    await fixture.whenStable();
    expect(text()).not.toContain('Loading');
  });

  it('shows memories, changes, the extraction log and a link to this record', async () => {
    list.mockReturnValue(of(page(full)));
    await render();
    expect(text()).toContain('6 created');
    expect(text()).toContain('Memory number 4');
    expect(text()).not.toContain('Memory number 5');
    button('Show 1 more').click();
    await fixture.whenStable();
    expect(text()).toContain('Memory number 5');

    expect(fixture.nativeElement.querySelector('[data-field="summary"]').textContent).toContain('New');
    expect(fixture.nativeElement.querySelector('[data-field="scratchpad"]')).toBeNull();
    expect(text()).toContain('Scratchpad: no change.');
    expect(fixture.nativeElement.querySelector('app-extraction-log')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('a').getAttribute('href')).toBe('/memories?tab=compaction-log&chat=chat-1&event=event-1');
  });

  it('opens a memory in the memory manager', async () => {
    list.mockReturnValue(of(page(full)));
    await render();
    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    button('View memory').click();
    expect(navigate).toHaveBeenCalledWith(['/memories', 'mem-0']);
  });

  it('offers to try again after a failure', async () => {
    list.mockReturnValueOnce(throwError(() => new Error('offline'))).mockReturnValueOnce(of(page(full)));
    await render();
    expect(fixture.nativeElement.querySelector('[role="alert"]').textContent).toContain('could not be loaded');
    button('Try again').click();
    await fixture.whenStable();
    expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
    expect(text()).toContain('Memory number 0');
  });

  it('keeps the record on screen while loading it again, then shows what was undone since', async () => {
    const again = new Subject<PaginatedCompactionEventResponse>();
    list.mockReturnValueOnce(of(page(full))).mockReturnValueOnce(again);
    await render();
    fixture.componentInstance.load();
    await fixture.whenStable();
    expect(text()).toContain('Memory number 0');
    expect(text()).not.toContain('Loading');
    expect(fixture.nativeElement.getAttribute('aria-busy')).toBe('true');

    const merge = { id: 'm', survivor_memory_id: 's', merge_type: 'fold_live' as const, content: 'Joined', duplicates_folded: 1 };
    again.next(page({ ...full, merge_events: [{ ...merge, created_at: at, updated_at: at, reverted_at: at }] }));
    await fixture.whenStable();
    button('Show 2 more').click();
    await fixture.whenStable();
    expect(text()).toContain('Undone');
    expect(fixture.nativeElement.hasAttribute('aria-busy')).toBe(false);
  });

  it('says a record on screen may be out of date when loading it again fails', async () => {
    list
      .mockReturnValueOnce(of(page(full)))
      .mockReturnValueOnce(throwError(() => new Error('offline')))
      .mockReturnValueOnce(of(page(full)));
    await render();
    fixture.componentInstance.load();
    await fixture.whenStable();
    expect(text()).toContain('Memory number 0');
    expect(fixture.nativeElement.querySelector('[role="alert"]').textContent).toContain('could not be refreshed');
    button('Try again').click();
    await fixture.whenStable();
    expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
  });

  it('does not show another message its predecessor while loading', async () => {
    list.mockReturnValueOnce(of(page(full))).mockReturnValueOnce(new Subject());
    await render();
    fixture.componentRef.setInput('messageId', 'msg-2');
    await fixture.whenStable();
    expect(text()).toContain('Loading');
    expect(text()).not.toContain('Memory number 0');
  });

  it('says when a checkpoint has no record, and links to the thread log instead', async () => {
    list.mockReturnValue(of(page()));
    await render();
    expect(text()).toContain('There is no record of this checkpoint.');
    expect(fixture.nativeElement.querySelector('a').getAttribute('href')).toBe('/memories?tab=compaction-log&chat=chat-1');
  });

  it('says a checkpoint is still finishing, and looks again when asked', async () => {
    const running = { ...full, new_summary: null, updated_at: new Date().toISOString() };
    list.mockReturnValueOnce(of(page(running))).mockReturnValueOnce(of(page(full)));
    await render();
    expect(text()).toContain('still finishing');
    button('Check again').click();
    await fixture.whenStable();
    expect(text()).not.toContain('still finishing');
  });
});

describe('checkpoint details helpers', () => {
  const now = Date.parse(at) + 60 * 60 * 1000;

  it('does not show a missing new text as a deletion', () => {
    const event = { ...full, new_summary: null, new_scratchpad: null };
    expect(checkpointTextChanges(event)).toEqual([]);
    expect(checkpointUnchanged(event)).toEqual([]);
  });

  it('shows a first summary as new rather than against nothing', () => {
    const [change] = checkpointTextChanges({ ...full, old_summary: snapshot('summary', '') });
    expect(change).toMatchObject({ label: 'Thread summary (new)', before: undefined, after: 'New summary line' });
  });

  it('names each step that did not finish', () => {
    const notes = (overrides: Partial<CompactionEvent>) => checkpointNotes({ ...full, ...overrides }, now).map(n => n.text);
    expect(notes({})).toEqual([]);
    expect(notes({ new_scratchpad: null })).toEqual([expect.stringContaining('scratchpad could not be updated')]);
    expect(notes({ new_scratchpad: null, personality_id: null })).toEqual([]); // no personality, no scratchpad step
    expect(notes({ extraction_log: extraction('failed') })).toEqual([expect.stringContaining('stopped part way')]);
    expect(notes({ extraction_log: extraction('running') })).toEqual([expect.stringContaining('stopped part way')]);
    expect(notes({ extraction_log: extraction('capped') })).toEqual([]);
    expect(notes({ new_summary: null })).toEqual([expect.stringContaining('summary was not recorded')]);
  });
});

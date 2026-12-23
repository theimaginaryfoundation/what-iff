import { TestBed } from '@angular/core/testing';

import { ExtractionLog } from '../../../core/models/memory.model';
import { ExtractionLogComponent, extractionEntryLabel, extractionRunSummary } from './extraction-log.component';

const LOG: ExtractionLog = {
  mode: 'loop',
  status: 'done',
  model: 'gpt-test',
  max_rounds: 10,
  rounds: 3,
  outcome: 'Archived the Berlin memory; tea was already stored.',
  started_at: '2026-12-06T10:00:00Z',
  finished_at: '2026-12-06T10:00:05Z',
  entries: [
    { round: 1, kind: 'intent', summary: 'Check whether the tea preference is stored.' },
    { round: 1, kind: 'tool', tool: 'find_context', summary: 'fetch: memory:tea', memory_ids: ['tea-id'] },
    { round: 2, kind: 'skip', summary: 'Tea preference is already stored.', memory_ids: ['tea-id'] },
    { round: 2, kind: 'tool', tool: 'archive_memory', summary: 'moved to Lisbon', before: 'Lives in Berlin', memory_ids: ['berlin-id'] },
    { round: 2, kind: 'tool', tool: 'update_scratchpad', summary: 'refused: not an extraction tool', error: 'not available' },
  ],
};

describe('ExtractionLogComponent', () => {
  function render(log: ExtractionLog) {
    const fixture = TestBed.createComponent(ExtractionLogComponent);
    fixture.componentRef.setInput('log', log);
    fixture.detectChanges();
    return fixture;
  }

  it('shows how the run went, its closing note and every entry in order', () => {
    const el = render(LOG).nativeElement as HTMLElement;
    expect(el.querySelector('.extraction-log__run')?.textContent?.trim()).toBe('Finished in 3 of 10 rounds');
    expect(el.querySelector('.extraction-log__outcome')?.textContent).toContain('Archived the Berlin memory');
    const labels = Array.from(el.querySelectorAll('.extraction-entry__label')).map(n => n.textContent?.trim());
    expect(labels).toEqual(['Plan', 'Checked', 'Skipped', 'Archived', 'update_scratchpad']);
  });

  it('shows what an archived or corrected memory said before', () => {
    const el = render(LOG).nativeElement as HTMLElement;
    expect(el.querySelector('.extraction-entry__before')?.textContent).toContain('Lives in Berlin');
  });

  it('marks refused calls', () => {
    const el = render(LOG).nativeElement as HTMLElement;
    const failed = el.querySelectorAll('.extraction-entry--failed');
    expect(failed.length).toBe(1);
    expect(failed[0].querySelector('.extraction-entry__error')?.textContent).toContain('not available');
  });

  it('opens a touched memory', () => {
    const fixture = render(LOG);
    const opened: string[] = [];
    fixture.componentInstance.openMemory.subscribe(id => opened.push(id));
    const links = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLButtonElement>('.extraction-entry__link');
    links[links.length - 1].click();
    expect(opened).toEqual(['berlin-id']);
  });

  it('names each entity page a memory went to, with no round', () => {
    const el = render({
      ...LOG,
      mode: 'single',
      entries: [
        { round: 0, kind: 'page', page: 'Dana Lee', page_action: 'created', summary: 'Dana Lee moved to Lisbon', memory_ids: ['dana-id'] },
        { round: 0, kind: 'page', page: 'Garden', page_action: 'skipped', summary: 'the user edits this page by hand' },
      ],
    }).nativeElement as HTMLElement;
    const text = (selector: string) => Array.from(el.querySelectorAll(selector)).map(n => n.textContent?.trim());
    expect(text('.extraction-entry__label')).toEqual(['New page', 'Page skipped']);
    expect(text('.extraction-entry__page')).toEqual(['Dana Lee', 'Garden']);
    expect(text('.extraction-entry__round')).toEqual(['', '']);
    expect(text('.extraction-entry__summary')[0]).toBe('Dana Lee moved to Lisbon');
  });

  it('says when there was nothing to log', () => {
    const el = render({ ...LOG, entries: [] }).nativeElement as HTMLElement;
    expect(el.querySelector('.extraction-log__empty')).not.toBeNull();
  });
});

describe('extractionRunSummary', () => {
  it('flags a run that did not finish on its own', () => {
    expect(extractionRunSummary({ ...LOG, status: 'capped', rounds: 10 })).toBe('Stopped at the round cap (10 of 10 rounds)');
    expect(extractionRunSummary({ ...LOG, status: 'running', rounds: 7 })).toBe('Did not finish (7 of 10 rounds)');
    expect(extractionRunSummary({ ...LOG, status: 'failed', rounds: 2, max_rounds: undefined })).toBe('Failed part way (2 rounds)');
  });

  it('names the one-shot fallback', () => {
    expect(extractionRunSummary({ ...LOG, mode: 'single' })).toBe('One-shot extraction');
  });
});

describe('extractionEntryLabel', () => {
  it('names known tools by what they did and falls back to the tool name', () => {
    expect(extractionEntryLabel({ round: 1, kind: 'tool', tool: 'create_memory', summary: '' })).toBe('Saved');
    expect(extractionEntryLabel({ round: 1, kind: 'tool', tool: 'update_memory', summary: '' })).toBe('Corrected');
    expect(extractionEntryLabel({ round: 1, kind: 'tool', tool: 'save_entity', summary: '' })).toBe('save_entity');
    expect(extractionEntryLabel({ round: 1, kind: 'note', summary: '' })).toBe('Note');
  });
});

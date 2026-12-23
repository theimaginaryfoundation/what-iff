import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Observable, of, Subject, throwError } from 'rxjs';

import { BatchCreateMemoryInput, BatchCreateMemoryResponse, CreateMemoryInput, Memory } from '../../../core/models/memory.model';
import { MemoryService } from '../../../core/services/memory.service';
import { MEMORY_IMPORT_TEMPLATE_FILENAME } from '../helpers/memory-import.helpers';
import { IMPORT_BATCH_SIZE, MemoryBulkImportDialogComponent } from './memory-bulk-import-dialog.component';

const PERSONALITIES = [{ id: 'persona-a', label: 'Nova' }];

function created(content: string): Memory {
  return {
    id: `m-${content}`,
    content,
    level: 'global',
    type: 'Context',
    status: 'active',
    confidence: 0.6,
    starred: false,
    created_at: '2026-08-28T00:00:00Z',
    updated_at: '2026-08-28T00:00:00Z',
  };
}

/** A batch response: every item created except the ones reject names (by item), with its message. */
function respond(items: CreateMemoryInput[], reject: (item: CreateMemoryInput) => string | null = () => null): BatchCreateMemoryResponse {
  const results: Memory[] = [];
  const failed: BatchCreateMemoryResponse['failed'] = [];
  items.forEach((item, index) => {
    const message = reject(item);
    if (message) failed.push({ index, message });
    else results.push(created(item.content));
  });
  return { results, created_count: results.length, failed };
}

const CSV = ['content,level,personality', 'Likes tea,user,', 'Prefers short replies,personality,Nova', 'Bad row,personality,Wren'].join(
  '\n',
);

describe('MemoryBulkImportDialogComponent', () => {
  let fixture: ComponentFixture<MemoryBulkImportDialogComponent>;
  let component: MemoryBulkImportDialogComponent;
  let createMemoriesBatch: ReturnType<typeof vi.fn>;

  async function setup(
    create: (payload: BatchCreateMemoryInput) => Observable<BatchCreateMemoryResponse> = payload => of(respond(payload.items)),
  ) {
    TestBed.resetTestingModule();
    createMemoriesBatch = vi.fn(create);
    await TestBed.configureTestingModule({
      imports: [MemoryBulkImportDialogComponent],
      providers: [provideZonelessChangeDetection(), { provide: MemoryService, useValue: { createMemoriesBatch } }],
    }).compileComponents();
    fixture = TestBed.createComponent(MemoryBulkImportDialogComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('personalities', PERSONALITIES);
    fixture.detectChanges();
  }

  function host(): HTMLElement {
    return fixture.nativeElement as HTMLElement;
  }

  function rowTexts(): string[] {
    return Array.from(host().querySelectorAll('.memory-import__row')).map(row => row.textContent?.replace(/\s+/g, ' ').trim() ?? '');
  }

  function importButton(): HTMLButtonElement {
    const buttons = Array.from(host().querySelectorAll('ui-button button')) as HTMLButtonElement[];
    return buttons.find(button => button.textContent?.includes('Import'))!;
  }

  afterEach(() => {
    fixture?.destroy();
    vi.restoreAllMocks();
  });

  it('downloads a CSV template named for memory import', async () => {
    await setup();
    const createUrl = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:template');
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });

    component.downloadTemplate();

    expect(names).toEqual([MEMORY_IMPORT_TEMPLATE_FILENAME]);
    const blob = createUrl.mock.calls[0][0] as Blob;
    expect(blob.type).toContain('text/csv');
    expect(await blob.text()).toContain('content,level,personality,thread_id,confidence,starred');
  });

  it('lists every row for review before sending anything, and skips the invalid ones', async () => {
    await setup();
    component.loadCsv(CSV, 'memories.csv');
    fixture.detectChanges();

    expect(createMemoriesBatch).not.toHaveBeenCalled();
    expect(host().querySelector('.memory-import__summary')?.textContent).toContain('2 ready to import · 1 with problems (skipped)');
    const rows = rowTexts();
    expect(rows[0]).toContain('Row 2');
    expect(rows[0]).toContain('Ready');
    expect(rows[1]).toContain('Personality: Nova');
    expect(rows[2]).toContain('Skipped');
    expect(rows[2]).toContain('No personality named "Wren"');
    expect(importButton().textContent).toContain('Import 2 memories');
    expect(importButton().disabled).toBe(false);
  });

  it('creates the valid rows in one batch and reports a per-row result', async () => {
    await setup(payload => of(respond(payload.items, item => (item.content === 'Likes tea' ? null : 'Personality not found'))));
    const imported = vi.fn();
    component.imported.subscribe(imported);

    component.loadCsv(CSV, 'memories.csv');
    fixture.detectChanges();
    importButton().click();
    fixture.detectChanges();

    expect(createMemoriesBatch).toHaveBeenCalledTimes(1);
    expect(createMemoriesBatch).toHaveBeenCalledWith({
      items: [
        { content: 'Likes tea', level: 'global', type: 'Context' },
        { content: 'Prefers short replies', level: 'personality', type: 'Context', pinned_personality_id: 'persona-a' },
      ],
      all_or_none: false,
    });
    expect(component.finished()).toBe(true);
    expect(imported).toHaveBeenCalledWith(1);
    expect(host().querySelector('.memory-import__summary')?.textContent).toContain('1 created · 1 failed · 1 skipped');
    const rows = rowTexts();
    expect(rows[0]).toContain('Created');
    expect(rows[1]).toContain('Failed');
    expect(rows[1]).toContain('Personality not found');
    expect(host().textContent).toContain('Done');
    expect(Array.from(host().querySelectorAll('ui-button button')).some(b => b.textContent?.includes('Import'))).toBe(false);
  });

  it('shows progress and cannot be closed while importing', async () => {
    const pending = new Subject<BatchCreateMemoryResponse>();
    await setup(() => pending);
    const close = vi.fn();
    component.close.subscribe(close);

    component.loadCsv('content\nOne\nTwo', 'memories.csv');
    component.startImport();
    fixture.detectChanges();

    expect(component.importing()).toBe(true);
    expect(host().querySelector('.memory-import__summary')?.textContent).toContain('Importing 0 of 2…');
    component.requestClose();
    expect(close).not.toHaveBeenCalled();

    pending.next(
      respond([
        { content: 'One', level: 'global' },
        { content: 'Two', level: 'global' },
      ]),
    );
    pending.complete();
    fixture.detectChanges();
    expect(component.importing()).toBe(false);
    component.requestClose();
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('sends rows in batches of the API cap, one batch after another', async () => {
    await setup();
    const rows = Array.from({ length: IMPORT_BATCH_SIZE * 2 + 5 }, (_, i) => `Fact ${i + 1}`);
    component.loadCsv(['content', ...rows].join('\n'), 'many.csv');
    component.startImport();
    fixture.detectChanges();

    expect(createMemoriesBatch.mock.calls.map(([payload]) => (payload as BatchCreateMemoryInput).items.length)).toEqual([
      IMPORT_BATCH_SIZE,
      IMPORT_BATCH_SIZE,
      5,
    ]);
    expect(component.finished()).toBe(true);
    expect(host().querySelector('.memory-import__summary')?.textContent).toContain(`${rows.length} created`);
  });

  it('marks every row of a batch that could not be sent as failed', async () => {
    await setup(() => throwError(() => new Error('Network down')));
    component.loadCsv('content\nOne\nTwo', 'memories.csv');
    component.startImport();
    fixture.detectChanges();

    expect(component.finished()).toBe(true);
    expect(host().querySelector('.memory-import__summary')?.textContent).toContain('2 failed');
    expect(rowTexts().every(row => row.includes('Network down'))).toBe(true);
  });

  it('reports a file-level problem and offers nothing to import', async () => {
    await setup();
    component.loadCsv('name,level\nx,user', 'wrong.csv');
    fixture.detectChanges();

    expect(host().querySelector('[role="alert"]')?.textContent).toContain('including "content"');
    expect(host().querySelector('.memory-import__rows')).toBeNull();
    expect(component.canImport()).toBe(false);
  });

  it('reads the chosen file and resets the input so the same file can be picked again', async () => {
    await setup();
    const file = new File(['content\nFrom a file'], 'picked.csv', { type: 'text/csv' });
    const input = host().querySelector('[data-testid="memory-import-file"]') as HTMLInputElement;
    Object.defineProperty(input, 'files', { value: [file], configurable: true });

    await component.onFileSelected({ target: input } as unknown as Event);
    fixture.detectChanges();

    expect(component.fileName()).toBe('picked.csv');
    expect(component.readyRows().map(row => row.content)).toEqual(['From a file']);
    expect(input.value).toBe('');
  });
});

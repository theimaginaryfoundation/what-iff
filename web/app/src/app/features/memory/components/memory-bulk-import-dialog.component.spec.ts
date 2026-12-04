import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Observable, of, Subject, throwError } from 'rxjs';

import { CreateMemoryInput, Memory } from '../../../core/models/memory.model';
import { MemoryService } from '../../../core/services/memory.service';
import { MEMORY_IMPORT_TEMPLATE_FILENAME } from '../helpers/memory-import.helpers';
import { MemoryBulkImportDialogComponent } from './memory-bulk-import-dialog.component';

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

const CSV = ['content,level,personality', 'Likes tea,user,', 'Prefers short replies,personality,Nova', 'Bad row,personality,Wren'].join('\n');

describe('MemoryBulkImportDialogComponent', () => {
  let fixture: ComponentFixture<MemoryBulkImportDialogComponent>;
  let component: MemoryBulkImportDialogComponent;
  let createMemory: ReturnType<typeof vi.fn>;

  async function setup(create: (input: CreateMemoryInput) => Observable<Memory> = input => of(created(input.content))) {
    TestBed.resetTestingModule();
    createMemory = vi.fn(create);
    await TestBed.configureTestingModule({
      imports: [MemoryBulkImportDialogComponent],
      providers: [provideZonelessChangeDetection(), { provide: MemoryService, useValue: { createMemory } }],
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

    expect(createMemory).not.toHaveBeenCalled();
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

  it('creates each valid row and reports a per-row result', async () => {
    await setup(input =>
      input.content === 'Likes tea' ? of(created(input.content)) : throwError(() => new Error('Personality not found')),
    );
    const imported = vi.fn();
    component.imported.subscribe(imported);

    component.loadCsv(CSV, 'memories.csv');
    fixture.detectChanges();
    importButton().click();
    fixture.detectChanges();

    expect(createMemory).toHaveBeenCalledTimes(2);
    expect(createMemory).toHaveBeenCalledWith({ content: 'Likes tea', level: 'global', type: 'Context' });
    expect(createMemory).toHaveBeenCalledWith({
      content: 'Prefers short replies',
      level: 'personality',
      type: 'Context',
      pinned_personality_id: 'persona-a',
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
    const pending = new Subject<Memory>();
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

    pending.next(created('One'));
    pending.complete();
    fixture.detectChanges();
    expect(component.importing()).toBe(false);
    component.requestClose();
    expect(close).toHaveBeenCalledTimes(1);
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

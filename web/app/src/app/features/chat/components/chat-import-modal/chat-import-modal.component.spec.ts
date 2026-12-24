import { Component, provideZonelessChangeDetection, signal, ChangeDetectionStrategy } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { Observable, defer, of, throwError } from 'rxjs';

import { Chat, ChatFilters } from '../../../../core/models/chat.model';
import { PaginatedResponse } from '../../../../core/models/common.model';
import { Job, JobStatus } from '../../../../core/models/job.model';
import { ChatService } from '../../../../core/services/chat.service';
import { JobService } from '../../../../core/services/job.service';
import { ChatImportModalComponent } from './chat-import-modal.component';
import { ConversationImportChunkService } from './conversation-import-chunk.service';
import { ConversationZipService } from './conversation-zip.service';

const JOB_ID = '4da9a6fa-96f7-4e4b-8a83-760be6c486a3';
const IMPORTED_IDS = ['98e8ebba-12cb-415f-bc51-45e6619fc2ea', '405953cf-e067-43cc-b3dc-bf687227d463'];

/** The parsing-phase payload the backend writes at job creation: real counters, all zero. */
const PARSING_PROGRESS = '{"phase":"parsing","source":"openai","total":0,"imported":0,"skipped":0}';
/** A terminal payload copied from a real chat_import job row. */
const COMPLETE_PROGRESS = JSON.stringify({
  phase: 'complete',
  source: 'openai',
  total: 115,
  imported: 115,
  skipped: 0,
  imported_ids: IMPORTED_IDS,
});

function jobRow(status: JobStatus, progress: string): Job {
  return {
    id: JOB_ID,
    user_id: '020700fd-a594-4d5b-b89b-4f50c6fb3fe8',
    job_type: 'chat_import',
    reference: '020700fd-a594-4d5b-b89b-4f50c6fb3fe8',
    status,
    progress,
    created_at: '2026-07-28T22:08:26Z',
    updated_at: '2026-07-28T22:08:27Z',
  };
}

class StubJobService {
  /** Polled in order; the last entry repeats once exhausted. An Error fails that poll. */
  responses: (Job | Error)[] = [];
  calls = 0;

  getJob(): Observable<Job> {
    return defer(() => {
      const next = this.responses[Math.min(this.calls, this.responses.length - 1)];
      this.calls++;
      return next instanceof Error ? throwError(() => next) : of(next);
    });
  }
}

class StubChatService {
  listChatsPageCalls: string[] = [];
  /** Calls in the order the modal made them, e.g. "patch:id", "rehydrate:id". */
  calls: string[] = [];
  /** Threads whose unarchive fails. */
  failing = new Set<string>();
  filters: (ChatFilters | undefined)[] = [];
  /** What the list answers; the two imported threads unless a test sets it. */
  listed: string[] = IMPORTED_IDS;

  patchChat(id: string): Observable<Chat> {
    this.calls.push(`patch:${id}`);
    if (this.failing.has(id)) return throwError(() => new Error('offline'));
    return of({ id, archived: false } as Chat);
  }

  rehydrateChat(id: string): Observable<Chat> {
    this.calls.push(`rehydrate:${id}`);
    return of({ id, archived: false, rehydration_state: 'pending' } as Chat);
  }

  importConversations(): Observable<Job> {
    return defer(() => of(jobRow('pending', PARSING_PROGRESS)));
  }

  listChatsPage(_page: number, _limit: number, filters?: ChatFilters): Observable<PaginatedResponse<Chat>> {
    this.listChatsPageCalls.push(filters?.ids ?? '');
    this.filters.push(filters);
    const results = this.listed.map(id => ({ id, name: `Imported ${id.slice(0, 4)}` }) as Chat);
    return of({ results, total_count: results.length, page: 1 });
  }
}

class StubChunkService {
  parts = 1;

  async splitExport(blob: Blob): Promise<{
    chunks: Blob[];
    totalConversations: number;
  }> {
    return { chunks: Array.from({ length: this.parts }, () => blob), totalConversations: 115 };
  }
}

@Component({
  standalone: true,
  imports: [ChatImportModalComponent],
  changeDetection: ChangeDetectionStrategy.Eager,
  template: `<app-chat-import-modal [open]="open()" (imported)="importedEvents = importedEvents + 1" />`,
})
class HostComponent {
  readonly open = signal(true);
  importedEvents = 0;
}

describe('ChatImportModalComponent', () => {
  let fixture: ComponentFixture<HostComponent>;
  let modal: ChatImportModalComponent;
  let jobs: StubJobService;
  let chats: StubChatService;

  beforeEach(async () => {
    jobs = new StubJobService();
    chats = new StubChatService();

    await TestBed.configureTestingModule({
      imports: [HostComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: JobService, useValue: jobs },
        { provide: ChatService, useValue: chats },
        { provide: ConversationImportChunkService, useClass: StubChunkService },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(HostComponent);
    await fixture.whenStable();
    modal = fixture.debugElement.query(By.directive(ChatImportModalComponent)).componentInstance;
  });

  /** Selects a conversations.json so the modal reaches the 'ready' stage. */
  async function chooseExport(): Promise<void> {
    const file = new File(['[]'], 'conversations.json', { type: 'application/json' });
    const input = { files: [file], value: '' } as unknown as HTMLInputElement;
    await modal.onFileSelected({ target: input } as unknown as Event);
  }

  /** Runs the import and waits for a terminal stage (the poll loop uses real 1.5s timers). */
  async function runImport(timeoutMs = 6000): Promise<void> {
    modal.startImport();
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      const stage = modal.stage();
      if (stage === 'picker' || stage === 'done' || stage === 'error') break;
      await new Promise(resolve => setTimeout(resolve, 25));
    }
    await fixture.whenStable();
    fixture.detectChanges();
  }

  it('keeps the terminal counts when the job is still parsing on the first poll', async () => {
    jobs.responses = [jobRow('processing', PARSING_PROGRESS), jobRow('complete', COMPLETE_PROGRESS)];

    await chooseExport();
    expect(modal.stage()).toBe('ready');

    await runImport();

    expect(jobs.calls).toBeGreaterThan(1);
    expect(modal.progress()?.imported).toBe(115);
    expect(modal.stage()).toBe('picker');
    expect(chats.listChatsPageCalls).toEqual([IMPORTED_IDS.join(',')]);
  });

  it('goes on after a status check that fails', async () => {
    jobs.responses = [jobRow('complete', COMPLETE_PROGRESS)];
    vi.spyOn(jobs, 'getJob').mockReturnValueOnce(throwError(() => new Error('offline')));

    await chooseExport();
    await runImport();

    expect(modal.stage()).toBe('picker');
    expect(modal.progress()?.imported).toBe(115);
  });

  it('reports the dedup summary when every conversation was already imported', async () => {
    jobs.responses = [jobRow('complete', JSON.stringify({ phase: 'complete', source: 'openai', total: 115, imported: 0, skipped: 115 }))];

    await chooseExport();
    await runImport();

    expect(modal.stage()).toBe('done');
    expect(modal.progress()?.skipped).toBe(115);
    expect(fixture.nativeElement.textContent).toContain('No new threads');
  });

  it('says how many threads could not be imported, on the picker and the summary', async () => {
    jobs.responses = [
      jobRow(
        'complete',
        JSON.stringify({ phase: 'complete', source: 'openai', total: 3, imported: 2, skipped: 0, failed: 1, imported_ids: IMPORTED_IDS }),
      ),
    ];
    await chooseExport();
    await runImport();
    expect(modal.stage()).toBe('picker');
    expect(fixture.nativeElement.textContent).toContain('1 thread could not be imported');

    modal.skipPicker();
    fixture.detectChanges();
    expect(modal.stage()).toBe('done');
    expect(fixture.nativeElement.textContent).toContain('Imported 2 threads');
    expect(fixture.nativeElement.textContent).toContain('1 thread could not be imported');
  });

  it('adds up what failed across the parts of a large export', async () => {
    const part = (imported: number, failed: number): Job =>
      jobRow('complete', JSON.stringify({ phase: 'complete', total: 5, imported, skipped: 5 - imported, failed }));
    jobs.responses = [part(0, 2), part(0, 1)];
    vi.spyOn(TestBed.inject(ConversationImportChunkService), 'splitExport').mockResolvedValue({
      chunks: [new Blob(['[]']), new Blob(['[]'])],
      totalConversations: 13,
    });
    await chooseExport();
    await runImport();

    expect(modal.stage()).toBe('done');
    expect(modal.progress()?.failed).toBe(3);
    expect(fixture.nativeElement.textContent).toContain('3 threads could not be imported');
  });

  it('unarchives each picked thread and starts its summary right away', async () => {
    jobs.responses = [jobRow('complete', COMPLETE_PROGRESS)];
    await chooseExport();
    await runImport();
    expect(modal.stage()).toBe('picker');

    modal.toggleSelect(IMPORTED_IDS[0]);
    modal.prepareSelected();
    await fixture.whenStable();

    // Unarchiving alone no longer starts the summary, so the picker asks for it explicitly.
    expect(chats.calls).toEqual([`patch:${IMPORTED_IDS[0]}`, `rehydrate:${IMPORTED_IDS[0]}`]);
    expect(modal.preparedCount()).toBe(1);
    expect(modal.stage()).toBe('done');
  });

  it('notifies the parent once so the archive list refreshes', async () => {
    jobs.responses = [jobRow('complete', COMPLETE_PROGRESS)];

    await chooseExport();
    await runImport();

    expect(fixture.componentInstance.importedEvents).toBe(1);
  });

  it('reports the threads that could not be prepared and still prepares the others', async () => {
    jobs.responses = [jobRow('complete', COMPLETE_PROGRESS)];
    chats.failing.add(IMPORTED_IDS[0]);
    await chooseExport();
    await runImport();

    modal.toggleSelect(IMPORTED_IDS[0]);
    modal.toggleSelect(IMPORTED_IDS[1]);
    modal.prepareSelected();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(chats.calls).toContain(`rehydrate:${IMPORTED_IDS[1]}`);
    expect(modal.preparedCount()).toBe(1);
    expect(fixture.nativeElement.textContent).toContain('1 of 2 threads could not be prepared');
    // Once for the import, once for the thread that was brought back.
    expect(fixture.componentInstance.importedEvents).toBe(2);
  });

  it('offers threads to prepare after an import too large to list by id', async () => {
    const ids = Array.from({ length: 201 }, (_, i) => `imported-${i}`);
    const progress = { ...JSON.parse(COMPLETE_PROGRESS), imported: 201, total: 201, imported_ids: ids };
    jobs.responses = [jobRow('complete', JSON.stringify(progress))];
    chats.listed = ['from-an-earlier-import', ...ids.slice(100)];
    await chooseExport();
    await runImport();

    expect(chats.filters).toEqual([{ archived: true, source: 'openai' }]);
    expect(modal.stage()).toBe('picker');
    expect(modal.candidates().map(chat => chat.id)).toEqual(ids.slice(100, 130));
  });

  describe('when the import runs into trouble', () => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'setInterval', 'clearInterval', 'Date'] });
    });
    afterEach(() => {
      vi.useRealTimers();
    });

    async function runFor(ms: number): Promise<void> {
      modal.startImport();
      await vi.advanceTimersByTimeAsync(ms);
      fixture.detectChanges();
    }

    it('keeps going when checking on it fails now and then', async () => {
      const offline = new Error('offline');
      jobs.responses = [offline, offline, jobRow('processing', PARSING_PROGRESS), offline, jobRow('complete', COMPLETE_PROGRESS)];
      await chooseExport();
      await runFor(10_000);

      expect(modal.stage()).toBe('picker');
      expect(modal.progress()?.imported).toBe(115);
    });

    it('gives up when the server stays out of reach', async () => {
      jobs.responses = [new Error('offline')];
      await chooseExport();
      await runFor(60_000);

      expect(modal.stage()).toBe('error');
      expect(modal.errorMsg()).toContain('Lost contact with the server');
      expect(jobs.calls).toBe(30);
      expect(fixture.componentInstance.importedEvents).toBe(0);
    });

    it('says how many threads made it when a later part fails', async () => {
      (TestBed.inject(ConversationImportChunkService) as unknown as StubChunkService).parts = 3;
      jobs.responses = [jobRow('complete', COMPLETE_PROGRESS), { ...jobRow('failed', PARSING_PROGRESS), error: 'Unreadable part' }];
      await chooseExport();
      await runFor(5_000);

      expect(modal.stage()).toBe('error');
      const text = fixture.nativeElement.textContent.replace(/\s+/g, ' ');
      expect(text).toContain('Unreadable part');
      expect(text).toContain('115 threads were imported before it stopped');
      expect(fixture.componentInstance.importedEvents).toBe(1);
    });
  });

  it('warns about files in the .zip it could not read, before and after importing', async () => {
    const zip = TestBed.inject(ConversationZipService);
    vi.spyOn(zip, 'extractConversationsJson').mockResolvedValue({
      blob: new Blob(['[{"id":"a"}]']),
      unreadableFiles: ['conversations-001.json'],
    });
    jobs.responses = [jobRow('complete', COMPLETE_PROGRESS)];
    const input = { files: [new File(['zip'], 'export.zip', { type: 'application/zip' })], value: '' };
    await modal.onFileSelected({ target: input } as unknown as Event);
    fixture.detectChanges();
    expect(modal.stage()).toBe('ready');
    expect(fixture.nativeElement.textContent).toContain('Could not read conversations-001.json');

    await runImport();
    modal.skipPicker();
    fixture.detectChanges();
    expect(fixture.nativeElement.textContent).toContain('Could not read conversations-001.json');
  });
});

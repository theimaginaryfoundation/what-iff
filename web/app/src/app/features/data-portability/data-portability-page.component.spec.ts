import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { Router } from '@angular/router';
import { of, throwError } from 'rxjs';

import { ACTIVE_ACCOUNT_IMPORT_JOB_STORAGE_KEY, AccountExportService } from '../../core/services/account-export.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { PersonalityService } from '../../core/services/personality.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { AccountArchiveService } from './account-archive.service';
import { DataPortabilityPageComponent } from './data-portability-page.component';
import { ExportDeliveryService } from '../../extensions/export-delivery.service';

describe('DataPortabilityPageComponent', () => {
  let router: { navigate: ReturnType<typeof vi.fn> };
  let confirmation: { confirm: ReturnType<typeof vi.fn> };
  let personalities: { invalidate: ReturnType<typeof vi.fn>; listAllPersonalities: ReturnType<typeof vi.fn> };
  let threadList: { refresh: ReturnType<typeof vi.fn> };
  let accountExport: {
    getActivity: ReturnType<typeof vi.fn>;
    getImportStatus: ReturnType<typeof vi.fn>;
    activeImportJobId: ReturnType<typeof signal<string | null>>;
    clearActiveImport: ReturnType<typeof vi.fn>;
  };

  beforeEach(async () => {
    sessionStorage.clear();
    router = { navigate: vi.fn().mockName('Router.navigate') };
    confirmation = { confirm: vi.fn().mockResolvedValue(false) };
    personalities = {
      invalidate: vi.fn().mockName('PersonalityService.invalidate'),
      listAllPersonalities: vi.fn().mockReturnValue(of([{ id: 'p-1', name: 'Nova' }])),
    };
    threadList = { refresh: vi.fn().mockResolvedValue(undefined) };
    accountExport = {
      getActivity: vi.fn().mockReturnValue(of([])),
      getImportStatus: vi.fn().mockReturnValue(of({ status: 'complete', progress: '{"message":"Import complete."}' })),
      activeImportJobId: signal<string | null>(null),
      clearActiveImport: vi.fn().mockImplementation(() => accountExport.activeImportJobId.set(null)),
    };

    await TestBed.configureTestingModule({
      imports: [DataPortabilityPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: Router, useValue: router },
        { provide: ConfirmationService, useValue: confirmation },
        { provide: PersonalityService, useValue: personalities },
        { provide: ThreadListService, useValue: threadList },
        { provide: AccountArchiveService, useValue: { inspect: vi.fn() } },
        { provide: AccountExportService, useValue: accountExport },
        {
          provide: ExportDeliveryService,
          useValue: {
            copy: {
              description: 'Local export description',
              confirmation: 'Local export confirmation',
              completed: 'Local export complete',
            },
          },
        },
      ],
    })
      .overrideComponent(DataPortabilityPageComponent, { set: { template: '' } })
      .compileComponents();
  });

  afterEach(() => sessionStorage.clear());

  it('refreshes the activity log and the thread list after a chat import', () => {
    const page = TestBed.createComponent(DataPortabilityPageComponent).componentInstance;
    accountExport.getActivity.mockClear();

    page.onChatsImported();

    expect(accountExport.getActivity).toHaveBeenCalledTimes(1);
    expect(threadList.refresh).toHaveBeenCalledTimes(1);
  });

  it('opens the CSV memory import with the personalities its rows may name', () => {
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);
    const page = fixture.componentInstance;
    expect(page.memoryImportOpen()).toBe(false);

    page.openMemoryImport();

    expect(page.memoryPersonalities()).toEqual([{ id: 'p-1', label: 'Nova' }]);
    expect(page.memoryImportOpen()).toBe(true);
  });

  it('still opens the CSV memory import when personalities fail to load', () => {
    personalities.listAllPersonalities.mockReturnValue(throwError(() => new Error('offline')));
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);

    fixture.componentInstance.openMemoryImport();

    expect(fixture.componentInstance.memoryPersonalities()).toEqual([]);
    expect(fixture.componentInstance.memoryImportOpen()).toBe(true);
  });

  it('returns to the Thread Manager when closed', () => {
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);

    fixture.componentInstance.close();

    expect(router.navigate).toHaveBeenCalledWith(['/chat']);
  });

  it('uses grammatical item lists in the account-import confirmation', async () => {
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);
    const component = fixture.componentInstance;
    (component as any).pendingFile = new File(['zip'], 'account.zip', { type: 'application/zip' });
    component.selectedPersonalityIds.set(new Set(['personality-1']));
    component.selectedConversationIds.set(new Set(['thread-1']));
    component.includeMemories.set(true);
    component.includeSetup.set(false);

    await component.startSelectedImport();

    expect(confirmation.confirm).toHaveBeenCalledWith(
      expect.objectContaining({
        message: expect.stringContaining('1 personality, 1 thread, and memories and entities'),
      }),
    );
  });

  it('sends the skills, modes and jobs choice, and lets it be the only one', async () => {
    const importAccount = vi.fn().mockReturnValue(of({ id: 'job-1' }));
    Object.assign(accountExport, { importAccount, trackActiveImport: vi.fn() });
    confirmation.confirm.mockResolvedValue(true);
    const component = TestBed.createComponent(DataPortabilityPageComponent).componentInstance;
    (component as any).pendingFile = new File(['zip'], 'account.zip', { type: 'application/zip' });
    component.includeMemories.set(false);
    component.includeSetup.set(false);
    expect(component.nothingSelected()).toBe(true);
    component.includeSetup.set(true);
    expect(component.nothingSelected()).toBe(false);

    await component.startSelectedImport();

    expect(importAccount).toHaveBeenCalledWith(expect.any(File), {
      personality_ids: [],
      conversation_ids: [],
      include_memories: false,
      include_setup: true,
    });
  });

  it('uses the build-specific export delivery copy before confirmation', async () => {
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);

    await fixture.componentInstance.requestAccountExport();

    expect(confirmation.confirm).toHaveBeenCalledWith(
      expect.objectContaining({
        confirmText: 'Confirm export',
        message: 'Local export confirmation',
      }),
    );
  });

  it('renders activity outcome and detail from structured metadata', () => {
    const fixture = TestBed.createComponent(DataPortabilityPageComponent);
    const failedEntry = {
      occurred_at: '2026-09-16T12:00:00Z',
      category: 'account_export',
      action: 'completed',
      message: 'Account export completed',
      metadata: { success: false, exported_count: 2 },
    };

    expect(fixture.componentInstance.activityFailed(failedEntry)).toBe(true);
    expect(fixture.componentInstance.activityDetail(failedEntry)).toBe('Account export completed — success: false, exported count: 2');
  });

  it('keeps watching an import when one read of its status fails', async () => {
    accountExport.getImportStatus
      .mockReturnValueOnce(throwError(() => new Error('Bad gateway')))
      .mockReturnValue(of({ status: 'complete', progress: '{"message":"Import complete."}' }));
    accountExport.activeImportJobId.set('import-job-1');
    const component = TestBed.createComponent(DataPortabilityPageComponent).componentInstance;
    TestBed.tick();
    await vi.waitFor(() => expect(component.importMessage()).toBe('Reconnecting…'));
    expect(component.importing()).toBe(true);
    expect(component.importError()).toBeNull();
    await vi.waitFor(() => expect(component.importPhase()).toBe('complete'), { timeout: 4000 });
  });

  it('resumes an active account import after returning to the page', async () => {
    sessionStorage.setItem(ACTIVE_ACCOUNT_IMPORT_JOB_STORAGE_KEY, 'import-job-1');
    accountExport.activeImportJobId.set('import-job-1');

    const fixture = TestBed.createComponent(DataPortabilityPageComponent);
    await vi.waitFor(() => expect(accountExport.getImportStatus).toHaveBeenCalledWith('import-job-1'));

    expect(fixture.componentInstance.importPhase()).toBe('complete');
    expect(fixture.componentInstance.importMessage()).toBe('Import complete.');
    expect(accountExport.clearActiveImport).toHaveBeenCalled();
    // The restore may have added personalities, so cached pickers must refetch (#318).
    expect(personalities.invalidate).toHaveBeenCalled();
  });
});

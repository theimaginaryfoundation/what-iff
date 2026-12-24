import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { of, throwError } from 'rxjs';

import { AccountExportService } from '../../core/services/account-export.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { ExportDeliveryService } from '../../extensions/export-delivery.service';
import { FilesExportCardComponent, completedMessage, filesExportCopy, filesExportStatusLine } from './files-export-card.component';

describe('FilesExportCardComponent', () => {
  let confirmation: { confirm: ReturnType<typeof vi.fn> };
  let accountExport: {
    enqueueFilesExport: ReturnType<typeof vi.fn>;
    getFilesExportStatus: ReturnType<typeof vi.fn>;
  };
  let delivery: { copy: Record<string, unknown> };

  beforeEach(async () => {
    confirmation = { confirm: vi.fn().mockResolvedValue(true) };
    accountExport = {
      enqueueFilesExport: vi.fn().mockReturnValue(of({ id: 'files-job-1', status: 'pending' })),
      getFilesExportStatus: vi.fn().mockReturnValue(
        of({
          id: 'files-job-1',
          status: 'complete',
          progress: JSON.stringify({ phase: 'complete', counts: { files: 12, missing: 1, parts: 2 }, parts: 2, bytes: 3 * 1024 * 1024 }),
        }),
      ),
    };
    delivery = {
      copy: {
        description: 'Account description',
        confirmation: 'Account confirmation',
        completed: 'Account complete',
        files: { description: 'Files description', confirmation: 'Files confirmation', completed: 'Files are ready.' },
      },
    };

    await TestBed.configureTestingModule({
      imports: [FilesExportCardComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: ConfirmationService, useValue: confirmation },
        { provide: AccountExportService, useValue: accountExport },
        { provide: ExportDeliveryService, useValue: delivery },
      ],
    })
      .overrideComponent(FilesExportCardComponent, { set: { template: '' } })
      .compileComponents();
  });

  it('confirms with the files delivery copy, then polls the job to completion', async () => {
    const fixture = TestBed.createComponent(FilesExportCardComponent);
    const component = fixture.componentInstance;
    const finished = vi.fn();
    component.finished.subscribe(finished);

    await component.requestFilesExport();

    expect(confirmation.confirm).toHaveBeenCalledWith(
      expect.objectContaining({ confirmText: 'Export files', message: 'Files confirmation' }),
    );
    await vi.waitFor(() => expect(component.phase()).toBe('complete'));
    expect(accountExport.getFilesExportStatus).toHaveBeenCalledWith('files-job-1');
    expect(component.message()).toBe(
      'Files are ready. 12 files, 3.0 MB, in 2 parts; 1 could not be found in storage and are listed in the manifest.',
    );
    expect(component.running()).toBe(false);
    expect(finished).toHaveBeenCalled();
  });

  it('does nothing when the confirmation is declined', async () => {
    confirmation.confirm.mockResolvedValue(false);
    const component = TestBed.createComponent(FilesExportCardComponent).componentInstance;

    await component.requestFilesExport();

    expect(accountExport.enqueueFilesExport).not.toHaveBeenCalled();
    expect(component.phase()).toBe('idle');
  });

  it('shows the server message when a files export is already running', async () => {
    accountExport.enqueueFilesExport.mockReturnValue(throwError(() => new Error('A files export is already in progress.')));
    const component = TestBed.createComponent(FilesExportCardComponent).componentInstance;

    await component.requestFilesExport();

    expect(component.phase()).toBe('failed');
    expect(component.message()).toBe('A files export is already in progress.');
    expect(component.running()).toBe(false);
  });

  it('goes on after a status check that fails', async () => {
    vi.useFakeTimers();
    try {
      const component = TestBed.createComponent(FilesExportCardComponent).componentInstance;
      accountExport.getFilesExportStatus.mockReturnValueOnce(throwError(() => new Error('offline')));
      await component.requestFilesExport();
      vi.advanceTimersByTime(100);
      expect(component.phase()).toBe('queued');
      expect(component.running()).toBe(true);
      vi.advanceTimersByTime(2000);
      expect(component.phase()).toBe('complete');
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps watching when one read of the status fails', async () => {
    accountExport.getFilesExportStatus.mockReturnValueOnce(throwError(() => new Error('Bad gateway')));
    const component = TestBed.createComponent(FilesExportCardComponent).componentInstance;

    await component.requestFilesExport();

    await vi.waitFor(() => expect(component.message()).toBe('Reconnecting…'));
    expect(component.running()).toBe(true);
    await vi.waitFor(() => expect(component.phase()).toBe('complete'), { timeout: 4000 });
  });

  it('reports a failed job with its message', async () => {
    accountExport.getFilesExportStatus.mockReturnValue(
      of({ id: 'files-job-1', status: 'failed', error: 'boom', progress: '{"phase":"failed","message":"Failed to store files export"}' }),
    );
    const component = TestBed.createComponent(FilesExportCardComponent).componentInstance;

    await component.requestFilesExport();

    await vi.waitFor(() => expect(component.phase()).toBe('failed'));
    expect(component.message()).toBe('Failed to store files export');
  });
});

describe('filesExportCopy', () => {
  it('falls back to delivery-neutral copy with the overlay’s completed line when it has no files copy', () => {
    const copy = filesExportCopy({ completed: 'We emailed you a link.' });

    expect(copy.completed).toBe('We emailed you a link.');
    expect(copy.description).toContain('ZIP');
    expect(copy.confirmation).toContain('Export files');
    expect(copy.confirmation).not.toMatch(/API logs|email/i);
  });
});

describe('filesExportStatusLine', () => {
  it('describes each phase', () => {
    expect(filesExportStatusLine('queued', { message: 'Waiting for another export to finish…' })).toBe(
      'Waiting for another export to finish…',
    );
    expect(filesExportStatusLine('building', null)).toBe('Gathering your files…');
    expect(filesExportStatusLine('building', { counts: { files: 40 }, bytes: 2048 })).toBe('Archiving your files… 40 so far (2 KB).');
    expect(filesExportStatusLine('uploading', { counts: { files: 40 } })).toBe('Finishing your files export…');
  });
});

describe('completedMessage', () => {
  it('says there was nothing to export instead of promising links', () => {
    expect(
      completedMessage({ counts: { files: 0, missing: 2 }, message: 'You have no stored files to export.' }, 'Check your email.'),
    ).toBe('You have no stored files to export.');
  });

  it('follows the delivery line with one size: the files themselves', () => {
    expect(completedMessage({ counts: { files: 1 }, parts: 1, bytes: 1536 }, 'Ready.')).toBe('Ready. 1 file, 2 KB.');
  });
});

import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { of, throwError } from 'rxjs';

import { AccountDeletionService } from '../../core/services/account-deletion.service';
import { AccountExportService } from '../../core/services/account-export.service';
import { AuthService } from '../../core/services/auth.service';
import { PendingDeletionPageComponent } from './pending-deletion-page.component';

describe('PendingDeletionPageComponent', () => {
  let fixture: ComponentFixture<PendingDeletionPageComponent>;
  let service: { status: ReturnType<typeof vi.fn>; restore: ReturnType<typeof vi.fn> };
  let auth: { checkAuthState: ReturnType<typeof vi.fn>; logoutPreferred: ReturnType<typeof vi.fn> };
  let router: { navigateByUrl: ReturnType<typeof vi.fn> };
  let exports: { enqueue: ReturnType<typeof vi.fn> };

  async function render(): Promise<void> {
    fixture = TestBed.createComponent(PendingDeletionPageComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  beforeEach(async () => {
    service = {
      status: vi.fn(() => of({ status: 'scheduled', scheduled_for: '2026-12-15T10:00:00Z', grace_days: 14, self_service: true })),
      restore: vi.fn(() => of({ status: 'none', grace_days: 14, self_service: true })),
    };
    auth = { checkAuthState: vi.fn(), logoutPreferred: vi.fn(() => Promise.resolve()) };
    router = { navigateByUrl: vi.fn(() => Promise.resolve(true)) };
    exports = { enqueue: vi.fn(() => of({ id: 'job-1' })) };
    await TestBed.configureTestingModule({
      imports: [PendingDeletionPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AccountDeletionService, useValue: service },
        { provide: AuthService, useValue: auth },
        { provide: Router, useValue: router },
        { provide: AccountExportService, useValue: exports },
      ],
    }).compileComponents();
  });

  it('shows the deletion date and restores the account', async () => {
    await render();
    const el = fixture.nativeElement as HTMLElement;
    expect(el.textContent).toContain('scheduled for deletion');
    expect(el.querySelector('[data-testid="pending-deletion-date"]')?.textContent).toContain('2026');

    await fixture.componentInstance.restore();
    expect(service.restore).toHaveBeenCalled();
    expect(auth.checkAuthState).toHaveBeenCalled();
    expect(router.navigateByUrl).toHaveBeenCalledWith('/');
  });

  it('says when it is too late to restore', async () => {
    service.restore.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 410 })));
    await render();
    await fixture.componentInstance.restore();
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('can no longer be undone');
  });

  it('says nothing about the schedule when the status cannot be read, and offers another try', async () => {
    service.status.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 0 })));
    await render();
    const el = fixture.nativeElement as HTMLElement;
    expect(el.textContent).not.toContain('not scheduled for deletion');
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Could not load');

    (el.querySelector('[data-testid="pending-deletion-retry"] button') as HTMLButtonElement).click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(el.querySelector('[data-testid="pending-deletion-date"]')).not.toBeNull();
  });

  it('signs out', async () => {
    await render();
    fixture.componentInstance.signOut();
    expect(auth.logoutPreferred).toHaveBeenCalled();
  });

  it('can still export the data while locked', async () => {
    await render();
    await fixture.componentInstance.exportData();
    fixture.detectChanges();
    expect(exports.enqueue).toHaveBeenCalled();
    expect((fixture.nativeElement as HTMLElement).querySelector('[data-testid="pending-deletion-export-sent"]')).not.toBeNull();
  });

  it("shows the server's reason when the export is refused", async () => {
    exports.enqueue.mockReturnValue(throwError(() => new Error('An export was requested recently')));
    await render();
    await fixture.componentInstance.exportData();
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('requested recently');
  });
});

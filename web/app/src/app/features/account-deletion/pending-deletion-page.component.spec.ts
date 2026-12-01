import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { of, throwError } from 'rxjs';

import { AccountDeletionService } from '../../core/services/account-deletion.service';
import { AuthService } from '../../core/services/auth.service';
import { PendingDeletionPageComponent } from './pending-deletion-page.component';

describe('PendingDeletionPageComponent', () => {
  let fixture: ComponentFixture<PendingDeletionPageComponent>;
  let service: { status: ReturnType<typeof vi.fn>; restore: ReturnType<typeof vi.fn> };
  let auth: { checkAuthState: ReturnType<typeof vi.fn>; logoutPreferred: ReturnType<typeof vi.fn> };
  let router: { navigateByUrl: ReturnType<typeof vi.fn> };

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
    await TestBed.configureTestingModule({
      imports: [PendingDeletionPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AccountDeletionService, useValue: service },
        { provide: AuthService, useValue: auth },
        { provide: Router, useValue: router },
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

  it('signs out', async () => {
    await render();
    fixture.componentInstance.signOut();
    expect(auth.logoutPreferred).toHaveBeenCalled();
  });
});

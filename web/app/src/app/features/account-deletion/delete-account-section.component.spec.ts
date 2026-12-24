import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router } from '@angular/router';
import { of, throwError } from 'rxjs';

import { AccountDeletionStatus } from '../../core/models/account-deletion.model';
import { AccountDeletionService } from '../../core/services/account-deletion.service';
import { DeleteAccountSectionComponent } from './delete-account-section.component';

const base: AccountDeletionStatus = {
  status: 'none',
  grace_days: 14,
  grace_seconds: 14 * 86400,
  self_service: true,
  email_hint: 'g***@example.com',
};

describe('DeleteAccountSectionComponent', () => {
  let fixture: ComponentFixture<DeleteAccountSectionComponent>;
  let service: {
    status: ReturnType<typeof vi.fn>;
    sendCode: ReturnType<typeof vi.fn>;
    confirm: ReturnType<typeof vi.fn>;
  };
  let router: { navigateByUrl: ReturnType<typeof vi.fn> };

  const el = () => fixture.nativeElement as HTMLElement;
  const q = (id: string) => el().querySelector(`[data-testid="${id}"]`) as HTMLElement | null;
  const click = async (id: string) => {
    (q(id)!.querySelector('button') ?? q(id)!).click();
    await fixture.whenStable();
    fixture.detectChanges();
  };

  beforeEach(async () => {
    service = {
      status: vi.fn(() => of(base)),
      sendCode: vi.fn(() => of({ ...base, status: 'awaiting_verification', code_expires_at: new Date().toISOString() })),
      confirm: vi.fn(() => of({ ...base, status: 'scheduled', scheduled_for: new Date().toISOString() })),
    };
    router = { navigateByUrl: vi.fn(() => Promise.resolve(true)) };
    await TestBed.configureTestingModule({
      imports: [DeleteAccountSectionComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AccountDeletionService, useValue: service },
        { provide: Router, useValue: router },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(DeleteAccountSectionComponent);
    fixture.detectChanges();
  });

  it('offers another try, and a way out, when the status cannot be read', async () => {
    service.status.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 0 })));
    await click('delete-account-start');
    expect(el().textContent).not.toContain('Loading…');
    expect(q('delete-account-error')?.textContent).toContain('Could not load');

    await click('delete-account-close');
    expect(q('delete-account-start')).not.toBeNull();

    await click('delete-account-start');
    service.status.mockReturnValue(of(base));
    await click('delete-account-retry');
    expect(q('delete-account-send-code')).not.toBeNull();
    expect(q('delete-account-error')).toBeNull();
  });

  it('explains, emails a code, and schedules the deletion with it', async () => {
    const scheduled = vi.fn();
    fixture.componentInstance.scheduled.subscribe(scheduled);

    await click('delete-account-start');
    expect(el().textContent).toContain('after 14 days');
    expect(q('delete-account-why-code')?.textContent).toContain('nobody can delete your account with just a signed-in session');
    expect(el().textContent).toContain('g***@example.com');

    await click('delete-account-send-code');
    expect(service.sendCode).toHaveBeenCalled();

    fixture.componentInstance.code = '123456';
    fixture.detectChanges();
    await fixture.componentInstance.confirm();

    expect(service.confirm).toHaveBeenCalledWith('123456');
    expect(scheduled).toHaveBeenCalled();
    expect(router.navigateByUrl).toHaveBeenCalledWith('/account-deletion');
  });

  it('says so when the code is wrong', async () => {
    service.confirm.mockReturnValue(
      throwError(() => new HttpErrorResponse({ status: 400, error: { code: 'account_deletion_code_invalid', message: 'bad' } })),
    );
    await click('delete-account-start');
    await click('delete-account-send-code');
    fixture.componentInstance.code = '000000';
    await fixture.componentInstance.confirm();
    fixture.detectChanges();
    expect(q('delete-account-error')?.textContent).toContain('wrong or has expired');
    expect(router.navigateByUrl).not.toHaveBeenCalled();
  });

  it('explains why an account that cannot delete itself here cannot', async () => {
    service.status.mockReturnValue(of({ ...base, self_service: false, reason: 'Your organisation manages this account' }));
    await click('delete-account-start');
    expect(q('delete-account-not-self-service')?.textContent).toContain('Your organisation manages this account');
    expect(q('delete-account-send-code')).toBeNull();
  });

  it('resumes at the code step when a code is already out', async () => {
    service.status.mockReturnValue(of({ ...base, status: 'awaiting_verification' }));
    await click('delete-account-start');
    expect(q('delete-account-code')).not.toBeNull();
  });

  it('words a short grace period in its own unit, not "0 days"', async () => {
    service.status.mockReturnValue(of({ ...base, grace_days: 0, grace_seconds: 180 }));
    await click('delete-account-start');
    expect(el().textContent).toContain('after 3 minutes');
  });
});

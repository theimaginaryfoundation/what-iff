import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { environment } from '../../../environments/environment';
import { UserResponse } from '../../core/models/user.model';
import { AuthService } from '../../core/services/auth.service';
import { TourInviteComponent } from './tour-invite.component';

const URL = `${environment.apiUrl}/learning`;

describe('TourInviteComponent', () => {
  let http: HttpTestingController;
  const currentUser = signal<UserResponse | null>(null);

  function setUp(daysOld: number): ComponentFixture<TourInviteComponent> {
    currentUser.set({ id: 'user-1', created_at: new Date(Date.now() - daysOld * 86_400_000).toISOString() } as UserResponse);
    return TestBed.createComponent(TourInviteComponent);
  }

  async function settle(fixture: ComponentFixture<TourInviteComponent>, completed: string[]): Promise<void> {
    fixture.detectChanges();
    http.expectOne(URL).flush({ completed, rewards: {} });
    // The answer is awaited in the service before the card can follow it.
    await new Promise(resolve => setTimeout(resolve));
    await fixture.whenStable();
  }

  const card = (fixture: ComponentFixture<TourInviteComponent>) =>
    (fixture.nativeElement as HTMLElement).querySelector('[data-testid="tour-invite"]');

  beforeEach(() => {
    localStorage.clear();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        { provide: AuthService, useValue: { currentUser } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('invites a new account that has not taken a tour', async () => {
    const fixture = setUp(1);
    await settle(fixture, []);
    expect(card(fixture)).not.toBeNull();
  });

  it('leaves alone an account that has finished a lesson', async () => {
    const fixture = setUp(1);
    await settle(fixture, ['jobs']);
    expect(card(fixture)).toBeNull();
  });

  it('does not even ask about an account that is not new', async () => {
    const fixture = setUp(90);
    await fixture.whenStable();
    expect(card(fixture)).toBeNull();
  });

  it('stays away after "Not now"', async () => {
    const fixture = setUp(1);
    await settle(fixture, []);
    card(fixture)!.querySelector<HTMLButtonElement>('[data-testid="tour-invite-dismiss"]')!.click();
    await fixture.whenStable();
    expect(card(fixture)).toBeNull();

    const later = setUp(1);
    await later.whenStable();
    expect(card(later)).toBeNull();
  });

  it('is always on a page only newcomers see, without a way to dismiss it', async () => {
    const fixture = setUp(90);
    fixture.componentRef.setInput('always', true);
    await fixture.whenStable();
    expect(card(fixture)).not.toBeNull();
    expect(card(fixture)!.querySelector('[data-testid="tour-invite-dismiss"]')).toBeNull();
  });
});

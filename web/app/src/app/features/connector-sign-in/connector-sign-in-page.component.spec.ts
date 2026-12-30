import { HttpErrorResponse } from '@angular/common/http';
import { Location } from '@angular/common';
import { Component, provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { of, throwError } from 'rxjs';

import { ExternalAuthProvider, NoopExternalAuthProvider } from '../../core/auth/external-auth.provider';
import { LOAD_PAGE, authGuard } from '../../core/guards/auth.guard';
import { AuthService } from '../../core/services/auth.service';
import { ConnectorSignInService } from '../../core/services/connector-sign-in.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { keepSignInAnswer, keptSignInAnswer } from '../../core/utils/connector-sign-in-answer';
import { ConnectorSignInPageComponent } from './connector-sign-in-page.component';

describe('ConnectorSignInPageComponent', () => {
  const answer = { state: 's', code: 'c' };
  const api = { finishOAuth: vi.fn() };
  const tabs = { handOver: vi.fn() };
  const auth = { isLoggedIn: vi.fn(), checkAuthState: vi.fn(), needsFreshPage: vi.fn() };
  const router = { navigate: vi.fn(), navigateByUrl: vi.fn() };
  const location = { replaceState: vi.fn() };
  let fixture: ComponentFixture<ConnectorSignInPageComponent>;

  async function render(fragment: string | null): Promise<HTMLElement> {
    await TestBed.configureTestingModule({
      imports: [ConnectorSignInPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: MCPServerService, useValue: api },
        { provide: ConnectorSignInService, useValue: tabs },
        { provide: AuthService, useValue: auth },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: Router, useValue: router },
        { provide: Location, useValue: location },
        { provide: ActivatedRoute, useValue: { snapshot: { fragment } } },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(ConnectorSignInPageComponent);
    fixture.detectChanges();
    await vi.waitFor(() => expect(fixture.componentInstance.state() === 'working' && !router.navigateByUrl.mock.calls.length).toBe(false));
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  beforeEach(() => {
    vi.resetAllMocks();
    sessionStorage.clear();
    auth.isLoggedIn.mockReturnValue(true);
    api.finishOAuth.mockReturnValue(
      of({ success: true, message: 'ok', redirect_url: 'https://app.example.com/chat/1?oauth_status=success' }),
    );
  });

  it('finishes the sign-in and returns to where it was started', async () => {
    await render(btoa(JSON.stringify(answer)));
    expect(location.replaceState).toHaveBeenCalledWith('/connector-sign-in');
    expect(api.finishOAuth).toHaveBeenCalledExactlyOnceWith(answer);
    expect(tabs.handOver).not.toHaveBeenCalled();
    expect(router.navigateByUrl).toHaveBeenCalledWith('/chat/1?oauth_status=success', { replaceUrl: true });
    expect(keptSignInAnswer()).toBeNull();
  });

  const refused = (status: number, error: unknown = null) => throwError(() => new HttpErrorResponse({ status, error }));
  const button = (page: HTMLElement, name: string) =>
    page.querySelector<HTMLButtonElement>(`[data-testid="connector-sign-in-${name}"] button`);

  it('says so when another account started it, and does not try again', async () => {
    api.finishOAuth.mockReturnValue(refused(403, { error: 'This sign-in was started from another account' }));
    const page = await render(btoa(JSON.stringify(answer)));
    expect(page.textContent).toContain('started from another account');
    expect(button(page, 'retry')).toBeNull();
    expect(keptSignInAnswer()).toBeNull();
    expect(router.navigateByUrl).not.toHaveBeenCalled();
  });

  it('says why a sign-in did not work out, wherever it was started', async () => {
    api.finishOAuth.mockReturnValue(
      of({ success: false, message: 'The provider declined.', redirect_url: 'https://app.example.com/chat/1?oauth_status=error' }),
    );
    const page = await render(btoa(JSON.stringify(answer)));
    expect(page.querySelector('[role="alert"]')?.textContent).toBe('The provider declined.');
    expect(page.querySelector('h1')?.textContent).toBe("The connector wasn't connected");
    expect(router.navigateByUrl).not.toHaveBeenCalled();
    expect(button(page, 'retry')).toBeNull();
    expect(keptSignInAnswer()).toBeNull();
  });

  it.each([0, 401, 404, 409, 502])('keeps the answer after a %i, and finishes when tried again', async status => {
    api.finishOAuth.mockReturnValueOnce(refused(status));
    const page = await render(btoa(JSON.stringify(answer)));
    expect(keptSignInAnswer()).toEqual(answer);
    expect(page.querySelector('h1')?.textContent).toBe("The sign-in isn't confirmed yet");

    button(page, 'retry')!.click();
    await vi.waitFor(() => expect(router.navigateByUrl).toHaveBeenCalledWith('/chat/1?oauth_status=success', { replaceUrl: true }));
    expect(api.finishOAuth).toHaveBeenCalledTimes(2);
    expect(keptSignInAnswer()).toBeNull();
  });

  it('gives the answer up when the person leaves for the connectors', async () => {
    api.finishOAuth.mockReturnValue(refused(502));
    const page = await render(btoa(JSON.stringify(answer)));
    button(page, 'connectors')!.click();
    expect(router.navigateByUrl).toHaveBeenCalledWith('/integrations');
    expect(keptSignInAnswer()).toBeNull();
  });

  it('hands the answer over again when the other tab could not reach the server', async () => {
    auth.isLoggedIn.mockReturnValue(false);
    tabs.handOver.mockResolvedValueOnce({ success: false, message: 'offline', retry: true });
    tabs.handOver.mockResolvedValueOnce({ success: true, message: 'ok' });
    const page = await render(btoa(JSON.stringify(answer)));
    button(page, 'retry')!.click();
    await vi.waitFor(() => expect(fixture.componentInstance.state()).toBe('done'));
    expect(tabs.handOver).toHaveBeenCalledTimes(2);
    expect(keptSignInAnswer()).toBeNull();
  });

  it('without a session, lets the tab that started it finish', async () => {
    auth.isLoggedIn.mockReturnValue(false);
    tabs.handOver.mockResolvedValue({ success: true, message: 'ok' });
    const page = await render(btoa(JSON.stringify(answer)));
    expect(tabs.handOver).toHaveBeenCalledWith(answer);
    expect(api.finishOAuth).not.toHaveBeenCalled();
    expect(page.textContent).toContain('close this tab');
    expect(keptSignInAnswer()).toBeNull();
  });

  it('without that tab either, asks to sign in and keeps the answer until then', async () => {
    auth.isLoggedIn.mockReturnValue(false);
    tabs.handOver.mockResolvedValue(null);
    const page = await render(btoa(JSON.stringify(answer)));
    page.querySelector<HTMLButtonElement>('[data-testid="connector-sign-in-login"] button')!.click();
    expect(router.navigate).toHaveBeenCalledWith(['/auth/login'], { queryParams: { returnUrl: '/connector-sign-in' } });
    expect(keptSignInAnswer()).toEqual(answer);
    expect(api.finishOAuth).not.toHaveBeenCalled();
  });

  it('finishes a kept sign-in after the person signed in', async () => {
    keepSignInAnswer(answer);
    await render(null);
    expect(api.finishOAuth).toHaveBeenCalledExactlyOnceWith(answer);
  });

  it('takes the answer out of the address', async () => {
    auth.isLoggedIn.mockReturnValue(false);
    tabs.handOver.mockResolvedValue(null);
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([{ path: 'connector-sign-in', component: ConnectorSignInPageComponent }]),
        { provide: MCPServerService, useValue: api },
        { provide: ConnectorSignInService, useValue: tabs },
        { provide: AuthService, useValue: auth },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
      ],
    });
    const harness = await RouterTestingHarness.create();
    const page = await harness.navigateByUrl('/connector-sign-in#' + btoa(JSON.stringify(answer)), ConnectorSignInPageComponent);
    await vi.waitFor(() => expect(page.state()).toBe('signed-out'));
    expect(tabs.handOver).toHaveBeenCalledWith(answer);
    expect(TestBed.inject(Location).path(true)).toBe('/connector-sign-in');
  });

  // The two ways back from signing in: a screen that follows the return address, and one that opens
  // the app where it likes. The session before ended on this page, so the app loads from the start.
  it.each(['/connector-sign-in', '/chat/latest'])('finishes for someone who signed in and came back to %s', async cameBackTo => {
    @Component({ template: '' })
    class OtherPageComponent {}
    const loadPage = vi.fn();
    auth.isLoggedIn.mockReturnValue(false);
    auth.needsFreshPage.mockReturnValue(true);
    tabs.handOver.mockResolvedValue(null);
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([
          { path: 'connector-sign-in', component: ConnectorSignInPageComponent },
          { path: 'auth/login', component: OtherPageComponent },
          { path: 'chat/:id', component: OtherPageComponent, canActivate: [authGuard] },
        ]),
        { provide: MCPServerService, useValue: api },
        { provide: ConnectorSignInService, useValue: tabs },
        { provide: AuthService, useValue: auth },
        { provide: ExternalAuthProvider, useClass: NoopExternalAuthProvider },
        { provide: LOAD_PAGE, useValue: loadPage },
      ],
    });
    const harness = await RouterTestingHarness.create();
    const page = await harness.navigateByUrl('/connector-sign-in#' + btoa(JSON.stringify(answer)), ConnectorSignInPageComponent);
    await vi.waitFor(() => expect(page.state()).toBe('signed-out'));
    page.signIn();
    await vi.waitFor(() => expect(TestBed.inject(Router).url).toBe('/auth/login?returnUrl=%2Fconnector-sign-in'));

    auth.isLoggedIn.mockReturnValue(true);
    await harness.navigateByUrl(cameBackTo);
    if (cameBackTo !== '/connector-sign-in') {
      expect(loadPage).toHaveBeenCalledExactlyOnceWith(cameBackTo);
      expect(api.finishOAuth).not.toHaveBeenCalled();
      auth.needsFreshPage.mockReturnValue(false); // the page was loaded
      await harness.navigateByUrl(cameBackTo);
    }

    await vi.waitFor(() => expect(api.finishOAuth).toHaveBeenCalledExactlyOnceWith(answer));
    await vi.waitFor(() => expect(keptSignInAnswer()).toBeNull());
    if (cameBackTo === '/connector-sign-in') {
      await vi.waitFor(() => expect(loadPage).toHaveBeenCalledExactlyOnceWith('/chat/1?oauth_status=success'));
    } else {
      await vi.waitFor(() => expect(TestBed.inject(Router).url).toBe('/chat/1?oauth_status=success'));
    }
  });

  it('has nothing to do when opened by itself', async () => {
    const page = await render(null);
    expect(page.textContent).toContain('no sign-in to finish');
    expect(api.finishOAuth).not.toHaveBeenCalled();
  });
});

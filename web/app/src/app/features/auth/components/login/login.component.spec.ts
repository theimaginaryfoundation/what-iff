import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router, ActivatedRoute } from '@angular/router';

import { LoginComponent } from './login.component';
import { AuthService } from '../../../../core/services/auth.service';

describe('LoginComponent', () => {
  let authService: { login: ReturnType<typeof vi.fn> };
  let activatedRoute: { snapshot: { queryParams: Record<string, string> } };
  let router: { navigate: ReturnType<typeof vi.fn>; navigateByUrl: ReturnType<typeof vi.fn> };

  beforeEach(async () => {
    authService = { login: vi.fn().mockName('AuthService.login') };
    router = { navigate: vi.fn().mockName('Router.navigate'), navigateByUrl: vi.fn().mockName('Router.navigateByUrl') };
    activatedRoute = { snapshot: { queryParams: {} } };

    await TestBed.configureTestingModule({
      imports: [LoginComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AuthService, useValue: authService },
        { provide: Router, useValue: router },
        { provide: ActivatedRoute, useValue: activatedRoute },
      ],
    }).compileComponents();
  });

  it('does not submit while the form is invalid', async () => {
    const fixture = TestBed.createComponent(LoginComponent);
    const component = fixture.componentInstance;

    await component.onSubmit();

    expect(authService.login).not.toHaveBeenCalled();
  });

  it.each([
    ['/gallery?file=f-1&comment=c-1', '/gallery?file=f-1&comment=c-1'],
    ['//elsewhere.example', '/chat'],
    ['https://elsewhere.example', '/chat'],
  ])('returns to %s as %s', async (returnUrl, expected) => {
    authService.login.mockResolvedValue(undefined);
    activatedRoute.snapshot.queryParams = { returnUrl };
    const component = TestBed.createComponent(LoginComponent).componentInstance;
    component.loginForm.setValue({ username: 'gori', password: 'password1', remember: false });
    await component.onSubmit();
    expect(router.navigateByUrl).toHaveBeenCalledWith(expected);
  });

  it('logs in with the local provider and navigates to the return url', async () => {
    authService.login.mockResolvedValue(undefined);
    const fixture = TestBed.createComponent(LoginComponent);
    const component = fixture.componentInstance;
    component.loginForm.setValue({ username: 'gori', password: 'password1', remember: false });

    await component.onSubmit();

    expect(authService.login).toHaveBeenCalledWith({ username: 'gori', password: 'password1' }, 'local');
    expect(router.navigateByUrl).toHaveBeenCalledWith('/chat');
  });

  it('shows an error message when login fails', async () => {
    authService.login.mockRejectedValue(new Error('Incorrect username or password'));
    const fixture = TestBed.createComponent(LoginComponent);
    const component = fixture.componentInstance;
    component.loginForm.setValue({ username: 'gori', password: 'password1', remember: false });

    await component.onSubmit();

    expect(component.errorMessage()).toBe('Incorrect username or password');
    expect(router.navigateByUrl).not.toHaveBeenCalled();
    expect(component.isLoading()).toBe(false);
  });

  it('navigates to register', () => {
    const fixture = TestBed.createComponent(LoginComponent);
    fixture.componentInstance.navigateToRegister();
    expect(router.navigate).toHaveBeenCalledWith(['/auth/register']);
  });

  it('toggles password visibility without changing the entered value', () => {
    const fixture = TestBed.createComponent(LoginComponent);
    const component = fixture.componentInstance;
    component.loginForm.setValue({ username: 'gori', password: 'password1', remember: false });
    fixture.detectChanges();

    const passwordInput = fixture.nativeElement.querySelector('#password') as HTMLInputElement;
    expect(passwordInput.type).toBe('password');

    const toggle = fixture.nativeElement.querySelector('button[aria-label="Show password"]') as HTMLButtonElement;
    expect(toggle.getAttribute('aria-pressed')).toBe('false');

    toggle.click();
    fixture.detectChanges();

    expect(passwordInput.type).toBe('text');
    expect(component.loginForm.value.password).toBe('password1');
    expect(toggle.getAttribute('aria-label')).toBe('Hide password');
    expect(toggle.getAttribute('aria-pressed')).toBe('true');

    toggle.click();
    fixture.detectChanges();

    expect(passwordInput.type).toBe('password');
    expect(component.loginForm.value.password).toBe('password1');
  });
});

import { Component, inject, signal, ChangeDetectionStrategy } from '@angular/core';

import { FormBuilder, FormGroup, Validators, ReactiveFormsModule } from '@angular/forms';
import { Router, ActivatedRoute } from '@angular/router';
import { AuthService } from '../../../../core/services/auth.service';
import { UserLoginRequest } from '../../../../core/models/user.model';
import { CheckboxComponent } from '../../../../shared/ui/checkbox/checkbox.component';
import { PasswordFieldComponent } from '../../../../shared/ui/password-field/password-field.component';

/**
 * Local username/password sign-in against the built-in account store.
 */
@Component({
  selector: 'app-login',
  standalone: true,
  imports: [CheckboxComponent, ReactiveFormsModule, PasswordFieldComponent],
  templateUrl: './login.component.html',
  changeDetection: ChangeDetectionStrategy.Eager,
  styleUrls: ['./login.component.scss'],
})
export class LoginComponent {
  private fb: FormBuilder = inject(FormBuilder);
  private authService: AuthService = inject(AuthService);
  private router: Router = inject(Router);
  private route: ActivatedRoute = inject(ActivatedRoute);

  loginForm: FormGroup = this.fb.group({
    username: ['', [Validators.required]],
    password: ['', [Validators.required, Validators.minLength(8)]],
    remember: [false],
  });

  isLoading = signal(false);
  errorMessage = signal<string | null>(null);

  async onSubmit(): Promise<void> {
    if (!this.loginForm.valid) {
      return;
    }

    this.isLoading.set(true);
    this.errorMessage.set(null);

    const loginData: UserLoginRequest = {
      username: this.loginForm.value.username,
      password: this.loginForm.value.password,
    };

    try {
      await this.authService.login(loginData, 'local');
      // By URL, since the page asked for can carry a query string. Only a path in this app is followed.
      const returnUrl: unknown = this.route.snapshot.queryParams['returnUrl'];
      const target = typeof returnUrl === 'string' && /^\/(?!\/)/.test(returnUrl) ? returnUrl : '/chat';
      void this.router.navigateByUrl(target);
    } catch (error: any) {
      this.errorMessage.set(error?.message || 'Login failed. Please try again.');
    } finally {
      this.isLoading.set(false);
    }
  }

  navigateToRegister(): void {
    this.router.navigate(['/auth/register']);
  }
}

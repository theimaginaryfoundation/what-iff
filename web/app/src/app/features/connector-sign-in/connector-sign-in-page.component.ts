import { Location } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnInit, inject, signal } from '@angular/core';
import { ActivatedRoute, Router } from '@angular/router';
import { firstValueFrom } from 'rxjs';

import { ExternalAuthProvider } from '../../core/auth/external-auth.provider';
import { hasSession } from '../../core/guards/auth.guard';
import { MCPServerSignInAnswer } from '../../core/models/mcp-server.model';
import { AuthService } from '../../core/services/auth.service';
import { ConnectorSignInService } from '../../core/services/connector-sign-in.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import {
  CONNECTOR_SIGN_IN_PATH,
  dropSignInAnswer,
  keepSignInAnswer,
  keptSignInAnswer,
  mayFinishLater,
  parseSignInAnswer,
} from '../../core/utils/connector-sign-in-answer';
import { ButtonComponent } from '../../shared/ui/button/button.component';

type State = 'working' | 'signed-out' | 'done' | 'failed';

/**
 * Where a connector's provider sends people back to. The server connects an account only for the
 * person who started the sign-in, so this page brings it the provider's answer together with a
 * session: this tab's own, that of the tab the sign-in was started in, or a new one.
 */
@Component({
  selector: 'app-connector-sign-in-page',
  standalone: true,
  imports: [ButtonComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="connector-sign-in" data-testid="connector-sign-in-page">
      <section class="connector-sign-in__card" aria-labelledby="connector-sign-in-title">
        @switch (state()) {
          @case ('working') {
            <h1 id="connector-sign-in-title">Finishing the connector sign-in…</h1>
            <p class="connector-sign-in__muted" role="status">This takes a few seconds.</p>
          }
          @case ('signed-out') {
            <h1 id="connector-sign-in-title">Sign in to finish connecting</h1>
            <p>
              You're not signed in here. Sign in with the account you started from, within ten minutes, and the connector is set up right
              after.
            </p>
            <div class="connector-sign-in__actions">
              <ui-button variant="primary" data-testid="connector-sign-in-login" (activate)="signIn()">Sign in</ui-button>
            </div>
          }
          @case ('done') {
            <h1 id="connector-sign-in-title">Connector signed in</h1>
            <p role="status">You can close this tab and go back to the one you started from.</p>
          }
          @case ('failed') {
            <h1 id="connector-sign-in-title">{{ canRetry() ? "The sign-in isn't confirmed yet" : "The connector wasn't connected" }}</h1>
            <p role="alert" data-testid="connector-sign-in-error">{{ message() }}</p>
            <div class="connector-sign-in__actions">
              @if (canRetry()) {
                <ui-button variant="primary" data-testid="connector-sign-in-retry" (activate)="retry()">Try again</ui-button>
              }
              <ui-button
                [variant]="canRetry() ? 'secondary' : 'primary'"
                data-testid="connector-sign-in-connectors"
                (activate)="openConnectors()"
                >Go to connectors</ui-button
              >
            </div>
          }
        }
      </section>
    </main>
  `,
  styles: `
    .connector-sign-in {
      align-items: center;
      background: var(--bg-base);
      display: flex;
      justify-content: center;
      min-height: 100dvh;
      padding: 1.5rem 1rem;
    }
    .connector-sign-in__card {
      background: var(--bg-card);
      border: 1px solid var(--border);
      border-radius: 0.9rem;
      color: var(--text-primary);
      display: flex;
      flex-direction: column;
      gap: 0.85rem;
      max-width: 32rem;
      padding: 1.75rem;
      width: 100%;
    }
    h1 {
      font-size: 1.25rem;
      font-weight: 600;
      margin: 0;
    }
    p {
      line-height: 1.5;
      margin: 0;
    }
    .connector-sign-in__muted {
      color: var(--text-secondary);
      font-size: 0.9rem;
    }
    .connector-sign-in__actions {
      display: flex;
      flex-wrap: wrap;
      gap: 0.6rem;
      margin-top: 0.5rem;
    }
  `,
})
export class ConnectorSignInPageComponent implements OnInit {
  private readonly api = inject(MCPServerService);
  private readonly tabs = inject(ConnectorSignInService);
  private readonly auth = inject(AuthService);
  private readonly externalAuth = inject(ExternalAuthProvider);
  private readonly route = inject(ActivatedRoute);
  private readonly location = inject(Location);
  private readonly router = inject(Router);

  readonly state = signal<State>('working');
  readonly message = signal('');
  readonly canRetry = signal(false);

  async ngOnInit(): Promise<void> {
    const arrived = parseSignInAnswer(this.route.snapshot.fragment);
    // The answer holds a one-time code: out of the address bar and the history at once.
    this.location.replaceState(CONNECTOR_SIGN_IN_PATH);
    if (arrived) keepSignInAnswer(arrived);
    const answer = arrived ?? keptSignInAnswer();
    if (!answer) {
      this.fail('There is no sign-in to finish here. Start authentication again.');
      return;
    }
    await this.attempt(answer);
  }

  async retry(): Promise<void> {
    const answer = keptSignInAnswer();
    if (!answer) {
      this.fail('This sign-in is too old to finish. Start authentication again.');
      return;
    }
    this.state.set('working');
    await this.attempt(answer);
  }

  signIn(): void {
    void this.router.navigate(['/auth/login'], { queryParams: { returnUrl: CONNECTOR_SIGN_IN_PATH } });
  }

  openConnectors(): void {
    dropSignInAnswer(); // else the route guard would lead back here
    void this.router.navigateByUrl('/integrations');
  }

  private async attempt(answer: MCPServerSignInAnswer): Promise<void> {
    if (await hasSession(this.auth, this.externalAuth)) {
      await this.finish(answer);
      return;
    }
    const result = await this.tabs.handOver(answer);
    if (!result) {
      this.state.set('signed-out');
      return;
    }
    if (result.success) {
      dropSignInAnswer();
      this.state.set('done');
    } else {
      this.fail(result.message, result.retry);
    }
  }

  private async finish(answer: MCPServerSignInAnswer): Promise<void> {
    let back: URL;
    try {
      const { success, message, redirect_url } = await firstValueFrom(this.api.finishOAuth(answer));
      if (!success) {
        // Shown here, as not every page a sign-in can start from has a place for it.
        this.fail(message);
        return;
      }
      back = new URL(redirect_url, window.location.origin);
    } catch (error: unknown) {
      this.fail(apiErrorMessage(error, 'Could not finish the sign-in.'), mayFinishLater(error));
      return;
    }
    dropSignInAnswer();
    await this.router.navigateByUrl(back.pathname + back.search, { replaceUrl: true });
  }

  /** Shows why it failed. The answer is kept only while it may still work. */
  private fail(message: string, canRetry = false): void {
    if (!canRetry) dropSignInAnswer();
    this.message.set(message);
    this.canRetry.set(canRetry);
    this.state.set('failed');
  }
}

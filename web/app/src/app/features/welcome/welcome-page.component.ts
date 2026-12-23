import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Injector,
  OnInit,
  afterNextRender,
  computed,
  effect,
  inject,
  signal,
  viewChild,
} from '@angular/core';
import { Location } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { catchError, firstValueFrom, map, of } from 'rxjs';

import { OnboardingCatalogue, OnboardingCategory, OnboardingOption } from '../../core/models/starter-onboarding.model';
import { AuthService } from '../../core/services/auth.service';
import { ChatService } from '../../core/services/chat.service';
import { PersonalityPresenceService } from '../../core/services/personality-presence.service';
import { StarterOnboardingService } from '../../core/services/starter-onboarding.service';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { environment } from '../../../environments/environment';
import { IntroChatService } from '../chat/intro/intro-chat.service';

/**
 * New-account onboarding (ADR 0x057): "what brings you here?", then which starter personality to
 * begin with. Choosing installs it (the server seeds its scratchpad with things to show the
 * person) and opens the chat, where the first thread is created with it. "I'll set things up
 * myself" goes to the personality wizard instead.
 *
 * The page sits outside the app layout, so it carries its own way out: "Sign out", and (for an
 * account that already has personalities, which got here from the add card) a way back. The
 * category step is a history entry (`?category=`), so the browser's back button steps from the
 * starters to the categories.
 */
@Component({
  selector: 'app-welcome-page',
  standalone: true,
  imports: [ButtonComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <main class="welcome" data-testid="welcome-page">
      <section class="welcome__panel" [attr.aria-busy]="loading()">
        <div class="welcome__topbar">
          @if (hasPersonalities()) {
            <button type="button" class="welcome__back" (click)="leave()" [disabled]="!!choosing()" data-testid="welcome-leave">
              ← Back to my personalities
            </button>
          }
          <ui-button class="welcome__signout" variant="ghost" size="sm" (activate)="signOut()" data-testid="welcome-signout">
            Sign out
          </ui-button>
        </div>
        @if (loading()) {
          <p class="welcome__muted">Loading…</p>
        } @else if (loadFailed()) {
          <h1 #heading tabindex="-1">Getting you started</h1>
          <p class="welcome__error" role="alert" data-testid="welcome-load-failed">We couldn't load your starters just now.</p>
          @if (error(); as message) {
            <p class="welcome__error" role="alert">{{ message }}</p>
          }
          <div class="welcome__footer welcome__footer--row">
            <ui-button variant="primary" size="md" [disabled]="skipping()" (activate)="retryLoad()" data-testid="welcome-retry"
              >Try again</ui-button
            >
            <ui-button variant="secondary" size="md" [loading]="skipping()" (activate)="skip()" data-testid="welcome-skip">
              I'll set things up myself
            </ui-button>
          </div>
        } @else if (catalogue(); as cat) {
          @if (category(); as cat2) {
            <button type="button" class="welcome__back" (click)="back()" [disabled]="!!choosing()" data-testid="welcome-back">
              ← Back
            </button>
            <h1 #heading tabindex="-1">Who would you like to start with?</h1>
            <p class="welcome__muted">
              {{ cat2.emoji ? cat2.emoji + ' ' : '' }}{{ cat2.label }}. You can meet others, or make your own, any time.
            </p>
            <ul class="welcome__grid welcome__grid--options" role="list">
              @for (option of cat2.options; track option.id) {
                <li>
                  <button
                    type="button"
                    class="welcome__card welcome__card--option"
                    [style.--option-accent]="option.accent_color || null"
                    [disabled]="!!choosing()"
                    [attr.aria-busy]="choosing() === option.id"
                    [attr.data-testid]="'welcome-option-' + option.id"
                    (click)="choose(option)"
                  >
                    @if (avatarSrc(option); as src) {
                      <img
                        class="welcome__avatar"
                        [src]="src"
                        [alt]="'Portrait of ' + option.name"
                        loading="lazy"
                        (error)="avatarFailed(option)"
                        [attr.data-testid]="'welcome-option-portrait-' + option.id"
                      />
                    } @else {
                      <span class="welcome__avatar welcome__avatar--initial" aria-hidden="true">{{ initial(option) }}</span>
                    }
                    <span class="welcome__card-text">
                      <span class="welcome__card-title">{{ option.name }}</span>
                      @if (option.tagline) {
                        <span class="welcome__card-sub">{{ option.tagline }}</span>
                      }
                      @if (option.no_pictures) {
                        <span class="welcome__tag" [attr.data-testid]="'welcome-option-no-pictures-' + option.id"
                          >No pictures: text only</span
                        >
                      }
                    </span>
                    @if (choosing() === option.id) {
                      <span class="welcome__card-status" role="status">Setting up {{ option.name }}…</span>
                    }
                  </button>
                </li>
              }
            </ul>
          } @else {
            <h1 #heading tabindex="-1">{{ cat.heading }}</h1>
            @if (cat.subheading) {
              <p class="welcome__muted">{{ cat.subheading }}</p>
            }
            <ul class="welcome__grid" role="list">
              @for (c of cat.categories; track c.id) {
                <li>
                  <button type="button" class="welcome__card" [attr.data-testid]="'welcome-category-' + c.id" (click)="pick(c)">
                    @if (c.emoji) {
                      <span class="welcome__emoji" aria-hidden="true">{{ c.emoji }}</span>
                    }
                    <span class="welcome__card-text">
                      <span class="welcome__card-title">{{ c.label }}</span>
                      @if (c.description) {
                        <span class="welcome__card-sub">{{ c.description }}</span>
                      }
                    </span>
                  </button>
                </li>
              }
            </ul>
          }
          @if (error(); as message) {
            <p class="welcome__error" role="alert">{{ message }}</p>
          }
          <div class="welcome__footer">
            <ui-button
              variant="secondary"
              size="md"
              [disabled]="!!choosing()"
              [loading]="skipping()"
              (activate)="skip()"
              data-testid="welcome-skip"
            >
              I'll set things up myself
            </ui-button>
          </div>
        }
      </section>
    </main>
  `,
  styles: `
    .welcome {
      align-items: center;
      background: var(--bg-base);
      display: flex;
      justify-content: center;
      min-height: 100dvh;
      padding: 1.5rem 1rem;
    }
    .welcome__panel {
      color: var(--text-primary);
      display: flex;
      flex-direction: column;
      gap: 0.85rem;
      max-width: 44rem;
      width: 100%;
    }
    h1 {
      font-size: var(--text-xl);
      font-weight: 600;
      margin: 0;
      outline: none;
    }
    .welcome__muted {
      color: var(--text-secondary);
      font-size: var(--text-sm);
      line-height: 1.5;
      margin: 0;
    }
    .welcome__grid {
      display: grid;
      gap: 0.75rem;
      grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
      list-style: none;
      margin: 0.5rem 0 0;
      padding: 0;
    }
    .welcome__card {
      align-items: center;
      background: var(--bg-card);
      border: 1px solid var(--border);
      border-radius: 0.9rem;
      color: inherit;
      cursor: pointer;
      display: flex;
      flex-wrap: wrap;
      gap: 0.75rem;
      height: 100%;
      padding: 1rem;
      text-align: left;
      transition:
        border-color 120ms ease,
        background-color 120ms ease;
      width: 100%;
    }
    .welcome__card:hover:not(:disabled) {
      border-color: var(--border-hover);
      background: var(--bg-elevated);
    }
    .welcome__card:focus-visible {
      outline: 2px solid var(--focus-ring);
      outline-offset: 2px;
    }
    .welcome__card:disabled {
      cursor: default;
      opacity: 0.6;
    }
    .welcome__card[aria-busy='true'] {
      border-color: var(--option-accent, var(--accent));
      opacity: 1;
    }
    .welcome__card--option {
      border-left: 4px solid var(--option-accent, var(--accent));
    }
    .welcome__emoji {
      font-size: 1.75rem;
      line-height: 1;
    }
    .welcome__avatar {
      border-radius: 9999px;
      flex: none;
      height: 3.5rem;
      object-fit: cover;
      width: 3.5rem;
    }
    .welcome__tag {
      align-self: flex-start;
      border: 1px solid var(--border);
      border-radius: 9999px;
      color: var(--text-secondary);
      font-size: var(--text-xs);
      line-height: 1.4;
      margin-top: 0.25rem;
      padding: 0.05rem 0.5rem;
    }
    .welcome__avatar--initial {
      align-items: center;
      background: var(--option-accent, var(--accent));
      color: #fff;
      display: inline-flex;
      font-size: 1.1rem;
      font-weight: 600;
      justify-content: center;
    }
    .welcome__card-text {
      display: flex;
      flex: 1;
      flex-direction: column;
      gap: 0.2rem;
      min-width: 0;
    }
    .welcome__card-title {
      font-weight: 600;
    }
    .welcome__card-sub {
      color: var(--text-secondary);
      font-size: var(--text-sm);
      line-height: 1.4;
    }
    .welcome__card-status {
      color: var(--text-secondary);
      font-size: var(--text-xs);
      width: 100%;
    }
    .welcome__back {
      align-self: flex-start;
      background: none;
      border: 0;
      color: var(--text-secondary);
      cursor: pointer;
      font-size: var(--text-sm);
      padding: 0.25rem 0;
    }
    .welcome__back:hover:not(:disabled) {
      color: var(--text-primary);
    }
    .welcome__back:focus-visible {
      outline: 2px solid var(--focus-ring);
      outline-offset: 2px;
    }
    .welcome__error {
      color: var(--color-danger);
      font-size: var(--text-sm);
      margin: 0;
    }
    .welcome__footer {
      display: flex;
      justify-content: center;
      margin-top: 1rem;
    }
    .welcome__footer--row {
      flex-wrap: wrap;
      gap: 0.75rem;
    }
    .welcome__topbar {
      align-items: center;
      display: flex;
      gap: 1rem;
      justify-content: space-between;
      min-height: 2.25rem;
    }
    .welcome__signout {
      margin-left: auto;
    }
  `,
})
export class WelcomePageComponent implements OnInit {
  private readonly onboarding = inject(StarterOnboardingService);
  private readonly router = inject(Router);
  private readonly chats = inject(ChatService);
  private readonly route = inject(ActivatedRoute);
  private readonly location = inject(Location);
  private readonly auth = inject(AuthService);
  private readonly presence = inject(PersonalityPresenceService);
  private readonly intro = inject(IntroChatService);
  private readonly heading = viewChild<ElementRef<HTMLElement>>('heading');
  private readonly injector = inject(Injector);

  readonly loading = signal(true);
  /** Onboarding could not be read (the server or network is having a moment): offer a retry. */
  readonly loadFailed = signal(false);
  readonly catalogue = signal<OnboardingCatalogue | null>(null);
  /** The chosen category lives in the URL, so the browser's back button steps back to the list. */
  private readonly categoryId = toSignal(this.route.queryParamMap.pipe(map(params => params.get('category'))), { initialValue: null });
  /** The category step was pushed by this page, so "Back" can pop it instead of stacking another. */
  private pushedCategory = false;
  private focusedCategory: string | null | undefined;
  /** The account already has personalities: it came here from the add card, and can go back. */
  readonly hasPersonalities = signal(false);
  readonly category = computed<OnboardingCategory | null>(() => this.catalogue()?.categories.find(c => c.id === this.categoryId()) ?? null);
  /** The option being installed, while a choice is in flight. */
  readonly choosing = signal<string | null>(null);
  readonly skipping = signal(false);
  readonly error = signal<string | null>(null);

  /** Moves focus to the new step's heading when the step changes (a click, or the browser's back). */
  private readonly focusOnStepChange = effect(() => {
    const id = this.category()?.id ?? null;
    const first = this.focusedCategory === undefined;
    const changed = this.focusedCategory !== id;
    this.focusedCategory = id;
    if (!first && changed) this.focusHeading();
  });

  async ngOnInit(): Promise<void> {
    void this.checkForPersonalities();
    await this.loadCatalogue();
  }

  /** Reads onboarding again after a failed read. */
  async retryLoad(): Promise<void> {
    this.error.set(null);
    this.loadFailed.set(false);
    this.loading.set(true);
    await this.loadCatalogue();
  }

  private async loadCatalogue(): Promise<void> {
    const state = await firstValueFrom(this.onboarding.load());
    if (state.unreachable) {
      // Leaving would land a brand-new account in the wizard, past the chooser it should get.
      this.loadFailed.set(true);
      this.loading.set(false);
      return;
    }
    if (state.status !== 'pending' || !state.catalogue?.categories?.length) {
      // Nothing to choose (already chose, skipped, or never offered): the app's guard decides.
      await this.router.navigate(['/chat'], { replaceUrl: true });
      return;
    }
    this.catalogue.set(state.catalogue);
    this.loading.set(false);
  }

  pick(category: OnboardingCategory): void {
    this.error.set(null);
    this.pushedCategory = true;
    void this.router.navigate([], { relativeTo: this.route, queryParams: { category: category.id }, queryParamsHandling: 'merge' });
  }

  back(): void {
    this.error.set(null);
    if (this.pushedCategory) {
      this.pushedCategory = false;
      this.location.back();
      return;
    }
    // Opened straight on a category (a reload or a shared link): there is no step to pop.
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: { category: null },
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  /** Leaves the app's sign-in, so nobody is stuck on a page with nothing else on it. */
  signOut(): void {
    void this.auth.logoutPreferred();
  }

  /**
   * Back to the personalities page, for an account that has some. The chooser was reopened from
   * there, so this puts onboarding back to "skipped" (it would otherwise stay pending).
   */
  async leave(): Promise<void> {
    if (this.choosing() || this.skipping()) return;
    this.skipping.set(true);
    try {
      if (!(await this.markSkipped())) return;
    } finally {
      this.skipping.set(false);
    }
    await this.router.navigate(['/personality'], { replaceUrl: true });
  }

  /**
   * Tells the server the account is done choosing. True when it is, or already was (409: chosen or
   * skipped in another tab). Any other failure leaves onboarding pending on the server, so this
   * says so and returns false: carrying on would only bounce back here, or leave the two out of step.
   */
  private async markSkipped(): Promise<boolean> {
    this.error.set(null);
    try {
      await firstValueFrom(this.onboarding.skip());
      return true;
    } catch (err) {
      // 409: chosen or skipped elsewhere. 404: this deployment has no onboarding to skip.
      if (err instanceof HttpErrorResponse && (err.status === 409 || err.status === 404)) return true;
      this.error.set("We couldn't save that just now. Try again, or sign out.");
      return false;
    }
  }

  private async checkForPersonalities(): Promise<void> {
    const has = await firstValueFrom(this.presence.hasPersonality().pipe(catchError(() => of(false))));
    this.hasPersonalities.set(has);
  }

  /** Options whose portrait failed to load: they show their initial instead of a broken image. */
  private readonly failedAvatars = signal<ReadonlySet<string>>(new Set());

  /** The card's picture: the catalogue's own, else the starter's portrait (a path on the API). */
  avatarSrc(option: OnboardingOption): string | null {
    if (this.failedAvatars().has(option.id)) return null;
    if (option.avatar_url) return option.avatar_url;
    return option.avatar_path ? `${environment.apiUrl}${option.avatar_path}` : null;
  }

  avatarFailed(option: OnboardingOption): void {
    this.failedAvatars.update(ids => new Set(ids).add(option.id));
  }

  initial(option: OnboardingOption): string {
    return option.name.trim().charAt(0).toUpperCase() || '?';
  }

  async choose(option: OnboardingOption): Promise<void> {
    if (this.choosing()) return;
    this.error.set(null);
    this.choosing.set(option.id);
    try {
      await firstValueFrom(this.onboarding.choose(option.id));
      // A brand-new account has no last thread. One left in this browser by an earlier session
      // (expired rather than logged out) would send /chat there and skip the intro thread.
      this.chats.clearLastChatId();
      // Straight into a thread with the new starter, also for an account that already has
      // threads (the chat page opens one itself only for an account with none).
      const intro = await this.intro.openIntroChat({ afterChoice: true });
      await this.router.navigate(intro ? ['/chat', intro.id] : ['/chat'], { replaceUrl: true });
    } catch (err) {
      if (err instanceof HttpErrorResponse && err.status === 409) {
        // Chosen elsewhere (another tab) or skipped: carry on with whatever the account has.
        await this.router.navigate(['/chat'], { replaceUrl: true });
        return;
      }
      this.error.set(`We couldn't set up ${option.name} just now. Try again, or pick someone else.`);
    } finally {
      this.choosing.set(null);
    }
  }

  async skip(): Promise<void> {
    if (this.choosing() || this.skipping()) return;
    this.skipping.set(true);
    try {
      // Already chosen or skipped elsewhere (409): the wizard (or the guard) sorts it out.
      if (!(await this.markSkipped())) return;
    } finally {
      this.skipping.set(false);
    }
    await this.router.navigate(['/personality'], { queryParams: { setup: '1' }, replaceUrl: true });
  }

  /**
   * Move focus to the new step's heading once it is on screen. The app is zoneless, so a
   * microtask runs before the step is rendered and would focus the old heading, which is about
   * to be removed, leaving focus on the page body (QA: keyboard users tabbed past the starters).
   */
  private focusHeading(): void {
    afterNextRender({ write: () => this.heading()?.nativeElement.focus() }, { injector: this.injector });
  }
}

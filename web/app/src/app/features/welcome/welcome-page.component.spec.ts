import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Location } from '@angular/common';
import { ActivatedRoute, Router, convertToParamMap } from '@angular/router';
import { BehaviorSubject, of, throwError } from 'rxjs';

import { WelcomePageComponent } from './welcome-page.component';
import { AuthService } from '../../core/services/auth.service';
import { ChatService } from '../../core/services/chat.service';
import { PersonalityPresenceService } from '../../core/services/personality-presence.service';
import { IntroChatService } from '../chat/intro/intro-chat.service';
import { StarterOnboardingService } from '../../core/services/starter-onboarding.service';
import { OnboardingState } from '../../core/models/starter-onboarding.model';
import { environment } from '../../../environments/environment';

describe('WelcomePageComponent', () => {
  let onboarding: { load: ReturnType<typeof vi.fn>; choose: ReturnType<typeof vi.fn>; skip: ReturnType<typeof vi.fn> };
  let router: { navigate: ReturnType<typeof vi.fn> };
  let chats: { clearLastChatId: ReturnType<typeof vi.fn> };
  let auth: { logoutPreferred: ReturnType<typeof vi.fn> };
  let presence: { hasPersonality: ReturnType<typeof vi.fn> };
  let intro: { openIntroChat: ReturnType<typeof vi.fn> };
  let location: { back: ReturnType<typeof vi.fn> };
  /** The page's query params, which the router mock updates as navigating would. */
  let params$: BehaviorSubject<ReturnType<typeof convertToParamMap>>;
  let fixture: ComponentFixture<WelcomePageComponent>;

  const pending: OnboardingState = {
    status: 'pending',
    starter_personality_id: null,
    catalogue: {
      heading: 'What brings you here?',
      subheading: 'Pick whatever fits best.',
      categories: [
        {
          id: 'cooking',
          label: 'Cooking',
          emoji: '🍳',
          description: "What's for dinner",
          options: [
            { id: 'saffron', name: 'Saffron', tagline: 'A home cook', accent_color: '#e07a2f' },
            { id: 'basil', name: 'Basil', avatar_url: 'https://example.test/basil.png' },
          ],
        },
        { id: 'work', label: 'Work', options: [{ id: 'pip', name: 'Pip' }] },
      ],
    },
  };

  async function render(state: OnboardingState = pending): Promise<HTMLElement> {
    onboarding.load.mockReturnValue(of(state));
    fixture = TestBed.createComponent(WelcomePageComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  function click(el: HTMLElement, testId: string): void {
    (el.querySelector(`[data-testid="${testId}"]`) as HTMLButtonElement).click();
    fixture.detectChanges();
  }

  beforeEach(() => {
    onboarding = {
      load: vi.fn(),
      choose: vi.fn().mockReturnValue(of({ personality_id: 'p-1', name: 'Saffron' })),
      skip: vi.fn().mockReturnValue(of(undefined)),
    };
    params$ = new BehaviorSubject(convertToParamMap({}));
    router = {
      navigate: vi.fn().mockImplementation(async (_commands: unknown[], extras?: { queryParams?: Record<string, string | null> }) => {
        if (extras?.queryParams && 'category' in extras.queryParams) {
          const category = extras.queryParams['category'];
          params$.next(convertToParamMap(category ? { category } : {}));
        }
        return true;
      }),
    };
    chats = { clearLastChatId: vi.fn() };
    auth = { logoutPreferred: vi.fn().mockResolvedValue(undefined) };
    presence = { hasPersonality: vi.fn().mockReturnValue(of(false)) };
    intro = { openIntroChat: vi.fn().mockResolvedValue(null) };
    // The browser's back button pops the category step.
    location = { back: vi.fn().mockImplementation(() => params$.next(convertToParamMap({}))) };
    TestBed.configureTestingModule({
      imports: [WelcomePageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: StarterOnboardingService, useValue: onboarding },
        { provide: Router, useValue: router },
        { provide: ChatService, useValue: chats },
        { provide: AuthService, useValue: auth },
        { provide: PersonalityPresenceService, useValue: presence },
        { provide: IntroChatService, useValue: intro },
        { provide: Location, useValue: location },
        { provide: ActivatedRoute, useValue: { queryParamMap: params$.asObservable() } },
      ],
    });
  });

  it('asks what brings them here, then shows that category\'s starters', async () => {
    const el = await render();
    expect(el.querySelector('h1')?.textContent).toContain('What brings you here?');
    expect(el.textContent).toContain('Pick whatever fits best.');
    expect(el.querySelectorAll('[data-testid^="welcome-category-"]').length).toBe(2);

    click(el, 'welcome-category-cooking');
    expect(el.querySelector('h1')?.textContent).toContain('Who would you like to start with?');
    expect(el.textContent).toContain('A home cook');
    expect(el.querySelector('[data-testid="welcome-option-basil"] img')?.getAttribute('src')).toBe('https://example.test/basil.png');
    expect(el.querySelector('[data-testid="welcome-option-saffron"]')?.textContent).toContain('S');

    click(el, 'welcome-back');
    expect(el.querySelector('h1')?.textContent).toContain('What brings you here?');
    // The step was a history entry, so "Back" pops it rather than stacking another.
    expect(location.back).toHaveBeenCalled();
  });

  it('puts the category in the URL, so the browser back button returns to the list', async () => {
    const el = await render();
    click(el, 'welcome-category-cooking');
    expect(router.navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { category: 'cooking' } }));

    params$.next(convertToParamMap({})); // the browser's back button
    fixture.detectChanges();
    expect(el.querySelector('h1')?.textContent).toContain('What brings you here?');
  });

  it('opens straight on a category from the URL, and Back replaces rather than pops', async () => {
    params$.next(convertToParamMap({ category: 'work' }));
    const el = await render();
    expect(el.querySelector('h1')?.textContent).toContain('Who would you like to start with?');

    click(el, 'welcome-back');
    expect(location.back).not.toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { category: null }, replaceUrl: true }));
    expect(el.querySelector('h1')?.textContent).toContain('What brings you here?');
  });

  it('ignores a category the catalogue does not have', async () => {
    params$.next(convertToParamMap({ category: 'nope' }));
    const el = await render();
    expect(el.querySelector('h1')?.textContent).toContain('What brings you here?');
  });

  it('always offers a way out: sign out', async () => {
    const el = await render();
    (el.querySelector('[data-testid="welcome-signout"] button') as HTMLButtonElement).click();
    expect(auth.logoutPreferred).toHaveBeenCalled();
    expect(el.querySelector('[data-testid="welcome-leave"]')).toBeNull();
  });

  it('lets an account that has personalities go back to them', async () => {
    presence.hasPersonality.mockReturnValue(of(true));
    const el = await render();
    click(el, 'welcome-leave');
    await vi.waitFor(() => expect(router.navigate).toHaveBeenCalledWith(['/personality'], { replaceUrl: true }));
    expect(onboarding.skip).toHaveBeenCalled(); // not left pending
  });

  it('makes the skip option a real button, not a text link', async () => {
    const el = await render();
    const skip = el.querySelector('[data-testid="welcome-skip"] button') as HTMLButtonElement;
    expect(skip.className).toContain('border-[var(--btn-secondary-border)]');
    expect(skip.className).toContain('min-h-11');
  });

  it('moves keyboard focus to the heading of each new step', async () => {
    const el = await render();
    // Focus only lands on elements in the document. Let the app render on its own after a click,
    // as it does in the browser (zoneless): an explicit detectChanges() here would hide a focus
    // call that runs before the new step is drawn.
    document.body.appendChild(el);
    fixture.autoDetectChanges();
    const press = (testId: string) => (el.querySelector(`[data-testid="${testId}"]`) as HTMLButtonElement).click();
    try {
      press('welcome-category-cooking');
      await fixture.whenStable();
      expect(document.activeElement?.tagName).toBe('H1');
      expect(document.activeElement?.textContent).toContain('Who would you like to start with?');

      press('welcome-back');
      await fixture.whenStable();
      expect(document.activeElement?.tagName).toBe('H1');
      expect(document.activeElement?.textContent).toContain('What brings you here?');
    } finally {
      el.remove();
    }
  });

  it('installs the chosen starter and opens the chat', async () => {
    const el = await render();
    click(el, 'welcome-category-cooking');
    click(el, 'welcome-option-saffron');
    await fixture.whenStable();

    expect(onboarding.choose).toHaveBeenCalledWith('saffron');
    // A last thread left in this browser by an earlier session must not hide the intro thread.
    expect(chats.clearLastChatId).toHaveBeenCalled();
    expect(intro.openIntroChat).toHaveBeenCalledWith({ afterChoice: true });
    await vi.waitFor(() => expect(router.navigate).toHaveBeenCalledWith(['/chat'], { replaceUrl: true }));
  });

  it('opens a thread with the new starter when one is created', async () => {
    intro.openIntroChat.mockResolvedValue({ id: 'chat-9' });
    const el = await render();
    click(el, 'welcome-category-cooking');
    click(el, 'welcome-option-saffron');
    await fixture.whenStable();

    await vi.waitFor(() => expect(router.navigate).toHaveBeenCalledWith(['/chat', 'chat-9'], { replaceUrl: true }));
  });

  it('shows an error and lets them pick again when the install fails', async () => {
    onboarding.choose.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 502 })));
    const el = await render();
    click(el, 'welcome-category-cooking');
    click(el, 'welcome-option-saffron');
    await fixture.whenStable();
    fixture.detectChanges();

    expect(el.querySelector('[role="alert"]')?.textContent).toContain("We couldn't set up Saffron");
    expect(router.navigate).not.toHaveBeenCalledWith(expect.arrayContaining(['/chat']), expect.anything());
    expect((el.querySelector('[data-testid="welcome-option-basil"]') as HTMLButtonElement).disabled).toBe(false);
  });

  it('carries on to the chat when the choice was already made elsewhere', async () => {
    onboarding.choose.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 409 })));
    const el = await render();
    click(el, 'welcome-category-work');
    click(el, 'welcome-option-pip');
    await fixture.whenStable();

    expect(router.navigate).toHaveBeenCalledWith(['/chat'], { replaceUrl: true });
  });

  it('skips to the personality wizard', async () => {
    const el = await render();
    (el.querySelector('[data-testid="welcome-skip"] button') as HTMLButtonElement).click();
    await fixture.whenStable();

    expect(onboarding.skip).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/personality'], { queryParams: { setup: '1' }, replaceUrl: true });
  });

  it('stays put and says so when skipping fails on the server', async () => {
    onboarding.skip.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 503 })));
    const el = await render();
    (el.querySelector('[data-testid="welcome-skip"] button') as HTMLButtonElement).click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(router.navigate).not.toHaveBeenCalledWith(['/personality'], expect.anything());
    expect(el.querySelector('[role="alert"]')?.textContent).toContain("couldn't save");
  });

  it('carries on to the wizard when skip finds onboarding already finished', async () => {
    onboarding.skip.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 409 })));
    const el = await render();
    (el.querySelector('[data-testid="welcome-skip"] button') as HTMLButtonElement).click();
    await fixture.whenStable();

    expect(router.navigate).toHaveBeenCalledWith(['/personality'], { queryParams: { setup: '1' }, replaceUrl: true });
  });

  it('stays on the page when going back to personalities cannot be saved', async () => {
    presence.hasPersonality.mockReturnValue(of(true));
    onboarding.skip.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 500 })));
    const el = await render();
    click(el, 'welcome-leave');
    await fixture.whenStable();
    fixture.detectChanges();

    expect(router.navigate).not.toHaveBeenCalledWith(['/personality'], expect.anything());
    expect(el.querySelector('[role="alert"]')).not.toBeNull();
  });

  it('offers a retry instead of leaving when onboarding could not be read', async () => {
    onboarding.load.mockReturnValueOnce(of({ status: '', starter_personality_id: null, unreachable: true }));
    const el = await render();
    fixture.detectChanges();

    expect(el.querySelector('[data-testid="welcome-load-failed"]')).not.toBeNull();
    expect(router.navigate).not.toHaveBeenCalledWith(['/chat'], expect.anything());
    expect(el.querySelector('[data-testid="welcome-signout"]')).not.toBeNull();

    (el.querySelector('[data-testid="welcome-retry"] button') as HTMLButtonElement).click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(el.querySelector('[data-testid="welcome-load-failed"]')).toBeNull();
    expect(el.querySelector('[data-testid="welcome-category-work"]')).not.toBeNull();
  });

  it('can still go to the wizard when onboarding could not be read, even if there is none to skip', async () => {
    onboarding.load.mockReturnValueOnce(of({ status: '', starter_personality_id: null, unreachable: true }));
    onboarding.skip.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 404 })));
    const el = await render();
    fixture.detectChanges();
    (el.querySelector('[data-testid="welcome-skip"] button') as HTMLButtonElement).click();

    await vi.waitFor(() =>
      expect(router.navigate).toHaveBeenCalledWith(['/personality'], { queryParams: { setup: '1' }, replaceUrl: true }),
    );
  });

  it("shows a starter's portrait, and marks one that comes without pictures", async () => {
    const el = await render({
      status: 'pending',
      starter_personality_id: null,
      catalogue: {
        heading: 'What brings you here?',
        categories: [
          {
            id: 'work',
            label: 'Work',
            options: [
              { id: 'pip', name: 'Pip', avatar_path: '/nexus/listings/l-1/cover?v=3' },
              { id: 'plain', name: 'Plain', no_pictures: true },
              { id: 'own', name: 'Own', avatar_url: 'https://cdn.test/own.png', avatar_path: '/ignored' },
            ],
          },
        ],
      },
    });
    click(el, 'welcome-category-work');

    const pip = el.querySelector('[data-testid="welcome-option-portrait-pip"]') as HTMLImageElement;
    expect(pip.getAttribute('src')).toBe(`${environment.apiUrl}/nexus/listings/l-1/cover?v=3`);
    expect(pip.alt).toBe('Portrait of Pip');
    expect(el.querySelector('[data-testid="welcome-option-no-pictures-pip"]')).toBeNull();

    expect(el.querySelector('[data-testid="welcome-option-portrait-plain"]')).toBeNull();
    expect(el.querySelector('[data-testid="welcome-option-no-pictures-plain"]')?.textContent).toContain('No pictures');

    expect((el.querySelector('[data-testid="welcome-option-portrait-own"]') as HTMLImageElement).getAttribute('src')).toBe(
      'https://cdn.test/own.png',
    );

    pip.dispatchEvent(new Event('error'));
    fixture.detectChanges();
    expect(el.querySelector('[data-testid="welcome-option-portrait-pip"]')).toBeNull(); // falls back to the initial
  });

  it('leaves for the chat when onboarding is not pending', async () => {
    await render({ status: 'chosen', starter_personality_id: 'p-1' });
    expect(router.navigate).toHaveBeenCalledWith(['/chat'], { replaceUrl: true });
    expect(onboarding.choose).not.toHaveBeenCalled();
  });
});

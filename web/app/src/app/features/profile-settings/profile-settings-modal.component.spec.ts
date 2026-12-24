import { HttpErrorResponse } from '@angular/common/http';
import { Signal, WritableSignal, computed, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Router } from '@angular/router';
import { Subject, of, throwError } from 'rxjs';

import { ProfileSettingsModalComponent } from './profile-settings-modal.component';
import { ProfileSettingsModalService } from './profile-settings-modal.service';
import { AuthService } from '../../core/services/auth.service';
import { ExternalAuthProvider, NoopExternalAuthProvider } from '../../core/auth/external-auth.provider';
import { LoggerService } from '../../core/services/logger.service';
import { ModelService } from '../../core/services/model.service';
import { PersonalityService } from '../../core/services/personality.service';
import { ThemeService } from '../../core/services/theme.service';
import { UserPreferencesService } from '../../core/services/user-preferences.service';
import type { Model } from '../../core/models/model.model';
import type { UserPreferences } from '../../core/models/user.model';
import { ProviderKeysService } from '../../core/services/provider-keys.service';
import { UtilityModelsService } from '../../core/services/utility-models.service';
import { ProviderAccess } from '../../core/models/provider-key.model';

describe('ProfileSettingsModalComponent (open-source profile-only)', () => {
  let modelService: { getModels: ReturnType<typeof vi.fn>; getAudioModels: ReturnType<typeof vi.fn>; models$: Subject<Model[]> };
  let preferencesService: {
    getUserPreferences: ReturnType<typeof vi.fn>;
    updateUserPreferences: ReturnType<typeof vi.fn>;
    preferences$: Subject<UserPreferences | null>;
  };
  let personalityService: {
    listAllPersonalities: ReturnType<typeof vi.fn>;
  };
  let router: { navigate: ReturnType<typeof vi.fn> };
  let authService: {
    currentUser: ReturnType<typeof signal<Record<string, unknown>>>;
    getUserProfile: ReturnType<typeof vi.fn>;
    updateProfile: ReturnType<typeof vi.fn>;
    updatePassword: ReturnType<typeof vi.fn>;
    logoutPreferred: ReturnType<typeof vi.fn>;
  };
  let user: Record<string, unknown>;
  let logger: { error: ReturnType<typeof vi.fn> };
  let providerAccess: WritableSignal<ProviderAccess | null>;
  let providerKeys: {
    access: WritableSignal<ProviderAccess | null>;
    accountsSupplyKeys: Signal<boolean>;
    refreshAccess: ReturnType<typeof vi.fn>;
    list: ReturnType<typeof vi.fn>;
  };
  /** Swapped per test before the component is created; the provider factory reads it lazily. */
  let externalAuth: ExternalAuthProvider;

  /** An external provider with a live session that refuses attribute writes. */
  function attributeRefusingProvider(): ExternalAuthProvider & { updateProfileAttributes: ReturnType<typeof vi.fn> } {
    const provider = new NoopExternalAuthProvider() as unknown as ExternalAuthProvider & {
      available: boolean;
      updateProfileAttributes: ReturnType<typeof vi.fn>;
    };
    Object.defineProperty(provider, 'available', { value: true });
    provider.fetchSession = vi.fn().mockResolvedValue({ accessToken: 'access', idToken: 'id' });
    provider.updateProfileAttributes = vi.fn().mockRejectedValue(new Error('attribute write refused'));
    return provider;
  }

  async function openAndWaitForProfile(fixture: ReturnType<typeof TestBed.createComponent<ProfileSettingsModalComponent>>): Promise<void> {
    const component = fixture.componentInstance;
    component.modal.open('profile');
    fixture.detectChanges();
    await vi.waitFor(() => expect(component.loadingProfile()).toBe(false));
    fixture.detectChanges();
  }

  beforeEach(async () => {
    user = {
      id: 'user-1',
      username: 'testuser',
      email: 'testuser@example.com',
      created_at: '2024-01-01T00:00:00Z',
      updated_at: '2024-01-01T00:00:00Z',
    };
    externalAuth = new NoopExternalAuthProvider();
    logger = { error: vi.fn() };
    authService = {
      currentUser: signal(user),
      getUserProfile: vi.fn().mockReturnValue(of(user)),
      updateProfile: vi.fn().mockReturnValue(of(user)),
      updatePassword: vi.fn().mockReturnValue(of({ message: 'ok' }) as any),
      logoutPreferred: vi.fn(),
    };
    const themeService = {
      mode: signal<'system' | 'light' | 'dark'>('system'),
      setTheme: vi.fn(),
    };
    const preferences = {
      id: 'prefs-1',
      user_id: 'user-1',
      default_model_id: 'model-1',
      default_personality_id: 'personality-1',
      favorite_model_ids: [],
    };
    preferencesService = {
      getUserPreferences: vi.fn().mockReturnValue(of(preferences)),
      updateUserPreferences: vi.fn().mockImplementation(updated => of(updated)),
      preferences$: new Subject<UserPreferences | null>(),
    };
    modelService = {
      models$: new Subject<Model[]>(),
      getModels: vi.fn().mockReturnValue(
        of([
          { id: 'model-1', name: 'model-one', display_name: 'Model One', description: '', tool_support: true },
          { id: 'model-2', name: 'model-two', display_name: 'Model Two', description: '', tool_support: true },
        ]),
      ),
      getAudioModels: vi.fn().mockReturnValue(of([])),
    };
    personalityService = {
      listAllPersonalities: vi.fn().mockReturnValue(of([{ id: 'personality-1', name: 'Vera' }])),
    };
    router = { navigate: vi.fn().mockName('Router.navigate') };
    providerAccess = signal<ProviderAccess | null>({
      keys_from: 'deployment',
      providers: ['openai'],
      connections: 0,
      custom_addresses: true,
    });
    providerKeys = {
      access: providerAccess,
      accountsSupplyKeys: computed(() => providerAccess()?.keys_from === 'account'),
      refreshAccess: vi.fn().mockReturnValue(of(null)),
      list: vi.fn().mockReturnValue(of([])),
    };

    await TestBed.configureTestingModule({
      imports: [ProfileSettingsModalComponent],
      providers: [
        provideZonelessChangeDetection(),
        ProfileSettingsModalService,
        { provide: AuthService, useValue: authService },
        { provide: ThemeService, useValue: themeService },
        { provide: UserPreferencesService, useValue: preferencesService },
        { provide: ModelService, useValue: modelService },
        { provide: PersonalityService, useValue: personalityService },
        { provide: Router, useValue: router },
        { provide: ExternalAuthProvider, useFactory: () => externalAuth },
        { provide: LoggerService, useValue: logger },
        { provide: ProviderKeysService, useValue: providerKeys },
        // The background and dictation model sections load their roles; none here.
        { provide: UtilityModelsService, useValue: { get: () => of({ accounts_choose: false, roles: [], speech_roles: [] }) } },
      ],
    }).compileComponents();
  });

  it('exposes only the profile tab when the deployment supplies keys', () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    expect(component).toBeTruthy();
    expect(component.tabs().map(t => t.id)).toEqual(['profile']);
  });

  it('hides the tab bar while there is only a single tab', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    expect(fixture.nativeElement.querySelector('.profile-settings__tabs')).toBeNull();
  });

  it('adds a Providers tab when accounts bring their own keys', async () => {
    providerAccess.set({ keys_from: 'account', providers: [], connections: 0, custom_addresses: true });
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    expect(fixture.componentInstance.tabs().map(t => t.id)).toEqual(['profile', 'providers']);
    const tabs = fixture.nativeElement.querySelectorAll('.profile-settings__tab') as NodeListOf<HTMLButtonElement>;
    expect([...tabs].map(t => t.textContent?.trim())).toEqual(['Profile', 'Providers']);
    expect(providerKeys.refreshAccess).toHaveBeenCalled();
  });

  it('shows the providers on the Providers tab', async () => {
    providerAccess.set({ keys_from: 'account', providers: [], connections: 0, custom_addresses: true });
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    fixture.componentInstance.modal.open('providers');
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('app-providers-section')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.profile-settings__identity-card')).toBeNull();
  });

  it('renders default model and default personality settings', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const text = fixture.nativeElement.textContent ?? '';
    expect(text).toContain('Default model');
    expect(text).toContain('Model One');
    expect(text).toContain('Default personality');
    expect(text).toContain('Vera');
  });

  it('groups model and personality as chat defaults and explains their scope', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const defaults = fixture.nativeElement.querySelector('[data-testid="chat-defaults"]') as HTMLElement | null;
    expect(defaults).not.toBeNull();
    expect(defaults?.textContent).toContain('Thread defaults');
    expect(defaults?.textContent).toContain('Choose what new threads start with.');
    expect(defaults?.textContent).toContain('Default model');
    expect(defaults?.textContent).toContain('Default personality');
    expect(defaults?.textContent).toContain('No default personality');
  });

  it('keeps auto-saving chat defaults outside the profile submit form', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const defaults = fixture.nativeElement.querySelector('[data-testid="chat-defaults"]') as HTMLElement | null;
    expect(defaults).not.toBeNull();
    expect(defaults?.closest('form')).toBeNull();
    expect(defaults?.querySelector('button[type="submit"]')).toBeNull();
  });

  it('persists a changed default model without dropping other preferences', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);

    await component.onDefaultModelChange('model-2');

    expect(preferencesService.updateUserPreferences).toHaveBeenCalledWith(
      expect.objectContaining({
        user_id: 'user-1',
        default_model_id: 'model-2',
        default_personality_id: 'personality-1',
        favorite_model_ids: [],
      }),
    );
  });

  it('shows the saved defaults in the selects, not the first option', async () => {
    preferencesService.getUserPreferences.mockReturnValue(
      of({
        id: 'prefs-1',
        user_id: 'user-1',
        default_model_id: 'model-2',
        default_personality_id: 'personality-1',
        favorite_model_ids: [],
      }),
    );
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const modelSelect = fixture.nativeElement.querySelector('[data-testid="default-model-select"]') as HTMLSelectElement;
    const personalitySelect = fixture.nativeElement.querySelector('[data-testid="default-personality-select"]') as HTMLSelectElement;
    expect(modelSelect.value).toBe('model-2');
    expect(personalitySelect.value).toBe('personality-1');
  });

  it('shows a placeholder rather than another model when the saved default is not listed', async () => {
    preferencesService.getUserPreferences.mockReturnValue(
      of({ id: 'prefs-1', user_id: 'user-1', default_model_id: 'retired-model', favorite_model_ids: [] }),
    );
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const modelSelect = fixture.nativeElement.querySelector('[data-testid="default-model-select"]') as HTMLSelectElement;
    expect(modelSelect.value).toBe('');
    expect(modelSelect.selectedOptions[0]?.textContent).toContain('Current default is unavailable');
  });

  it('names the connection a model comes from in the default-model list', async () => {
    modelService.getModels.mockReturnValue(
      of([
        { id: 'model-1', name: 'gpt-5.1', display_name: 'GPT-5.1', description: '', provider: 'openai', tool_support: true },
        {
          id: 'model-2',
          name: 'qwen3:4b',
          display_name: 'qwen3:4b',
          description: '',
          provider: 'ollama',
          tool_support: true,
          connection_id: 'c1',
          connection_name: 'Desk Ollama',
        },
      ]),
    );
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);
    const options = [...(fixture.nativeElement.querySelector('[data-testid="default-model-select"]') as HTMLSelectElement).options].map(o =>
      o.textContent?.trim(),
    );
    expect(options).toEqual(['GPT-5.1', 'qwen3:4b · Desk Ollama']);
  });

  // ADR 0x027: on an install without a model catalog an account has no default until it enables a model.
  it('says there is no default model yet, and where to choose one', async () => {
    preferencesService.getUserPreferences.mockReturnValue(
      of({ id: 'prefs-1', user_id: 'user-1', default_model_id: '00000000-0000-0000-0000-000000000000', favorite_model_ids: [] }),
    );
    modelService.getModels.mockReturnValue(of([]));
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const modelSelect = fixture.nativeElement.querySelector('[data-testid="default-model-select"]') as HTMLSelectElement;
    expect(modelSelect.selectedOptions[0]?.textContent).toContain('None yet');
    const hint = fixture.nativeElement.querySelector('[data-testid="default-model-none"]') as HTMLElement;
    expect(hint.textContent).toContain('Choose models from a provider first.');
    (hint.querySelector('button') as HTMLButtonElement).click();
    expect(TestBed.inject(ProfileSettingsModalService).activeTab()).toBe('providers');
  });

  it('follows the models and default chosen on the Providers tab, without reopening', async () => {
    preferencesService.getUserPreferences.mockReturnValue(
      of({ id: 'prefs-1', user_id: 'user-1', default_model_id: '00000000-0000-0000-0000-000000000000', favorite_model_ids: [] }),
    );
    modelService.getModels.mockReturnValue(of([]));
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    modelService.models$.next([{ id: 'model-9', name: 'gpt-5.4', display_name: 'gpt-5.4', description: '', tool_support: true }]);
    preferencesService.preferences$.next({
      id: 'prefs-1',
      user_id: 'user-1',
      default_model_id: 'model-9',
      favorite_model_ids: [],
    } as UserPreferences);
    fixture.detectChanges();

    const modelSelect = fixture.nativeElement.querySelector('[data-testid="default-model-select"]') as HTMLSelectElement;
    expect(modelSelect.value).toBe('model-9');
    expect(fixture.nativeElement.querySelector('[data-testid="default-model-none"]')).toBeNull();
  });

  it('merges a default change onto freshly read preferences so it cannot undo other writes', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);
    // Another writer (theme toggle, model-picker favorites) changed the record after the modal loaded.
    preferencesService.getUserPreferences.mockReturnValue(
      of({
        id: 'prefs-1',
        user_id: 'user-1',
        default_model_id: 'model-1',
        default_personality_id: 'personality-1',
        theme: 'light',
        favorite_model_ids: ['model-2'],
      }),
    );

    await component.onDefaultModelChange('model-2');

    expect(preferencesService.updateUserPreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ default_model_id: 'model-2', theme: 'light', favorite_model_ids: ['model-2'] }),
    );
  });

  it('saves the default reasoning effort and agent loop, sending an empty string to clear', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);

    await component.onDefaultReasoningEffortChange('high');
    expect(preferencesService.updateUserPreferences).toHaveBeenLastCalledWith(
      expect.objectContaining({ reasoning_effort: 'high', default_model_id: 'model-1' }),
    );

    await component.onDefaultAgentLoopChange('advanced');
    expect(preferencesService.updateUserPreferences).toHaveBeenLastCalledWith(expect.objectContaining({ agent_loop: 'advanced' }));

    await component.onDefaultReasoningEffortChange('');
    expect(preferencesService.updateUserPreferences).toHaveBeenLastCalledWith(expect.objectContaining({ reasoning_effort: '' }));

    await component.onDefaultAgentLoopChange('bogus');
    expect(preferencesService.updateUserPreferences).toHaveBeenLastCalledWith(expect.objectContaining({ agent_loop: '' }));
  });

  it('clears the default personality by omitting it from the serialized update', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);

    await component.onDefaultPersonalityChange('');

    const update = preferencesService.updateUserPreferences.mock.calls.at(-1)?.[0];
    expect(update).toEqual(
      expect.objectContaining({
        user_id: 'user-1',
        default_model_id: 'model-1',
        favorite_model_ids: [],
      }),
    );
    expect(update).not.toHaveProperty('default_personality_id');
    expect(JSON.stringify(update)).not.toContain('default_personality_id');
  });

  it('offers every personality in the default selector', async () => {
    personalityService.listAllPersonalities.mockReturnValue(
      of(Array.from({ length: 101 }, (_, index) => ({ id: `personality-${index}`, name: `Personality ${index}` }))),
    );
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;

    await openAndWaitForProfile(fixture);

    expect(component.personalities()).toHaveLength(101);
  });

  it('loads the profile when the modal opens', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);
    expect(component.currentUser()?.email).toBe('testuser@example.com');
  });

  it('applies a picked text size to this device and ignores values outside the list', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    const component = fixture.componentInstance;
    await openAndWaitForProfile(fixture);

    const select = fixture.nativeElement.querySelector('[data-testid="text-size-select"]') as HTMLSelectElement;
    select.value = 'larger';
    select.dispatchEvent(new Event('change'));
    expect(component.textSize()).toBe('larger');

    component.onTextSizeChange('huge');
    expect(component.textSize()).toBe('larger');

    component.onTextSizeChange('default');
    expect(component.textSize()).toBe('default');
  });

  it('links to Import & Export just above Delete account', async () => {
    const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
    await openAndWaitForProfile(fixture);

    const row = fixture.nativeElement.querySelector('.profile-settings__data-action') as HTMLElement;
    expect(row.textContent).toContain('Import & Export');
    expect(row.textContent).toContain('import memories from a CSV');
    expect(row.nextElementSibling?.tagName.toLowerCase()).toBe('app-delete-account-section');
    const button = row.querySelector('button') as HTMLButtonElement;
    expect(button.textContent).toContain('Open');

    button.click();
    expect(router.navigate).toHaveBeenCalledWith(['/data']);
  });

  describe('experimental memory extraction', () => {
    function toggle(fixture: { nativeElement: HTMLElement }): HTMLInputElement {
      return fixture.nativeElement.querySelector('[data-testid="extraction-loop-toggle"]') as HTMLInputElement;
    }

    it('shows the stored opt-in, off by default', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      expect(fixture.nativeElement.querySelector('[data-testid="extraction-loop"]')?.textContent).toContain('Memory (experimental)');
      expect(toggle(fixture).checked).toBe(false);
    });

    it('saves the opt-in without dropping other preferences', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      toggle(fixture).click();
      await fixture.whenStable();

      expect(preferencesService.updateUserPreferences).toHaveBeenCalledWith(
        expect.objectContaining({ default_model_id: 'model-1', experimental_memory_extraction_loop: true }),
      );
      fixture.detectChanges();
      expect(toggle(fixture).checked).toBe(true);
    });
  });

  describe('image generation', () => {
    function withImageProviders(chosen: string, offered: string[]): void {
      preferencesService.getUserPreferences.mockReturnValue(
        of({
          id: 'prefs-1',
          user_id: 'user-1',
          default_model_id: 'model-1',
          default_personality_id: 'personality-1',
          favorite_model_ids: [],
          image_generation_provider: chosen,
          image_generation_providers: offered,
        }),
      );
    }

    function imageSection(fixture: { nativeElement: HTMLElement }): HTMLElement | null {
      return fixture.nativeElement.querySelector('[data-testid="image-generation"]');
    }

    it('is hidden when the deployment offers no choice of provider', async () => {
      withImageProviders('openai', ['openai']);
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      expect(imageSection(fixture)).toBeNull();
    });

    it('offers the configured providers with the stored pick selected', async () => {
      withImageProviders('zai', ['openai', 'google', 'zai', 'qwen']);
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      const select = imageSection(fixture)?.querySelector('select') as HTMLSelectElement | null;
      expect(select).not.toBeNull();
      expect(Array.from(select!.options).map(o => o.textContent?.trim())).toEqual([
        'OpenAI (GPT Image)',
        'Google (Gemini image)',
        'Z.ai (GLM-Image)',
        'Qwen (Qwen-Image)',
      ]);
      expect(select!.value).toBe('zai');
    });

    it('shows the provider the server falls back to when the stored pick is not offered', async () => {
      withImageProviders('qwen', ['google', 'zai']);
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      expect(fixture.componentInstance.imageGenerationProvider()).toBe('google');
    });

    it('saves a new provider without dropping other preferences', async () => {
      withImageProviders('openai', ['openai', 'google']);
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      await fixture.componentInstance.onImageGenerationProviderChange('google');

      expect(preferencesService.updateUserPreferences).toHaveBeenCalledWith(
        expect.objectContaining({
          default_model_id: 'model-1',
          default_personality_id: 'personality-1',
          image_generation_provider: 'google',
        }),
      );
      expect(fixture.componentInstance.imageGenerationProvider()).toBe('google');
    });
  });

  describe('timezone', () => {
    const timezoneInput = (fixture: ReturnType<typeof TestBed.createComponent<ProfileSettingsModalComponent>>) =>
      fixture.nativeElement.querySelector('select[formControlName="timezone"]') as HTMLSelectElement;

    const mockBrowserTimezone = (timeZone: string): void => {
      vi.spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions').mockReturnValue({
        timeZone,
      } as unknown as Intl.ResolvedDateTimeFormatOptions);
    };

    afterEach(() => {
      vi.restoreAllMocks();
    });

    const timezoneOffer = (fixture: ReturnType<typeof TestBed.createComponent<ProfileSettingsModalComponent>>) =>
      fixture.nativeElement.querySelector('[data-testid="timezone-offer"]') as HTMLElement | null;

    it('shows the saved timezone with no offer when the browser agrees', async () => {
      mockBrowserTimezone('America/Chicago');
      user['timezone'] = 'America/Chicago';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      expect(timezoneInput(fixture).value).toBe('America/Chicago');
      expect(timezoneOffer(fixture)).toBeNull();
    });

    it('offers every zone in a select and keeps a saved zone the browser does not list', async () => {
      user['timezone'] = 'Legacy/Zone';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      const select = timezoneInput(fixture);
      const values = Array.from(select.options).map(option => option.value);
      expect(values).toContain('America/New_York');
      expect(values).toContain('UTC');
      expect(values).toContain('Legacy/Zone');
      expect(select.value).toBe('Legacy/Zone');
    });

    // The server gives every account a timezone (America/New_York by default), so a saved
    // zone that differs from the browser's is the normal case for a user who never chose one.
    it('offers the browser timezone when it differs from the saved one, without changing the form', async () => {
      mockBrowserTimezone('Europe/Berlin');
      user['timezone'] = 'America/New_York';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      expect(timezoneInput(fixture).value).toBe('America/New_York');
      expect(timezoneOffer(fixture)?.textContent).toContain('Your browser is set to Europe/Berlin.');
      expect(component.profileForm.pristine).toBe(true);
      expect(authService.updateProfile).not.toHaveBeenCalled();
    });

    it('does not slip the browser timezone into an unrelated save', async () => {
      mockBrowserTimezone('Europe/Berlin');
      user['timezone'] = 'America/New_York';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      component.profileForm.patchValue({ first_name: 'Ada' });
      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalledWith(expect.objectContaining({ first_name: 'Ada', timezone: 'America/New_York' }));
    });

    it('sends an emptied name, so it is cleared', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      component.profileForm.patchValue({ first_name: '', last_name: '' });
      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalledWith(expect.objectContaining({ first_name: '', last_name: '' }));
    });

    it('offers nothing when the browser reports an unusable zone', async () => {
      mockBrowserTimezone('Etc/Unknown');
      user['timezone'] = 'America/New_York';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);

      expect(timezoneOffer(fixture)).toBeNull();
      expect(fixture.componentInstance.profileForm.valid).toBe(true);
    });

    it('saves the timezone through the profile API on Save Changes', async () => {
      user['timezone'] = 'America/Chicago';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      component.profileForm.patchValue({ timezone: ' Asia/Tokyo ' });
      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalledWith(
        expect.objectContaining({ email: 'testuser@example.com', timezone: 'Asia/Tokyo' }),
      );
      expect(component.message()?.type).toBe('success');
    });

    it('forgets typed passwords when it is closed without saving', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);
      component.passwordForm.patchValue({ current_password: 'the-password', new_password: 'another-password' });

      component.close();
      fixture.detectChanges();
      await openAndWaitForProfile(fixture);

      expect(component.passwordForm.value).toEqual({ current_password: null, new_password: null, confirm_password: null });
    });

    it('forgets the password typed for a new email when it is closed without saving', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);
      component.profileForm.patchValue({ email: 'new@example.com' });
      component.emailPassword.setValue('the-password');

      component.close();
      fixture.detectChanges();
      await openAndWaitForProfile(fixture);
      component.profileForm.patchValue({ email: 'new@example.com' });

      expect(component.emailPassword.value).toBe('');
      await component.saveProfile();
      expect(authService.updateProfile).not.toHaveBeenCalled();
    });

    it('asks for the current password when the email changes, and sends it', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);
      const passwordField = () => fixture.nativeElement.querySelector('[data-testid="email-change-password"]') as HTMLElement | null;
      expect(passwordField()).toBeNull();

      const email = fixture.nativeElement.querySelector('input[formControlName="email"]') as HTMLInputElement;
      email.value = 'new@example.com';
      email.dispatchEvent(new Event('input'));
      fixture.detectChanges();
      expect(passwordField()).not.toBeNull();

      await component.saveProfile();
      expect(authService.updateProfile).not.toHaveBeenCalled();
      expect(component.message()?.type).toBe('error');

      component.emailPassword.setValue('the-password');
      authService.updateProfile.mockReturnValue(of({ ...user, email: 'new@example.com' }));
      await component.saveProfile();
      expect(authService.updateProfile).toHaveBeenCalledWith(
        expect.objectContaining({ email: 'new@example.com', current_password: 'the-password' }),
      );
      expect(component.emailPassword.value).toBe('');
      expect(component.emailChanged()).toBe(false);
    });

    it('sends no password when the email stays the same', async () => {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);
      await fixture.componentInstance.saveProfile();
      expect(authService.updateProfile).toHaveBeenCalledWith(expect.objectContaining({ current_password: undefined }));
    });

    it('does not let an account without a password edit its email', async () => {
      user['has_password'] = false;
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      await openAndWaitForProfile(fixture);
      const email = fixture.nativeElement.querySelector('input[formControlName="email"]') as HTMLInputElement;
      expect(email.readOnly).toBe(true);
    });

    it('selects the offered browser timezone on click and saves it on Save Changes', async () => {
      mockBrowserTimezone('Europe/Berlin');
      user['timezone'] = 'America/New_York';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      (timezoneOffer(fixture)?.querySelector('button') as HTMLButtonElement).click();
      fixture.detectChanges();

      expect(timezoneInput(fixture).value).toBe('Europe/Berlin');
      expect(component.profileForm.dirty).toBe(true);
      expect(timezoneOffer(fixture)).toBeNull();
      expect(authService.updateProfile).not.toHaveBeenCalled();

      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalledWith(expect.objectContaining({ timezone: 'Europe/Berlin' }));
    });

    it('rejects an unknown timezone without calling the API', async () => {
      user['timezone'] = 'America/Chicago';
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      component.profileForm.patchValue({ timezone: 'Mars/Olympus_Mons' });
      await component.saveProfile();
      fixture.detectChanges();

      expect(component.profileForm.controls.timezone.hasError('timezone')).toBe(true);
      expect(authService.updateProfile).not.toHaveBeenCalled();
      expect(fixture.nativeElement.textContent).toContain('Enter a valid IANA timezone');
    });

    it('surfaces the server error when saving fails', async () => {
      user['timezone'] = 'America/Chicago';
      authService.updateProfile.mockReturnValue(
        throwError(() => new HttpErrorResponse({ status: 400, error: { message: 'Invalid timezone' } })),
      );
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);

      await component.saveProfile();

      expect(component.message()).toEqual({ type: 'error', text: 'Invalid timezone' });
    });
  });

  describe('saving the profile', () => {
    async function openAndEditName(): Promise<ProfileSettingsModalComponent> {
      const fixture = TestBed.createComponent(ProfileSettingsModalComponent);
      const component = fixture.componentInstance;
      await openAndWaitForProfile(fixture);
      component.profileForm.patchValue({ first_name: ' Ada ', last_name: 'Lovelace' });
      return component;
    }

    it('saves through the profile API and reports success', async () => {
      const component = await openAndEditName();

      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalledWith({
        email: 'testuser@example.com',
        first_name: 'Ada',
        last_name: 'Lovelace',
      });
      expect(component.message()).toEqual({ type: 'success', text: 'Profile updated.' });
    });

    it('still saves when the identity provider rejects the name update', async () => {
      const provider = attributeRefusingProvider();
      externalAuth = provider;
      const component = await openAndEditName();

      await component.saveProfile();

      expect(authService.updateProfile).toHaveBeenCalled();
      expect(provider.updateProfileAttributes).toHaveBeenCalledWith({ given_name: 'Ada', family_name: 'Lovelace' });
      expect(component.message()).toEqual({ type: 'success', text: 'Profile updated.' });
      expect(logger.error).toHaveBeenCalled();
    });

    it('shows the server error and skips the provider update when the save fails', async () => {
      const provider = attributeRefusingProvider();
      externalAuth = provider;
      authService.updateProfile.mockReturnValue(throwError(() => new Error('Email already in use')));
      const component = await openAndEditName();

      await component.saveProfile();

      expect(component.message()).toEqual({ type: 'error', text: 'Email already in use' });
      expect(provider.updateProfileAttributes).not.toHaveBeenCalled();
    });
  });
});

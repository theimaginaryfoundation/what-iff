import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { of, throwError } from 'rxjs';

import { IntroChatService } from './intro-chat.service';
import { ChatService } from '../../../core/services/chat.service';
import { UserPreferencesService } from '../../../core/services/user-preferences.service';
import { Chat } from '../../../core/models/chat.model';
import { UserPreferences } from '../../../core/models/user.model';
import { INTRO_CHAT_NAME, INTRO_STARTERS } from './intro-starters';
import { StarterOnboardingService } from '../../../core/services/starter-onboarding.service';
import { OnboardingState } from '../../../core/models/starter-onboarding.model';

describe('IntroChatService', () => {
  let chatService: {
    listChatsPage: ReturnType<typeof vi.fn>;
    createChat: ReturnType<typeof vi.fn>;
  };
  let preferences: { getUserPreferences: ReturnType<typeof vi.fn> };
  let onboarding: { state: ReturnType<typeof signal<OnboardingState | null>>; load: ReturnType<typeof vi.fn> };
  let service: IntroChatService;

  const introChat = { id: 'intro-1', user_id: 'u', name: INTRO_CHAT_NAME, created_at: '', updated_at: '' } as Chat;
  const prefs = (overrides: Partial<UserPreferences> = {}): UserPreferences =>
    ({ user_id: 'u', default_model_id: 'm', starter_personality_id: 'guide-1', ...overrides }) as UserPreferences;

  beforeEach(() => {
    localStorage.clear();
    chatService = {
      listChatsPage: vi.fn().mockReturnValue(of({ results: [], total_count: 0, page: 1 })),
      createChat: vi.fn().mockReturnValue(of(introChat)),
    };
    preferences = { getUserPreferences: vi.fn().mockReturnValue(of(prefs())) };
    onboarding = {
      state: signal<OnboardingState | null>(null),
      load: vi.fn().mockReturnValue(of({ status: 'chosen', starter_personality_id: 'guide-1' })),
    };
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: ChatService, useValue: chatService },
        { provide: UserPreferencesService, useValue: preferences },
        { provide: StarterOnboardingService, useValue: onboarding },
      ],
    });
    service = TestBed.inject(IntroChatService);
  });

  it('opens a thread with the starter personality for an account with no threads', async () => {
    await expect(service.openIntroChat()).resolves.toEqual(introChat);
    expect(chatService.listChatsPage).toHaveBeenCalledWith(1, 1);
    expect(chatService.createChat).toHaveBeenCalledWith({ name: INTRO_CHAT_NAME, personality_id: 'guide-1' });
  });

  it('does nothing for an account without a starter', async () => {
    preferences.getUserPreferences.mockReturnValue(of(prefs({ starter_personality_id: null })));
    await expect(service.openIntroChat()).resolves.toBeNull();
    expect(chatService.listChatsPage).not.toHaveBeenCalled();
    expect(chatService.createChat).not.toHaveBeenCalled();
  });

  it('does nothing for an account that already has threads', async () => {
    chatService.listChatsPage.mockReturnValue(of({ results: [introChat], total_count: 3, page: 1 }));
    await expect(service.openIntroChat()).resolves.toBeNull();
    expect(chatService.createChat).not.toHaveBeenCalled();
  });

  it('opens a thread right after a starter is chosen, even when the account already has threads', async () => {
    chatService.listChatsPage.mockReturnValue(of({ results: [introChat], total_count: 3, page: 1 }));
    await expect(service.openIntroChat({ afterChoice: true })).resolves.toEqual(introChat);
    expect(chatService.listChatsPage).not.toHaveBeenCalled();
    expect(chatService.createChat).toHaveBeenCalledWith({ name: INTRO_CHAT_NAME, personality_id: 'guide-1' });
  });

  it('resolves null, and does not retry, when the starter was deleted', async () => {
    chatService.createChat.mockReturnValue(throwError(() => new Error('personality not found')));
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    await expect(service.openIntroChat()).resolves.toBeNull();
    await expect(service.openIntroChat()).resolves.toBeNull();
    expect(chatService.createChat).toHaveBeenCalledTimes(1);
  });

  it('shares one attempt between concurrent callers', async () => {
    const [a, b] = await Promise.all([service.openIntroChat(), service.openIntroChat()]);
    expect(a).toEqual(introChat);
    expect(b).toEqual(introChat);
    expect(chatService.createChat).toHaveBeenCalledTimes(1);
  });

  it('does not create a second intro thread while another tab (or a reload) is creating one', async () => {
    await expect(service.openIntroChat()).resolves.toEqual(introChat);
    // A second tab, or the page after a reload: a fresh service, the same storage, and a thread
    // list that does not show the first create yet.
    TestBed.resetTestingModule();
    TestBed.configureTestingModule({
      providers: [
        provideZonelessChangeDetection(),
        { provide: ChatService, useValue: chatService },
        { provide: UserPreferencesService, useValue: preferences },
        { provide: StarterOnboardingService, useValue: onboarding },
      ],
    });
    const reloaded = TestBed.inject(IntroChatService);
    await expect(reloaded.openIntroChat()).resolves.toBeNull();
    expect(chatService.createChat).toHaveBeenCalledTimes(1);
  });

  it('claims again once the cross-tab lease has expired', async () => {
    localStorage.setItem('introChatClaim:guide-1', String(Date.now() - 10 * 60 * 1000));
    await expect(service.openIntroChat()).resolves.toEqual(introChat);
    expect(chatService.createChat).toHaveBeenCalledTimes(1);
  });

  it('never rejects when preferences fail to load', async () => {
    preferences.getUserPreferences.mockReturnValue(throwError(() => new Error('offline')));
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    await expect(service.openIntroChat()).resolves.toBeNull();
  });

  it('recognises a thread with the starter personality', () => {
    expect(service.isIntroThread({ personality_id: 'guide-1' }, 'guide-1')).toBe(true);
    expect(service.isIntroThread({ personality_id: 'other' }, 'guide-1')).toBe(false);
    expect(service.isIntroThread({ personality_id: 'guide-1' }, null)).toBe(false);
    expect(service.isIntroThread(null, 'guide-1')).toBe(false);
  });

  it("uses the chosen starter's chips, else the generic set", () => {
    expect(service.starters()).toEqual(INTRO_STARTERS);
    onboarding.state.set({ status: 'chosen', starter_personality_id: 'guide-1', starters: [{ label: 'Dinner?', prompt: 'Dinner ideas' }] });
    expect(service.starters()).toEqual([{ label: 'Dinner?', prompt: 'Dinner ideas' }]);
    onboarding.state.set({ status: 'chosen', starter_personality_id: 'guide-1', starters: [] });
    expect(service.starters()).toEqual(INTRO_STARTERS);
  });

  it('reads the chips again when this tab still holds the pending state from the chooser', () => {
    // The starter was chosen in another tab while this one showed the chooser.
    onboarding.state.set({ status: 'pending', starter_personality_id: null });
    service.loadStarters();
    expect(onboarding.load).toHaveBeenCalledTimes(1);
  });

  it('reads the chips once, and not at all when a choice already set them', () => {
    service.loadStarters();
    service.loadStarters();
    expect(onboarding.load).toHaveBeenCalledTimes(1);

    onboarding.load.mockClear();
    onboarding.state.set({ status: 'chosen', starter_personality_id: 'guide-1' });
    const fresh = TestBed.runInInjectionContext(() => new IntroChatService());
    fresh.loadStarters();
    expect(onboarding.load).not.toHaveBeenCalled();
  });
});

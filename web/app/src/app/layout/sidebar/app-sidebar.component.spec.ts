import type { Mock, MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideRouter, Router } from '@angular/router';
import { BehaviorSubject, Subject, of, throwError } from 'rxjs';

import { ChatGroup } from '../../core/models/chat-group.model';
import { AuthService } from '../../core/services/auth.service';
import { ChatGroupService } from '../../core/services/chat-group.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { CommandPaletteService } from '../../core/services/command-palette.service';
import { GalleryViewService } from '../../core/services/gallery-view.service';
import { MemoryViewService } from '../../core/services/memory-view.service';
import { ModeViewService } from '../../core/services/mode-view.service';
import { NavService } from '../../core/services/nav.service';
import { NewThreadDialogService } from '../../core/services/new-thread-dialog.service';
import { PersonalityChange, PersonalityService } from '../../core/services/personality.service';
import { RitualViewService } from '../../core/services/ritual-view.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { ContextPanelService } from '../../features/chat/services/context-panel.service';
import { ProfileSettingsModalService } from '../../features/profile-settings/profile-settings-modal.service';
import { AppSidebarComponent } from './app-sidebar.component';

describe('AppSidebarComponent', () => {
  let navSpy: Pick<MockedObject<NavService>, 'setMode' | 'toggleCollapsed' | 'setCollapsed' | 'mode' | 'collapsed'>;
  let paletteSpy: Pick<
    MockedObject<CommandPaletteService>,
    | 'open'
    | 'close'
    | 'toggle'
    | 'register'
    | 'registerCommand'
    | 'setQuery'
    | 'runCommand'
    | 'visible'
    | 'query'
    | 'sections'
    | 'loading'
    | 'commandResults'
  >;
  let threadsStub: any;
  let galleryViewStub: any;
  let memoryViewStub: any;
  let ritualViewStub: any;
  let modeViewStub: any;
  let router: Router;
  let routerUrlSpy: Mock;
  let navMode: 'app' | 'config';
  let navCollapsed: boolean;
  let confirmationSpy: Pick<MockedObject<ConfirmationService>, 'confirm'>;
  let personalityService: { listAllPersonalities: Mock; changes$: Subject<PersonalityChange> };
  let chatGroups: { groups: ReturnType<typeof signal<ChatGroup[]>>; loaded: ReturnType<typeof signal<boolean>>; load: Mock; get: Mock };

  beforeEach(async () => {
    navMode = 'app';
    navCollapsed = false;

    navSpy = {
      setMode: vi.fn().mockName('NavService.setMode'),
      toggleCollapsed: vi.fn().mockName('NavService.toggleCollapsed'),
      setCollapsed: vi.fn().mockName('NavService.setCollapsed'),
      mode: (() => navMode) as any,
      collapsed: (() => navCollapsed) as any,
    } as unknown as Pick<MockedObject<NavService>, 'setMode' | 'toggleCollapsed' | 'setCollapsed' | 'mode' | 'collapsed'>;

    paletteSpy = {
      open: vi.fn().mockName('CommandPaletteService.open'),
      close: vi.fn().mockName('CommandPaletteService.close'),
      toggle: vi.fn().mockName('CommandPaletteService.toggle'),
      register: vi.fn().mockName('CommandPaletteService.register'),
      registerCommand: vi.fn().mockName('CommandPaletteService.registerCommand'),
      setQuery: vi.fn().mockName('CommandPaletteService.setQuery'),
      runCommand: vi.fn().mockName('CommandPaletteService.runCommand'),
      visible: (() => false) as any,
      query: (() => '') as any,
      sections: (() => []) as any,
      loading: (() => false) as any,
      commandResults: (() => []) as any,
    } as unknown as Pick<
      MockedObject<CommandPaletteService>,
      | 'open'
      | 'close'
      | 'toggle'
      | 'register'
      | 'registerCommand'
      | 'setQuery'
      | 'runCommand'
      | 'visible'
      | 'query'
      | 'sections'
      | 'loading'
      | 'commandResults'
    >;

    const authSpy = {
      currentUser: (() => ({ id: '1', username: 'jane', email: 'j@x.io' })) as any,
    };
    personalityService = {
      listAllPersonalities: vi.fn().mockName('PersonalityService.listAllPersonalities'),
      changes$: new Subject<PersonalityChange>(),
    };
    personalityService.listAllPersonalities.mockReturnValue(
      new BehaviorSubject([
        {
          id: 'persona-1',
          name: 'Ada',
          system_prompt: '',
          auto_pin_memories: false,
          expressions_enabled: true,
          image_style: 'auto',
          cover_image_id: null,
          cover_image_url: '/zook.jpg',
          created_at: '',
          updated_at: '',
          stats: { chat_count: 1, last_used_at: null },
        },
      ]).asObservable(),
    );
    localStorage.removeItem('sidebarOpenFolderIds');
    chatGroups = {
      groups: signal<ChatGroup[]>([]),
      loaded: signal(true),
      load: vi.fn().mockName('ChatGroupService.load').mockResolvedValue(undefined),
      get: vi.fn().mockName('ChatGroupService.get').mockReturnValue(null),
    };
    threadsStub = {
      holdsAllActive: signal(true),
      refresh: vi.fn().mockName('refresh').mockResolvedValue(undefined),
      unpinAll: vi.fn().mockName('unpinAll').mockResolvedValue(undefined),
      setSidebarPersonalityFilter: vi.fn().mockName('setSidebarPersonalityFilter'),
      setActiveThreadId: vi.fn().mockName('setActiveThreadId'),
      activeThreadId: signal<string | null>('thread-1'),
      setGroupFilter: vi.fn().mockName('setGroupFilter'),
      setScope: vi.fn().mockName('setScope'),
      loading: signal(false),
      query: signal(''),
      pinnedOnly: signal(false),
      selectedTag: signal<string | null>(null),
      selectedPersonalityId: signal<string | null>(null),
      personalities: signal([
        { id: 'persona-1', label: 'Ada' },
        { id: 'persona-2', label: 'Vera' },
      ]),
      filteredThreads: signal([{ id: 'thread-1', name: 'Thread 1', is_favorite: true }]),
      recentOpenedIds: signal<string[]>([]),
      openedThreadsOutsideList: signal<Array<Record<string, unknown>>>([]),
      pinnedThreads: signal([{ id: 'thread-1', name: 'Thread 1', is_favorite: true, personality_id: 'persona-1' }]),
    };
    galleryViewStub = {
      mode: signal<'gallery' | 'expressions'>('gallery'),
      associationFilterMode: signal<'all' | 'global' | 'personality'>('all'),
      selectedPersonalityIds: signal<string[]>([]),
      importRequestTick: signal(0),
      setSelectedPersonalityIds: vi.fn().mockName('setSelectedPersonalityIds'),
      selectAllAssociations: vi.fn().mockName('selectAllAssociations'),
      selectGlobalAssociations: vi.fn().mockName('selectGlobalAssociations'),
      requestImportModalOpen: vi.fn().mockName('requestImportModalOpen'),
    };
    memoryViewStub = {
      associationFilterMode: signal<'all' | 'global' | 'personality'>('all'),
      selectedPersonalityIds: signal<string[]>([]),
      filters: signal({
        scope: 'all',
        level: 'all',
        sort: 'created_desc',
        query: '',
        personalityId: '',
        chatId: '',
        minDate: '',
        maxDate: '',
      }),
      setFilters: vi.fn().mockName('setFilters'),
      setSelectedPersonalityIds: vi.fn().mockName('setSelectedPersonalityIds'),
      selectAllAssociations: vi.fn().mockName('selectAllAssociations'),
      selectGlobalAssociations: vi.fn().mockName('selectGlobalAssociations'),
    };
    ritualViewStub = {
      filters: signal({
        query: '',
        personalityId: '',
        personalityIds: [],
        globalOnly: false,
        hasHotkey: 'all',
        sort: 'name_asc',
        minDate: '',
        maxDate: '',
      }),
      setFilters: vi.fn().mockName('setFilters'),
    };
    confirmationSpy = {
      confirm: vi.fn().mockName('ConfirmationService.confirm'),
    } as unknown as Pick<MockedObject<ConfirmationService>, 'confirm'>;
    confirmationSpy.confirm.mockResolvedValue(true);

    modeViewStub = {
      associationFilterMode: signal<'all' | 'personality'>('all'),
      selectedPersonalityIds: signal<string[]>([]),
      createRequestTick: signal(0),
      setSelectedPersonalityIds: vi.fn().mockName('setSelectedPersonalityIds'),
      selectAllAssociations: vi.fn().mockName('selectAllAssociations'),
      requestCreateModalOpen: vi.fn().mockName('requestCreateModalOpen'),
    };

    await TestBed.configureTestingModule({
      imports: [AppSidebarComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        provideRouter([]),
        { provide: NavService, useValue: navSpy },
        { provide: CommandPaletteService, useValue: paletteSpy },
        { provide: AuthService, useValue: authSpy },
        { provide: PersonalityService, useValue: personalityService },
        { provide: ThreadListService, useValue: threadsStub },
        { provide: ChatGroupService, useValue: chatGroups },
        { provide: GalleryViewService, useValue: galleryViewStub },
        { provide: MemoryViewService, useValue: memoryViewStub },
        { provide: ModeViewService, useValue: modeViewStub },
        { provide: RitualViewService, useValue: ritualViewStub },
        { provide: ConfirmationService, useValue: confirmationSpy },
      ],
    }).compileComponents();

    router = TestBed.inject(Router);
    routerUrlSpy = vi.spyOn(router, 'url', 'get').mockReturnValue('/chat');
  });

  function create() {
    const fixture = TestBed.createComponent(AppSidebarComponent);
    fixture.detectChanges();
    return fixture;
  }

  // A private build swaps nav-actions-outlet for its own action (a release-notes
  // bell); the slot must sit between help and the collapse toggle, and take no
  // space while it is empty (the open-source stub). This spec also runs in the
  // composed private build, where the slot is filled, so "hidden" is only
  // asserted empty.
  it('mounts the nav actions outlet between help and the collapse toggle, hidden while empty', () => {
    const fixture = create();
    const actions = fixture.nativeElement.querySelector('.app-sidebar-header__actions') as HTMLElement;
    const order = Array.from(actions.children).map(el =>
      el.tagName.toLowerCase() === 'app-nav-actions-outlet'
        ? 'outlet'
        : el.className.includes('help')
          ? 'help'
          : el.className.includes('collapse-toggle')
            ? 'collapse'
            : el.className.includes('learn')
              ? 'learn'
              : el.className,
    );
    expect(order).toEqual(['learn', 'help', 'outlet', 'collapse']);
    const outlet = actions.querySelector('app-nav-actions-outlet') as HTMLElement;
    if (outlet.childElementCount === 0) {
      expect(getComputedStyle(outlet).display).toBe('none');
    }
  });

  it('renders top nav tabs by default', () => {
    const fixture = create();
    const tabs = fixture.nativeElement.querySelectorAll('.app-sidebar__tab');
    expect(tabs.length).toBeGreaterThan(0);
  });

  it('shows Tools and Jobs nav entries in config mode when jobs feature is enabled', () => {
    navMode = 'config';
    const fixture = create();
    const tools = fixture.nativeElement.querySelector('a.app-sidebar__tab[aria-label="Tools"]');
    const jobs = fixture.nativeElement.querySelector('a.app-sidebar__tab[aria-label="Jobs"]');
    expect(tools).toBeTruthy();
    expect(jobs).toBeTruthy();
  });

  it('keeps Jobs nav entry visible in config mode', () => {
    navMode = 'config';
    const fixture = create();
    const tools = fixture.nativeElement.querySelector('a.app-sidebar__tab[aria-label="Tools"]');
    const jobs = fixture.nativeElement.querySelector('a.app-sidebar__tab[aria-label="Jobs"]');
    expect(tools).toBeTruthy();
    expect(jobs).toBeTruthy();
  });

  it('the config toggle button switches mode', () => {
    const fixture = create();
    const configButton = fixture.nativeElement.querySelector('button[aria-label="Switch to configuration mode"]') as HTMLButtonElement;
    configButton.click();
    expect(navSpy.setMode).toHaveBeenCalledWith('config');
  });

  it('the header panel toggle collapses the sidebar, replacing the mid-edge handle', () => {
    const fixture = create();
    expect(fixture.nativeElement.querySelector('.app-sidebar__collapse-handle')).toBeNull();
    const collapse = fixture.nativeElement.querySelector('.app-sidebar-header__collapse-toggle') as HTMLButtonElement;
    expect(collapse.getAttribute('aria-label')).toBe('Collapse sidebar');
    expect(collapse.getAttribute('aria-expanded')).toBe('true');
    collapse.click();
    expect(navSpy.toggleCollapsed).toHaveBeenCalled();
  });

  it('keeps the IF logo topmost on the collapsed rail with Expand just below it', () => {
    navCollapsed = true;
    const fixture = create();
    const header = fixture.nativeElement.querySelector('.app-sidebar-header') as HTMLElement;
    expect(header.classList).toContain('app-sidebar-header--collapsed');

    const logo = header.querySelector('.app-sidebar-header__logo') as HTMLImageElement;
    expect(logo).toBeTruthy();
    expect(header.querySelector('.app-sidebar-header__brand')).toBeNull();

    const collapse = header.querySelector('.app-sidebar-header__collapse-toggle') as HTMLButtonElement;
    expect(collapse.getAttribute('aria-label')).toBe('Expand sidebar');
    expect(collapse.getAttribute('aria-expanded')).toBe('false');

    // Logo is a direct header child above the actions stack; toggle is first in that stack.
    expect(logo.nextElementSibling?.classList.contains('app-sidebar-header__actions')).toBe(true);
    const actions = header.querySelector('.app-sidebar-header__actions') as HTMLElement;
    expect(actions.querySelector('.app-sidebar-header__collapse-toggle')).toBe(collapse);
    expect(fixture.nativeElement.querySelector('app-nav-actions-outlet')).not.toBeNull();
  });

  it('moves the profile trigger out of the header into the footer, below Search', () => {
    const fixture = create();
    const header = fixture.nativeElement.querySelector('app-sidebar-header') as HTMLElement;
    expect(header.querySelector('[aria-label^="Open profile for"]')).toBeNull();

    const footer = fixture.nativeElement.querySelector('.app-sidebar__footer') as HTMLElement;
    const children = Array.from(footer.children).map(el => el.className || el.tagName.toLowerCase());
    expect(children).toEqual(['app-sidebar__footer-search', 'app-sidebar-profile']);

    const profile = footer.querySelector('button[aria-label="Open profile for jane"]') as HTMLButtonElement;
    expect(profile.textContent?.trim()).toBe('jane');
  });

  it('opens the profile modal from the footer without touching the collapsed state', () => {
    const modal = TestBed.inject(ProfileSettingsModalService);
    const open = vi.spyOn(modal, 'open').mockImplementation(() => undefined);
    const fixture = create();
    (fixture.nativeElement.querySelector('.app-sidebar-profile') as HTMLButtonElement).click();
    expect(open).toHaveBeenCalledWith('profile');
    expect(navSpy.setCollapsed).not.toHaveBeenCalled();
    expect(navSpy.toggleCollapsed).not.toHaveBeenCalled();
  });

  it('keeps an icon-only profile trigger on the collapsed rail', () => {
    navCollapsed = true;
    const fixture = create();
    expect(fixture.nativeElement.querySelector('.app-sidebar__footer-search')).toBeNull();
    const profile = fixture.nativeElement.querySelector('.app-sidebar-profile') as HTMLButtonElement;
    expect(profile.classList).toContain('app-sidebar-profile--collapsed');
    expect(profile.getAttribute('aria-label')).toBe('Open profile for jane');
    expect(profile.querySelector('.app-sidebar-profile__name')).toBeNull();
  });

  it('offers a round New thread button on the collapsed rail in chat view', () => {
    navCollapsed = true;
    const fixture = create();
    const emitted = vi.fn();
    fixture.componentInstance.newThread.subscribe(emitted);
    const fab = fixture.nativeElement.querySelector('.app-sidebar__new-thread-fab') as HTMLButtonElement;
    expect(fab.getAttribute('aria-label')).toBe('New thread');
    fab.click();
    expect(emitted).toHaveBeenCalledTimes(1);
  });

  it('keeps the rail New thread button to chat view, like the expanded one', () => {
    navCollapsed = true;
    routerUrlSpy.mockReturnValue('/gallery');
    const fixture = create();
    expect(fixture.nativeElement.querySelector('.app-sidebar__new-thread-fab')).toBeNull();
  });

  it('shows a search icon above the profile icon on the collapsed rail that opens the palette', () => {
    navCollapsed = true;
    const fixture = create();
    const footer = fixture.nativeElement.querySelector('.app-sidebar__footer') as HTMLElement;
    const search = footer.querySelector('.app-sidebar__footer-search-icon') as HTMLButtonElement;
    expect(search.getAttribute('aria-label')).toBe('Open command palette');
    expect(search.nextElementSibling?.tagName.toLowerCase()).toBe('app-sidebar-profile');
    search.click();
    expect(paletteSpy.open).toHaveBeenCalled();
  });

  it('uses the full launcher, not the rail icons, when expanded', () => {
    const fixture = create();
    expect(fixture.nativeElement.querySelector('.app-sidebar__footer-search-icon')).toBeNull();
    expect(fixture.nativeElement.querySelector('.app-sidebar__new-thread-fab')).toBeNull();
  });

  it('renders starred threads and allows unstar-all after confirmation', async () => {
    const fixture = create();
    expect(fixture.nativeElement.textContent).toContain('Starred Threads');
    const unstar = fixture.nativeElement.querySelector('.app-sidebar__pinned-header button') as HTMLButtonElement;
    unstar.click();
    await fixture.whenStable();
    expect(confirmationSpy.confirm).toHaveBeenCalledWith({
      title: 'Unstar all threads',
      message: 'Are you sure you want to unstar all threads?',
      confirmText: 'Unstar all',
      cancelText: 'Cancel',
      type: 'warning',
    });
    expect(threadsStub.unpinAll).toHaveBeenCalled();
  });

  it('does not unstar all when confirmation is cancelled', async () => {
    confirmationSpy.confirm.mockResolvedValue(false);
    const fixture = create();
    const unstar = fixture.nativeElement.querySelector('.app-sidebar__pinned-header button') as HTMLButtonElement;
    unstar.click();
    await fixture.whenStable();
    expect(confirmationSpy.confirm).toHaveBeenCalled();
    expect(threadsStub.unpinAll).not.toHaveBeenCalled();
  });

  it('renders recent threads below starred threads', () => {
    threadsStub.filteredThreads.set([
      { id: 'thread-1', name: 'Starred', is_favorite: true, personality_id: 'persona-1' },
      { id: 'thread-2', name: 'Recent One', is_favorite: false, personality_id: 'persona-1' },
    ]);
    threadsStub.recentOpenedIds.set(['thread-2']);
    const fixture = create();
    expect(fixture.nativeElement.textContent).toContain('Recent Threads');
    expect(fixture.nativeElement.textContent).toContain('Recent One');
  });

  it('lists an opened archived thread that is not in the loaded list under recent threads', () => {
    threadsStub.filteredThreads.set([{ id: 'thread-2', name: 'Recent One', is_favorite: false, personality_id: 'persona-1' }]);
    threadsStub.openedThreadsOutsideList.set([{ id: 'thread-9', name: 'Archived Chat', archived: true, personality_id: 'persona-1' }]);
    threadsStub.recentOpenedIds.set(['thread-9', 'thread-2']);
    const fixture = create();
    const text = fixture.nativeElement.textContent as string;
    expect(text).toContain('Archived Chat');
    expect(text.indexOf('Archived Chat')).toBeLessThan(text.indexOf('Recent One'));
  });

  it('shows the personality picker with people icon and opens the searchable dropdown on focus', () => {
    const fixture = create();
    const picker = fixture.nativeElement.querySelector('.app-sidebar__personality-picker') as HTMLElement;
    expect(picker.querySelector('ui-users-icon')).toBeTruthy();
    expect(picker.querySelector('ui-search-icon')).toBeNull();
    const input = fixture.nativeElement.querySelector('.app-sidebar__personality-search') as HTMLInputElement;
    expect(input?.getAttribute('placeholder')).toBe('Pick Personalities');
    expect(input?.getAttribute('aria-label')).toBe('Pick personalities');
    expect(input?.getAttribute('role')).toBeNull();
    expect(picker.querySelector('button.app-sidebar__personality-chevron')).toBeNull();
    expect(picker.querySelector('span.app-sidebar__personality-chevron')).toBeTruthy();
    input.dispatchEvent(new Event('focus'));
    fixture.detectChanges();
    const dropdown = fixture.nativeElement.querySelector('.app-sidebar__personality-dropdown');
    expect(dropdown).toBeTruthy();
  });

  it('names the Chat control by Thread Manager state and the All pill by its open action', () => {
    vi.spyOn(router, 'navigate').mockResolvedValue(true);
    const fixture = create();
    const chat = fixture.nativeElement.querySelector('.app-sidebar__tab[aria-label="Open Thread Manager"]') as HTMLButtonElement;
    expect(chat).toBeTruthy();
    expect(chat.hasAttribute('aria-pressed')).toBe(false);

    const all = fixture.nativeElement.querySelector('.app-sidebar__pill.app-sidebar__pill--active') as HTMLButtonElement;
    expect(all.getAttribute('aria-label')).toBe('Open Thread Manager');

    chat.click();
    fixture.detectChanges();
    threadsStub.activeThreadId.set(null);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.app-sidebar__tab[aria-label="Back to thread"]') as HTMLButtonElement).toBeTruthy();
  });

  it('filters personality options by typed name while keeping the picker open', () => {
    personalityService.listAllPersonalities.mockReturnValue(
      of([
        {
          id: 'persona-1',
          name: 'Ada',
          system_prompt: '',
          auto_pin_memories: false,
          expressions_enabled: true,
          image_style: 'auto',
          cover_image_id: null,
          cover_image_url: null,
          created_at: '',
          updated_at: '',
        },
        {
          id: 'persona-2',
          name: 'Vera',
          system_prompt: '',
          auto_pin_memories: false,
          expressions_enabled: true,
          image_style: 'auto',
          cover_image_id: null,
          cover_image_url: null,
          created_at: '',
          updated_at: '',
        },
      ]),
    );
    const fixture = create();
    const input = fixture.nativeElement.querySelector('.app-sidebar__personality-search') as HTMLInputElement;
    input.value = 'ver';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(optionLabels(fixture)).toEqual(['Vera']);
  });

  it('clears Pick Personalities and closes the dropdown on Escape', () => {
    const fixture = create();
    const input = fixture.nativeElement.querySelector('.app-sidebar__personality-search') as HTMLInputElement;
    input.value = 'Ada';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.app-sidebar__personality-dropdown')).toBeTruthy();

    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    fixture.detectChanges();
    expect(input.value).toBe('');
    expect(fixture.componentInstance.personalityQuery()).toBe('');
    expect(fixture.nativeElement.querySelector('.app-sidebar__personality-dropdown')).toBeNull();
  });

  it('toggles personality selection from dropdown options', () => {
    const fixture = create();
    const input = fixture.nativeElement.querySelector('.app-sidebar__personality-search') as HTMLInputElement;
    input.dispatchEvent(new Event('focus'));
    fixture.detectChanges();
    const option = fixture.nativeElement.querySelector('.app-sidebar__personality-option') as HTMLButtonElement;
    option.dispatchEvent(new MouseEvent('mousedown'));
    fixture.detectChanges();
    const carousel = fixture.nativeElement.querySelector('.app-sidebar__personality-carousel');
    expect(carousel).toBeTruthy();
  });

  it('refetches the personality filter list when a personality is created elsewhere (#318)', () => {
    const fixture = create();
    const input = fixture.nativeElement.querySelector('.app-sidebar__personality-search') as HTMLInputElement;
    input.dispatchEvent(new Event('focus'));
    fixture.detectChanges();
    expect(optionLabels(fixture)).toEqual(['Ada']);

    const imported = {
      id: 'persona-3',
      name: 'Imported Card',
      system_prompt: '',
      auto_pin_memories: false,
      expressions_enabled: true,
      image_style: 'auto',
      cover_image_id: null,
      cover_image_url: null,
      created_at: '',
      updated_at: '',
    };
    personalityService.listAllPersonalities.mockReturnValue(of([...currentCatalog(fixture), imported]));
    personalityService.changes$.next({ kind: 'created', personality: imported as any });
    fixture.detectChanges();

    expect(personalityService.listAllPersonalities).toHaveBeenCalledTimes(2);
    expect(optionLabels(fixture)).toEqual(['Ada', 'Imported Card']);
  });

  it('keeps the last personality list when a refresh fails', () => {
    const fixture = create();
    const before = currentCatalog(fixture);
    expect(before.map(p => p.name)).toEqual(['Ada']);
    personalityService.listAllPersonalities.mockReturnValue(throwError(() => new Error('offline')));
    personalityService.changes$.next({ kind: 'invalidated' });
    fixture.detectChanges();

    expect(currentCatalog(fixture)).toEqual(before);
  });

  function currentCatalog(fixture: ReturnType<typeof create>) {
    return [...fixture.componentInstance.personalityCatalog()];
  }

  function optionLabels(fixture: ReturnType<typeof create>): string[] {
    return Array.from(fixture.nativeElement.querySelectorAll('.app-sidebar__personality-option-label') as NodeListOf<HTMLElement>).map(
      el => el.textContent?.trim() ?? '',
    );
  }

  it('the footer search launcher opens the palette', () => {
    const fixture = create();
    const launcher = fixture.nativeElement.querySelector('button.app-sidebar__palette-launcher') as HTMLButtonElement;
    expect(launcher.getAttribute('aria-label')).toBe('Open command palette');
    launcher.click();
    expect(paletteSpy.open).toHaveBeenCalled();
  });

  it('emits a new-thread request from the chat control button', () => {
    const fixture = create();
    const emitted = vi.fn().mockName('newThread');
    fixture.componentInstance.newThread.subscribe(emitted);

    const button = fixture.nativeElement.querySelector('button.app-sidebar__new-thread') as HTMLButtonElement;
    button.click();

    expect(emitted).toHaveBeenCalled();
  });

  it('shows personality actions panel on personality route', async () => {
    routerUrlSpy.mockReturnValue('/personality');
    const fixture = create();
    const emitGenerate = vi.fn().mockName('generate');
    fixture.componentInstance.generatePersonality.subscribe(emitGenerate);
    vi.spyOn(router, 'navigate').mockResolvedValue(true);

    const section = fixture.nativeElement.querySelector('.app-sidebar__personality-actions');
    expect(section?.textContent).toContain('ADD PERSONALITY');

    const buttons = fixture.nativeElement.querySelectorAll(
      '.app-sidebar__personality-actions-buttons button',
    ) as NodeListOf<HTMLButtonElement>;
    buttons[0].click();
    buttons[1].click();
    await fixture.whenStable();

    expect(emitGenerate).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/personality'], { queryParams: { create: '1' } });
  });

  it('shows gallery controls on gallery route and opens import modal request', () => {
    routerUrlSpy.mockReturnValue('/gallery');
    const fixture = create();

    const gallerySection = fixture.nativeElement.querySelector('.app-sidebar__gallery-controls');
    expect(gallerySection).toBeTruthy();

    const importButton = fixture.nativeElement.querySelector(
      'section.app-sidebar__gallery-controls button.app-sidebar__new-thread',
    ) as HTMLButtonElement;
    importButton.click();

    expect(galleryViewStub.requestImportModalOpen).toHaveBeenCalled();
  });

  it('shows mode controls on mode route and requests create modal', () => {
    routerUrlSpy.mockReturnValue('/mode');
    const fixture = create();
    const section = fixture.nativeElement.querySelector('.app-sidebar__gallery-controls');
    expect(section).toBeTruthy();
    const createButton = section.querySelector('button.app-sidebar__new-thread') as HTMLButtonElement;
    expect(createButton.textContent).toContain('Create Mode');
    createButton.click();
    expect(modeViewStub.requestCreateModalOpen).toHaveBeenCalled();
  });

  it('disables global filter button in expression manager mode', () => {
    routerUrlSpy.mockReturnValue('/gallery');
    galleryViewStub.mode.set('expressions');
    const fixture = create();
    const globalButton = fixture.nativeElement.querySelector(
      'section.app-sidebar__gallery-controls .app-sidebar__pill:nth-child(2)',
    ) as HTMLButtonElement;
    expect(globalButton.disabled).toBe(true);
  });

  it('shows memory controls on memories route and handles filter + add actions', () => {
    routerUrlSpy.mockReturnValue('/memories');
    vi.spyOn(router, 'navigate').mockResolvedValue(true);
    const fixture = create();
    const memorySection = fixture.nativeElement.querySelector('.app-sidebar__gallery-controls');
    expect(memorySection).toBeTruthy();
    const pills = memorySection.querySelectorAll('.app-sidebar__pill') as NodeListOf<HTMLButtonElement>;
    pills[0].click();
    pills[1].click();
    const addButton = memorySection.querySelector('button.app-sidebar__new-thread') as HTMLButtonElement;
    addButton.click();
    expect(memoryViewStub.selectAllAssociations).toHaveBeenCalled();
    expect(memoryViewStub.selectGlobalAssociations).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalledWith(['/memories'], { queryParams: { create: '1' }, queryParamsHandling: 'merge' });
  });

  it('puts a picked memory personality in the URL, where the Memories page reads its filters back from', () => {
    routerUrlSpy.mockReturnValue('/memories');
    vi.spyOn(router, 'navigate').mockResolvedValue(true);
    memoryViewStub.setSelectedPersonalityIds.mockImplementation((ids: string[]) =>
      memoryViewStub.filters.update((filters: object) => ({ ...filters, personalityId: ids.join(',') })),
    );
    const fixture = create();

    fixture.componentInstance.toggleMemoryPersonalityFilter('p-1');

    expect(router.navigate).toHaveBeenLastCalledWith([], {
      queryParams: { personality_id: 'p-1', level: null, page: null },
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  });

  it('shows skills controls on skills route and handles filter + create actions', () => {
    routerUrlSpy.mockReturnValue('/skills');
    vi.spyOn(router, 'navigate').mockResolvedValue(true);
    const fixture = create();
    const skillsSection = fixture.nativeElement.querySelector('.app-sidebar__gallery-controls');
    expect(skillsSection).toBeTruthy();

    const pills = skillsSection.querySelectorAll('.app-sidebar__pill') as NodeListOf<HTMLButtonElement>;
    pills[0].click();
    pills[1].click();

    const createButton = skillsSection.querySelector('button.app-sidebar__new-thread') as HTMLButtonElement;
    createButton.click();

    expect(ritualViewStub.setFilters).toHaveBeenCalledWith({ globalOnly: false, personalityIds: [], personalityId: '' });
    expect(ritualViewStub.setFilters).toHaveBeenCalledWith({ globalOnly: true, personalityIds: [], personalityId: '' });
    expect(router.navigate).toHaveBeenCalledWith(['/skills'], { queryParams: { create: '1' }, queryParamsHandling: 'merge' });
  });
  describe('thread drag source', () => {
    it('makes every thread draggable, the open one too: it can go to a folder', () => {
      threadsStub.filteredThreads.set([
        { id: 'thread-1', name: 'Active', is_favorite: true, personality_id: 'persona-1' },
        { id: 'thread-2', name: 'Cooking', is_favorite: false, personality_id: 'persona-1' },
      ]);
      threadsStub.recentOpenedIds.set(['thread-2']);
      const fixture = create();
      const rows = [...fixture.nativeElement.querySelectorAll('.app-sidebar__pinned-thread')] as HTMLButtonElement[];
      const byName = (name: string) => rows.find(r => r.textContent?.includes(name))!;

      expect(byName('Active').getAttribute('draggable')).toBe('true');
      expect(byName('Cooking').getAttribute('draggable')).toBe('true');
    });
  });

  describe('folders', () => {
    const group = (partial: Partial<ChatGroup> = {}): ChatGroup => ({
      id: 'g1',
      name: 'Garden',
      context_scope: 'account',
      thread_count: 2,
      archived_count: 0,
      hidden: false,
      created_at: '',
      updated_at: '',
      ...partial,
    });
    const q = (fixture: ReturnType<typeof create>, selector: string) =>
      fixture.nativeElement.querySelector(selector) as HTMLButtonElement | null;

    beforeEach(() => {
      vi.spyOn(router, 'navigate').mockResolvedValue(true);
      threadsStub.filteredThreads.set([
        { id: 'thread-1', name: 'Seeds', group_id: 'g1', personality_id: 'persona-1', updated_at: '2026-01-02T00:00:00Z' },
        { id: 'thread-2', name: 'Soil', group_id: 'g1', personality_id: 'persona-2', updated_at: '2026-01-01T00:00:00Z' },
      ]);
    });

    afterEach(() => localStorage.removeItem('sidebarOpenFolderIds'));

    function openFolder() {
      const fixture = create();
      q(fixture, '[data-testid="sidebar-folder"] [aria-expanded]')!.click();
      fixture.detectChanges();
      const rows = () =>
        Array.from(fixture.nativeElement.querySelectorAll('app-sidebar-folders .app-sidebar__pinned-thread') as NodeListOf<HTMLElement>);
      return { fixture, rows };
    }

    it('loads the folders once, and shows no section to an account without any', () => {
      const fixture = create();
      expect(chatGroups.load).toHaveBeenCalledTimes(1);
      expect(q(fixture, 'app-sidebar-folders')).toBeNull();

      chatGroups.groups.set([group()]);
      fixture.detectChanges();
      const sections = Array.from((q(fixture, '.app-sidebar__threads') as HTMLElement).children).map(el => el.className || el.localName);
      expect(sections).toEqual(['app-sidebar__pinned', 'app-sidebar-folders', 'app-sidebar__recent']);
    });

    it('lists the threads of an open folder like the others, and keeps them in Recent', () => {
      chatGroups.groups.set([group()]);
      const { fixture, rows } = openFolder();
      expect(rows().map(row => row.textContent?.trim())).toEqual(['Seeds', 'Soil']);
      expect(q(fixture, '.app-sidebar__recent')!.textContent).toContain('Seeds');

      rows()[1].click();
      expect(threadsStub.setActiveThreadId).toHaveBeenCalledWith('thread-2');
      expect(router.navigate).toHaveBeenCalledWith(['/chat', 'thread-2']);
    });

    it('narrows a folder by the personalities picked above', () => {
      chatGroups.groups.set([group()]);
      const { fixture, rows } = openFolder();
      fixture.componentInstance.togglePersonalityFilter('persona-2');
      fixture.detectChanges();
      expect(rows().map(row => row.textContent?.trim())).toEqual(['Soil']);

      fixture.componentInstance.togglePersonalityFilter('persona-2');
      fixture.componentInstance.togglePersonalityFilter('persona-9');
      fixture.detectChanges();
      expect(q(fixture, 'app-sidebar-folders')!.textContent).toContain('No threads here match the filter.');
    });

    it('picks threads in a folder to attach, without the folder buttons in the way', () => {
      chatGroups.groups.set([group()]);
      const { fixture, rows } = openFolder();
      expect(q(fixture, '[data-testid="sidebar-folder-menu"]')).not.toBeNull();
      q(fixture, '.app-sidebar__select-btn')!.click();
      fixture.detectChanges();
      expect(q(fixture, '[data-testid="sidebar-folder-menu"]')).toBeNull();
      expect(q(fixture, '[data-testid="sidebar-folder-new-thread"]')).toBeNull();

      rows()[1].click();
      fixture.detectChanges();
      expect(rows()[1].getAttribute('aria-pressed')).toBe('true');
      expect(
        TestBed.inject(ContextPanelService)
          .composerThreadReferences()
          .map(thread => thread.id),
      ).toEqual(['thread-2']);
    });

    it('opens the Thread Manager on a folder with more threads than are loaded', () => {
      chatGroups.groups.set([group({ thread_count: 12 })]);
      const { fixture } = openFolder();
      q(fixture, '[aria-label="Show all 12 threads in Garden"]')!.click();
      // On the active threads, which the folder counts, whatever tab was open before.
      expect(threadsStub.setScope).toHaveBeenCalledWith('active');
      expect(threadsStub.setGroupFilter).toHaveBeenCalledWith('g1');
      expect(router.navigate).toHaveBeenCalledWith(['/chat']);
      expect(navSpy.setCollapsed).not.toHaveBeenCalled();
    });

    it('starts a thread in a folder from its "+"', () => {
      chatGroups.groups.set([group()]);
      const fixture = create();
      q(fixture, '[aria-label="New thread in Garden"]')!.click();
      const dialog = TestBed.inject(NewThreadDialogService);
      expect(dialog.open()).toBe(true);
      expect(dialog.group()?.id).toBe('g1');
    });

    it('leaves the folder the Thread Manager was on when asked for all threads', () => {
      const fixture = create();
      q(fixture, '.app-sidebar__pill--active')!.click();
      expect(threadsStub.setGroupFilter).toHaveBeenCalledWith(null);
      expect(router.navigate).toHaveBeenCalledWith(['/chat']);
    });
  });

  describe('mobile long-press thread selection', () => {
    const pointer = (type: string, init: PointerEventInit = {}) =>
      new PointerEvent(type, { bubbles: true, pointerType: 'touch', clientX: 10, clientY: 10, ...init });

    function setup() {
      threadsStub.filteredThreads.set([
        { id: 'thread-1', name: 'Active', is_favorite: true, personality_id: 'persona-1' },
        { id: 'thread-2', name: 'Cooking', is_favorite: false, personality_id: 'persona-1' },
        { id: 'thread-3', name: 'Travel', is_favorite: false, personality_id: 'persona-1' },
      ]);
      threadsStub.recentOpenedIds.set(['thread-2', 'thread-3']);
      vi.useFakeTimers();
      const fixture = create();
      const rows = () => [...fixture.nativeElement.querySelectorAll('.app-sidebar__pinned-thread')] as HTMLButtonElement[];
      const row = (name: string) => rows().find(r => r.textContent?.includes(name))!;
      const refs = () =>
        TestBed.inject(ContextPanelService)
          .composerThreadReferences()
          .map(t => t.id);
      return { fixture, row, refs };
    }

    afterEach(() => vi.useRealTimers());

    it('enters selection mode after a 500 ms touch hold and suppresses the opening click', () => {
      const { fixture, row, refs } = setup();
      const openSpy = vi.spyOn(router, 'navigate').mockResolvedValue(true);

      row('Cooking').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(499);
      expect(refs()).toEqual([]);
      vi.advanceTimersByTime(1);
      fixture.detectChanges();

      expect(refs()).toEqual(['thread-2']);
      expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeTruthy();

      row('Cooking').dispatchEvent(pointer('pointerup'));
      row('Cooking').click();
      expect(openSpy).not.toHaveBeenCalled();
      expect(refs()).toEqual(['thread-2']);
    });

    it('does not start selection for mouse pointers, the active thread, or a moving finger', () => {
      const { fixture, row, refs } = setup();

      row('Cooking').dispatchEvent(pointer('pointerdown', { pointerType: 'mouse' }));
      row('Active').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(600);
      expect(refs()).toEqual([]);

      row('Travel').dispatchEvent(pointer('pointerdown'));
      row('Travel').dispatchEvent(pointer('pointermove', { clientX: 40, clientY: 10 }));
      vi.advanceTimersByTime(600);
      fixture.detectChanges();

      expect(refs()).toEqual([]);
      expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeNull();
    });

    it('toggles other threads by tap while selecting, then Cancel restores the snapshot', () => {
      const { fixture, row, refs } = setup();
      const openSpy = vi.spyOn(router, 'navigate').mockResolvedValue(true);
      row('Cooking').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(500);
      fixture.detectChanges();
      row('Cooking').click(); // swallowed release click

      row('Travel').click();
      fixture.detectChanges();
      expect(refs()).toEqual(['thread-2', 'thread-3']);
      expect(openSpy).not.toHaveBeenCalled();

      (fixture.nativeElement.querySelector('.app-sidebar__ref-bar-cancel') as HTMLButtonElement).click();
      fixture.detectChanges();

      expect(refs()).toEqual([]);
      expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeNull();
    });

    it('Select button enters selection mode without a long-press, and Cancel exits it', () => {
      const { fixture, row, refs } = setup();
      const select = fixture.nativeElement.querySelector('.app-sidebar__select-btn') as HTMLButtonElement;
      expect(select).toBeTruthy();
      expect(select.querySelector('.app-sidebar__select-label--desktop')?.textContent).toBe('Select');
      expect(select.querySelector('.app-sidebar__select-label--mobile')?.textContent).toBe('Pick threads');

      select.click();
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeTruthy();
      expect(fixture.nativeElement.querySelector('.app-sidebar__select-btn')).toBeNull();
      expect(refs()).toEqual([]);

      row('Cooking').click();
      fixture.detectChanges();
      expect(refs()).toEqual(['thread-2']);

      (fixture.nativeElement.querySelector('.app-sidebar__ref-bar-cancel') as HTMLButtonElement).click();
      fixture.detectChanges();
      expect(refs()).toEqual([]);
      expect(fixture.nativeElement.querySelector('.app-sidebar__select-btn')).toBeTruthy();
    });

    it('hides the Select button when no thread is open', () => {
      threadsStub.activeThreadId.set(null);
      const { fixture } = setup();

      expect(fixture.nativeElement.querySelector('.app-sidebar__select-btn')).toBeNull();
    });

    function stubViewport(mobile: boolean): () => void {
      const original = window.matchMedia;
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: (query: string) => ({ matches: mobile && query.includes('max-width'), media: query }),
      });
      return () => Object.defineProperty(window, 'matchMedia', { configurable: true, writable: true, value: original });
    }

    it('closes the mobile drawer when a folder opens the Thread Manager', () => {
      const restore = stubViewport(true);
      try {
        const { fixture } = setup();
        vi.spyOn(router, 'navigate').mockResolvedValue(true);
        fixture.componentInstance.openFolderInThreadManager({ id: 'g1' } as ChatGroup);
        expect(navSpy.setCollapsed).toHaveBeenCalledWith(true);
      } finally {
        restore();
      }
    });

    it('Confirm keeps the selection and closes the drawer on mobile', () => {
      const restore = stubViewport(true);
      try {
        const { fixture, row, refs } = setup();
        row('Cooking').dispatchEvent(pointer('pointerdown'));
        vi.advanceTimersByTime(500);
        fixture.detectChanges();

        (fixture.nativeElement.querySelector('.app-sidebar__ref-bar-confirm') as HTMLButtonElement).click();
        fixture.detectChanges();

        expect(refs()).toEqual(['thread-2']);
        expect(navSpy.setCollapsed).toHaveBeenCalledWith(true);
        expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeNull();
      } finally {
        restore();
      }
    });

    it('closes the mobile drawer and focuses main content after opening a thread', () => {
      const restore = stubViewport(true);
      const main = document.createElement('main');
      main.id = 'main-content';
      main.tabIndex = -1;
      document.body.appendChild(main);
      const focusSpy = vi.spyOn(main, 'focus');
      try {
        const { row } = setup();
        vi.spyOn(router, 'navigate').mockResolvedValue(true);
        vi.mocked(navSpy.setCollapsed).mockClear();

        row('Cooking').click();
        expect(navSpy.setCollapsed).toHaveBeenCalledWith(true);
        // Pending timers only: the private build's header outlet runs a refresh setInterval,
        // which runAllTimers would keep firing until Vitest aborts.
        vi.runOnlyPendingTimers();
        expect(focusSpy).toHaveBeenCalled();
        expect(threadsStub.setActiveThreadId).toHaveBeenCalledWith('thread-2');
      } finally {
        focusSpy.mockRestore();
        main.remove();
        restore();
      }
    });

    it('Confirm leaves the sidebar open on desktop', () => {
      const restore = stubViewport(false);
      try {
        const { fixture, refs } = setup();
        (fixture.nativeElement.querySelector('.app-sidebar__select-btn') as HTMLButtonElement).click();
        fixture.detectChanges();

        (fixture.nativeElement.querySelector('.app-sidebar__ref-bar-confirm') as HTMLButtonElement).click();
        fixture.detectChanges();

        expect(refs()).toEqual([]);
        expect(navSpy.setCollapsed).not.toHaveBeenCalled();
        expect(fixture.nativeElement.querySelector('.app-sidebar__ref-bar')).toBeNull();
      } finally {
        restore();
      }
    });

    it('marks rows with aria-pressed only while selecting (never the open thread)', () => {
      const { fixture, row } = setup();
      expect(row('Cooking').hasAttribute('aria-pressed')).toBe(false);

      (fixture.nativeElement.querySelector('.app-sidebar__select-btn') as HTMLButtonElement).click();
      fixture.detectChanges();
      expect(row('Cooking').getAttribute('aria-pressed')).toBe('false');
      expect(row('Active').hasAttribute('aria-pressed')).toBe(false);

      row('Cooking').click();
      fixture.detectChanges();
      expect(row('Cooking').getAttribute('aria-pressed')).toBe('true');
    });

    it('does not let a long-press with no trailing click swallow a later tap', () => {
      const { fixture, row, refs } = setup();
      row('Cooking').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(500);
      fixture.detectChanges();
      // The browser sent no click after the hold; the suppression window expires.
      vi.advanceTimersByTime(1000);

      row('Travel').click();
      expect(refs()).toEqual(['thread-2', 'thread-3']);
    });

    it('resets click suppression on the next pointerdown and on pointercancel', () => {
      const { fixture, row, refs } = setup();
      row('Cooking').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(500);
      fixture.detectChanges();

      row('Travel').dispatchEvent(pointer('pointerdown'));
      row('Travel').dispatchEvent(pointer('pointerup'));
      row('Travel').click();
      expect(refs()).toEqual(['thread-2', 'thread-3']);

      // Long-press again, then the gesture is cancelled (became a scroll): no click follows.
      row('Travel').dispatchEvent(pointer('pointerdown'));
      vi.advanceTimersByTime(500);
      row('Travel').dispatchEvent(pointer('pointercancel'));
      row('Travel').click();
      expect(refs()).toEqual(['thread-2']);
    });

    it('clears a pending long-press timer on destroy', () => {
      const { fixture, row, refs } = setup();
      row('Cooking').dispatchEvent(pointer('pointerdown'));

      fixture.destroy();
      vi.advanceTimersByTime(600);

      expect(refs()).toEqual([]);
    });
  });
});

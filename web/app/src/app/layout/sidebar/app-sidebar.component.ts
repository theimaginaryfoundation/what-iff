import { AsyncPipe, DOCUMENT, NgComponentOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnDestroy, OnInit, computed, effect, inject, output, signal } from '@angular/core';
import { Router, RouterLink, RouterLinkActive } from '@angular/router';
import { Subscription, catchError, map, of, startWith, switchMap } from 'rxjs';

import { AnnouncerService } from '../../core/services/announcer.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { CommandPaletteService } from '../../core/services/command-palette.service';
import { NavService } from '../../core/services/nav.service';
import { Chat, isSandboxed } from '../../core/models/chat.model';
import { Personality } from '../../core/models/personality.model';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { PersonalityService } from '../../core/services/personality.service';
import { ThreadListService } from '../../core/services/thread-list.service';
import { pickSidebarRecentThreads } from '../../features/chat/helpers/thread-list.helpers';
import { startThreadDrag } from '../../features/chat/helpers/thread-drag.helpers';
import { threadReferenceCountLabel } from '../../features/chat/helpers/thread-reference.helpers';
import { ContextPanelService, type ContextPanelTab } from '../../features/chat/services/context-panel.service';
import { GalleryViewService } from '../../core/services/gallery-view.service';
import { MemoryViewService } from '../../core/services/memory-view.service';
import { ModeViewService } from '../../core/services/mode-view.service';
import { RitualViewService } from '../../core/services/ritual-view.service';
import {
  ArrowLeftIconComponent,
  GearIconComponent,
  PlusIconComponent,
  SearchIconComponent,
  ShieldIconComponent,
  SparkleIconComponent,
  UserIconComponent,
  UsersIconComponent,
} from '../../shared/ui/icons/icons';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { AuthImagePipe } from '../../core/pipes/auth-image.pipe';
import { personalityCoverUrl } from '../../features/personality/helpers/cover-image.helpers';
import { thumbnailCircleToCirclePreviewTransform } from '../../shared/ui/avatar/avatar-thumbnail.helpers';
import { personalityAccent, personalityAccentSurface } from '../../features/personality/helpers/personality-vm.helpers';
import { AvatarComponent } from '../../shared/ui/avatar/avatar.component';
import { PersonaAccentScopeComponent } from '../../features/personality/picker/persona-accent-scope.component';
import { serializeFilters } from '../../features/memory/helpers/memory-filter.helpers';
import { AppSidebarHeaderComponent } from './app-sidebar-header.component';
import { ThreadRowMenuComponent } from './thread-row-menu.component';
import { AppSidebarProfileComponent } from './app-sidebar-profile.component';
import { SidebarRecentJobsComponent } from './sidebar-recent-jobs.component';
import { APP_MODE_HINT, CONFIG_MODE_HINT, appNavItems, configNavItems, NavItem, navTooltip } from './nav.helpers';

const PORTRAIT_SOURCE_WIDTH = 200;
const PORTRAIT_SOURCE_HEIGHT = 267;
const SIDEBAR_THREAD_AVATAR_SIZE = 30;
/** Hold time before a touch on a thread row starts multi-select. */
const SIDEBAR_LONG_PRESS_MS = 500;
/** Finger travel that turns a press into a scroll and cancels the long-press. */
const SIDEBAR_LONG_PRESS_SLOP_PX = 10;
/**
 * After a long-press fires, the browser may or may not deliver a trailing click (it usually
 * doesn't once the finger moved or a context menu was suppressed). Only swallow a click that
 * arrives within this window so a stale flag can't eat the user's next real tap.
 */
const SIDEBAR_LONG_PRESS_CLICK_WINDOW_MS = 700;
/** Matches AppLayoutComponent's mobile-nav breakpoint (desktop starts at 1024px). */
const SIDEBAR_MOBILE_QUERY = '(max-width: 1023px)';

/**
 * Concept-D dual-sidebar shell. Composes the header (with the collapse toggle),
 * the active nav list, the mode-switch gear, and the footer (palette launcher
 * and profile). Mode
 * is route-derived (see {@link NavService}); this component is presentation
 * only.
 */
@Component({
  selector: 'app-sidebar',
  standalone: true,
  imports: [
    RouterLink,
    SidebarRecentJobsComponent,
    RouterLinkActive,
    AsyncPipe,
    AuthImagePipe,
    AvatarComponent,
    PersonaAccentScopeComponent,
    NgComponentOutlet,
    AppSidebarHeaderComponent,
    AppSidebarProfileComponent,
    ArrowLeftIconComponent,
    GearIconComponent,
    PlusIconComponent,
    SearchIconComponent,
    ShieldIconComponent,
    SparkleIconComponent,
    UserIconComponent,
    UsersIconComponent,
    TooltipDirective,
    ThreadRowMenuComponent,
  ],
  templateUrl: './app-sidebar.component.html',
  styleUrl: './app-sidebar.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppSidebarComponent implements OnInit, OnDestroy {
  protected readonly isSandboxed = isSandboxed;
  readonly nav = inject(NavService);
  readonly palette = inject(CommandPaletteService);
  readonly threads = inject(ThreadListService);
  readonly galleryView = inject(GalleryViewService);
  readonly memoryView = inject(MemoryViewService);
  readonly modeView = inject(ModeViewService);
  readonly ritualView = inject(RitualViewService);
  private readonly imageGallery = inject(ImageGalleryService);
  private readonly personalityService = inject(PersonalityService);
  private readonly router = inject(Router);
  private readonly confirmationService = inject(ConfirmationService);
  private readonly announcer = inject(AnnouncerService);
  private readonly contextPanel = inject(ContextPanelService);
  private readonly document = inject(DOCUMENT);
  private readonly subscriptions = new Subscription();
  /** Thread to return to when the Chat button closes the Thread Manager (set when it opens it). */
  private threadManagerReturnId: string | null = null;

  /** Mobile multi-select: long-press a thread, tap others to attach them to the next message. */
  readonly refSelectionMode = signal(false);
  readonly composerRefs = this.contextPanel.composerThreadReferences;
  readonly refSelectionLabel = computed(() => threadReferenceCountLabel(this.composerRefs().length));
  private refSelectionSnapshot: readonly Chat[] = [];
  private longPressTimer: ReturnType<typeof setTimeout> | null = null;
  private longPressOrigin: { x: number; y: number } | null = null;
  private suppressNextClick = false;
  private suppressClickTimer: ReturnType<typeof setTimeout> | null = null;
  private lastPointerType = 'mouse';

  /** Closing the drawer while selecting keeps what was picked (same as Confirm). */
  private readonly exitSelectionOnCollapse = effect(() => {
    if (this.nav.collapsed() && this.refSelectionMode()) {
      this.refSelectionMode.set(false);
    }
  });

  readonly navTooltip = navTooltip;
  readonly configModeHint = CONFIG_MODE_HINT;
  readonly appModeHint = APP_MODE_HINT;
  readonly mode = this.nav.mode;
  readonly collapsed = this.nav.collapsed;
  readonly personalityQuery = signal('');
  readonly personalityDropdownOpen = signal(false);
  readonly selectedPersonalityIds = signal<string[]>([]);
  readonly galleryPersonalityQuery = signal('');
  readonly galleryPersonalityDropdownOpen = signal(false);
  readonly personalityCatalog = signal<readonly Personality[]>([]);
  readonly newThread = output<void>();
  readonly generatePersonality = output<void>();

  readonly items = computed<ReadonlyArray<NavItem>>(() => {
    return this.mode() === 'config' ? configNavItems() : appNavItems();
  });

  readonly sidebarFilteredThreads = computed(() => {
    const selected = new Set(this.selectedPersonalityIds());
    const threads = this.threads.filteredThreads();
    if (selected.size === 0) return threads;
    return threads.filter(thread => !!thread.personality_id && selected.has(thread.personality_id));
  });

  readonly sidebarPinnedThreads = computed(() => this.sidebarFilteredThreads().filter(thread => !!thread.is_favorite && !!thread.id));
  /** Opened archived threads the loaded list lacks, narrowed by the same personality filter. */
  private readonly sidebarOpenedOutsideList = computed(() => {
    const selected = new Set(this.selectedPersonalityIds());
    const threads = this.threads.openedThreadsOutsideList();
    if (selected.size === 0) return threads;
    return threads.filter(thread => !!thread.personality_id && selected.has(thread.personality_id));
  });
  readonly sidebarRecentThreads = computed(() =>
    pickSidebarRecentThreads([...this.sidebarFilteredThreads(), ...this.sidebarOpenedOutsideList()], this.threads.recentOpenedIds()),
  );
  readonly sidebarThreadAvatarMeta = computed(() => {
    const byId = new Map(this.personalityCatalog().map(personality => [personality.id, personality]));
    const threadIds = new Set([
      ...this.sidebarPinnedThreads().map(thread => thread.id),
      ...this.sidebarRecentThreads().map(thread => thread.id),
    ]);
    return new Map(
      [...this.sidebarFilteredThreads(), ...this.sidebarOpenedOutsideList()]
        .filter(thread => threadIds.has(thread.id))
        .map(thread => {
          const personality = thread.personality_id ? (byId.get(thread.personality_id) ?? null) : null;
          return [
            thread.id,
            {
              coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
              accentColor: personality
                ? personalityAccent(personality)
                : personalityAccent({
                    id: thread.personality_id ?? '',
                    name: thread.personality_name ?? thread.name,
                    accent_color: null,
                  }),
              accentSurface: personalityAccentSurface(
                personality
                  ? personalityAccent(personality)
                  : personalityAccent({
                      id: thread.personality_id ?? '',
                      name: thread.personality_name ?? thread.name,
                      accent_color: null,
                    }),
              ),
              transform: thumbnailCircleToCirclePreviewTransform(
                personality?.thumbnail_circle,
                PORTRAIT_SOURCE_WIDTH,
                PORTRAIT_SOURCE_HEIGHT,
                SIDEBAR_THREAD_AVATAR_SIZE,
              ),
            },
          ] as const;
        }),
    );
  });
  readonly personalitiesById = computed(
    () => new Map(this.personalityCatalog().map(personality => [personality.id, personality] as const)),
  );

  readonly filteredPersonalityOptions = computed(() => {
    const selected = new Set(this.selectedPersonalityIds());
    const query = this.personalityQuery().trim().toLowerCase();
    const options = this.personalityCatalog()
      .map(personality => ({ id: personality.id, label: personality.name }))
      .filter(option => !selected.has(option.id));
    if (!query) return options;
    return options.filter(option => option.label.toLowerCase().includes(query));
  });

  readonly selectedPersonalityCards = computed(() => {
    const byId = new Map(this.personalityCatalog().map(persona => [persona.id, persona]));
    return this.selectedPersonalityIds()
      .map(id => {
        const personality = byId.get(id);
        const label = personality?.name ?? 'Unknown personality';
        return {
          id,
          label,
          coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
          initials: toInitials(label),
          placeholderColor: colorFromLabel(label),
        };
      })
      .filter(
        (
          value,
        ): value is {
          id: string;
          label: string;
          coverUrl: string | null;
          initials: string;
          placeholderColor: string;
        } => value !== null,
      );
  });
  readonly galleryFilteredPersonalityOptions = computed(() => {
    const selected = new Set(this.gallerySelectedPersonalityIds());
    const query = this.galleryPersonalityQuery().trim().toLowerCase();
    const options = this.personalityCatalog().filter(option => !selected.has(option.id));
    if (!query) return options;
    return options.filter(option => option.name.toLowerCase().includes(query));
  });
  readonly gallerySelectedPersonalityCards = computed(() => {
    const byId = new Map(this.personalityCatalog().map(persona => [persona.id, persona]));
    return this.gallerySelectedPersonalityIds()
      .map(id => {
        const personality = byId.get(id);
        if (!personality) return null;
        return {
          id,
          label: personality.name,
          coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
          initials: toInitials(personality.name),
          placeholderColor: colorFromLabel(personality.name),
        };
      })
      .filter(
        (
          value,
        ): value is {
          id: string;
          label: string;
          coverUrl: string | null;
          initials: string;
          placeholderColor: string;
        } => value !== null,
      );
  });
  readonly galleryFilterMode = computed(() => this.galleryView.associationFilterMode());
  readonly gallerySelectedPersonalityIds = computed(() => this.galleryView.selectedPersonalityIds());
  readonly galleryGlobalDisabled = computed(() => this.galleryView.mode() === 'expressions');
  readonly modePersonalityQuery = signal('');
  readonly modePersonalityDropdownOpen = signal(false);
  readonly modeFilterMode = computed(() => this.modeView.associationFilterMode());
  readonly modeSelectedPersonalityIds = computed(() => this.modeView.selectedPersonalityIds());
  readonly modeFilteredPersonalityOptions = computed(() => {
    const selected = new Set(this.modeSelectedPersonalityIds());
    const query = this.modePersonalityQuery().trim().toLowerCase();
    const options = this.personalityCatalog().filter(option => !selected.has(option.id));
    if (!query) return options;
    return options.filter(option => option.name.toLowerCase().includes(query));
  });
  readonly modeSelectedPersonalityCards = computed(() => {
    const byId = new Map(this.personalityCatalog().map(persona => [persona.id, persona]));
    return this.modeSelectedPersonalityIds()
      .map(id => {
        const personality = byId.get(id);
        if (!personality) return null;
        return {
          id,
          label: personality.name,
          coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
          initials: toInitials(personality.name),
          placeholderColor: colorFromLabel(personality.name),
        };
      })
      .filter(
        (
          value,
        ): value is {
          id: string;
          label: string;
          coverUrl: string | null;
          initials: string;
          placeholderColor: string;
        } => value !== null,
      );
  });
  readonly memoryPersonalityQuery = signal('');
  readonly memoryPersonalityDropdownOpen = signal(false);
  readonly skillPersonalityQuery = signal('');
  readonly skillPersonalityDropdownOpen = signal(false);
  readonly memoryFilterMode = computed(() => this.memoryView.associationFilterMode());
  readonly memorySelectedPersonalityIds = computed(() => this.memoryView.selectedPersonalityIds());
  readonly memoryAssociationInactive = computed(() => {
    const level = this.memoryView.filters().level;
    return level === 'personality' || level === 'thread' || level === 'summary';
  });
  readonly memoryFilteredPersonalityOptions = computed(() => {
    const selected = new Set(this.memorySelectedPersonalityIds());
    const query = this.memoryPersonalityQuery().trim().toLowerCase();
    const options = this.personalityCatalog().filter(option => !selected.has(option.id));
    if (!query) return options;
    return options.filter(option => option.name.toLowerCase().includes(query));
  });
  readonly memorySelectedPersonalityCards = computed(() => {
    const byId = new Map(this.personalityCatalog().map(persona => [persona.id, persona]));
    return this.memorySelectedPersonalityIds()
      .map(id => {
        const personality = byId.get(id);
        if (!personality) return null;
        return {
          id,
          label: personality.name,
          coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
          initials: toInitials(personality.name),
          placeholderColor: colorFromLabel(personality.name),
        };
      })
      .filter(
        (
          value,
        ): value is {
          id: string;
          label: string;
          coverUrl: string | null;
          initials: string;
          placeholderColor: string;
        } => value !== null,
      );
  });
  readonly skillFilterMode = computed<'all' | 'global' | 'personality'>(() => {
    const filters = this.ritualView.filters();
    if (filters.globalOnly) return 'global';
    const selectedIds = filters.personalityIds.length
      ? filters.personalityIds
      : filters.personalityId.trim()
        ? [filters.personalityId.trim()]
        : [];
    return selectedIds.length > 0 ? 'personality' : 'all';
  });
  readonly skillSelectedPersonalityIds = computed(() => {
    const filters = this.ritualView.filters();
    if (filters.globalOnly) return [];
    return filters.personalityIds.length ? filters.personalityIds : filters.personalityId.trim() ? [filters.personalityId.trim()] : [];
  });
  readonly skillFilteredPersonalityOptions = computed(() => {
    const selected = new Set(this.skillSelectedPersonalityIds());
    const query = this.skillPersonalityQuery().trim().toLowerCase();
    const options = this.personalityCatalog().filter(option => !selected.has(option.id));
    if (!query) return options;
    return options.filter(option => option.name.toLowerCase().includes(query));
  });
  readonly skillSelectedPersonalityCards = computed(() => {
    const byId = new Map(this.personalityCatalog().map(persona => [persona.id, persona]));
    return this.skillSelectedPersonalityIds()
      .map(id => {
        const personality = byId.get(id);
        if (!personality) return null;
        return {
          id,
          label: personality.name,
          coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
          initials: toInitials(personality.name),
          placeholderColor: colorFromLabel(personality.name),
        };
      })
      .filter(
        (
          value,
        ): value is {
          id: string;
          label: string;
          coverUrl: string | null;
          initials: string;
          placeholderColor: string;
        } => value !== null,
      );
  });

  ngOnInit(): void {
    this.syncThreadListPersonalityFilter();
    void this.threads.refresh();
    // Load once, then again whenever a personality is created, imported, edited or deleted anywhere
    // in the app, so the filter never offers a stale list (#318). switchMap lets the newest fetch win.
    this.subscriptions.add(
      this.personalityService.changes$
        .pipe(
          startWith(null),
          switchMap(() =>
            this.personalityService.listPersonalities(1, 100).pipe(
              map(response => response.results ?? []),
              catchError(() => of(null)),
            ),
          ),
        )
        .subscribe(results => {
          // A failed refresh keeps the last good list; only a failed first load leaves it empty.
          if (results) this.personalityCatalog.set(results);
        }),
    );
  }

  ngOnDestroy(): void {
    this.subscriptions.unsubscribe();
    this.cancelLongPress();
    this.clearSuppressedClick();
  }

  toggleMode(): void {
    this.nav.setMode(this.mode() === 'config' ? 'app' : 'config');
  }

  openPalette(): void {
    this.palette.open();
  }

  onItemSelected(_item: NavItem): void {
    // Placeholder for mobile-drawer auto-close behaviour wired by the parent
    // layout. The list emits even when collapsed for consistency.
  }

  isChatView(): boolean {
    return this.router.url.startsWith('/chat');
  }

  /** True when the chat section is showing the Thread Manager (no specific thread open). */
  isThreadManagerView(): boolean {
    return this.isChatView() && !this.threads.activeThreadId();
  }

  /** Accessible name for the Chat control: reflects Thread Manager open/return, not a silent pressed state. */
  chatNavAriaLabel(): string {
    if (this.isThreadManagerView()) {
      return this.threadManagerReturnId ? 'Back to thread' : 'Chat';
    }
    return 'Open Thread Manager';
  }

  /**
   * Chat nav button: toggles the Thread Manager instead of re-navigating to (and reloading) the
   * currently open thread. From a thread — or any other view — it opens the manager; from the manager
   * it returns to the thread you came from, if there is one.
   */
  toggleThreadManager(): void {
    if (this.isThreadManagerView()) {
      const target = this.threadManagerReturnId;
      this.threadManagerReturnId = null;
      if (target) {
        this.threads.setActiveThreadId(target);
        void this.router.navigate(['/chat', target]);
      }
      return;
    }
    this.threadManagerReturnId = this.threads.activeThreadId();
    this.navigateToThreadManager();
  }

  isPersonalityView(): boolean {
    return this.router.url.startsWith('/personality');
  }

  isGalleryView(): boolean {
    return this.router.url.startsWith('/gallery') || this.router.url.startsWith('/image-gallery');
  }

  isMemoryView(): boolean {
    return this.router.url.startsWith('/memories') || this.router.url.startsWith('/memory');
  }

  isSkillsView(): boolean {
    return this.router.url.startsWith('/skills') || this.router.url.startsWith('/rituals') || this.router.url.startsWith('/ritual');
  }

  isJobsView(): boolean {
    return this.router.url.startsWith('/agent-jobs');
  }

  isModeView(): boolean {
    return this.router.url.startsWith('/mode');
  }

  onThreadDragStart(event: DragEvent, threadId: string): void {
    // The open thread can't be attached to its own composer; touch long-press must select,
    // not start a native drag (drag-to-composer is desktop only).
    if (threadId === this.threads.activeThreadId() || this.lastPointerType !== 'mouse') {
      event.preventDefault();
      return;
    }
    startThreadDrag(event, threadId);
  }

  onThreadPointerDown(event: PointerEvent, thread: Chat): void {
    this.lastPointerType = event.pointerType || 'mouse';
    this.cancelLongPress();
    // A new press starts fresh: whatever the previous long-press left behind no longer applies.
    this.clearSuppressedClick();
    if (this.lastPointerType === 'mouse' || thread.id === this.threads.activeThreadId()) {
      return;
    }
    this.longPressOrigin = { x: event.clientX, y: event.clientY };
    this.longPressTimer = setTimeout(() => {
      this.longPressTimer = null;
      this.suppressTrailingClick();
      this.activateRefSelection(thread);
    }, SIDEBAR_LONG_PRESS_MS);
  }

  onThreadPointerMove(event: PointerEvent): void {
    const origin = this.longPressOrigin;
    if (!this.longPressTimer || !origin) return;
    if (Math.hypot(event.clientX - origin.x, event.clientY - origin.y) > SIDEBAR_LONG_PRESS_SLOP_PX) {
      this.cancelLongPress();
    }
  }

  cancelLongPress(): void {
    if (this.longPressTimer) {
      clearTimeout(this.longPressTimer);
      this.longPressTimer = null;
    }
    this.longPressOrigin = null;
  }

  /** pointercancel: the gesture became a scroll/system gesture, so no click will follow. */
  onThreadPointerCancel(): void {
    this.cancelLongPress();
    this.clearSuppressedClick();
  }

  private suppressTrailingClick(): void {
    this.clearSuppressedClick();
    this.suppressNextClick = true;
    this.suppressClickTimer = setTimeout(() => {
      this.suppressNextClick = false;
      this.suppressClickTimer = null;
    }, SIDEBAR_LONG_PRESS_CLICK_WINDOW_MS);
  }

  private clearSuppressedClick(): void {
    if (this.suppressClickTimer) {
      clearTimeout(this.suppressClickTimer);
      this.suppressClickTimer = null;
    }
    this.suppressNextClick = false;
  }

  onThreadContextMenu(event: Event): void {
    if (this.lastPointerType !== 'mouse') {
      event.preventDefault();
    }
  }

  onThreadClick(thread: Chat): void {
    if (this.suppressNextClick) {
      this.clearSuppressedClick();
      return;
    }
    if (this.refSelectionMode()) {
      this.contextPanel.toggleComposerThreadReference(thread);
      return;
    }
    this.openThread(thread.id);
  }

  isRefSelected(threadId: string): boolean {
    return this.composerRefs().some(thread => thread.id === threadId);
  }

  private activateRefSelection(thread: Chat): void {
    if (!this.refSelectionMode()) {
      this.refSelectionSnapshot = [...this.composerRefs()];
      this.refSelectionMode.set(true);
    }
    if (!this.isRefSelected(thread.id)) {
      this.contextPanel.toggleComposerThreadReference(thread);
    }
  }

  /** Enters selection mode without a long-press (keyboard / mouse / screen-reader route). */
  startRefSelection(): void {
    if (this.refSelectionMode()) return;
    this.refSelectionSnapshot = [...this.composerRefs()];
    this.refSelectionMode.set(true);
  }

  cancelRefSelection(): void {
    this.contextPanel.setComposerThreadReferences(this.refSelectionSnapshot);
    this.refSelectionMode.set(false);
  }

  confirmRefSelection(): void {
    this.refSelectionMode.set(false);
    // On mobile the drawer covers the composer; close it so the chips are visible. Desktop keeps
    // the sidebar where the user left it.
    if (this.isMobileViewport()) {
      this.nav.setCollapsed(true);
    }
  }

  private isMobileViewport(): boolean {
    return this.document.defaultView?.matchMedia?.(SIDEBAR_MOBILE_QUERY).matches ?? false;
  }

  openThread(threadId: string): void {
    const activeId = this.threads.activeThreadId();
    if (activeId === threadId) {
      this.threads.setActiveThreadId(null);
      void this.router.navigate(['/chat']);
      return;
    }
    this.threads.setActiveThreadId(threadId);
    void this.router.navigate(['/chat', threadId]);
    if (this.isMobileViewport()) {
      this.nav.setCollapsed(true);
      setTimeout(() => {
        (this.document.getElementById('main-content') as HTMLElement | null)?.focus();
      }, 0);
    }
  }

  threadAvatarMeta(threadId: string): {
    coverUrl: string | null;
    transform: string | null;
    accentColor: string | null;
    accentSurface: string | null;
  } {
    return this.sidebarThreadAvatarMeta().get(threadId) ?? { coverUrl: null, transform: null, accentColor: null, accentSurface: null };
  }

  threadAvatarBackground(threadId: string): string {
    return this.threadAvatarMeta(threadId).accentSurface ?? 'var(--bg-secondary, var(--bg-base))';
  }

  threadAvatarForeground(threadId: string): string {
    return this.threadAvatarMeta(threadId).accentColor || 'var(--text-muted)';
  }

  async unpinAll(): Promise<void> {
    const confirmed = await this.confirmationService.confirm({
      title: 'Unstar all threads',
      message: 'Are you sure you want to unstar all threads?',
      confirmText: 'Unstar all',
      cancelText: 'Cancel',
      type: 'warning',
    });
    if (!confirmed) {
      return;
    }

    await this.threads.unpinAll();
  }

  /** The thread whose row menu is open, so its row keeps the "⋮" button visible. */
  readonly menuThreadId = signal<string | null>(null);

  /** Stars or unstars a thread from the row menu, and says so for screen readers. */
  async toggleThreadStar(thread: Chat): Promise<void> {
    const starring = !thread.is_favorite;
    await this.threads.togglePinned(thread);
    this.announcer.announce(starring ? `Starred ${thread.name}` : `Removed ${thread.name} from Starred Threads`);
  }

  /** Archives a thread from the row menu: the same call as Archive in the Thread Manager. */
  async archiveThread(thread: Chat): Promise<void> {
    if (await this.threads.setThreadArchived(thread, true)) {
      this.announcer.announce(`Archived ${thread.name}`);
    }
  }

  /** Opens the thread with one right-panel section showing (docked on desktop, a sheet on mobile). */
  openThreadPanel({ thread, tab }: { thread: Chat; tab: ContextPanelTab }): void {
    this.contextPanel.revealTabForChat(thread.id, tab);
    this.threads.setActiveThreadId(thread.id);
    void this.router.navigate(['/chat', thread.id]);
    if (this.isMobileViewport()) this.nav.setCollapsed(true);
  }

  startNewThread(): void {
    this.newThread.emit();
  }

  openGeneratePersonality(): void {
    this.generatePersonality.emit();
  }

  openCreatePersonalityManually(): void {
    void this.router.navigate(['/personality'], { queryParams: { create: '1' } });
  }

  onPersonalityQueryChange(value: string): void {
    this.personalityQuery.set(value);
    this.personalityDropdownOpen.set(true);
  }

  openPersonalityDropdown(): void {
    this.personalityDropdownOpen.set(true);
  }

  closePersonalityDropdown(): void {
    setTimeout(() => this.personalityDropdownOpen.set(false), 100);
  }

  /** Escape clears the query and closes the combobox (matches thread search / persona picker). */
  onPersonalitySearchEscape(event: Event): void {
    event.preventDefault();
    event.stopPropagation();
    this.personalityQuery.set('');
    this.personalityDropdownOpen.set(false);
    const target = event.target;
    if (target instanceof HTMLElement) {
      target.blur();
    }
  }

  togglePersonalityFilter(personalityId: string, event?: Event): void {
    event?.preventDefault();
    this.selectedPersonalityIds.update(current => {
      if (current.includes(personalityId)) {
        return current.filter(id => id !== personalityId);
      }
      return [...current, personalityId];
    });
    this.personalityQuery.set('');
    this.personalityDropdownOpen.set(true);
    this.syncThreadListPersonalityFilter();
  }

  removePersonalityFilter(personalityId: string): void {
    this.selectedPersonalityIds.update(current => current.filter(id => id !== personalityId));
    this.syncThreadListPersonalityFilter();
  }

  clearPersonalityFilters(): void {
    this.selectedPersonalityIds.set([]);
    this.syncThreadListPersonalityFilter();
  }

  navigateToThreadManager(): void {
    localStorage.removeItem('lastChatId');
    void this.router.navigate(['/chat']);
  }

  /** Navigate to the Thread Manager and open the import modal (handled by chat-page via ?import). */
  navigateToImport(): void {
    // The import flow now lives on the Import & Export screen (was a chat-page popup).
    void this.router.navigate(['/data']);
  }

  private syncThreadListPersonalityFilter(): void {
    this.threads.setSidebarPersonalityFilter(this.selectedPersonalityIds());
  }

  clearGalleryPersonalityFilters(): void {
    this.galleryView.selectAllAssociations();
  }

  clearModePersonalityFilters(): void {
    this.modeView.selectAllAssociations();
  }

  onModePersonalityQueryChange(value: string): void {
    this.modePersonalityQuery.set(value);
    this.modePersonalityDropdownOpen.set(true);
  }

  openModePersonalityDropdown(): void {
    this.modePersonalityDropdownOpen.set(true);
  }

  closeModePersonalityDropdown(): void {
    setTimeout(() => this.modePersonalityDropdownOpen.set(false), 100);
  }

  toggleModePersonalityFilter(personalityId: string, event?: Event): void {
    event?.preventDefault();
    const current = this.modeSelectedPersonalityIds();
    const next = current.includes(personalityId) ? current.filter(id => id !== personalityId) : [...current, personalityId];
    this.modeView.setSelectedPersonalityIds(next);
    this.modePersonalityQuery.set('');
    this.modePersonalityDropdownOpen.set(true);
  }

  removeModePersonalityFilter(personalityId: string): void {
    const next = this.modeSelectedPersonalityIds().filter(id => id !== personalityId);
    this.modeView.setSelectedPersonalityIds(next);
  }

  openCreateMode(): void {
    this.modeView.requestCreateModalOpen();
  }

  onGalleryPersonalityQueryChange(value: string): void {
    this.galleryPersonalityQuery.set(value);
    this.galleryPersonalityDropdownOpen.set(true);
  }

  openGalleryPersonalityDropdown(): void {
    this.galleryPersonalityDropdownOpen.set(true);
  }

  closeGalleryPersonalityDropdown(): void {
    setTimeout(() => this.galleryPersonalityDropdownOpen.set(false), 100);
  }

  toggleGalleryPersonalityFilter(personalityId: string, event?: Event): void {
    event?.preventDefault();
    const current = this.gallerySelectedPersonalityIds();
    const next = current.includes(personalityId) ? current.filter(id => id !== personalityId) : [...current, personalityId];
    this.galleryView.setSelectedPersonalityIds(next);
    this.galleryPersonalityQuery.set('');
    this.galleryPersonalityDropdownOpen.set(true);
  }

  selectGlobalGalleryFilter(): void {
    if (this.galleryGlobalDisabled()) {
      return;
    }
    this.galleryView.selectGlobalAssociations();
  }

  removeGalleryPersonalityFilter(personalityId: string): void {
    const next = this.gallerySelectedPersonalityIds().filter(id => id !== personalityId);
    this.galleryView.setSelectedPersonalityIds(next);
  }

  openGalleryImportModal(): void {
    this.galleryView.requestImportModalOpen();
  }

  clearMemoryPersonalityFilters(): void {
    this.memoryView.setFilters({ level: 'all' });
    this.memoryView.selectAllAssociations();
    this.writeMemoryFilterToUrl();
  }

  /**
   * The Memories page reads its filters back from the URL on every sort, page or tab change, so a
   * personality picked here has to be there too. The page number belongs to the old filter.
   */
  private writeMemoryFilterToUrl(): void {
    const params = serializeFilters(this.memoryView.filters());
    void this.router.navigate([], {
      queryParams: { personality_id: params['personality_id'] ?? null, level: params['level'] ?? null, page: null },
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  onMemoryPersonalityQueryChange(value: string): void {
    this.memoryPersonalityQuery.set(value);
    this.memoryPersonalityDropdownOpen.set(true);
  }

  openMemoryPersonalityDropdown(): void {
    this.memoryPersonalityDropdownOpen.set(true);
  }

  closeMemoryPersonalityDropdown(): void {
    setTimeout(() => this.memoryPersonalityDropdownOpen.set(false), 100);
  }

  toggleMemoryPersonalityFilter(personalityId: string, event?: Event): void {
    event?.preventDefault();
    this.memoryView.setFilters({ level: 'all' });
    const current = this.memorySelectedPersonalityIds();
    const next = current.includes(personalityId) ? current.filter(id => id !== personalityId) : [...current, personalityId];
    this.memoryView.setSelectedPersonalityIds(next);
    this.writeMemoryFilterToUrl();
    this.memoryPersonalityQuery.set('');
    this.memoryPersonalityDropdownOpen.set(true);
  }

  selectGlobalMemoryFilter(): void {
    this.memoryView.setFilters({ level: 'all' });
    this.memoryView.selectGlobalAssociations();
    this.writeMemoryFilterToUrl();
  }

  removeMemoryPersonalityFilter(personalityId: string): void {
    const next = this.memorySelectedPersonalityIds().filter(id => id !== personalityId);
    this.memoryView.setSelectedPersonalityIds(next);
    this.writeMemoryFilterToUrl();
  }

  openAddMemory(): void {
    void this.router.navigate(['/memories'], { queryParams: { create: '1' }, queryParamsHandling: 'merge' });
  }

  clearSkillPersonalityFilters(): void {
    this.ritualView.setFilters({ globalOnly: false, personalityIds: [], personalityId: '' });
  }

  onSkillPersonalityQueryChange(value: string): void {
    this.skillPersonalityQuery.set(value);
    this.skillPersonalityDropdownOpen.set(true);
  }

  openSkillPersonalityDropdown(): void {
    this.skillPersonalityDropdownOpen.set(true);
  }

  closeSkillPersonalityDropdown(): void {
    setTimeout(() => this.skillPersonalityDropdownOpen.set(false), 100);
  }

  toggleSkillPersonalityFilter(personalityId: string, event?: Event): void {
    event?.preventDefault();
    const current = this.skillSelectedPersonalityIds();
    const next = current.includes(personalityId) ? current.filter(id => id !== personalityId) : [...current, personalityId];
    this.ritualView.setFilters({ globalOnly: false, personalityIds: next, personalityId: '' });
    this.skillPersonalityQuery.set('');
    this.skillPersonalityDropdownOpen.set(true);
  }

  selectGlobalSkillFilter(): void {
    this.ritualView.setFilters({ globalOnly: true, personalityIds: [], personalityId: '' });
  }

  removeSkillPersonalityFilter(personalityId: string): void {
    const next = this.skillSelectedPersonalityIds().filter(id => id !== personalityId);
    this.ritualView.setFilters({ globalOnly: false, personalityIds: next, personalityId: '' });
  }

  openCreateSkill(): void {
    void this.router.navigate(['/skills'], { queryParams: { create: '1' }, queryParamsHandling: 'merge' });
  }

  personalityForFilter(personalityId: string): Personality | null {
    return this.personalitiesById().get(personalityId) ?? null;
  }
}

function toInitials(label: string): string {
  const parts = label.trim().split(/\s+/).filter(Boolean).slice(0, 2);
  return parts.map(part => part[0]?.toUpperCase() ?? '').join('') || '?';
}

function colorFromLabel(label: string): string {
  const colors = ['#1f9d8e', '#8b5cf6', '#f97316', '#3b82f6', '#e11d48', '#0ea5e9', '#16a34a'];
  let hash = 0;
  for (let i = 0; i < label.length; i += 1) {
    hash = (hash * 31 + label.charCodeAt(i)) >>> 0;
  }
  return colors[hash % colors.length];
}

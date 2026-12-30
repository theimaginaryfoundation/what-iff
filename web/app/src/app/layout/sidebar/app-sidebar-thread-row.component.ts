import { AsyncPipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, OnDestroy, computed, inject, input, output, signal } from '@angular/core';

import { Chat, isSandboxed } from '../../core/models/chat.model';
import { Personality } from '../../core/models/personality.model';
import { AuthImagePipe } from '../../core/pipes/auth-image.pipe';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { startThreadDrag } from '../../features/chat/helpers/thread-drag.helpers';
import type { ContextPanelTab } from '../../features/chat/services/context-panel.service';
import { ThreadFoldersService } from '../../features/chat/services/thread-folders.service';
import { personalityCoverUrl } from '../../features/personality/helpers/cover-image.helpers';
import { personalityAccent, personalityAccentSurface } from '../../features/personality/helpers/personality-vm.helpers';
import { thumbnailCircleToCirclePreviewTransform } from '../../shared/ui/avatar/avatar-thumbnail.helpers';
import { ShieldIconComponent, UserIconComponent } from '../../shared/ui/icons/icons';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { ThreadRowMenuComponent } from './thread-row-menu.component';

const PORTRAIT_SOURCE_WIDTH = 200;
const PORTRAIT_SOURCE_HEIGHT = 267;
const AVATAR_SIZE = 30;
/** Hold time before a touch on a thread row starts multi-select. */
const LONG_PRESS_MS = 500;
/** Finger travel that turns a press into a scroll and cancels the long-press. */
const LONG_PRESS_SLOP_PX = 10;
/**
 * After a long-press fires, the browser may or may not deliver a trailing click (it usually
 * doesn't once the finger moved or a context menu was suppressed). Only swallow a click that
 * arrives within this window so a stale flag can't eat the user's next real tap.
 */
const LONG_PRESS_CLICK_WINDOW_MS = 700;

/**
 * One thread in the sidebar: avatar, name, shield, unread badge and the "⋮" menu. It can be dragged to
 * the composer to attach it or to a folder to move it there, and a long press on a touch screen asks to select threads instead. The
 * sidebar decides what opening and selecting mean.
 */
@Component({
  selector: 'app-sidebar-thread-row',
  standalone: true,
  imports: [AsyncPipe, AuthImagePipe, ShieldIconComponent, ThreadRowMenuComponent, TooltipDirective, UserIconComponent],
  templateUrl: './app-sidebar-thread-row.component.html',
  styleUrl: './app-sidebar-thread-row.component.scss',
  host: { class: 'app-sidebar__thread-row', '[class.app-sidebar__thread-row--menu-open]': 'menuOpen()' },
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppSidebarThreadRowComponent implements OnDestroy {
  private readonly imageGallery = inject(ImageGalleryService);
  protected readonly folders = inject(ThreadFoldersService);

  readonly thread = input.required<Chat>();
  /** The thread's personality, for the avatar; null while it isn't known. */
  readonly personality = input<Personality | null>(null);
  /** Whether this is the open thread, which can't be attached to its own composer. */
  readonly active = input(false);
  /** Whether rows are being picked to attach (selection mode), and whether this one is picked. */
  readonly selecting = input(false);
  readonly selected = input(false);

  readonly pressed = output<void>();
  readonly longPressed = output<void>();
  readonly toggleStar = output<Chat>();
  readonly archive = output<Chat>();
  readonly openPanel = output<{ thread: Chat; tab: ContextPanelTab }>();

  /** Keeps the "⋮" button visible while its menu is open. */
  protected readonly menuOpen = signal(false);
  protected readonly sandboxed = computed(() => isSandboxed(this.thread()));
  protected readonly avatar = computed(() => {
    const thread = this.thread();
    const personality = this.personality();
    const accent = personalityAccent(
      personality ?? { id: thread.personality_id ?? '', name: thread.personality_name ?? thread.name, accent_color: null },
    );
    return {
      coverUrl: personalityCoverUrl(personality, [], this.imageGallery.getImageUrl.bind(this.imageGallery)),
      background: personalityAccentSurface(accent),
      color: accent,
      transform: thumbnailCircleToCirclePreviewTransform(
        personality?.thumbnail_circle,
        PORTRAIT_SOURCE_WIDTH,
        PORTRAIT_SOURCE_HEIGHT,
        AVATAR_SIZE,
      ),
    };
  });

  private longPressTimer: ReturnType<typeof setTimeout> | null = null;
  private longPressOrigin: { x: number; y: number } | null = null;
  private suppressNextClick = false;
  private suppressClickTimer: ReturnType<typeof setTimeout> | null = null;
  private lastPointerType = 'mouse';

  ngOnDestroy(): void {
    this.cancelLongPress();
    this.clearSuppressedClick();
  }

  protected onDragStart(event: DragEvent): void {
    // The open thread can't be attached to its own composer, and one in a shared sandbox stays there.
    // Touch long-press must select, not start a native drag (dragging is desktop only).
    const thread = this.thread();
    const attachable = !this.active();
    const movable = this.folders.canMove(thread);
    if (this.lastPointerType !== 'mouse' || (!attachable && !movable)) {
      event.preventDefault();
      return;
    }
    startThreadDrag(event, thread.id, attachable && movable ? 'copyMove' : attachable ? 'copy' : 'move');
    this.folders.dragged.set(thread);
  }

  protected onPointerDown(event: PointerEvent): void {
    this.lastPointerType = event.pointerType || 'mouse';
    this.cancelLongPress();
    // A new press starts fresh: whatever the previous long-press left behind no longer applies.
    this.clearSuppressedClick();
    if (this.lastPointerType === 'mouse' || this.active()) return;
    this.longPressOrigin = { x: event.clientX, y: event.clientY };
    this.longPressTimer = setTimeout(() => {
      this.longPressTimer = null;
      this.suppressTrailingClick();
      this.longPressed.emit();
    }, LONG_PRESS_MS);
  }

  protected onPointerMove(event: PointerEvent): void {
    const origin = this.longPressOrigin;
    if (!this.longPressTimer || !origin) return;
    if (Math.hypot(event.clientX - origin.x, event.clientY - origin.y) > LONG_PRESS_SLOP_PX) this.cancelLongPress();
  }

  /** pointercancel: the gesture became a scroll/system gesture, so no click will follow. */
  protected onPointerCancel(): void {
    this.cancelLongPress();
    this.clearSuppressedClick();
  }

  protected onContextMenu(event: Event): void {
    if (this.lastPointerType !== 'mouse') event.preventDefault();
  }

  protected onClick(): void {
    if (this.suppressNextClick) {
      this.clearSuppressedClick();
      return;
    }
    this.pressed.emit();
  }

  protected cancelLongPress(): void {
    if (this.longPressTimer) {
      clearTimeout(this.longPressTimer);
      this.longPressTimer = null;
    }
    this.longPressOrigin = null;
  }

  private suppressTrailingClick(): void {
    this.clearSuppressedClick();
    this.suppressNextClick = true;
    this.suppressClickTimer = setTimeout(() => {
      this.suppressNextClick = false;
      this.suppressClickTimer = null;
    }, LONG_PRESS_CLICK_WINDOW_MS);
  }

  private clearSuppressedClick(): void {
    if (this.suppressClickTimer) {
      clearTimeout(this.suppressClickTimer);
      this.suppressClickTimer = null;
    }
    this.suppressNextClick = false;
  }
}

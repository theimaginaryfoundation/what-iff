import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, OnInit, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { catchError, map, of } from 'rxjs';

import { Chat } from '../../../core/models/chat.model';
import { CreateMemoryInput, Memory } from '../../../core/models/memory.model';
import { ChatService } from '../../../core/services/chat.service';
import { MemoryService } from '../../../core/services/memory.service';
import { ButtonComponent } from '../../../shared/ui/button/button.component';
import { ModalComponent, ModalDismissReason } from '../../../shared/ui/modal/modal.component';
import { RadioComponent } from '../../../shared/ui/radio/radio.component';
import { GLOBAL_SCOPE_LABEL } from '../helpers/memory-vm.helpers';
import { MemoryPersonalityOption } from './memory-form.component';

/** The levels a person can create a memory at; summaries are written by checkpoints. */
export type MemoryCreateLevel = 'global' | 'personality' | 'thread';

/** Threads offered in the picker; the list is for picking, not browsing (as in the Move dialog). */
const THREAD_PICKER_LIMIT = 100;

/**
 * Creates one memory by hand (POST /memory), from the Memory Manager's "Add memory" button and the
 * sidebar's Add memory (`/memories?create=1`). The person picks where it is used (every
 * personality, one personality, or one thread) and writes the content.
 */
@Component({
  selector: 'app-memory-create-dialog',
  standalone: true,
  imports: [ButtonComponent, FormsModule, ModalComponent, RadioComponent],
  templateUrl: './memory-create-dialog.component.html',
  styleUrl: './memory-create-dialog.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class MemoryCreateDialogComponent implements OnInit {
  private readonly memoryService = inject(MemoryService);
  private readonly chatService = inject(ChatService);
  private readonly destroyRef = inject(DestroyRef);

  readonly personalities = input<MemoryPersonalityOption[]>([]);
  /** Level selected when the dialog opens (e.g. the list's current personality filter). */
  readonly initialLevel = input<MemoryCreateLevel>('global');
  readonly initialPersonalityId = input<string | null>(null);

  readonly created = output<Memory>();
  readonly cancel = output<void>();

  readonly globalScopeLabel = GLOBAL_SCOPE_LABEL;
  readonly level = signal<MemoryCreateLevel>('global');
  readonly personalityId = signal<string | null>(null);
  readonly threadId = signal<string | null>(null);
  readonly content = signal('');
  readonly saving = signal(false);
  readonly error = signal<string | null>(null);
  readonly threads = signal<Chat[]>([]);
  readonly threadsLoading = signal(false);
  private threadsRequested = false;

  readonly levelHint = computed(() => {
    switch (this.level()) {
      case 'personality':
        return 'Used only in threads with this personality.';
      case 'thread':
        return 'Used only in this thread.';
      default:
        return 'Used in threads with every personality.';
    }
  });
  readonly canSubmit = computed(() => {
    if (this.saving() || this.content().trim() === '') return false;
    if (this.level() === 'personality') return this.personalityId() !== null;
    if (this.level() === 'thread') return this.threadId() !== null;
    return true;
  });

  ngOnInit(): void {
    const personalityId = this.initialPersonalityId();
    const knownPersonality = personalityId && this.personalities().some(personality => personality.id === personalityId);
    if (this.initialLevel() === 'personality' && knownPersonality) {
      this.personalityId.set(personalityId);
      this.setLevel('personality');
    } else if (this.initialLevel() === 'thread') {
      this.setLevel('thread');
    }
  }

  setLevel(level: MemoryCreateLevel): void {
    this.level.set(level);
    this.error.set(null);
    if (level === 'personality' && this.personalityId() === null) {
      this.personalityId.set(this.personalities()[0]?.id ?? null);
    }
    if (level === 'thread') this.loadThreads();
  }

  submit(): void {
    if (!this.canSubmit()) return;
    const payload: CreateMemoryInput = { content: this.content().trim(), level: this.level(), type: 'Context' };
    if (this.level() === 'personality') payload.pinned_personality_id = this.personalityId();
    if (this.level() === 'thread') payload.chat_id = this.threadId() ?? undefined;

    this.saving.set(true);
    this.error.set(null);
    this.memoryService
      .createMemory(payload)
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: memory => {
          this.saving.set(false);
          this.created.emit(memory);
        },
        error: (err: unknown) => {
          this.saving.set(false);
          this.error.set(err instanceof Error && err.message ? err.message : 'Failed to save memory');
        },
      });
  }

  /** A stray backdrop click does not throw away typed content; Escape and the close button still close. */
  onDismiss(reason: ModalDismissReason): void {
    if (this.saving()) return;
    if (reason === 'backdrop' && this.content().trim() !== '') return;
    this.cancel.emit();
  }

  private loadThreads(): void {
    if (this.threadsRequested) return;
    this.threadsRequested = true;
    this.threadsLoading.set(true);
    this.chatService
      .listChatsPage(1, THREAD_PICKER_LIMIT)
      .pipe(
        map(page => page.results ?? []),
        catchError(() => of<Chat[]>([])),
        takeUntilDestroyed(this.destroyRef),
      )
      .subscribe(threads => {
        this.threads.set(threads);
        this.threadsLoading.set(false);
      });
  }
}

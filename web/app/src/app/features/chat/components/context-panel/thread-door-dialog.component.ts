import { HttpErrorResponse } from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Injector,
  afterNextRender,
  computed,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';

import {
  SandboxDoorItem,
  SandboxDoorPreview,
  SandboxDoorPreviewItem,
  SandboxDoorVerdict,
} from '../../../../core/models/sandbox-door.model';
import { AnnouncerService } from '../../../../core/services/announcer.service';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { apiErrorMessage } from '../../../../core/utils/api-error.helpers';
import { BadgeComponent } from '../../../../shared/ui/badge/badge.component';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { CheckboxComponent } from '../../../../shared/ui/checkbox/checkbox.component';
import { ModalComponent, ModalDismissReason } from '../../../../shared/ui/modal/modal.component';
import { TagComponent } from '../../../../shared/ui/tag/tag.component';
import { ThreadDoorService } from '../../services/thread-door.service';

const GROUPS: readonly { verdict: SandboxDoorVerdict; title: string }[] = [
  { verdict: 'pass', title: 'Would come in' },
  { verdict: 'ask', title: "You'd be asked" },
  { verdict: 'hold', title: 'Stays out' },
  { verdict: 'unchecked', title: "Couldn't be checked" },
];

/** What the owner said about a memory they were shown, and the rule and readers they said it for. */
interface Answer {
  content: string;
  private: boolean;
  allow: boolean;
  rule: string;
  audience: string;
}

/** The lists of memories at the door, each with buttons in its rows. */
export type DoorList = 'waiting' | 'decided' | 'held';

/**
 * Sets the rule of a sandboxed thread's door (ADR 0x067). The rule is prose, so the way to know what
 * it does is to try it: the dialog shows what it would do with the owner's own latest memories, and
 * their corrections are saved as answers the door keeps to.
 */
@Component({
  selector: 'app-thread-door-dialog',
  standalone: true,
  imports: [BadgeComponent, ButtonComponent, CheckboxComponent, ModalComponent, TagComponent],
  templateUrl: './thread-door-dialog.component.html',
  styleUrl: './thread-door-dialog.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ThreadDoorDialogComponent {
  readonly service = inject(ThreadDoorService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly announcer = inject(AnnouncerService);
  private readonly injector = inject(Injector);
  private readonly destroyRef = inject(DestroyRef);
  private readonly body = viewChild<ElementRef<HTMLElement>>('body');

  readonly chatId = input.required<string>();
  readonly closed = output<void>();

  private readonly saved = this.service.door();
  readonly rule = signal(this.saved?.rule ?? '');
  readonly audience = signal(this.saved?.audience ?? '');
  /** A new rule is written to be used, so its door starts open; nothing changes until Save. */
  readonly doorOpen = signal(this.saved?.rule ? this.saved.open : true);

  readonly tried = signal<(SandboxDoorPreview & { rule: string; audience: string }) | null>(null);
  private readonly answers = signal<ReadonlyMap<string, Answer>>(new Map());
  /** How many answers the last try dropped, because their memories changed or are not among the latest any more. */
  readonly dropped = signal(0);
  readonly busy = signal<'trying' | 'saving' | 'deciding' | null>(null);
  readonly error = signal<string | null>(null);

  readonly hasRule = computed(() => this.rule().trim().length > 0);
  /** An open door needs a rule, and somebody to judge it for. */
  readonly canSave = computed(() => !this.doorOpen() || (this.hasRule() && this.audience().trim().length > 0));
  /** The owner's corrections that still count, by memory. Saved with the rule. */
  readonly rulings = computed<ReadonlyMap<string, boolean>>(
    () => new Map([...this.answers()].filter(([, a]) => !a.allow || this.yesStands(a, a.private)).map(([id, a]) => [id, a.allow])),
  );
  /** How many memories the owner had let in that saving makes wait for them again. */
  readonly lapsing = computed(() => {
    const saved = this.saved;
    if (!saved) return 0;
    return this.service
      .decided()
      .filter(i => i.status === 'let_in' && !this.rulings().has(i.memory_id) && !this.yesStands(saved, i.private)).length;
  });
  /** How many answers of this visit no longer count, because the rule or the readers changed after them. */
  readonly voided = computed(() => this.answers().size - this.rulings().size);
  readonly groups = computed(() => {
    const items = this.tried()?.items ?? [];
    return GROUPS.map(g => ({ ...g, items: items.filter(i => i.verdict === g.verdict) })).filter(g => g.items.length);
  });
  /** The rule on screen is not the one that was tried. */
  readonly outdated = computed(() => {
    const tried = this.tried();
    return !!tried && (tried.rule !== this.rule().trim() || tried.audience !== this.audience().trim());
  });
  private readonly dirty = computed(
    () =>
      this.rule().trim() !== (this.saved?.rule ?? '') ||
      this.audience().trim() !== (this.saved?.audience ?? '') ||
      this.answers().size > 0 ||
      (!!this.saved?.rule && this.doorOpen() !== this.saved.open),
  );

  async tryRule(): Promise<void> {
    if (this.busy() || !this.hasRule()) return;
    const settings = { rule: this.rule().trim(), audience: this.audience().trim() };
    await this.run('trying', 'Failed to try the rule', async () => {
      const preview = await this.service.preview(this.chatId(), settings);
      const { items } = preview;
      this.tried.set({ ...preview, ...settings });
      const text = new Map(items.map(i => [i.memory_id, i.content]));
      const kept = [...this.answers()].filter(([id, a]) => text.get(id) === a.content);
      this.dropped.set(this.answers().size - kept.length);
      this.answers.set(new Map(kept));
      const count = (v: SandboxDoorVerdict) => items.filter(i => i.verdict === v).length;
      this.announcer.announce(
        `Tried on ${items.length} memories: ${count('pass')} would come in, you'd be asked about ${count('ask')}, ${count('hold')} stay out.` +
          (count('unchecked') ? ` ${count('unchecked')} couldn't be checked.` : ''),
      );
    });
  }

  /** Sets the owner's answer about a tried memory; choosing the same answer again takes it back. */
  setRuling(item: SandboxDoorPreviewItem, allow: boolean): void {
    const next = new Map(this.answers());
    if (this.rulings().get(item.memory_id) === allow) next.delete(item.memory_id);
    else
      next.set(item.memory_id, {
        content: item.content,
        private: item.private || item.verdict === 'unchecked', // nothing says it is not
        allow,
        rule: this.rule().trim(),
        audience: this.audience().trim(),
      });
    this.answers.set(next);
  }

  async save(): Promise<void> {
    if (this.busy() || !this.canSave()) return;
    const settings = { rule: this.rule().trim(), audience: this.audience().trim(), open: this.doorOpen() };
    const rulings = [...this.answers()]
      .filter(([id]) => this.rulings().has(id))
      .map(([memory_id, a]) => ({ memory_id, content: a.content, allow: a.allow, private: a.private }));
    await this.run('saving', 'Failed to save', async () => {
      await this.service.save(this.chatId(), settings, rulings);
      this.announcer.announce(settings.open ? 'Saved. The door is open.' : 'Saved. The door is closed.');
      this.closed.emit();
    });
  }

  async decide(item: SandboxDoorItem, allow: boolean, list: DoorList = 'waiting'): Promise<void> {
    await this.answer(list, item, 'Failed to save your answer', async () => {
      await this.service.decide(this.chatId(), item, allow);
      this.dropAnswer(item);
      this.announcer.announce(`${allow ? 'Let in.' : 'Kept out.'} ${this.service.waiting().length} still waiting.`);
    });
  }

  async forget(item: SandboxDoorItem): Promise<void> {
    await this.answer('decided', item, 'Failed to take your answer back', async () => {
      await this.service.forget(this.chatId(), item);
      this.dropAnswer(item);
      this.announcer.announce('Taken back. Your rule decides about it again.');
    });
  }

  /** The latest word counts: one given in a list replaces what was chosen in the result of a try. */
  private dropAnswer(item: SandboxDoorItem): void {
    const next = new Map(this.answers());
    if (next.delete(item.memory_id)) this.answers.set(next);
  }

  /** Works on one row of a list, whose buttons are off meanwhile, and puts the focus back near it. */
  private async answer(list: DoorList, item: SandboxDoorItem, failure: string, work: () => Promise<void>): Promise<void> {
    if (this.busy()) return;
    const row = this.service[list]().findIndex(i => i.id === item.id);
    await this.run('deciding', failure, async () => {
      try {
        await work();
      } catch (error) {
        // The memory says something else by now: show what.
        if (error instanceof HttpErrorResponse && error.status === 409) await this.service.refresh(this.chatId()).catch(() => undefined);
        throw error;
      }
    });
    if (this.destroyRef.destroyed) return; // the person moved to another thread meanwhile
    afterNextRender(
      () => {
        const body = this.body()?.nativeElement;
        const rows = body?.querySelectorAll<HTMLElement>(`[data-list="${list}"] li`) ?? [];
        const next = rows[Math.min(row, rows.length - 1)]?.querySelector('button');
        (next ?? body?.querySelector<HTMLElement>('#thread-door-rule'))?.focus();
      },
      { injector: this.injector },
    );
  }

  /** As the server sees it: a yes was for those who read the thread then, and a private one for that rule. */
  private yesStands(given: { rule: string; audience: string }, isPrivate: boolean): boolean {
    return given.audience === this.audience().trim() && (given.rule === this.rule().trim() || !isPrivate);
  }

  async dismiss(reason: ModalDismissReason | 'cancel'): Promise<void> {
    if (this.busy() === 'saving') return; // it is on its way, and a failure has to be seen
    const slip = reason === 'backdrop' || reason === 'escape';
    if (slip && this.dirty()) {
      const leave = await this.confirmation.confirm({
        title: 'Leave without saving?',
        message: 'Your changes to what may come in are not saved.',
        confirmText: 'Leave',
        cancelText: 'Keep editing',
        type: 'warning',
      });
      if (!leave) return;
    }
    this.closed.emit();
  }

  private async run(what: 'trying' | 'saving' | 'deciding', failure: string, work: () => Promise<void>): Promise<void> {
    this.busy.set(what);
    this.error.set(null);
    try {
      await work();
    } catch (error) {
      this.error.set(apiErrorMessage(error, failure));
    } finally {
      this.busy.set(null);
    }
  }
}

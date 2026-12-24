import { DOCUMENT } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  InjectionToken,
  afterNextRender,
  computed,
  effect,
  inject,
  input,
  signal,
  untracked,
  viewChild,
} from '@angular/core';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { writeTextToClipboard } from '../../core/utils/clipboard.helpers';
import { ButtonComponent } from '../../shared/ui/button/button.component';
import { IconButtonComponent } from '../../shared/ui/icon-button/icon-button.component';
import {
  ArrowLeftIconComponent,
  ArrowRightIconComponent,
  ContractIconComponent,
  ExpandIconComponent,
  GlobeIconComponent,
  RefreshIconComponent,
  XIconComponent,
} from '../../shared/ui/icons/icons';
import { SpinnerComponent } from '../../shared/ui/spinner/spinner.component';
import { TooltipDirective } from '../../shared/ui/tooltip/tooltip.directive';
import { BrowserApiService } from './browser-api.service';
import { BrowserLive, BrowserLiveOptions, BrowserTab } from './browser-live';
import { BrowserPaneService } from './browser-pane.service';
import { BrowserViewComponent } from './browser-view.component';

/** Makes the live connection; tests replace it. */
export const BROWSER_LIVE_FACTORY = new InjectionToken<(options: BrowserLiveOptions) => BrowserLive>('BROWSER_LIVE_FACTORY', {
  providedIn: 'root',
  factory: () => options => new BrowserLive(options),
});

/**
 * The shared browser's window: tabs, address bar, the live page and who is using it. It connects
 * while it is on screen; the browser itself lives on the server and outlasts it.
 */
@Component({
  selector: 'app-browser-pane',
  standalone: true,
  imports: [
    ArrowLeftIconComponent,
    ArrowRightIconComponent,
    BrowserViewComponent,
    ButtonComponent,
    ContractIconComponent,
    ExpandIconComponent,
    GlobeIconComponent,
    IconButtonComponent,
    RefreshIconComponent,
    SpinnerComponent,
    TooltipDirective,
    XIconComponent,
  ],
  templateUrl: './browser-pane.component.html',
  styleUrl: './browser-pane.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrowserPaneComponent {
  /** Offers the full-window view (a large screen). */
  readonly expandable = input(false);
  /** The pane lies over the thread, so a question waiting there needs a way back to it. */
  readonly coversThread = input(false);

  readonly pane = inject(BrowserPaneService);
  private readonly api = inject(BrowserApiService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly document = inject(DOCUMENT);
  private readonly newLive = inject(BROWSER_LIVE_FACTORY);
  readonly view = viewChild(BrowserViewComponent);
  private readonly address = viewChild.required<ElementRef<HTMLInputElement>>('address');

  /** The connection to the browser on screen, and which browser that is. */
  readonly live = signal<BrowserLive | null>(null);
  readonly status = computed(() => this.live()?.status() ?? null);
  readonly state = computed(() => (this.pane.browser() ? (this.live()?.state() ?? null) : null));
  readonly usable = computed(() => this.status() === 'live');
  readonly personOnly = computed(() => this.state()?.control === 'user');
  readonly tabs = computed(() => this.state()?.tabs ?? []);
  readonly url = computed(() => {
    const url = this.state()?.url ?? '';
    return url === 'about:blank' ? '' : url;
  });
  /** A new browser, with nothing to look at yet. */
  readonly blank = computed(() => this.usable() && !!this.state() && !this.url());
  /** Null while the address bar shows the page's address rather than what is being typed. */
  readonly typed = signal<string | null>(null);
  readonly touch = !!this.document.defaultView?.matchMedia?.('(pointer: coarse)').matches;
  private readonly dialogBox = viewChild<ElementRef<HTMLElement>>('dialogBox');
  private readonly promptText = viewChild<ElementRef<HTMLInputElement>>('promptText');

  constructor() {
    // One connection per browser: a new browser in the thread replaces the old one's.
    let last: { id: string; live: BrowserLive } | null = null;
    effect(() => {
      const id = this.pane.browser()?.id;
      const chatId = this.pane.chatId();
      untracked(() => {
        // Gone: its connection stays to say so.
        if (!id || !chatId || last?.id === id) return;
        last?.live.stop();
        last = {
          id,
          live: this.newLive({
            url: this.api.liveUrl(),
            ticket: () => this.api.ticket(chatId),
            draw: picture => this.view()?.draw(picture) ?? Promise.resolve(),
            copied: text => void this.copied(text),
            document: this.document,
          }),
        };
        this.typed.set(null);
        this.live.set(last.live);
      });
    });
    effect(() => {
      if (this.status() === 'closed') untracked(() => last && this.pane.gone(last.id));
    });
    // The page's keys go nowhere while its message box is open, so they go to the box.
    effect(() => {
      const box = this.dialogBox()?.nativeElement;
      if (box && untracked(() => this.view()?.focused())) box.querySelector<HTMLElement>('input, button')?.focus();
    });
    inject(DestroyRef).onDestroy(() => last?.live.stop());
    afterNextRender(() => {
      // Only when the person opened it: the agent's browser must not take the cursor from the message.
      if (this.pane.takePersonOpened() && !this.touch) this.address().nativeElement.focus();
    });
  }

  go(event: Event): void {
    event.preventDefault();
    const url = (this.typed() ?? this.url()).trim();
    if (!url || !this.usable()) return;
    this.live()?.send({ type: 'navigate', url });
    this.typed.set(null);
    this.address().nativeElement.value = url;
    if (this.touch) this.address().nativeElement.blur();
    else this.view()?.focusPage();
  }

  resetAddress(event: Event): void {
    if (this.typed() === null) return; // Escape then means what it does everywhere else.
    event.preventDefault();
    event.stopPropagation();
    this.typed.set(null);
    const input = this.address().nativeElement;
    input.value = this.url();
    input.select();
  }

  selectTab(tab: BrowserTab): void {
    if (!tab.active) this.live()?.send({ type: 'tab', tab: tab.id });
  }

  tabName(tab: BrowserTab): string {
    return tab.title || tab.url || 'New tab';
  }

  setControl(control: 'agent' | 'user'): void {
    this.live()?.send({ type: 'control', control });
  }

  answerDialog(accept: boolean): void {
    this.live()?.answerDialog(accept, accept ? (this.promptText()?.nativeElement.value ?? '') : '');
  }

  /** Escape twice from the page: on to the first control after it. */
  leavePage(): void {
    this.document.getElementById('browser-pane-control')?.querySelector('button')?.focus();
  }

  async end(): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: 'Close this browser?',
      message: 'Its tabs close, and any site you signed in to here is signed out.',
      type: 'warning',
      confirmText: 'Close browser',
      cancelText: 'Keep it open',
    });
    if (confirmed) await this.pane.end();
  }

  private async copied(text: string): Promise<void> {
    const ok = await writeTextToClipboard(this.document, text);
    if (!ok) this.live()?.say('Copying was blocked by your own browser.');
  }
}

import { DOCUMENT, NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from '@angular/core';

import { ToolCall, ToolCallStatus } from '../../../../core/models/toolcall.model';
import { writeTextToClipboard } from '../../../../core/utils/clipboard.helpers';
import { toolCallFailed } from '../../helpers/tool-call-format.helpers';
import { indentJson } from '../../helpers/tool-payload-values.helpers';
import { PayloadBlock, toolErrorBlocks, toolInputBlocks, toolOutputBlocks } from '../../helpers/tool-payload.helpers';
import { AgentPromptChangesComponent } from '../agent-prompt-card/agent-prompt-changes.component';
import { PayloadClampComponent } from './payload-clamp.component';
import { PayloadTextComponent } from './payload-text.component';

interface RawPart {
  label: string;
  /** Exactly what was saved: this is what Copy copies. */
  text: string;
  /** The same characters, laid out over lines when it is JSON. */
  shown: string;
}

/**
 * What a tool call did, to read at a glance: what was asked, then what came back, with the exact
 * data one press away under Raw. Used by the row in the chat and by the details dialog. Render it
 * only while it is open; the payloads are parsed on first read.
 */
@Component({
  selector: 'app-tool-payload',
  standalone: true,
  imports: [AgentPromptChangesComponent, NgTemplateOutlet, PayloadClampComponent, PayloadTextComponent],
  templateUrl: './tool-payload.component.html',
  styleUrl: './tool-payload.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ToolPayloadComponent {
  private readonly document = inject(DOCUMENT);

  readonly toolCall = input.required<ToolCall>();
  /** Set for a live call, whose texts are previews the server cuts short; null for a saved one. */
  readonly status = input<ToolCallStatus | null>(null);
  /** Whether long parts are cut with "Show all". Off where the surroundings already scroll. */
  readonly capped = input(true);

  readonly raw = signal(false);
  /** The Raw part last copied, or that could not be. */
  readonly copied = signal<{ label: string; ok: boolean } | null>(null);
  /** Folded JSON the reader opened, by its block. */
  readonly unfolded = signal<ReadonlySet<PayloadBlock>>(new Set());

  readonly running = computed(() => this.status() === 'running');
  /** A call that ended in an error but has a view: often a form waiting for the person, so not an alarm. */
  readonly failed = computed(() => (this.status() ? this.status() === 'error' : toolCallFailed(this.toolCall())));
  readonly quietError = computed(() => !!this.toolCall().app?.resource_uri);

  readonly inputBlocks = computed(() => toolInputBlocks(this.toolCall().tool_name, this.toolCall().tool_input, this.failed()));
  readonly resultBlocks = computed<PayloadBlock[]>(() => {
    if (this.running()) return [];
    const call = this.toolCall();
    if (!this.failed()) return toolOutputBlocks(call.tool_name, call.tool_output, call.tool_input);
    if (this.quietError()) return [{ kind: 'text', text: call.tool_error.trim() }];
    return toolErrorBlocks(call.tool_error);
  });
  /** Said in place of a result with nothing in it to read. */
  readonly emptyNote = computed(() => {
    if (this.running()) return 'Waiting for result…';
    if (!this.result().trim()) return 'No output';
    return /"success"\s*:\s*true/.test(this.result()) ? 'Done.' : 'Nothing to show here. Raw has the full result.';
  });
  readonly cutShort = computed(() => !this.running() && this.status() !== null && this.result().endsWith('…'));

  readonly rawParts = computed<RawPart[]>(() => {
    const call = this.toolCall();
    return [
      { label: 'Input', text: call.tool_input },
      { label: 'Output', text: this.running() ? '' : call.tool_output },
      { label: 'Error', text: call.tool_error },
    ]
      .filter(part => part.text?.trim())
      .map(part => ({ ...part, shown: indentJson(part.text) }));
  });

  private readonly result = computed(() => {
    const call = this.toolCall();
    return (this.failed() ? call.tool_error : call.tool_output) ?? '';
  });

  toggleRaw(): void {
    this.raw.update(on => !on);
    this.copied.set(null);
  }

  toggleFold(block: PayloadBlock): void {
    this.unfolded.update(open => {
      const next = new Set(open);
      if (!next.delete(block)) next.add(block);
      return next;
    });
  }

  async copy(part: RawPart): Promise<void> {
    const ok = await writeTextToClipboard(this.document, part.text);
    this.copied.set({ label: part.label, ok });
  }

  readonly indent = indentJson;
  /** ng-template contexts are untyped; this gives the blocks their type back. */
  readonly asBlocks = (items: PayloadBlock[]) => items;
}

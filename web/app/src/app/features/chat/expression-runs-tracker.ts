import { signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ChatExpressionRun } from '../../core/models/personality-media-job.model';
import { ExpressionRunsService } from '../../core/services/expression-runs.service';

/**
 * The open chat's agent expression runs (generate_expressions), so the message list can show a
 * candidates card for a run whose tool call was never saved (withExpressionRuns). The chat page
 * reloads it when the chat changes, a turn settles, or a generate_expressions call starts or ends.
 */
export class ExpressionRunsTracker {
  readonly runs = signal<readonly ChatExpressionRun[]>([]);
  /** The chat the runs belong to; another chat's are never shown. */
  private shownFor: string | null = null;
  /** Only the latest load may land, so an earlier, slower one can't overwrite it. */
  private loadToken = 0;

  constructor(private readonly service: ExpressionRunsService) {}

  async load(chatId: string | null): Promise<void> {
    const token = ++this.loadToken;
    if (chatId !== this.shownFor) {
      this.runs.set([]);
      this.shownFor = chatId;
    }
    if (!chatId) return;
    try {
      const runs = await firstValueFrom(this.service.list(chatId));
      if (token === this.loadToken) this.runs.set(runs);
    } catch (error) {
      // The cards are a fallback for stopped turns; a failed load shows none rather than an error.
      console.warn('Failed to load expression runs:', error);
    }
  }
}

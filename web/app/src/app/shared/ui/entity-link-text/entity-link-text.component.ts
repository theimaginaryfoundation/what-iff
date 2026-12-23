import { ChangeDetectionStrategy, Component, Injector, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { RouterLink } from '@angular/router';

import { EntityLinkResolverService } from '../../../core/services/entity-link-resolver.service';
import {
  EntityLinkState,
  entityLinkTooltip,
  entityPageQueryParams,
  entityTextSegments,
  linkedEntityNames,
} from '../../../core/utils/entity-links';
import { TooltipDirective } from '../tooltip/tooltip.directive';

const PENDING: EntityLinkState = { status: 'pending' };

/**
 * Plain text with its [[Name]] entity links shown as links to the entities' pages (issue #431).
 * A name with no entity stays text, marked with a dotted underline and a "No entity named …"
 * tooltip. Text without links renders as it is. Put it where the text was interpolated; it keeps
 * the surrounding element's white-space handling.
 */
@Component({
  selector: 'app-entity-link-text',
  standalone: true,
  imports: [RouterLink, TooltipDirective],
  changeDetection: ChangeDetectionStrategy.OnPush,
  // On one line: whitespace between the blocks would show up in the text.
  template: `@for (segment of segments(); track $index) {
    @if (segment.kind === 'text') {
      <ng-container>{{ segment.text }}</ng-container>
    } @else {
      @let state = stateOf(segment.key);
      @if (state.status === 'missing') {
        <span class="entity-link entity-link--missing" data-testid="entity-link-missing" [uiTooltip]="tooltip(segment.name, state)">{{
          segment.display
        }}</span>
      } @else {
        <a
          class="entity-link"
          data-testid="entity-link"
          [class.entity-link--pending]="state.status === 'pending'"
          routerLink="/memories"
          [queryParams]="queryParams(segment.name)"
          [uiTooltip]="tooltip(segment.name, state)"
          (click)="$event.stopPropagation()"
          >{{ segment.display }}</a
        >
      }
    }
  }`,
})
export class EntityLinkTextComponent {
  private readonly injector = inject(Injector);

  readonly text = input.required<string>();

  readonly segments = computed(() => entityTextSegments(this.text() ?? ''));
  /** Made the first time the text has a link, so text without links needs no HTTP. */
  private readonly resolver = signal<EntityLinkResolverService | null>(null);

  constructor() {
    effect(() => {
      const names = linkedEntityNames(this.segments());
      if (names.length === 0) return;
      untracked(() => {
        let resolver = this.resolver();
        if (!resolver) {
          resolver = this.injector.get(EntityLinkResolverService);
          this.resolver.set(resolver);
        }
        resolver.request(names);
      });
    });
  }

  stateOf(key: string): EntityLinkState {
    return this.resolver()?.state(key) ?? PENDING;
  }

  tooltip(name: string, state: EntityLinkState): string {
    return entityLinkTooltip(name, state);
  }

  queryParams(name: string): ReturnType<typeof entityPageQueryParams> {
    return entityPageQueryParams(name);
  }
}

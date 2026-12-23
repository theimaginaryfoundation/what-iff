import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import { textLines } from '../../helpers/tool-payload.helpers';

/**
 * Text from a tool call, kept as it was written, with web addresses as links. `prose` also reads
 * headings, bullets, bold and links. Everything is bound as text, never as HTML, and images are not
 * loaded: a tool's result is untrusted, which is why this is not app-message-content.
 */
@Component({
  selector: 'app-payload-text',
  standalone: true,
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @for (line of lines(); track $index) {
      <div class="line" [class.line--heading]="line.heading" [class.line--bullet]="line.bullet" [class.line--blank]="!line.parts.length">
        <!-- On one line: a space between the parts would show up in the text. -->
        <!-- prettier-ignore -->
        @for (part of line.parts; track $index) {@if (part.href) {<a [href]="part.href" target="_blank" rel="noopener noreferrer">{{ part.text }}</a>} @else if (part.strong) {<strong>{{ part.text }}</strong>} @else {<ng-container>{{ part.text }}</ng-container>}}
      </div>
    }
  `,
  styles: [
    `
      :host {
        display: block;
        line-height: var(--leading-normal);
        min-width: 0;
        overflow-wrap: anywhere;
      }

      .line {
        white-space: pre-wrap;
      }

      .line--blank {
        height: 0.5rem;
      }

      .line--heading {
        color: var(--text-primary);
        font-weight: 600;
      }

      .line--bullet {
        padding-left: 0.875rem;
        position: relative;
      }

      .line--bullet::before {
        content: '•';
        left: 0;
        position: absolute;
      }

      strong {
        color: var(--text-primary);
        font-weight: 600;
      }

      a {
        color: var(--text-primary);
        text-decoration: underline;
        text-decoration-color: var(--text-muted);
        text-underline-offset: 3px;
      }

      a:hover {
        text-decoration-color: currentcolor;
      }
    `,
  ],
})
export class PayloadTextComponent {
  readonly text = input.required<string>();
  readonly prose = input(false);
  readonly lines = computed(() => textLines(this.text(), this.prose()));
}

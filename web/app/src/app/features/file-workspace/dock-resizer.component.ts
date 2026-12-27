import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';

import { FileWorkspaceService } from './file-workspace.service';

const STEP_PX = 40;

/** The left edge of the docked column beside a thread, dragged or moved with the arrow keys. */
@Component({
  selector: 'app-dock-resizer',
  standalone: true,
  template: `
    <div
      class="dock-resizer"
      role="separator"
      aria-orientation="vertical"
      [attr.aria-label]="label()"
      tabindex="0"
      (pointerdown)="startResize($event)"
      (keydown)="onKey($event)"
    ></div>
  `,
  styles: [
    `
      .dock-resizer {
        cursor: col-resize;
        height: 100%;
        left: -3px;
        position: absolute;
        top: 0;
        touch-action: none;
        width: 6px;
        z-index: 1;
      }
      .dock-resizer:hover,
      .dock-resizer:focus-visible {
        background: var(--accent);
        opacity: 0.5;
        outline: none;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DockResizerComponent {
  readonly label = input.required<string>();
  private readonly workspace = inject(FileWorkspaceService);
  private readonly document = inject(DOCUMENT);

  /** Drags the panel's left edge; the width is the distance from the pointer to the right edge. */
  startResize(event: PointerEvent): void {
    event.preventDefault();
    const view = this.document.defaultView;
    if (!view) return;
    const move = (e: PointerEvent) => this.workspace.setDockedWidth(view.innerWidth - e.clientX);
    const stop = () => {
      view.removeEventListener('pointermove', move);
      view.removeEventListener('pointerup', stop);
      view.removeEventListener('pointercancel', stop);
    };
    view.addEventListener('pointermove', move);
    view.addEventListener('pointerup', stop);
    view.addEventListener('pointercancel', stop);
  }

  onKey(event: KeyboardEvent): void {
    const step = { ArrowLeft: STEP_PX, ArrowRight: -STEP_PX }[event.key];
    if (!step) return;
    event.preventDefault();
    this.workspace.setDockedWidth(this.workspace.dockedWidth() + step);
  }
}

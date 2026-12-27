import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';

import { OverlayComponent } from '../../shared/ui/overlay/overlay.component';
import { DockResizerComponent } from '../file-workspace/dock-resizer.component';
import { FileWorkspaceService } from '../file-workspace/file-workspace.service';
import { BrowserPaneComponent } from './browser-pane.component';
import { BrowserPaneService } from './browser-pane.service';

/**
 * The chat's host for the shared browser: docked beside the thread on a large screen, over it when
 * expanded or on a tablet, and filling a phone's screen. The layout decides where it goes.
 */
@Component({
  selector: 'app-browser-panel',
  standalone: true,
  imports: [BrowserPaneComponent, DockResizerComponent, NgTemplateOutlet, OverlayComponent],
  template: `
    @if (pane.dockedOpen()) {
      <div class="browser-panel" [style.width.px]="workspace.dockedWidth()">
        <app-dock-resizer label="Resize the browser" />
        <ng-container *ngTemplateOutlet="body" />
      </div>
    } @else {
      <ui-overlay
        [open]="pane.open()"
        labelledBy="browser-pane-title"
        [variant]="workspace.band() === 'large' ? 'inset' : 'fill'"
        (dismiss)="pane.expanded() ? pane.toggleExpanded() : pane.hide()"
      >
        <ng-container *ngTemplateOutlet="body" />
      </ui-overlay>
    }
    <ng-template #body>
      <app-browser-pane [expandable]="workspace.band() === 'large'" [coversThread]="!pane.dockedOpen()" />
    </ng-template>
  `,
  styles: [
    `
      :host {
        display: contents;
      }
      .browser-panel {
        border-left: 1px solid var(--border);
        display: flex;
        flex-direction: column;
        height: 100%;
        isolation: isolate;
        min-width: 0;
        position: relative;
      }
    `,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrowserPanelComponent {
  readonly pane = inject(BrowserPaneService);
  readonly workspace = inject(FileWorkspaceService);
}

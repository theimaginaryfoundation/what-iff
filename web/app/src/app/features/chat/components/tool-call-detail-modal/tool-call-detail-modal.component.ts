import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { ToolCallView } from '../../../../core/models/toolcall.model';
import { ButtonComponent } from '../../../../shared/ui/button/button.component';
import { ModalComponent } from '../../../../shared/ui/modal/modal.component';
import { friendlyToolName } from '../../helpers/tool-call-format.helpers';
import { ToolPayloadComponent } from '../tool-payload/tool-payload.component';

/** One tool call with room to read it: the same view as its row in the chat, not cut short. */
@Component({
  selector: 'app-tool-call-detail-modal',
  standalone: true,
  imports: [ButtonComponent, ModalComponent, ToolPayloadComponent],
  templateUrl: './tool-call-detail-modal.component.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ToolCallDetailModalComponent {
  readonly toolCall = input.required<ToolCallView>();
  readonly isOpen = input.required<boolean>();
  readonly closeModal = output<void>();

  readonly friendlyToolName = friendlyToolName;

  formatDateTime(value: string): string {
    return new Date(value).toLocaleString([], { dateStyle: 'medium', timeStyle: 'medium' });
  }
}


import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { AgentJobScheduleType, AgentJobStatus } from '../../../core/models/agent-job.model';
import { JOB_STATUSES, JobViewFilters } from '../../../core/services/job-view.service';
import { CheckboxComponent } from '../../../shared/ui/checkbox/checkbox.component';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import { statusDescription, statusLabel } from '../helpers/job-status.helpers';

@Component({
  selector: 'app-job-filter-bar',
  standalone: true,
  imports: [CheckboxComponent, FormsModule, TooltipDirective],
  templateUrl: './job-filter-bar.component.html',
  styleUrl: './job-filter-bar.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class JobFilterBarComponent {
  readonly filters = input.required<JobViewFilters>();
  readonly loading = input(false);

  readonly filtersChanged = output<Partial<JobViewFilters>>();
  readonly clear = output<void>();
  readonly createRequested = output<void>();

  readonly statuses = JOB_STATUSES.map(value => ({
    value,
    label: statusLabel(value),
    description: statusDescription(value),
  }));

  readonly scheduleTypes: ReadonlyArray<{ value: AgentJobScheduleType | ''; label: string }> = [
    { value: '', label: 'All schedule types' },
    { value: 'at', label: 'One-off' },
    { value: 'cron', label: 'Recurring' },
    { value: 'repeat', label: 'Repeats' },
  ];

  toggleStatus(status: AgentJobStatus, on: boolean): void {
    const current = this.filters().statuses;
    this.filtersChanged.emit({ statuses: JOB_STATUSES.filter(s => (s === status ? on : current.includes(s))) });
  }
}

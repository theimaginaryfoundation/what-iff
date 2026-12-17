import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

import { AgentJob } from '../../../core/models/agent-job.model';
import { repeatProgressLabel, repeatScheduleLabel } from '../helpers/job-repeat.helpers';
import { planHoldNote } from '../helpers/job-status.helpers';
import { formatDate } from '../helpers/job-vm.helpers';

@Component({
  selector: 'app-job-run-history',
  standalone: true,
  templateUrl: './job-run-history.component.html',
  styleUrl: './job-run-history.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class JobRunHistoryComponent {
  readonly job = input.required<AgentJob>();
  /** "3 of 5 runs" for a repeat job (ADR 0x060), else null. */
  readonly repeatProgress = computed(() => repeatProgressLabel(this.job()));
  readonly repeatSchedule = computed(() => repeatScheduleLabel(this.job()));
  /** Why the account's plan or credits hold the job back; not a failure, so not shown as one. */
  readonly planNote = computed(() => planHoldNote(this.job()));

  fmt(value?: string | null): string {
    return formatDate(value);
  }
}

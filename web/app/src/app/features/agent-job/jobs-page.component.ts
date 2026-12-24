import { ChangeDetectionStrategy, Component, OnDestroy, OnInit, computed, inject, signal } from '@angular/core';
import { Router } from '@angular/router';

import { ConfirmationService } from '../../core/services/confirmation.service';
import { JOB_STATUSES, JobViewService, JobViewFilters } from '../../core/services/job-view.service';
import { apiErrorMessage } from '../../core/utils/api-error.helpers';
import { statusLabel } from './helpers/job-status.helpers';
import { toJobCardVm } from './helpers/job-vm.helpers';
import { JobFilterBarComponent } from './components/job-filter-bar.component';
import { JobCardComponent } from './components/job-card.component';
import { MarketplaceBrowseLinkComponent } from '../../extensions/marketplace-browse-link.component';
import { HelpHintComponent } from '../../shared/ui/help-hint/help-hint.component';

@Component({
  selector: 'app-jobs-page',
  standalone: true,
  imports: [JobFilterBarComponent, JobCardComponent, HelpHintComponent, MarketplaceBrowseLinkComponent],
  templateUrl: './jobs-page.component.html',
  styleUrl: './jobs-page.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class JobsPageComponent implements OnInit, OnDestroy {
  private readonly view = inject(JobViewService);
  private readonly confirmation = inject(ConfirmationService);
  private readonly router = inject(Router);

  readonly jobs = this.view.jobs;
  readonly loading = this.view.loading;
  readonly error = this.view.error;
  readonly filters = this.view.filters;
  readonly currentPage = this.view.currentPage;
  readonly totalPages = this.view.totalPages;
  readonly totalCount = this.view.totalCount;
  readonly hiddenCount = this.view.hiddenCount;
  readonly countLabel = computed(() => `${this.totalCount()} ${this.totalCount() === 1 ? 'job' : 'jobs'}`);
  /** The statuses that are not ticked: "paused or complete". */
  readonly hiddenLabel = computed(() => {
    const names = JOB_STATUSES.filter(s => !this.filters().statuses.includes(s)).map(s => statusLabel(s).toLowerCase());
    return names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} or ${names[names.length - 1]}`;
  });
  readonly runningNowIds = this.view.runningNowIds;
  /** Why the last "Run now" from this page failed; shown above the cards. */
  readonly runNowError = signal<string | null>(null);

  readonly cardVms = computed(() => this.jobs().map(job => toJobCardVm(job)));

  onCreateJob(): void {
    void this.router.navigate(['/agent-jobs/new']);
  }

  ngOnInit(): void {
    this.view.load(1);
    this.view.startPollingActiveJobs();
  }

  ngOnDestroy(): void {
    this.view.stopPolling();
  }

  onFiltersChanged(partial: Partial<JobViewFilters>): void {
    this.view.setFilters(partial);
  }

  showAllStatuses(): void {
    this.view.setFilters({ statuses: JOB_STATUSES });
  }

  onClearFilters(): void {
    this.view.clearFilters();
  }

  onOpen(jobId: string): void {
    void this.router.navigate(['/agent-jobs', jobId]);
  }

  async onTogglePauseResume(event: { id: string; nextStatus: 'active' | 'paused' }): Promise<void> {
    const action = event.nextStatus === 'paused' ? 'Pause' : 'Resume';
    const confirmed = await this.confirmation.confirm({
      title: `${action} job`,
      message: `${action} this job now?`,
      type: 'warning',
      confirmText: action,
      cancelText: 'Cancel',
    });
    if (!confirmed) return;

    this.view.updateStatus(event.id, event.nextStatus).subscribe({
      next: updated => this.view.replaceJobs([updated]),
      error: error => this.alertFailure(`Could not ${action.toLowerCase()} this job`, error),
    });
  }

  onRunNow(jobId: string): void {
    this.runNowError.set(null);
    this.view.runNow(jobId).subscribe({
      next: () => {
        this.view.startPollingActiveJobs();
      },
      // A refused run (e.g. the job run limit, issue #427) used to fail silently here.
      error: (error: unknown) => {
        this.runNowError.set(error instanceof Error && error.message ? error.message : 'Failed to run job now');
      },
    });
  }

  dismissRunNowError(): void {
    this.runNowError.set(null);
  }

  async onDelete(jobId: string): Promise<void> {
    const confirmed = await this.confirmation.confirm({
      title: 'Delete job',
      message: 'Delete this job? This action cannot be undone.',
      type: 'danger',
      confirmText: 'Delete',
      cancelText: 'Cancel',
    });
    if (!confirmed) return;
    this.view.deleteOne(jobId).subscribe({
      next: () => this.view.load(this.currentPage()),
      error: error => this.alertFailure('Could not delete this job', error),
    });
  }

  private alertFailure(title: string, error: unknown): void {
    void this.confirmation.alert({ title, message: apiErrorMessage(error, 'Please try again.'), type: 'danger' });
  }

  onPageChange(page: number): void {
    if (page < 1 || page > this.totalPages()) return;
    this.view.load(page);
  }
}


import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';

import {
  AgentJob,
  AgentJobParameter,
  AgentJobParameterValues,
  AgentJobScheduleParseRequest,
  AgentJobSchedulePreview,
  UpdateAgentJobRequest,
} from '../../../core/models/agent-job.model';
import { Chat } from '../../../core/models/chat.model';
import { CurrentTimezoneService } from '../../../core/services/current-timezone.service';
import { Model } from '../../../core/models/model.model';
import { Personality } from '../../../core/models/personality.model';
import {
  AGENT_LOOP_DESCRIPTIONS,
  AGENT_LOOP_OPTIONS,
  AgentLoopUpdate,
  REASONING_EFFORT_DESCRIPTION,
  REASONING_EFFORT_OPTIONS,
  ReasoningEffortUpdate,
} from '../../../core/models/turn-settings.model';
import { LockedModelsDirective, injectModelOptionLabel } from '../../../core/plan/locked-models.directive';
import { HelpHintComponent } from '../../../shared/ui/help-hint/help-hint.component';
import { TooltipDirective } from '../../../shared/ui/tooltip/tooltip.directive';
import {
  analyzeParameters,
  cleanParameterValues,
  hasParameterErrors,
  normalizeDefinition,
  sameDefinitions,
  sameValues,
} from '../helpers/job-params.helpers';
import { isRepeatJob, repeatPreviewRuns, repeatProgressLabel, repeatScheduleLabel } from '../helpers/job-repeat.helpers';
import { formatDate } from '../helpers/job-vm.helpers';
import { JobParametersComponent } from './job-parameters/job-parameters.component';

/**
 * The form's values as last hydrated from the job, normalized the way the dirty checks compare
 * them (trimmed strings, timezone defaulting to UTC, `''` for an unset turn setting). Compared
 * against the live signals to tell local draft edits apart from a server refresh.
 */
interface JobFormSnapshot {
  title: string;
  prompt: string;
  scheduleInput: string;
  timezone: string;
  chatId: string;
  personalityId: string;
  modelId: string;
  reasoningEffort: ReasoningEffortUpdate;
  agentLoop: AgentLoopUpdate;
  followUserTimezone: boolean;
  parameters: AgentJobParameter[];
  parameterValues: AgentJobParameterValues;
}

@Component({
  selector: 'app-job-form',
  standalone: true,
  imports: [FormsModule, HelpHintComponent, JobParametersComponent, TooltipDirective, LockedModelsDirective],
  templateUrl: './job-form.component.html',
  styleUrl: './job-form.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class JobFormComponent {
  readonly job = input.required<AgentJob>();
  readonly createMode = input(false);
  readonly chats = input<Chat[]>([]);
  readonly personalities = input<Personality[]>([]);
  readonly modelLabel = injectModelOptionLabel();
  readonly models = input<Model[]>([]);
  readonly saving = input(false);
  readonly preview = input<AgentJobSchedulePreview | null>(null);
  readonly previewLoading = input(false);

  readonly save = output<UpdateAgentJobRequest>();
  readonly previewRequested = output<AgentJobScheduleParseRequest>();
  readonly scheduleEdited = output<AgentJobScheduleParseRequest>();

  readonly title = signal('');
  readonly prompt = signal('');
  readonly scheduleInput = signal('');
  readonly timezone = signal('UTC');
  readonly followUserTimezone = signal(false);
  private readonly currentTimezone = inject(CurrentTimezoneService);
  readonly timezoneFollowingPaused = this.currentTimezone.followingPaused;
  readonly resumeError = this.currentTimezone.resumeError;
  /**
   * Following only changes recurring schedules: a one-off run is a fixed moment, and a repeat
   * schedule's runs are a fixed time apart (ADR 0x060).
   */
  readonly isRecurring = computed(() => (this.preview()?.schedule_type ?? this.job().schedule_type) === 'cron');
  /** The preview's repeat series: its first runs labelled "Run 1 of 5", and how many more. */
  readonly repeatPreview = computed(() => {
    const preview = this.preview();
    if (!preview || preview.schedule_type !== 'repeat') return null;
    return { summary: repeatScheduleLabel(preview), ...repeatPreviewRuns(preview) };
  });
  /**
   * Where a saved repeat job's series stands, for the edit form: runs made so far count towards a
   * new schedule's total, and a finished series starts over when the schedule is saved.
   */
  readonly repeatSeries = computed(() => {
    const current = this.job();
    if (this.createMode() || !isRepeatJob(current)) return null;
    return { progress: repeatProgressLabel(current), done: current.status === 'complete', runs: current.repeat_run_count ?? 0 };
  });
  readonly formatDate = formatDate;
  readonly chatId = signal('');
  readonly personalityId = signal('');
  readonly modelId = signal('');
  /** Turn settings for this job's runs (ADR 0x026); `''` = use the thread's (and its mode's). */
  readonly reasoningEffort = signal<ReasoningEffortUpdate>('');
  readonly agentLoop = signal<AgentLoopUpdate>('');
  /** Parameter definitions and values (ADR 0x044), saved with the rest of the form. */
  readonly parameters = signal<AgentJobParameter[]>([]);
  readonly parameterValues = signal<AgentJobParameterValues>({});
  /** True while the prompt and parameters don't fit together; the job can't be saved then. */
  readonly parameterErrors = computed(() => hasParameterErrors(analyzeParameters(this.prompt(), this.parameters())));
  readonly reasoningEffortOptions = REASONING_EFFORT_OPTIONS;
  readonly reasoningEffortDescription = REASONING_EFFORT_DESCRIPTION;
  readonly agentLoopOptions = AGENT_LOOP_OPTIONS;
  readonly agentLoopDescriptions = AGENT_LOOP_DESCRIPTIONS;
  private hydratedJobId: string | null = null;
  private hydratedJobUpdatedAt: string | null = null;
  private hydratedFormSnapshot: JobFormSnapshot | null = null;
  // Reflect local draft edits without rehydrating on poll refreshes for the same job.
  readonly hasUnsavedEdits = computed(() => {
    const current = this.job();
    if (!current) return false;
    return (
      this.normalize(this.title()) !== this.normalize(current.title) ||
      this.normalize(this.prompt()) !== this.normalize(current.prompt) ||
      this.normalize(this.scheduleInput()) !== this.normalize(current.schedule_input) ||
      this.normalizeTimezone(this.timezone()) !== this.normalizeTimezone(current.timezone) ||
      this.followUserTimezone() !== !!current.follow_user_timezone ||
      this.normalize(this.chatId()) !== this.normalize(current.chat_id) ||
      this.normalize(this.personalityId()) !== this.normalize(current.personality_id) ||
      this.normalize(this.modelId()) !== this.normalize(current.model_id) ||
      this.reasoningEffort() !== (current.reasoning_effort ?? '') ||
      this.agentLoop() !== (current.agent_loop ?? '') ||
      !sameDefinitions(this.parameters(), current.parameters) ||
      !sameValues(this.cleanedValues(), current.parameter_values)
    );
  });
  // The timezone a following job runs in right now, when it is not the job's own.
  readonly travelTimezone = computed(() => {
    const current = this.job();
    const effective = this.normalize(current?.effective_timezone);
    if (!current?.follow_user_timezone || !effective) return null;
    return effective === this.normalizeTimezone(current.timezone) ? null : effective;
  });

  ngOnChanges(): void {
    const current = this.job();
    if (!current) {
      this.hydratedJobId = null;
      this.hydratedJobUpdatedAt = null;
      return;
    }
    if (this.hydratedJobId === null) {
      this.hydrateFromJob(current);
      return;
    }
    if (this.hydratedJobId !== current.id) {
      this.hydrateFromJob(current);
      return;
    }
    if ((this.hydratedJobUpdatedAt || '') === (current.updated_at || '')) {
      return;
    }
    if (this.matchesCurrentJob(current)) {
      this.hydrateFromJob(current);
      return;
    }
    if (this.hasLocalDraftEdits()) {
      return;
    }
    this.hydrateFromJob(current);
  }

  onScheduleChange(value: string): void {
    this.scheduleInput.set(value);
    this.scheduleEdited.emit({ schedule_input: value.trim(), timezone: this.timezone().trim() || 'UTC' });
  }

  onTimezoneChange(value: string): void {
    this.timezone.set(value);
    this.scheduleEdited.emit({
      schedule_input: this.scheduleInput().trim(),
      timezone: value.trim() || 'UTC',
    });
  }

  requestPreview(): void {
    this.previewRequested.emit({
      schedule_input: this.scheduleInput().trim(),
      timezone: this.timezone().trim() || 'UTC',
    });
  }

  submit(): void {
    this.save.emit({
      title: this.title().trim() || '',
      prompt: this.prompt().trim(),
      schedule_input: this.scheduleInput().trim(),
      timezone: this.timezone().trim() || 'UTC',
      follow_user_timezone: this.followUserTimezone(),
      chat_id: this.chatId().trim() || '',
      personality_id: this.personalityId().trim() || '',
      model_id: this.modelId().trim() || '',
      reasoning_effort: this.reasoningEffort(),
      agent_loop: this.agentLoop(),
      parameters: this.parameters().map(normalizeDefinition),
      parameter_values: this.cleanedValues(),
    });
  }

  resumeFollowing(): void {
    this.currentTimezone.resume();
  }

  /** The values as they would be saved: only usable values of defined parameters. */
  cleanedValues(): AgentJobParameterValues {
    return cleanParameterValues(this.parameters().map(normalizeDefinition), this.parameterValues());
  }

  private normalize(value: string | null | undefined): string {
    return (value || '').trim();
  }

  private normalizeTimezone(value: string | null | undefined): string {
    // Treat missing timezone as UTC to avoid false dirty-state diffs.
    return this.normalize(value) || 'UTC';
  }

  private hydrateFromJob(current: AgentJob): void {
    this.hydratedJobId = current.id;
    this.hydratedJobUpdatedAt = current.updated_at || '';
    this.title.set(current.title || '');
    this.prompt.set(current.prompt || '');
    this.scheduleInput.set(current.schedule_input || '');
    this.timezone.set(current.timezone || 'UTC');
    this.followUserTimezone.set(!!current.follow_user_timezone);
    this.chatId.set(current.chat_id || '');
    this.personalityId.set(current.personality_id || '');
    this.modelId.set(current.model_id || '');
    this.reasoningEffort.set(current.reasoning_effort ?? '');
    this.agentLoop.set(current.agent_loop ?? '');
    this.parameters.set((current.parameters ?? []).map(def => ({ ...def, options: def.options ? [...def.options] : undefined })));
    this.parameterValues.set({ ...(current.parameter_values ?? {}) });
    this.hydratedFormSnapshot = {
      title: this.normalize(current.title),
      prompt: this.normalize(current.prompt),
      scheduleInput: this.normalize(current.schedule_input),
      timezone: this.normalizeTimezone(current.timezone),
      followUserTimezone: !!current.follow_user_timezone,
      chatId: this.normalize(current.chat_id),
      personalityId: this.normalize(current.personality_id),
      modelId: this.normalize(current.model_id),
      reasoningEffort: current.reasoning_effort ?? '',
      agentLoop: current.agent_loop ?? '',
      parameters: current.parameters ?? [],
      parameterValues: current.parameter_values ?? {},
    };
  }

  private hasLocalDraftEdits(): boolean {
    const snapshot = this.hydratedFormSnapshot;
    if (!snapshot) return false;
    return (
      this.normalize(this.title()) !== snapshot.title ||
      this.normalize(this.prompt()) !== snapshot.prompt ||
      this.normalize(this.scheduleInput()) !== snapshot.scheduleInput ||
      this.normalizeTimezone(this.timezone()) !== snapshot.timezone ||
      this.followUserTimezone() !== snapshot.followUserTimezone ||
      this.normalize(this.chatId()) !== snapshot.chatId ||
      this.normalize(this.personalityId()) !== snapshot.personalityId ||
      this.normalize(this.modelId()) !== snapshot.modelId ||
      this.reasoningEffort() !== snapshot.reasoningEffort ||
      this.agentLoop() !== snapshot.agentLoop ||
      !sameDefinitions(this.parameters(), snapshot.parameters) ||
      !sameValues(this.cleanedValues(), snapshot.parameterValues)
    );
  }

  private matchesCurrentJob(current: AgentJob): boolean {
    return (
      this.normalize(this.title()) === this.normalize(current.title) &&
      this.normalize(this.prompt()) === this.normalize(current.prompt) &&
      this.normalize(this.scheduleInput()) === this.normalize(current.schedule_input) &&
      this.normalizeTimezone(this.timezone()) === this.normalizeTimezone(current.timezone) &&
      this.followUserTimezone() === !!current.follow_user_timezone &&
      this.normalize(this.chatId()) === this.normalize(current.chat_id) &&
      this.normalize(this.personalityId()) === this.normalize(current.personality_id) &&
      this.normalize(this.modelId()) === this.normalize(current.model_id) &&
      this.reasoningEffort() === (current.reasoning_effort ?? '') &&
      this.agentLoop() === (current.agent_loop ?? '') &&
      sameDefinitions(this.parameters(), current.parameters) &&
      sameValues(this.cleanedValues(), current.parameter_values)
    );
  }
}

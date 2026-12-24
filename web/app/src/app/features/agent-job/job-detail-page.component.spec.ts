import type { Mock, MockedObject } from 'vitest';
import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router } from '@angular/router';
import { NEVER, of, Subject, throwError } from 'rxjs';

import { AgentJob, AgentJobSchedulePreview } from '../../core/models/agent-job.model';
import { Ritual, RITUAL_SKILL_FIELD_DEFAULTS } from '../../core/models/ritual.model';
import { AgentJobService } from '../../core/services/agent-job.service';
import { AuthService } from '../../core/services/auth.service';
import { ChatService } from '../../core/services/chat.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { ModelService } from '../../core/services/model.service';
import { PersonalityService } from '../../core/services/personality.service';
import { RitualService } from '../../core/services/ritual.service';
import { By } from '@angular/platform-browser';
import { JobFormComponent } from './components/job-form.component';
import { JobDetailPageComponent } from './job-detail-page.component';

describe('JobDetailPageComponent', () => {
  let fixture: ComponentFixture<JobDetailPageComponent>;
  let agentJobService: Pick<
    MockedObject<AgentJobService>,
    | 'getAgentJob'
    | 'createAgentJob'
    | 'updateAgentJob'
    | 'updateAgentJobStatus'
    | 'deleteAgentJob'
    | 'parseSchedule'
    | 'runNow'
    | 'addRitual'
    | 'removeRitual'
  >;
  let chatService: Pick<MockedObject<ChatService>, 'listAllChats' | 'setLastChatId'>;
  let modelService: Pick<MockedObject<ModelService>, 'getModels'>;
  let personalityService: Pick<MockedObject<PersonalityService>, 'listAllPersonalities'>;
  let ritualService: Pick<MockedObject<RitualService>, 'listRituals'>;
  let authService: { getUserProfile: ReturnType<typeof vi.fn> };
  let router: { navigate: ReturnType<typeof vi.fn> };
  let confirmation: { confirm: Mock };
  let route: {
    snapshot: {
      paramMap: {
        get: Mock;
      };
    };
  };

  const job: AgentJob = {
    id: 'job-1',
    user_id: 'user-1',
    chat_id: 'chat-1',
    title: 'Morning summary',
    prompt: 'Summarize my day',
    schedule_input: 'Every day at 8am',
    schedule_type: 'cron',
    schedule: '0 8 * * *',
    timezone: 'UTC',
    status: 'active',
    run_count: 2,
    rituals: [],
    created_at: '2026-08-01T12:00:00Z',
    updated_at: '2026-08-01T12:00:00Z',
  };

  const ritual: Ritual = {
    ...RITUAL_SKILL_FIELD_DEFAULTS,
    id: 'ritual-1',
    name: 'Daily brief',
    description: 'Prepare a brief',
    content: 'Summarize today',
    hotkeys: '',
    personality_id: null,
    created_at: '2026-08-01T12:00:00Z',
    updated_at: '2026-08-01T12:00:00Z',
  };

  beforeEach(async () => {
    agentJobService = {
      getAgentJob: vi.fn().mockName('AgentJobService.getAgentJob'),
      createAgentJob: vi.fn().mockName('AgentJobService.createAgentJob'),
      updateAgentJob: vi.fn().mockName('AgentJobService.updateAgentJob'),
      updateAgentJobStatus: vi.fn().mockName('AgentJobService.updateAgentJobStatus'),
      deleteAgentJob: vi.fn().mockName('AgentJobService.deleteAgentJob'),
      parseSchedule: vi.fn().mockName('AgentJobService.parseSchedule'),
      runNow: vi.fn().mockName('AgentJobService.runNow'),
      addRitual: vi.fn().mockName('AgentJobService.addRitual'),
      removeRitual: vi.fn().mockName('AgentJobService.removeRitual'),
    } as unknown as Pick<
      MockedObject<AgentJobService>,
      | 'getAgentJob'
      | 'createAgentJob'
      | 'updateAgentJob'
      | 'updateAgentJobStatus'
      | 'deleteAgentJob'
      | 'parseSchedule'
      | 'runNow'
      | 'addRitual'
      | 'removeRitual'
    >;
    chatService = {
      listAllChats: vi.fn().mockName('ChatService.listAllChats'),
      setLastChatId: vi.fn().mockName('ChatService.setLastChatId'),
    } as unknown as Pick<MockedObject<ChatService>, 'listAllChats' | 'setLastChatId'>;
    modelService = {
      getModels: vi.fn().mockName('ModelService.getModels'),
    } as unknown as Pick<MockedObject<ModelService>, 'getModels'>;
    personalityService = {
      listAllPersonalities: vi.fn().mockName('PersonalityService.listAllPersonalities'),
    } as unknown as Pick<MockedObject<PersonalityService>, 'listAllPersonalities'>;
    ritualService = {
      listRituals: vi.fn().mockName('RitualService.listRituals'),
    } as unknown as Pick<MockedObject<RitualService>, 'listRituals' | never>;
    confirmation = {
      confirm: vi.fn().mockName('ConfirmationService.confirm'),
    };
    authService = {
      getUserProfile: vi
        .fn()
        .mockName('AuthService.getUserProfile')
        .mockReturnValue(of({ id: 'user-1', username: 'u', email: 'u@example.com', created_at: '', updated_at: '' })),
    };
    router = {
      navigate: vi.fn().mockName('Router.navigate'),
    };
    route = { snapshot: { paramMap: { get: vi.fn().mockName('get').mockReturnValue('job-1') } } };

    agentJobService.getAgentJob.mockReturnValue(of(job));
    chatService.listAllChats.mockReturnValue(of({ chats: [], truncated: false }));
    modelService.getModels.mockReturnValue(of([]));
    personalityService.listAllPersonalities.mockReturnValue(of([]));
    ritualService.listRituals.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));

    await TestBed.configureTestingModule({
      imports: [JobDetailPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: AgentJobService, useValue: agentJobService },
        { provide: ChatService, useValue: chatService },
        { provide: ModelService, useValue: modelService },
        { provide: PersonalityService, useValue: personalityService },
        { provide: RitualService, useValue: ritualService },
        { provide: ConfirmationService, useValue: confirmation },
        { provide: AuthService, useValue: authService },
        { provide: Router, useValue: router },
        { provide: ActivatedRoute, useValue: route },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(JobDetailPageComponent);
  });

  it('creates', () => {
    expect(fixture.componentInstance).toBeTruthy();
  });

  it('renders loading and error branches', () => {
    agentJobService.getAgentJob.mockReturnValue(NEVER);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="status"]')?.textContent).toContain('Loading job');

    fixture.destroy();
    fixture = TestBed.createComponent(JobDetailPageComponent);
    agentJobService.getAgentJob.mockReturnValue(throwError(() => new Error('Job unavailable')));
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('Job unavailable');
    expect(fixture.nativeElement.querySelector('app-job-form')).toBeNull();
  });

  it('renders the populated job actions and empty attached-skills branch', () => {
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Morning summary');
    expect(host.textContent).toContain('Status: Active');
    expect(host.textContent).toContain('Open thread');
    expect(host.textContent).toContain('Run now');
    expect(host.textContent).toContain('Pause');
    expect(host.textContent).toContain('No attached skills.');
    expect(host.querySelector('app-job-form')).not.toBeNull();
    expect(host.querySelector('app-job-run-history')).not.toBeNull();
  });

  it('keeps the form and what was typed when a save is refused', () => {
    fixture.detectChanges();
    const form = fixture.debugElement.query(By.directive(JobFormComponent)).componentInstance as JobFormComponent;
    form.prompt.set('A new prompt');
    agentJobService.updateAgentJob.mockReturnValue(throwError(() => new Error('That schedule is too frequent')));
    void fixture.componentInstance.save({ prompt: 'A new prompt' });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('That schedule is too frequent');
    const after = fixture.debugElement.query(By.directive(JobFormComponent))?.componentInstance as JobFormComponent;
    expect(after?.prompt()).toBe('A new prompt');
  });

  it('says why a skill could not be attached or removed', () => {
    fixture.detectChanges();
    agentJobService.addRitual.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 500 })));
    fixture.componentInstance.addRitual(ritual);
    expect(fixture.componentInstance.error()).toBe('Could not attach Daily brief.');
    expect(fixture.componentInstance.attachedRituals()).toEqual([]);

    agentJobService.removeRitual.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 500 })));
    fixture.componentInstance.removeRitual(ritual);
    expect(fixture.componentInstance.error()).toBe('Could not remove Daily brief.');
  });

  it('shows the newest schedule preview and skill search, whichever answers last', () => {
    fixture.detectChanges();
    const page = fixture.componentInstance;
    const older = new Subject<AgentJobSchedulePreview>();
    const newest = { schedule_type: 'cron' } as AgentJobSchedulePreview;
    agentJobService.parseSchedule.mockReturnValueOnce(older).mockReturnValueOnce(of(newest));
    page.requestPreview({ schedule_input: 'every', timezone: 'UTC' });
    page.requestPreview({ schedule_input: 'every day', timezone: 'UTC' });
    older.next({ schedule_type: 'at' } as AgentJobSchedulePreview);
    expect(page.preview()).toBe(newest);

    const olderSearch = new Subject<{ results: Ritual[]; total_count: number; page: number }>();
    ritualService.listRituals.mockReturnValueOnce(olderSearch).mockReturnValueOnce(of({ results: [ritual], total_count: 1, page: 1 }));
    page.searchRituals('d');
    page.searchRituals('daily');
    olderSearch.next({ results: [], total_count: 0, page: 1 });
    expect(page.ritualOptions()).toEqual([ritual]);
  });

  describe('polling', () => {
    beforeEach(() => vi.useFakeTimers());
    afterEach(() => {
      fixture.destroy();
      vi.useRealTimers();
    });

    it('drops an answer asked for before a save', () => {
      fixture.detectChanges();
      const stale = new Subject<AgentJob>();
      agentJobService.getAgentJob.mockReturnValue(stale);
      vi.advanceTimersByTime(5000);
      agentJobService.updateAgentJob.mockReturnValue(of({ ...job, title: 'Renamed' }));
      void fixture.componentInstance.save({ title: 'Renamed' });
      stale.next(job);
      expect(fixture.componentInstance.job()?.title).toBe('Renamed');
    });

    it('follows a finished job again once a save restarts it', () => {
      agentJobService.getAgentJob.mockReturnValue(of({ ...job, status: 'complete' }));
      fixture.detectChanges();
      agentJobService.getAgentJob.mockClear();
      vi.advanceTimersByTime(5000);
      expect(agentJobService.getAgentJob).not.toHaveBeenCalled();

      agentJobService.updateAgentJob.mockReturnValue(of(job));
      void fixture.componentInstance.save({ schedule_input: 'Every day at 9am' });
      vi.advanceTimersByTime(5000);
      expect(agentJobService.getAgentJob).toHaveBeenCalledTimes(1);
    });
  });

  it('explains a recurring job the scheduler paused, and not a plain pause', () => {
    agentJobService.getAgentJob.mockReturnValue(
      of({
        ...job,
        status: 'paused',
        last_error: 'failed to compute next_run_at: invalid cron schedule',
      }),
    );
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    expect(host.textContent).toContain('Status: Paused: schedule error');
    expect(host.textContent).toContain("Paused: couldn't schedule the next run. invalid cron schedule");

    fixture.destroy();
    fixture = TestBed.createComponent(JobDetailPageComponent);
    agentJobService.getAgentJob.mockReturnValue(of({ ...job, status: 'paused', last_error: null }));
    fixture.detectChanges();
    const plain = fixture.nativeElement as HTMLElement;
    expect(plain.textContent).toContain('Status: Paused');
    expect(plain.textContent).not.toContain("couldn't schedule");
  });

  it('keeps the status current past a failed check, and waits for a slow one', () => {
    vi.useFakeTimers();
    try {
      fixture.detectChanges();
      agentJobService.getAgentJob.mockClear();
      const slow = new Subject<AgentJob>();
      agentJobService.getAgentJob
        .mockReturnValueOnce(throwError(() => new Error('offline')))
        .mockReturnValueOnce(slow)
        .mockReturnValue(of({ ...job, status: 'complete' }));

      vi.advanceTimersByTime(20_000);
      expect(agentJobService.getAgentJob).toHaveBeenCalledTimes(2);
      slow.next({ ...job, run_count: 3 });
      slow.complete();
      expect(fixture.componentInstance.job()?.run_count).toBe(3);

      vi.advanceTimersByTime(20_000);
      expect(fixture.componentInstance.job()?.status).toBe('complete');
      expect(agentJobService.getAgentJob).toHaveBeenCalledTimes(3);
    } finally {
      vi.useRealTimers();
    }
  });

  it('opens the associated chat after a successful run-now trigger', () => {
    agentJobService.runNow.mockReturnValue(of({ status: 'triggered' }));
    fixture.detectChanges();

    fixture.componentInstance.runNow();

    expect(agentJobService.runNow).toHaveBeenCalledWith('job-1');
    expect(chatService.setLastChatId).toHaveBeenCalledWith('chat-1');
    expect(router.navigate).toHaveBeenCalledWith(['/chat']);
  });

  it('renders every attached and available skill, and hides ineligible actions', () => {
    fixture.detectChanges();
    const component = fixture.componentInstance;
    component.attachedRituals.set([ritual]);
    component.ritualOptions.set([{ ...ritual, id: 'ritual-2', name: 'Weekly review' }]);
    component.job.set({ ...job, chat_id: null, status: 'complete' });
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Daily brief');
    expect(host.textContent).toContain('+ Weekly review');
    expect(host.textContent).not.toContain('No attached skills.');
    expect(host.textContent).not.toContain('Open thread');
    expect(host.textContent).not.toContain('Run now');
    expect(host.textContent).not.toContain('Pause');
    expect(host.textContent).not.toContain('Resume');
  });

  it('renders create mode without edit-only sections or actions', () => {
    route.snapshot.paramMap.get.mockReturnValue('new');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.textContent).toContain('Create job');
    expect(host.textContent).not.toContain('Status:');
    expect(host.textContent).not.toContain('Attached skills');
    expect(host.textContent).not.toContain('Run now');
    expect(host.querySelector('app-job-form')).not.toBeNull();
    expect(host.querySelector('app-job-run-history')).toBeNull();
  });

  it('sends turn settings on create only when the form sets them', () => {
    route.snapshot.paramMap.get.mockReturnValue('new');
    agentJobService.createAgentJob.mockReturnValue(of(job));
    fixture.detectChanges();
    const base = { prompt: 'Summarize', schedule_input: 'every day at 9am', timezone: 'UTC' };

    fixture.componentInstance.save({ ...base, reasoning_effort: 'high', agent_loop: 'advanced' });
    expect(agentJobService.createAgentJob).toHaveBeenLastCalledWith(
      expect.objectContaining({ reasoning_effort: 'high', agent_loop: 'advanced' }),
    );

    fixture.componentInstance.save({ ...base, reasoning_effort: '', agent_loop: '' });
    const request = agentJobService.createAgentJob.mock.lastCall![0];
    expect(request).not.toHaveProperty('reasoning_effort');
    expect(request).not.toHaveProperty('agent_loop');
  });

  describe('create-mode timezone default', () => {
    const formTimezone = (): string => (fixture.nativeElement.querySelector('input[name="timezone"]') as HTMLInputElement).value;

    const mockBrowserTimezone = (timeZone: string | undefined): void => {
      vi.spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions').mockReturnValue({
        timeZone,
      } as unknown as Intl.ResolvedDateTimeFormatOptions);
    };

    beforeEach(() => {
      route.snapshot.paramMap.get.mockReturnValue('new');
    });

    afterEach(() => {
      vi.restoreAllMocks();
    });

    it("defaults to the user's saved timezone", async () => {
      authService.getUserProfile.mockReturnValue(of({ id: 'user-1', timezone: 'Asia/Tokyo' }));
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.componentInstance.job()?.timezone).toBe('Asia/Tokyo');
      expect(formTimezone()).toBe('Asia/Tokyo');
    });

    it('falls back to the browser timezone when none is saved', async () => {
      mockBrowserTimezone('Europe/Berlin');
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.componentInstance.job()?.timezone).toBe('Europe/Berlin');
      expect(formTimezone()).toBe('Europe/Berlin');
    });

    it('falls back to the browser timezone when the profile cannot be loaded', async () => {
      mockBrowserTimezone('Europe/Berlin');
      authService.getUserProfile.mockReturnValue(throwError(() => new Error('offline')));
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.componentInstance.job()?.timezone).toBe('Europe/Berlin');
    });

    it('falls back to UTC when neither is available', async () => {
      mockBrowserTimezone(undefined);
      fixture.detectChanges();
      await fixture.whenStable();
      fixture.detectChanges();

      expect(fixture.componentInstance.job()?.timezone).toBe('UTC');
      expect(formTimezone()).toBe('UTC');
    });
  });

  describe('job parameters (ADR 0x044)', () => {
    const paramJob: AgentJob = {
      ...job,
      prompt: 'News on {{topics}}',
      status: 'needs_values',
      parameters: [{ name: 'topics', label: 'Topics', type: 'list', format: 'bullets' }],
      parameter_values: {},
      missing_parameters: ['topics'],
    };

    beforeEach(() => {
      agentJobService.getAgentJob.mockReturnValue(of(paramJob));
    });

    it('shows the needs-setup notice and hides Run now and Resume', () => {
      fixture.detectChanges();
      const host = fixture.nativeElement as HTMLElement;
      expect(host.textContent).toContain('Needs setup: Topics has no value');
      expect(host.textContent).not.toContain('Run now');
      expect(host.textContent).not.toContain('Resume');
      expect(host.querySelector('app-job-parameters')).not.toBeNull();
    });

    it('warns before saving with missing values and saves only when confirmed', async () => {
      agentJobService.updateAgentJob.mockReturnValue(of(paramJob));
      fixture.detectChanges();
      const payload = {
        prompt: paramJob.prompt,
        schedule_input: paramJob.schedule_input,
        parameters: paramJob.parameters,
        parameter_values: {},
      };

      confirmation.confirm.mockResolvedValue(false);
      await fixture.componentInstance.save(payload);
      expect(confirmation.confirm).toHaveBeenLastCalledWith(
        expect.objectContaining({
          title: 'Some parameters have no value',
          confirmText: 'Save anyway',
          cancelText: 'Back to editing',
        }),
      );
      expect(agentJobService.updateAgentJob).not.toHaveBeenCalled();

      confirmation.confirm.mockResolvedValue(true);
      await fixture.componentInstance.save(payload);
      expect(agentJobService.updateAgentJob).toHaveBeenCalledWith('job-1', expect.objectContaining({ parameters: paramJob.parameters }));
    });

    it('saves without asking when every parameter has a value', async () => {
      agentJobService.updateAgentJob.mockReturnValue(of(paramJob));
      fixture.detectChanges();
      await fixture.componentInstance.save({
        prompt: paramJob.prompt,
        parameters: paramJob.parameters,
        parameter_values: { topics: ['AI'] },
      });
      expect(confirmation.confirm).not.toHaveBeenCalled();
      expect(agentJobService.updateAgentJob).toHaveBeenCalled();
    });

    it('asks before leaving a job that needs values', async () => {
      fixture.detectChanges();
      confirmation.confirm.mockResolvedValue(false);
      await expect(fixture.componentInstance.confirmLeave()).resolves.toBe(false);
      expect(confirmation.confirm).toHaveBeenCalledWith(
        expect.objectContaining({
          title: 'This job needs setup',
          cancelText: 'Stay and fill them in',
        }),
      );
    });

    it('lets the user leave a complete job with no edits without asking', async () => {
      agentJobService.getAgentJob.mockReturnValue(of(job));
      fixture.detectChanges();
      await expect(fixture.componentInstance.confirmLeave()).resolves.toBe(true);
      expect(confirmation.confirm).not.toHaveBeenCalled();
    });

    it('asks before discarding unsaved edits', async () => {
      agentJobService.getAgentJob.mockReturnValue(of(job));
      fixture.detectChanges();
      const form = fixture.debugElement.query(By.directive(JobFormComponent)).componentInstance as JobFormComponent;
      form.prompt.set('Something else');
      fixture.detectChanges();
      confirmation.confirm.mockResolvedValue(true);
      await expect(fixture.componentInstance.confirmLeave()).resolves.toBe(true);
      expect(confirmation.confirm).toHaveBeenCalledWith(expect.objectContaining({ title: 'Discard unsaved changes?' }));
    });
  });
});

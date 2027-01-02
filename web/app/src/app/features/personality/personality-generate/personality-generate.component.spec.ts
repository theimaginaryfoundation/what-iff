import { HttpErrorResponse } from '@angular/common/http';
import { NO_ERRORS_SCHEMA, provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, Subject, throwError } from 'rxjs';

import { PersonalityGenFlow } from '../../../core/models/personality-gen-flow.model';
import { ChatService } from '../../../core/services/chat.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { GeneratePersonalityModalService } from '../../../core/services/generate-personality-modal.service';
import { ImageGalleryService } from '../../../core/services/image-gallery.service';
import { PersonalityGenFlowService } from '../../../core/services/personality-gen-flow.service';
import { PersonalityMediaJobService } from '../../../core/services/personality-media-job.service';
import { ProviderKeysService } from '../../../core/services/provider-keys.service';
import { ProfileSettingsModalService } from '../../profile-settings/profile-settings-modal.service';
import { PersonalityGenerateComponent } from './personality-generate.component';

describe('PersonalityGenerateComponent with a drafted personality', () => {
  const draft = {
    id: 'flow-1',
    status: 'generated',
    current_step: 3,
    answers: { general_description: 'helpful fox' },
    generated_prompt: 'You are Rowan.',
    generated_about_me: 'I am Rowan.',
    generated_names: ['Rowan', 'Vesper'],
    image_style: 'auto',
  } as unknown as PersonalityGenFlow;

  let genFlow: Record<
    'getOrCreateFlow' | 'getFlow' | 'getActiveGenerationJob' | 'regenerateFlow' | 'updateFlow' | 'completeFlow' | 'acceptFlow',
    ReturnType<typeof vi.fn>
  >;
  const alert = vi.fn();
  let mediaJobs: Record<'startFlowPortrait' | 'pollUntilTerminal', ReturnType<typeof vi.fn>>;

  beforeEach(() => {
    genFlow = {
      getOrCreateFlow: vi.fn(() => of(draft)),
      getFlow: vi.fn(() => of({ ...draft, generated_names: ['Juniper'] })),
      getActiveGenerationJob: vi.fn(() => of(null)),
      regenerateFlow: vi.fn(() => of({ job_id: 'gen-1', job_type: 'personality_generation' })),
      // Saving answers clears a generated draft.
      updateFlow: vi.fn((_id: string, req: object) => of({ ...draft, ...req, status: 'in_progress', generated_prompt: '' })),
      completeFlow: vi.fn(() => of({ job_id: 'gen-1', job_type: 'personality_generation' })),
      acceptFlow: vi.fn(),
    };
    mediaJobs = {
      startFlowPortrait: vi.fn(() => of({ job_id: 'portrait-1', job_type: 'personality_portrait' })),
      pollUntilTerminal: vi.fn((id: string) => of({ id, status: 'complete', result_id: 'image-1' })),
    };
    TestBed.configureTestingModule({
      imports: [PersonalityGenerateComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: PersonalityGenFlowService, useValue: genFlow },
        { provide: PersonalityMediaJobService, useValue: mediaJobs },
        { provide: GeneratePersonalityModalService, useValue: { hide: vi.fn(), notifyPersonalityCreated: vi.fn() } },
        { provide: ImageGalleryService, useValue: {} },
        { provide: ConfirmationService, useValue: { alert } },
        { provide: ChatService, useValue: {} },
        { provide: ProviderKeysService, useValue: { accountsSupplyKeys: () => false } },
        { provide: ProfileSettingsModalService, useValue: { open: vi.fn() } },
      ],
    }).overrideComponent(PersonalityGenerateComponent, { set: { template: '', imports: [], schemas: [NO_ERRORS_SCHEMA] } });
  });

  function open(): PersonalityGenerateComponent {
    const fixture: ComponentFixture<PersonalityGenerateComponent> = TestBed.createComponent(PersonalityGenerateComponent);
    fixture.detectChanges();
    return fixture.componentInstance;
  }

  it('starts the portrait when no generation is running', () => {
    const wizard = open();

    expect(mediaJobs.startFlowPortrait).toHaveBeenCalledWith('flow-1');
    expect(wizard.coverImageId()).toBe('image-1');
  });

  it('follows a regeneration that is still running when the page is reopened', () => {
    const run = new Subject<{ id: string; status: string }>();
    genFlow.getActiveGenerationJob.mockReturnValue(of({ job_id: 'gen-1', job_type: 'personality_generation' }));
    mediaJobs.pollUntilTerminal.mockImplementation((id: string) =>
      id === 'gen-1' ? run : of({ id, status: 'complete', result_id: 'image-1' }),
    );

    const wizard = open();
    expect(wizard.isGenerating()).toBe(true);
    expect(mediaJobs.startFlowPortrait).not.toHaveBeenCalled();

    run.next({ id: 'gen-1', status: 'complete' });
    expect(wizard.isGenerating()).toBe(false);
    expect(wizard.selectedName()).toBe('Juniper');
    expect(mediaJobs.startFlowPortrait).toHaveBeenCalledTimes(1);
  });

  it('keeps the draft, the chosen name and the portrait when a regeneration fails', () => {
    const wizard = open();
    wizard.selectedNameIndex.set(1);
    mediaJobs.pollUntilTerminal.mockReturnValue(of({ id: 'gen-1', status: 'failed', error: 'model error' }));

    wizard.regenerate();

    expect(wizard.isGenerating()).toBe(false);
    expect(wizard.errorMessage()).toBe('model error');
    expect(wizard.isReviewScreen()).toBe(true);
    expect(wizard.selectedName()).toBe('Vesper');
    expect(wizard.coverImageId()).toBe('image-1');
  });

  it('does not offer a key under a later message that is not about keys', () => {
    TestBed.overrideProvider(ProviderKeysService, { useValue: { accountsSupplyKeys: () => true } });
    genFlow.getActiveGenerationJob.mockReturnValue(of({ job_id: 'gen-1', job_type: 'personality_generation' }));
    mediaJobs.pollUntilTerminal.mockReturnValue(of({ id: 'gen-1', status: 'failed', error_code: 'provider_not_configured' }));
    const wizard = open();
    expect(wizard.errorNeedsKey()).toBe(true);

    wizard.setAnswer('general_description', '');
    wizard.finishAndGenerate();

    expect(wizard.errorMessage()).toContain('at least one field');
    expect(wizard.errorNeedsKey()).toBe(false);
  });

  it('does not take a running image job for the regeneration', () => {
    const wizard = open();
    mediaJobs.startFlowPortrait.mockClear();
    genFlow.regenerateFlow.mockReturnValue(
      throwError(() => ({ status: 409, error: { active: { job_id: 'portrait-9', job_type: 'personality_portrait' } } })),
    );

    wizard.regenerate();

    expect(wizard.isGenerating()).toBe(false);
    expect(wizard.errorMessage()).toContain('is still running');
    expect(mediaJobs.pollUntilTerminal).not.toHaveBeenCalledWith('portrait-9');
    expect(mediaJobs.startFlowPortrait).not.toHaveBeenCalled();
  });

  it('does not go back to a draft the server cleared when Generate is refused', () => {
    const wizard = open();
    genFlow.completeFlow.mockReturnValue(
      throwError(() => ({ status: 409, error: { active: { job_id: 'portrait-9', job_type: 'personality_portrait' } } })),
    );
    wizard.goBackToEdit();
    wizard.setAnswer('general_description', 'grumpy fox');
    wizard.finishAndGenerate();
    expect(wizard.errorMessage()).toContain('is still running');

    wizard.setAnswer('general_description', 'helpful fox');
    wizard.finishAndGenerate();

    expect(wizard.isReviewScreen()).toBe(false);
    expect(genFlow.completeFlow).toHaveBeenCalledTimes(2);
  });

  it('says why the server refused to accept the draft', () => {
    const message = 'This draft was already accepted, and its personality has been deleted';
    genFlow.acceptFlow.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 409, error: { message } })));
    const wizard = open();

    wizard.accept();

    expect(alert).toHaveBeenCalledWith(expect.objectContaining({ message }));
    expect(wizard.isAccepting()).toBe(false);
  });

  describe('when the portrait is refused because another job is running', () => {
    function refuseWith(active: object): void {
      mediaJobs.startFlowPortrait.mockReturnValueOnce(throwError(() => ({ status: 409, error: { active } })));
    }

    it("follows this draft's own portrait", () => {
      refuseWith({ job_id: 'portrait-9', job_type: 'personality_portrait', flow_id: 'flow-1' });

      const wizard = open();

      expect(mediaJobs.pollUntilTerminal).toHaveBeenCalledWith('portrait-9');
      expect(wizard.coverImageId()).toBe('image-1');
    });

    it.each([
      { job_id: 'grid-1', job_type: 'expression_grid', personality_id: 'personality-1' },
      { job_id: 'portrait-9', job_type: 'personality_portrait', flow_id: 'flow-2' },
    ])("does not use another job's result as the portrait ($job_type)", active => {
      refuseWith(active);

      const wizard = open();

      expect(mediaJobs.pollUntilTerminal).not.toHaveBeenCalled();
      expect(wizard.coverImageId()).toBeNull();
      expect(wizard.portraitGenerating()).toBe(false);
    });

    it('follows a regeneration of this draft that the lookup missed', () => {
      genFlow.getActiveGenerationJob.mockReturnValue(throwError(() => ({ status: 500 })));
      refuseWith({ job_id: 'gen-1', job_type: 'personality_generation', flow_id: 'flow-1' });

      const wizard = open();

      expect(wizard.selectedName()).toBe('Juniper');
      expect(mediaJobs.startFlowPortrait).toHaveBeenCalledTimes(2);
      expect(wizard.coverImageId()).toBe('image-1');
    });
  });
});

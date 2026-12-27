import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse, provideHttpClient, withXhr } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { of, throwError } from 'rxjs';
import { Router } from '@angular/router';

import { Personality } from '../../../core/models/personality.model';
import { PersonalityService } from '../../../core/services/personality.service';
import { ImageGalleryService } from '../../../core/services/image-gallery.service';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { FileAttachmentService } from '../../../core/services/file-attachment.service';
import { PersonalityEditModalComponent } from './personality-edit-modal.component';
import { TEXT_LIMIT_HARD_MAX, TEXT_LIMIT_WARNING_THRESHOLD } from '../../../core/constants/text-limits.constants';

describe('PersonalityEditModalComponent', () => {
  let fixture: ComponentFixture<PersonalityEditModalComponent>;
  let component: PersonalityEditModalComponent;
  let personalityService: Pick<MockedObject<PersonalityService>, 'updatePersonality' | 'deletePersonality'>;
  let router: Pick<MockedObject<Router>, 'navigate'>;
  let confirmDiscardResult = true;
  let confirmDiscardCalls = 0;

  const personality: Personality = {
    id: 'p-1',
    name: 'Vera',
    system_prompt: 'Prompt',
    scratchpad: 'Scratchpad',
    auto_pin_memories: false,
    expressions_enabled: true,
    image_style: 'auto',
    cover_image_id: null,
    cover_image_url: null,
    accent_color: '#C2572A',
    thumbnail_circle: { cx: 0.5, cy: 0.42, r: 0.34 },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    stats: { chat_count: 0, last_used_at: null },
  };

  beforeEach(async () => {
    personalityService = {
      updatePersonality: vi.fn().mockName('PersonalityService.updatePersonality'),
      deletePersonality: vi.fn().mockName('PersonalityService.deletePersonality'),
    } as unknown as Pick<MockedObject<PersonalityService>, 'updatePersonality' | 'deletePersonality'>;
    personalityService.updatePersonality.mockReturnValue(of(personality));
    personalityService.deletePersonality.mockReturnValue(of(void 0));
    router = {
      navigate: vi.fn().mockName('Router.navigate'),
    } as unknown as Pick<MockedObject<Router>, 'navigate'>;

    await TestBed.configureTestingModule({
      imports: [PersonalityEditModalComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        // The background model section asks the API on open; no request leaves the test.
        provideHttpClientTesting(),
        { provide: PersonalityService, useValue: personalityService },
        {
          provide: ImageGalleryService,
          useValue: {
            listImages: () => of({ results: [], total_count: 0, page: 1, page_size: 40 }),
            getImageUrl: () => '/img',
          },
        },
        {
          provide: FileAttachmentService,
          useValue: {
            listFileAttachments: () => of({ results: [], total_count: 0, page: 1, page_size: 40 }),
            uploadPersonalityFileAttachment: () => of(null),
            deleteFileAttachment: () => of(void 0),
          },
        },
        {
          provide: ConfirmationService,
          useValue: {
            confirm: async () => true,
            alert: async () => undefined,
            confirmDiscardChanges: async () => {
              confirmDiscardCalls += 1;
              return confirmDiscardResult;
            },
          },
        },
        { provide: Router, useValue: router },
      ],
    }).compileComponents();

    confirmDiscardResult = true;
    confirmDiscardCalls = 0;

    fixture = TestBed.createComponent(PersonalityEditModalComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('open', true);
    fixture.componentRef.setInput('personality', personality);
    fixture.detectChanges();
  });

  it('hydrates draft state when opened', () => {
    expect(component.draft()?.name).toBe('Vera');
    expect(component.draft()?.accent_color).toBe('#C2572A');
    expect(component.draft()?.thumbnail_circle?.r).toBeCloseTo(0.34, 5);
  });

  it('offers an icon-only expand action', () => {
    const expandButton = fixture.nativeElement.querySelector('[aria-label="Expand editor"]') as HTMLButtonElement;

    expect(expandButton).toBeTruthy();
    expect(expandButton.textContent?.trim()).toBe('');
  });

  it('emits an expand request without discarding an in-progress draft', () => {
    vi.spyOn(component.expandRequested, 'emit').mockReturnValue(undefined);
    component.setDraftField('name', 'Unsaved Vera');

    component.requestExpand();

    expect(confirmDiscardCalls).toBe(0);
    expect(component.expandRequested.emit).toHaveBeenCalled();
    expect(component.draft()?.name).toBe('Unsaved Vera');
  });

  it('emits dismissed on cancel', () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    component.cancel();
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  it('is not dirty when freshly hydrated and dirty after an edit', () => {
    expect(component.isDirty()).toBe(false);
    component.setDraftField('name', 'Vera 2');
    expect(component.isDirty()).toBe(true);
  });

  it('closes immediately on the close button even when dirty', async () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    component.setDraftField('name', 'Vera 2');

    component.onModalDismiss('close-button');
    await Promise.resolve();

    expect(confirmDiscardCalls).toBe(0);
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  it('closes a clean form on backdrop dismiss without confirming', async () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);

    component.onModalDismiss('backdrop');
    await Promise.resolve();

    expect(confirmDiscardCalls).toBe(0);
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  it('confirms before discarding a dirty form on backdrop/escape', async () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    component.setDraftField('system_prompt', 'Changed prompt');

    confirmDiscardResult = false;
    component.onModalDismiss('escape');
    await Promise.resolve();
    await Promise.resolve();
    expect(confirmDiscardCalls).toBe(1);
    expect(component.dismissed.emit).not.toHaveBeenCalled();

    confirmDiscardResult = true;
    component.onModalDismiss('backdrop');
    await Promise.resolve();
    await Promise.resolve();
    expect(confirmDiscardCalls).toBe(2);
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  it('manage expressions navigates without confirming when the form is clean', async () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);

    await component.manageExpressions();

    expect(confirmDiscardCalls).toBe(0);
    expect(component.dismissed.emit).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalled();
  });

  it('manage expressions confirms before discarding a dirty form and stays put when declined', async () => {
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    component.setDraftField('name', 'Vera 2');

    confirmDiscardResult = false;
    await component.manageExpressions();
    expect(confirmDiscardCalls).toBe(1);
    expect(component.dismissed.emit).not.toHaveBeenCalled();
    expect(router.navigate).not.toHaveBeenCalled();

    confirmDiscardResult = true;
    await component.manageExpressions();
    expect(confirmDiscardCalls).toBe(2);
    expect(component.dismissed.emit).toHaveBeenCalled();
    expect(router.navigate).toHaveBeenCalled();
  });

  it('stays open and says why when a save is refused', () => {
    const dismissed = vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    personalityService.updatePersonality.mockReturnValueOnce(
      throwError(() => new HttpErrorResponse({ status: 400, error: { code: 'BAD_REQUEST', message: 'That name is taken.' } })),
    );
    component.setDraftField('name', 'Vera again');
    component.save();
    fixture.detectChanges();
    expect(dismissed).not.toHaveBeenCalled();
    expect(component.draft()?.name).toBe('Vera again');
    expect(document.body.querySelector('[role="alert"]')?.textContent).toContain('That name is taken.');

    component.save();
    fixture.detectChanges();
    expect(document.body.querySelector('[role="alert"]')).toBeNull();
    expect(dismissed).toHaveBeenCalled();
  });

  it('saves updates and emits saved + dismissed', () => {
    vi.spyOn(component.saved, 'emit').mockReturnValue(undefined);
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    component.setDraftField('accent_color', '#7A5AF8');
    component.setDraftField('auto_pin_memories', true);
    component.save();

    expect(personalityService.updatePersonality).toHaveBeenCalled();
    const request = vi.mocked(personalityService.updatePersonality).mock.lastCall![1];
    expect(request.auto_pin_memories).toBe(true);
    expect(request.image_style).toBe('auto');
    expect(request.expressions_enabled).toBe(true);
    expect(component.saved.emit).toHaveBeenCalled();
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  it('sends the prompt and scratchpad only when they were edited', () => {
    component.setDraftField('auto_pin_memories', true);
    component.save();
    const toggled = vi.mocked(personalityService.updatePersonality).mock.lastCall![1];
    expect('system_prompt' in toggled).toBe(false);
    expect('scratchpad' in toggled).toBe(false);

    component.setDraftField('system_prompt', ' New prompt ');
    component.setDraftField('scratchpad', '');
    component.save();
    const edited = vi.mocked(personalityService.updatePersonality).mock.lastCall![1];
    expect(edited.system_prompt).toBe('New prompt');
    expect(edited.scratchpad).toBe('');
  });

  it('keeps the advanced scratchpad section open while typing', () => {
    component.scratchpadAdvancedOpen.set(true);
    component.setDraftField('scratchpad_update_prompt', 'Keep it short');
    fixture.detectChanges();
    expect(component.scratchpadAdvancedOpen()).toBe(true);
  });

  it('sends only the turn settings that changed, so an unrecognised stored value is kept', () => {
    fixture.componentRef.setInput('personality', { ...personality, id: 'p-unknown', reasoning_effort: 'xhigh' as never, agent_loop: null });
    fixture.detectChanges();
    component.setDraftField('name', 'Vera II');
    component.save();
    const renamed = vi.mocked(personalityService.updatePersonality).mock.lastCall![1];
    expect('reasoning_effort' in renamed).toBe(false);
    expect('agent_loop' in renamed).toBe(false);

    component.setDraftField('agent_loop', 'advanced');
    component.save();
    const changed = vi.mocked(personalityService.updatePersonality).mock.lastCall![1];
    expect(changed.agent_loop).toBe('advanced');
    expect('reasoning_effort' in changed).toBe(false);
  });

  it('has the voice section, and keeps the draft when the voice is saved on its own', () => {
    expect(fixture.nativeElement.querySelector('[data-testid="personality-voice"]')).toBeTruthy();
    vi.spyOn(component.voiceChanged, 'emit').mockReturnValue(undefined);
    component.setDraftField('name', 'Unsaved Vera');
    const voice = { model_id: 'tts', voice: 'Kore' } as unknown as Personality['voice'];

    component.onVoiceChanged({ ...personality, voice });

    expect(component.voiced()?.voice).toEqual(voice);
    expect(component.voiceChanged.emit).toHaveBeenCalledWith({ ...personality, voice });
    expect(component.draft()?.name).toBe('Unsaved Vera');
  });

  it('routes view memories action to memories list', () => {
    component.viewMemories();
    expect(router.navigate).toHaveBeenCalledWith(['/memories'], {
      queryParams: { personality_id: 'p-1' },
    });
  });

  it('deletes personality after confirmation and emits deleted + dismissed', async () => {
    vi.spyOn(component.deleted, 'emit').mockReturnValue(undefined);
    vi.spyOn(component.dismissed, 'emit').mockReturnValue(undefined);
    await component.confirmDelete();
    expect(personalityService.deletePersonality).toHaveBeenCalledWith('p-1');
    expect(component.deleted.emit).toHaveBeenCalledWith('p-1');
    expect(component.dismissed.emit).toHaveBeenCalled();
  });

  describe('portrait picker', () => {
    const images = Array.from({ length: 45 }, (_, i) => ({ id: `img-${i}`, name: `Image ${i}` }));
    const button = (label: string) =>
      Array.from<HTMLButtonElement>(fixture.nativeElement.querySelectorAll('button')).find(b => b.textContent?.trim() === label);
    const page = (n: number) => of({ results: images.slice((n - 1) * 40, n * 40), total_count: images.length, page: n } as any);

    it('loads older images on request, until there are none left', () => {
      vi.spyOn(TestBed.inject(ImageGalleryService), 'listImages').mockImplementation((n = 1) => page(n));
      component.loadGallery();
      fixture.detectChanges();
      expect(component.picker.images()).toHaveLength(40);

      button('Load more')!.click();
      fixture.detectChanges();
      expect(component.picker.images().map(i => i.id)).toEqual(images.map(i => i.id));
      expect(button('Load more')).toBeUndefined();
    });

    it('shows an image that shifted onto the next page once', () => {
      vi.spyOn(TestBed.inject(ImageGalleryService), 'listImages').mockImplementation((n = 1) =>
        n === 1 ? page(1) : of({ results: images.slice(39), total_count: 46, page: 2 } as any),
      );
      component.loadGallery();
      component.picker.loadMore();
      expect(component.picker.images().map(i => i.id)).toEqual(images.map(i => i.id));
    });

    it('keeps the images shown when a page fails, and retries that page', () => {
      const listImages = vi.spyOn(TestBed.inject(ImageGalleryService), 'listImages').mockImplementation((n = 1) => page(n));
      component.loadGallery();
      listImages.mockReturnValueOnce(throwError(() => new Error('offline')));
      component.picker.loadMore();
      fixture.detectChanges();
      expect(component.picker.images()).toHaveLength(40);
      expect(fixture.nativeElement.textContent).toContain('Could not load your gallery images.');

      button('Try again')!.click();
      expect(listImages).toHaveBeenLastCalledWith(2, 40, undefined);
      expect(component.picker.images()).toHaveLength(45);
    });
  });

  it('blocks save when system prompt exceeds hard limit', () => {
    component.setDraftField('system_prompt', 'x'.repeat(TEXT_LIMIT_HARD_MAX + 1));
    component.save();

    expect(personalityService.updatePersonality).not.toHaveBeenCalled();
    expect(component.systemPromptOverLimit()).toBe(true);
  });

  it('shows warning modal for near-limit prompt and saves after confirmation', () => {
    component.setDraftField('system_prompt', 'x'.repeat(TEXT_LIMIT_WARNING_THRESHOLD));
    component.save();

    expect(component.systemPromptWarningOpen()).toBe(true);
    expect(personalityService.updatePersonality).not.toHaveBeenCalled();

    component.confirmWarningAndSave();
    expect(personalityService.updatePersonality).toHaveBeenCalled();
  });
});

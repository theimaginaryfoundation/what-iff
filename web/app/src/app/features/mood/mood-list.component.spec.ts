import type { MockedObject } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';
import { provideRouter, convertToParamMap } from '@angular/router';
import { Subject, of, throwError } from 'rxjs';

import { MoodListComponent } from './mood-list.component';
import { MoodService } from '../../core/services/mood.service';
import { PersonalityService } from '../../core/services/personality.service';
import { RitualService } from '../../core/services/ritual.service';
import { ImageGalleryService } from '../../core/services/image-gallery.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { ModeViewService } from '../../core/services/mode-view.service';
import { ModelService } from '../../core/services/model.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { ActivatedRoute, Router } from '@angular/router';

describe('MoodListComponent', () => {
  let moodServiceSpy: Pick<
    MockedObject<MoodService>,
    'listMoods' | 'getMood' | 'createMood' | 'updateMood' | 'attachToPersonalities' | 'deleteMood'
  >;

  const modeViewStub = {
    associationFilterMode: signal<'all' | 'personality'>('all'),
    selectedPersonalityIds: signal<string[]>([]),
    createRequestTick: signal(0),
    setSelectedPersonalityIds(ids: readonly string[]) {
      this.selectedPersonalityIds.set([...ids]);
      this.associationFilterMode.set(ids.length > 0 ? 'personality' : 'all');
    },
    selectAllAssociations() {
      this.selectedPersonalityIds.set([]);
      this.associationFilterMode.set('all');
    },
    requestCreateModalOpen() {
      this.createRequestTick.update(value => value + 1);
    },
  };

  beforeEach(async () => {
    moodServiceSpy = {
      listMoods: vi.fn().mockName('MoodService.listMoods'),
      getMood: vi.fn().mockName('MoodService.getMood'),
      createMood: vi.fn().mockName('MoodService.createMood'),
      updateMood: vi.fn().mockName('MoodService.updateMood'),
      attachToPersonalities: vi.fn().mockName('MoodService.attachToPersonalities'),
      deleteMood: vi.fn().mockName('MoodService.deleteMood'),
    } as unknown as Pick<
      MockedObject<MoodService>,
      'listMoods' | 'getMood' | 'createMood' | 'updateMood' | 'attachToPersonalities' | 'deleteMood'
    >;
    moodServiceSpy.listMoods.mockReturnValue(
      of({
        results: [
          {
            id: 'mode-1',
            name: 'Focused',
            description: 'Concise and direct',
            prompt_snippet: '',
            image_ids: [],
            ritual_ids: [],
            personality_ids: ['persona-1'],
            created_at: '',
            updated_at: '',
          },
          {
            id: 'mode-2',
            name: 'Creative',
            description: 'Open-ended style',
            prompt_snippet: '',
            image_ids: [],
            ritual_ids: [],
            personality_ids: ['persona-2'],
            created_at: '',
            updated_at: '',
          },
        ],
        total_count: 2,
        page: 1,
        page_size: 20,
      } as any),
    );
    moodServiceSpy.getMood.mockImplementation((id: string) =>
      of({
        id,
        name: id === 'mode-1' ? 'Focused' : 'Creative',
        description: '',
        prompt_snippet: '',
        image_ids: [],
        ritual_ids: [],
        personality_ids: id === 'mode-1' ? ['persona-1'] : ['persona-2'],
        created_at: '',
        updated_at: '',
      } as any),
    );
    moodServiceSpy.createMood.mockReturnValue(
      of({
        id: 'mode-3',
        name: 'New',
        description: '',
        prompt_snippet: '',
        image_ids: [],
        ritual_ids: [],
        personality_ids: [],
        created_at: '',
        updated_at: '',
      } as any),
    );
    moodServiceSpy.updateMood.mockImplementation((_id: string, req: any) =>
      of({
        id: 'mode-1',
        name: req.name,
        description: req.description,
        prompt_snippet: req.prompt_snippet,
        recommended_model: req.recommended_model,
        image_ids: req.image_ids ?? [],
        ritual_ids: req.ritual_ids ?? [],
        personality_ids: [],
        created_at: '',
        updated_at: '',
      } as any),
    );
    moodServiceSpy.attachToPersonalities.mockReturnValue(of(void 0));
    moodServiceSpy.deleteMood.mockReturnValue(of(void 0));

    await TestBed.configureTestingModule({
      imports: [MoodListComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        { provide: MoodService, useValue: moodServiceSpy },
        {
          provide: PersonalityService,
          useValue: {
            listPersonalities: () =>
              of({
                results: [
                  { id: 'persona-1', name: 'Ada' },
                  { id: 'persona-2', name: 'Vera' },
                ],
              }),
          },
        },
        { provide: RitualService, useValue: { listRituals: () => of({ results: [] }) } },
        { provide: ModelService, useValue: { getModels: () => of([]) } },
        { provide: MCPServerService, useValue: { listMCPServers: () => of({ results: [] }) } },
        { provide: ImageGalleryService, useValue: { getImageUrl: () => '', listImages: () => of({ results: [] }) } },
        { provide: ConfirmationService, useValue: { confirm: async () => true, alert: async () => {} } },
        { provide: ModeViewService, useValue: modeViewStub },
        { provide: ActivatedRoute, useValue: { paramMap: of(convertToParamMap({})) } },
      ],
    }).compileComponents();
  });

  it('renders a help hint next to the page title', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const trigger = (fixture.nativeElement as HTMLElement).querySelector('h1 ui-help-hint button');
    expect(trigger?.getAttribute('aria-label')).toBe('What is a mode?');
  });

  it('filters visible mode cards by selected personalities', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    expect(fixture.componentInstance.vm.visibleMoods().length).toBe(2);

    modeViewStub.setSelectedPersonalityIds(['persona-1']);
    fixture.detectChanges();
    expect(fixture.componentInstance.vm.visibleMoods().length).toBe(1);
    expect(fixture.componentInstance.vm.visibleMoods()[0].name).toBe('Focused');
  });

  describe('loading every mode', () => {
    const mode = (n: number, personaId = 'persona-1') => ({
      id: `mode-${n}`,
      name: `Mode ${n}`,
      description: '',
      prompt_snippet: '',
      image_ids: [],
      ritual_ids: [],
      personality_ids: [personaId],
      created_at: '',
      updated_at: '',
    });
    const text = (fixture: { nativeElement: HTMLElement }) => fixture.nativeElement.textContent ?? '';

    it("finds a personality's mode past the first page", () => {
      const all = [...Array.from({ length: 100 }, (_, i) => mode(i)), mode(100, 'persona-2')];
      moodServiceSpy.listMoods.mockImplementation((page = 1, limit = 20) =>
        of({ results: all.slice((page - 1) * limit, page * limit), total_count: all.length, page }),
      );
      modeViewStub.setSelectedPersonalityIds(['persona-2']);

      const fixture = TestBed.createComponent(MoodListComponent);
      fixture.detectChanges();

      expect(fixture.componentInstance.vm.moods()).toHaveLength(101);
      expect(fixture.componentInstance.vm.visibleMoods().map(m => m.id)).toEqual(['mode-100']);
    });

    it('says a failed load failed, and loads again on retry', () => {
      moodServiceSpy.listMoods.mockReturnValueOnce(throwError(() => new Error('offline')));
      modeViewStub.selectAllAssociations();
      const fixture = TestBed.createComponent(MoodListComponent);
      fixture.detectChanges();
      expect(text(fixture)).toContain('Could not load modes.');
      expect(text(fixture)).not.toContain('match the current filters');

      const retry = Array.from<HTMLButtonElement>(fixture.nativeElement.querySelectorAll('button')).find(
        b => b.textContent?.trim() === 'Try again',
      );
      retry!.click();
      fixture.detectChanges();
      expect(text(fixture)).not.toContain('Could not load modes.');
      expect(fixture.componentInstance.vm.moods()).toHaveLength(2);
    });

    it('drops an older load when a newer one starts', () => {
      const older = new Subject<any>();
      moodServiceSpy.listMoods.mockReturnValueOnce(older);
      const fixture = TestBed.createComponent(MoodListComponent);
      fixture.detectChanges();

      fixture.componentInstance.vm.loadMoods();
      older.next({ results: [mode(9)], total_count: 1, page: 1 });
      expect(fixture.componentInstance.vm.moods().map(m => m.id)).toEqual(['mode-1', 'mode-2']);
    });

    it('loads again when a mode is created while the list is loading', () => {
      const older = new Subject<any>();
      moodServiceSpy.listMoods.mockReturnValueOnce(older);
      const fixture = TestBed.createComponent(MoodListComponent);
      fixture.detectChanges();
      const vm = fixture.componentInstance.vm;
      vm.openCreateModeModal();
      vm.setFormName('New');
      moodServiceSpy.listMoods.mockReturnValueOnce(of({ results: [mode(3), mode(1)], total_count: 2, page: 1 }));
      vm.saveEditMood();
      older.next({ results: [mode(1)], total_count: 1, page: 1 });

      expect(vm.moods().map(m => m.id)).toEqual(['mode-3', 'mode-1']);
    });
  });

  it('opens create modal when sidebar requests create mode', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    expect(fixture.componentInstance.vm.isEditModalOpen()).toBe(false);

    modeViewStub.requestCreateModalOpen();
    fixture.detectChanges();
    expect(fixture.componentInstance.vm.isEditModalOpen()).toBe(true);
    expect(fixture.componentInstance.vm.modalMode()).toBe('create');
  });

  it('removes one personality association from a mode card', async () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const mood = fixture.componentInstance.vm.moods()[0];
    mood.personality_ids = ['persona-1', 'persona-2'];
    await fixture.componentInstance.vm.removePersonalityFromMode(mood as any, 'persona-2', new MouseEvent('click'));
    expect(moodServiceSpy.attachToPersonalities).toHaveBeenCalledWith('mode-1', { personality_ids: ['persona-1'] });
  });

  it('creates a mode and persists selected personality associations', () => {
    moodServiceSpy.attachToPersonalities.mockClear();
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    fixture.componentInstance.vm.openCreateModeModal();
    fixture.componentInstance.vm.formName.set('New mode');
    fixture.componentInstance.vm.formDescription.set('desc');
    fixture.componentInstance.vm.saveEditMood();
    expect(moodServiceSpy.createMood).toHaveBeenCalled();
    expect(moodServiceSpy.attachToPersonalities).not.toHaveBeenCalled();
  });

  it('adds personality association from mode card picker', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const mood = fixture.componentInstance.vm.moods()[0];
    mood.personality_ids = ['persona-1'];
    fixture.componentInstance.vm.addPersonalityToMode(mood as any, 'persona-2', new MouseEvent('click'));
    expect(moodServiceSpy.attachToPersonalities).toHaveBeenCalledWith('mode-1', { personality_ids: ['persona-1', 'persona-2'] });
  });

  it("hydrates, edits and saves a mode's turn settings", () => {
    moodServiceSpy.getMood.mockReturnValue(
      of({
        id: 'mode-1',
        name: 'Focused',
        description: '',
        prompt_snippet: '',
        reasoning_effort: 'low',
        agent_loop: null,
        image_ids: [],
        ritual_ids: [],
        personality_ids: ['persona-1'],
        created_at: '',
        updated_at: '',
      } as any),
    );
    // Saving closes the modal and navigates back to the list.
    vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const vm = fixture.componentInstance.vm;

    vm.openEditMoodModal('mode-1', false);
    expect(vm.modalState().reasoningEffort).toBe('low');
    expect(vm.modalState().agentLoop).toBe('');
    expect(vm.hasUnsavedModeEdits()).toBe(false);

    vm.setFormReasoningEffort('high');
    vm.setFormAgentLoop('advanced');
    expect(vm.hasUnsavedModeEdits()).toBe(true);
    vm.saveEditMood();
    expect(moodServiceSpy.updateMood).toHaveBeenLastCalledWith(
      'mode-1',
      expect.objectContaining({ reasoning_effort: 'high', agent_loop: 'advanced' }),
    );

    vm.openEditMoodModal('mode-1', false);
    vm.setFormReasoningEffort('');
    vm.setFormAgentLoop('not-a-loop');
    expect(vm.formReasoningEffort()).toBe('');
    expect(vm.formAgentLoop()).toBe('');
    vm.saveEditMood();
    // The loop was unset and stays unset, so it is left out (the server keeps an omitted field).
    const cleared = moodServiceSpy.updateMood.mock.lastCall![1];
    expect(cleared.reasoning_effort).toBeNull();
    expect('agent_loop' in cleared).toBe(false);
  });

  describe('when a mode cannot be read', () => {
    const modeA = {
      id: 'mode-1',
      name: 'Mode A',
      description: 'about A',
      prompt_snippet: 'prompt A',
      image_ids: [],
      ritual_ids: ['r-1'],
      personality_ids: [],
      created_at: '',
      updated_at: '',
    } as any;

    function open(id: string) {
      const fixture = TestBed.createComponent(MoodListComponent);
      fixture.detectChanges();
      fixture.componentInstance.vm.openEditMood(id, false);
      fixture.detectChanges();
      return fixture;
    }

    it('shows the error with a retry in place of the form, and saves nothing', () => {
      moodServiceSpy.getMood.mockReturnValueOnce(throwError(() => new Error('down')));
      const fixture = open('mode-1');
      const modal = fixture.nativeElement.querySelector('.mode-modal') as HTMLElement;
      expect(modal.querySelector('.mode-modal__error')?.textContent).toContain('Failed to load');
      expect(modal.querySelector('.mode-modal__name-input')).toBeNull();

      fixture.componentInstance.vm.setFormName('typed back in');
      fixture.componentInstance.vm.saveEditMood();
      expect(moodServiceSpy.updateMood).not.toHaveBeenCalled();

      moodServiceSpy.getMood.mockReturnValueOnce(of(modeA));
      const retry = Array.from(modal.querySelectorAll('button')).find(b => b.textContent?.trim() === 'Try again');
      retry!.click();
      fixture.detectChanges();
      expect(fixture.componentInstance.vm.formPromptSnippet()).toBe('prompt A');
      expect(modal.querySelector('.mode-modal__name-input')).not.toBeNull();
    });

    it('does not show or save the mode opened before it', () => {
      moodServiceSpy.getMood.mockReturnValueOnce(of(modeA));
      const fixture = open('mode-1');
      moodServiceSpy.getMood.mockReturnValueOnce(throwError(() => new Error('down')));
      fixture.componentInstance.vm.openEditMood('mode-2', false);
      expect(fixture.componentInstance.vm.formName()).toBe('');
      fixture.componentInstance.vm.saveEditMood();
      expect(moodServiceSpy.updateMood).not.toHaveBeenCalled();
    });

    it('ignores a late answer for a mode opened before', () => {
      const late = new Subject<any>();
      moodServiceSpy.getMood.mockReturnValueOnce(late);
      const fixture = open('mode-1');
      moodServiceSpy.getMood.mockReturnValueOnce(of({ ...modeA, id: 'mode-2', name: 'Mode B' }));
      fixture.componentInstance.vm.openEditMood('mode-2', false);
      late.next(modeA);
      expect(fixture.componentInstance.vm.formName()).toBe('Mode B');
    });
  });

  it('keeps the form open with a message when a save fails', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const vm = fixture.componentInstance.vm;
    vm.openEditMood('mode-1', false);
    vm.setFormName('Renamed');
    moodServiceSpy.updateMood.mockReturnValueOnce(throwError(() => new Error('down')));
    vm.saveEditMood();
    expect(vm.editError()).toContain('Failed to save');
    expect(vm.editSaving()).toBe(false);
    expect(vm.isEditModalOpen()).toBe(true);
    expect(vm.formName()).toBe('Renamed');
  });

  it('leaves a turn setting it does not recognise out of the save, so it is not cleared', () => {
    moodServiceSpy.getMood.mockReturnValue(
      of({
        id: 'mode-1',
        name: 'Focused',
        description: '',
        prompt_snippet: '',
        reasoning_effort: 'xhigh',
        agent_loop: 'swarm',
        image_ids: [],
        ritual_ids: [],
        personality_ids: [],
        created_at: '',
        updated_at: '',
      } as any),
    );
    vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const vm = fixture.componentInstance.vm;

    vm.openEditMoodModal('mode-1', false);
    vm.formName.set('Renamed');
    vm.saveEditMood();
    const renamed = moodServiceSpy.updateMood.mock.lastCall![1];
    expect(renamed.name).toBe('Renamed');
    expect('reasoning_effort' in renamed).toBe(false);
    expect('agent_loop' in renamed).toBe(false);

    // Changing one of them sends that one only.
    vm.openEditMoodModal('mode-1', false);
    vm.setFormAgentLoop('advanced');
    vm.saveEditMood();
    const changed = moodServiceSpy.updateMood.mock.lastCall![1];
    expect(changed.agent_loop).toBe('advanced');
    expect('reasoning_effort' in changed).toBe(false);
  });

  it('sends turn settings when creating a mode', () => {
    const fixture = TestBed.createComponent(MoodListComponent);
    fixture.detectChanges();
    const vm = fixture.componentInstance.vm;
    vm.openCreateModeModal();
    expect(vm.formReasoningEffort()).toBe('');
    vm.formName.set('Deep work');
    vm.setFormReasoningEffort('medium');
    vm.saveEditMood();
    expect(moodServiceSpy.createMood).toHaveBeenLastCalledWith(expect.objectContaining({ reasoning_effort: 'medium', agent_loop: null }));
  });
});

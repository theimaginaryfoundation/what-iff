import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';

import { Ritual } from '../../../core/models/ritual.model';
import { RitualFormComponent, RitualFormSave } from './ritual-form.component';

describe('RitualFormComponent', () => {
  let fixture: ComponentFixture<RitualFormComponent>;

  const ritual: Ritual = {
    id: 'ritual-1',
    slug: 'source-analysis',
    name: 'Source analysis',
    description: 'Analyze a source',
    content: 'Review the source carefully',
    hotkeys: 'Ctrl+Shift+1',
    personality_id: 'personality-1',
    license: '',
    compatibility: '',
    metadata: {},
    allowed_tools: ['web_search'],
    disable_model_invocation: false,
    user_invocable: true,
    created_at: '2026-08-01T12:00:00Z',
    updated_at: '2026-08-01T12:00:00Z',
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [RitualFormComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting()],
    }).compileComponents();

    fixture = TestBed.createComponent(RitualFormComponent);
  });

  it('creates', () => {
    expect(fixture.componentInstance).toBeTruthy();
  });

  it('renders and removes the error branch', () => {
    fixture.componentRef.setInput('error', 'Could not save skill');
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('Could not save skill');

    fixture.componentRef.setInput('error', null);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
  });

  it('keeps typed text while a save runs, when it is refused, and when option lists arrive late', () => {
    fixture.componentRef.setInput('creating', true);
    fixture.detectChanges();
    const component = fixture.componentInstance;
    component.name.set('New skill');
    component.content.set('Long instructions');
    component.toggleTool('web_search', true);

    fixture.componentRef.setInput('saving', true);
    fixture.detectChanges();
    fixture.componentRef.setInput('saving', false);
    fixture.componentRef.setInput('error', 'That slug is taken');
    fixture.detectChanges();
    fixture.componentRef.setInput('tools', [{ id: 'web_search', label: 'web_search' }]);
    fixture.componentRef.setInput('mcpServers', [{ id: 'mcp-1', label: 'Grafana' }]);
    fixture.componentRef.setInput('personalities', [{ id: 'personality-1', label: 'Ada' }]);
    fixture.detectChanges();

    expect(component.name()).toBe('New skill');
    expect(component.content()).toBe('Long instructions');
    expect(component.allowedTools()).toEqual(['web_search']);
  });

  it('refills the form when a different or updated skill is handed in', () => {
    fixture.componentRef.setInput('ritual', ritual);
    fixture.detectChanges();
    fixture.componentInstance.name.set('Half-typed');
    fixture.componentRef.setInput('ritual', { ...ritual, name: 'Imported name' });
    fixture.detectChanges();
    expect(fixture.componentInstance.name()).toBe('Imported name');
  });

  it('hydrates an existing ritual and renders every personality option', () => {
    fixture.componentRef.setInput('ritual', ritual);
    fixture.componentRef.setInput('personalities', [
      { id: 'personality-1', label: 'Ada' },
      { id: 'personality-2', label: 'Grace' },
    ]);
    fixture.detectChanges();
    const component = fixture.componentInstance;
    const host = fixture.nativeElement as HTMLElement;
    const options = host.querySelectorAll<HTMLOptionElement>('select option');

    expect(component.name()).toBe('Source analysis');
    expect(options.length).toBe(3);
    expect(Array.from(options).map(option => option.text)).toEqual(['Global (every personality)', 'Ada', 'Grace']);
  });

  it('links the name field to a hint explaining the / command', () => {
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    const nameInput = host.querySelector('input[placeholder="e.g., Source Analysis"]') as HTMLInputElement;
    const hint = host.querySelector(`#${nameInput.getAttribute('aria-describedby')}`);
    expect(hint?.textContent).toContain("typing '/' and this name");
  });

  it('names the hotkey field without a label around it, whose clicks would clear the hotkey', () => {
    fixture.componentRef.setInput('ritual', ritual);
    fixture.detectChanges();
    const field = (fixture.nativeElement as HTMLElement).querySelector('app-hotkey-input [role="group"]')!;
    expect(document.getElementById(field.getAttribute('aria-labelledby')!)?.textContent).toBe('Hotkey (optional)');
    expect(field.closest('label')).toBeNull();
  });

  it('toggles save validity and create/edit labels', () => {
    fixture.componentRef.setInput('creating', true);
    fixture.detectChanges();
    const component = fixture.componentInstance;
    const buttons = fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>;
    const saveButton = buttons[buttons.length - 1];

    expect(saveButton.textContent).toContain('Create Skill');
    expect(saveButton.disabled).toBe(true);

    component.name.set('New skill');
    component.description.set('A useful skill');
    component.content.set('Do the useful thing');
    fixture.detectChanges();
    expect(saveButton.disabled).toBe(false);

    fixture.componentRef.setInput('creating', false);
    fixture.detectChanges();
    expect(saveButton.textContent).toContain('Save Changes');
  });

  describe('Agent Skills fields', () => {
    function section(name: string): HTMLElement {
      return (fixture.nativeElement as HTMLElement).querySelector(`[data-section="${name}"]`) as HTMLElement;
    }

    it('derives the slug from the name while creating, until the slug is edited', () => {
      fixture.componentRef.setInput('creating', true);
      fixture.detectChanges();
      const component = fixture.componentInstance;

      component.name.set('PDF Forms!');
      expect(component.slug()).toBe('pdf-forms');

      component.onSlugChange('My-Forms');
      expect(component.slug()).toBe('my-forms');
      component.name.set('Renamed');
      expect(component.slug()).toBe('my-forms');
    });

    it("keeps an existing skill's slug when its name changes", () => {
      fixture.componentRef.setInput('ritual', ritual);
      fixture.detectChanges();
      const component = fixture.componentInstance;
      expect(component.slug()).toBe('source-analysis');
      component.name.set('Source review');
      expect(component.slug()).toBe('source-analysis');
    });

    it('blocks saving on an invalid slug or an over-long description', () => {
      fixture.componentRef.setInput('creating', true);
      fixture.detectChanges();
      const component = fixture.componentInstance;
      component.name.set('Notes');
      component.description.set('Keeps notes');
      component.content.set('Write it down');
      expect(component.canSave()).toBe(true);

      component.onSlugChange('Bad Slug');
      expect(component.slugValid()).toBe(false);
      expect(component.canSave()).toBe(false);

      component.onSlugChange('notes');
      component.description.set('d'.repeat(1025));
      expect(component.descriptionTooLong()).toBe(true);
      expect(component.canSave()).toBe(false);
    });

    it('warns above the advisory body size without blocking', () => {
      fixture.detectChanges();
      const component = fixture.componentInstance;
      component.content.set('x'.repeat(4 * 5001));
      expect(component.bodyOverSoftLimit()).toBe(true);
      expect(component.bodyTooLong()).toBe(false);
      fixture.detectChanges();
      expect((fixture.nativeElement as HTMLElement).textContent).toContain('Long skills cost context');
    });

    it("offers the deployment's tools, checks the allowed ones and lists foreign names", () => {
      fixture.componentRef.setInput('ritual', { ...ritual, allowed_tools: ['web_search', 'Bash(git:*)'] });
      fixture.componentRef.setInput('tools', [
        { id: 'web_search', label: 'web_search' },
        { id: 'fetch_page', label: 'fetch_page' },
      ]);
      fixture.detectChanges();

      const boxes = Array.from(section('tools').querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
      expect(boxes.map(box => box.checked)).toEqual([true, false]);
      expect(section('tools').textContent).toContain('Bash(git:*)');

      boxes[1].checked = true;
      boxes[1].dispatchEvent(new Event('change'));
      expect(fixture.componentInstance.allowedTools()).toEqual(['web_search', 'Bash(git:*)', 'fetch_page']);
    });

    it('sends every skill field on save', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, disable_model_invocation: true, license: 'MIT' });
      fixture.detectChanges();
      const component = fixture.componentInstance;
      let saved: RitualFormSave | undefined;
      component.save.subscribe(value => (saved = value));

      const activation = Array.from(section('activation').querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
      expect(activation.map(box => box.checked)).toEqual([false, true]);
      component.userInvocable.set(false);
      component.compatibility.set('Needs pypdf');
      component.submit();

      expect(saved).toBeDefined();
      expect(saved!.slug).toBe('source-analysis');
      expect(saved!.license).toBe('MIT');
      expect(saved!.compatibility).toBe('Needs pypdf');
      expect(saved!.allowed_tools).toEqual(['web_search']);
      expect(saved!.disable_model_invocation).toBe(true);
      expect(saved!.user_invocable).toBe(false);
      expect(saved!.mcp_server_ids).toBeUndefined();
    });
  });

  describe('connectors (MCP servers)', () => {
    const servers = [
      { id: 'mcp-1', label: 'Grafana' },
      { id: 'mcp-2', label: 'Oura' },
    ];

    function checkboxes(): HTMLInputElement[] {
      return Array.from(
        (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLInputElement>('[data-section="connectors"] input[type="checkbox"]'),
      );
    }

    function lastSave(): { value?: RitualFormSave } {
      const captured: { value?: RitualFormSave } = {};
      fixture.componentInstance.save.subscribe(value => (captured.value = value));
      return captured;
    }

    it('lists connectors and checks the ones already linked to the skill', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, mcp_server_ids: ['mcp-2'] });
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();

      const boxes = checkboxes();
      expect(boxes.length).toBe(2);
      expect(boxes.map(box => box.checked)).toEqual([false, true]);
      expect((fixture.nativeElement as HTMLElement).textContent).toContain('Grafana');
    });

    it('points at the Tools page when there are no connectors', () => {
      fixture.detectChanges();
      expect(checkboxes().length).toBe(0);
      expect((fixture.nativeElement as HTMLElement).textContent).toContain('Add one on the Tools page');
    });

    it('sends the selection on save after toggling', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, mcp_server_ids: ['mcp-2'] });
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();
      const saved = lastSave();

      const boxes = checkboxes();
      boxes[0].checked = true;
      boxes[0].dispatchEvent(new Event('change'));
      boxes[1].checked = false;
      boxes[1].dispatchEvent(new Event('change'));
      fixture.detectChanges();
      expect(fixture.componentInstance.hasUnsavedEdits()).toBe(true);

      fixture.componentInstance.submit();
      expect(saved.value?.mcp_server_ids).toEqual(['mcp-1']);
    });

    it('can clear every connector (sends an empty list)', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, mcp_server_ids: ['mcp-1'] });
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();
      const saved = lastSave();

      fixture.componentInstance.toggleMcp('mcp-1', false);
      fixture.componentInstance.submit();
      expect(saved.value?.mcp_server_ids).toEqual([]);
    });

    it('omits mcp_server_ids when the selection is untouched so Tools-page links are not overwritten', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, mcp_server_ids: ['mcp-1'] });
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();
      const saved = lastSave();

      fixture.componentInstance.name.set('Renamed');
      fixture.componentInstance.submit();
      expect(saved.value?.name).toBe('Renamed');
      expect(saved.value && 'mcp_server_ids' in saved.value).toBe(false);
    });

    it('keeps linked ids that are not in the loaded list when toggling others', () => {
      fixture.componentRef.setInput('ritual', { ...ritual, mcp_server_ids: ['hidden-id'] });
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();
      const saved = lastSave();

      fixture.componentInstance.toggleMcp('mcp-1', true);
      fixture.componentInstance.submit();
      expect(saved.value?.mcp_server_ids).toEqual(['hidden-id', 'mcp-1']);
    });

    it('always sends the selection when creating', () => {
      fixture.componentRef.setInput('creating', true);
      fixture.componentRef.setInput('mcpServers', servers);
      fixture.detectChanges();
      const saved = lastSave();

      const component = fixture.componentInstance;
      component.name.set('New skill');
      component.description.set('A useful skill');
      component.content.set('Do the useful thing');
      component.toggleMcp('mcp-2', true);
      component.submit();
      expect(saved.value?.mcp_server_ids).toEqual(['mcp-2']);
    });
  });
});

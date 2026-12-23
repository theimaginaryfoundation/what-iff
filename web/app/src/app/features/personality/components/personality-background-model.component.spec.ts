import { HttpErrorResponse } from '@angular/common/http';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { Model } from '../../../core/models/model.model';
import { Personality } from '../../../core/models/personality.model';
import { UtilityModels } from '../../../core/models/utility-model.model';
import { ModelService } from '../../../core/services/model.service';
import { UtilityModelsService } from '../../../core/services/utility-models.service';
import { PersonalityBackgroundModelComponent } from './personality-background-model.component';

const MODELS = [
  { id: 'luna', display_name: 'GPT-5.6 Luna', provider: 'openai' },
  { id: 'opus', display_name: 'Claude Opus', provider: 'anthropic' },
] as Model[];

describe('PersonalityBackgroundModelComponent', () => {
  let service: { get: ReturnType<typeof vi.fn>; setPersonalityModel: ReturnType<typeof vi.fn> };
  let fixture: ComponentFixture<PersonalityBackgroundModelComponent>;
  let changed: Personality[];

  async function render(utility: Partial<UtilityModels>, chosen?: string): Promise<HTMLElement> {
    service.get.mockReturnValue(of({ accounts_choose: false, roles: [], ...utility }));
    fixture = TestBed.createComponent(PersonalityBackgroundModelComponent);
    fixture.componentRef.setInput('personality', { id: 'p1', name: 'Aster', background_model_id: chosen } as Personality);
    fixture.componentInstance.changed.subscribe(p => changed.push(p));
    fixture.detectChanges();
    // ngOnInit awaits whether the account may choose, then its models.
    await fixture.whenStable();
    await new Promise(resolve => setTimeout(resolve));
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  const select = (el: HTMLElement) => el.querySelector('select')!;
  const options = (el: HTMLElement) => Array.from(select(el).options).map(o => o.textContent?.trim());

  async function choose(el: HTMLElement, value: string): Promise<void> {
    select(el).value = value;
    select(el).dispatchEvent(new Event('change'));
    await fixture.whenStable();
    fixture.detectChanges();
  }

  beforeEach(() => {
    changed = [];
    service = { get: vi.fn(), setPersonalityModel: vi.fn() };
    TestBed.configureTestingModule({
      imports: [PersonalityBackgroundModelComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: UtilityModelsService, useValue: service },
        { provide: ModelService, useValue: { getModels: () => of(MODELS) } },
      ],
    });
  });

  it('offers every model where accounts bring keys, and only the offered ones elsewhere', async () => {
    expect(options(await render({ accounts_choose: true }))).toEqual(['Default (your settings)', 'GPT-5.6 Luna', 'Claude Opus']);
    expect(options(await render({ offered_model_ids: ['luna'] }))).toEqual(['Default (your settings)', 'GPT-5.6 Luna']);
  });

  it('shows nothing where the account may choose none', async () => {
    expect((await render({})).querySelector('section')).toBeNull();
  });

  it('saves a model, and gives it back', async () => {
    const saved = { id: 'p1', name: 'Aster', background_model_id: 'luna' } as Personality;
    const el = await render({ accounts_choose: true });
    service.setPersonalityModel.mockReturnValue(of(saved));
    await choose(el, 'luna');
    expect(service.setPersonalityModel).toHaveBeenLastCalledWith('p1', 'luna');
    expect(changed).toEqual([saved]);

    fixture.componentRef.setInput('personality', saved);
    fixture.detectChanges();
    await choose(el, '');
    expect(service.setPersonalityModel).toHaveBeenLastCalledWith('p1', null);
  });

  it('says when the chosen model is gone', async () => {
    const el = await render({ offered_model_ids: ['luna'] }, 'opus');
    expect(select(el).selectedOptions[0].textContent?.trim()).toBe('Chosen model is unavailable');
    expect(el.querySelector('[data-testid="personality-background-model-unavailable"]')?.textContent).toContain('your settings are used');
  });

  it('puts the select back and says why when a save fails', async () => {
    const el = await render({ accounts_choose: true }, 'luna');
    service.setPersonalityModel.mockReturnValue(
      throwError(() => new HttpErrorResponse({ status: 400, error: { message: 'That model is not available' } })),
    );
    await choose(el, 'opus');
    expect(select(el).value).toBe('luna');
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('That model is not available');
    expect(changed).toEqual([]);
  });
});

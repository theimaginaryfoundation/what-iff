import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection, signal } from '@angular/core';

import { ModelPickerComponent } from './model-picker.component';
import { Model } from '../../../../core/models/model.model';
import { PlanUpsell } from '../../../../core/plan/plan-upsell';
import { ModelFavoritesService } from '../../services/model-favorites.service';
import { ProviderKeysService } from '../../../../core/services/provider-keys.service';
import { ProfileSettingsModalService } from '../../../profile-settings/profile-settings-modal.service';

/**
 * Signal-backed stand-in for ModelFavoritesService. The real service reads and writes
 * user preferences over HTTP, which a picker test has no business exercising; the picker
 * only cares that favoriteIds() is reactive and that toggling flips membership.
 */
class FakeModelFavoritesService {
    private readonly ids = signal<ReadonlySet<string>>(new Set<string>());
    readonly error = signal<string | null>(null);

    favoriteIds(): ReadonlySet<string> {
        return this.ids();
    }

    isFavorite(modelId: string): boolean {
        return this.ids().has(modelId);
    }

    toggle(modelId: string): void {
        const next = new Set(this.ids());
        if (!next.delete(modelId)) {
            next.add(modelId);
        }
        this.ids.set(next);
    }

    clearCache(): void {
        this.ids.set(new Set<string>());
    }
}

describe('ModelPickerComponent', () => {
    let fixture: ComponentFixture<ModelPickerComponent>;
    let favorites: FakeModelFavoritesService;
    const models: Model[] = [
        { id: 'm3', name: 'claude-sonnet-4-6', display_name: 'Claude Sonnet 4.6', description: 'Claude', provider: 'anthropic', tool_support: true, subscription_tier: 'high' },
        { id: 'm2', name: 'gpt-5.1', display_name: 'GPT-5.1', description: 'Two', provider: 'openai', tool_support: false, vision_support: false, subscription_tier: 'high' },
        { id: 'm1', name: 'gpt-4o-mini', display_name: 'GPT-4o Mini', description: 'One', provider: 'openai', tool_support: true, subscription_tier: 'low' },
    ];

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [ModelPickerComponent],
            providers: [
                provideZonelessChangeDetection(),
                { provide: ModelFavoritesService, useClass: FakeModelFavoritesService },
            ],
        }).compileComponents();

        favorites = TestBed.inject(ModelFavoritesService) as unknown as FakeModelFavoritesService;
        fixture = TestBed.createComponent(ModelPickerComponent);
        fixture.componentRef.setInput('models', models);
        fixture.componentRef.setInput('selectedId', 'm1');
        fixture.detectChanges();
    });

    it('counts each vendor\'s models, in the singular for one', () => {
        fixture.componentRef.setInput('selectedId', null);
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();
        const counts = [...fixture.nativeElement.querySelectorAll('.model-picker__vendor-count')].map((el: Element) => el.textContent?.replace(/\s+/g, ' ').trim());
        expect(counts).toEqual(['2 models', '1 model']);
    });

    it('renders current model and emits selection from vendor flow', () => {
        const spy = vi.fn().mockName('selected');
        fixture.componentInstance.selected.subscribe(spy);

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const options = fixture.nativeElement.querySelectorAll('.model-picker__option');
        expect(options.length).toBeGreaterThan(0);
        expect(options[0].textContent).toContain('GPT-4o Mini');
        options[0].click();

        expect(spy).toHaveBeenCalledWith(models[2]);
    });

    it('shows vendor step first when no model is selected', () => {
        fixture.componentRef.setInput('selectedId', null);
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const vendors = fixture.nativeElement.querySelectorAll('.model-picker__vendor');
        expect(vendors.length).toBe(2);
        expect(vendors[0].textContent).toContain('GPT');
        expect(vendors[1].textContent).toContain('Claude');
    });

    it('groups models by backend provider field instead of name heuristics', () => {
        fixture.componentRef.setInput('models', [
            ...models,
            {
                id: 'm4',
                name: 'gpt-looking-gemini',
                display_name: 'Gemini Pro',
                description: 'Google',
                provider: 'google',
                tool_support: true,
                subscription_tier: 'high',
            },
        ]);
        fixture.componentRef.setInput('selectedId', null);
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const vendors = [...fixture.nativeElement.querySelectorAll('.model-picker__vendor')].map((node: Element) => node.textContent ?? '');
        expect(vendors.some(text => text.includes('Gemini'))).toBe(true);
        expect(vendors.some(text => text.includes('GPT'))).toBe(true);
    });

    it('marks only models without vision support with the no-vision icon', () => {
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const rows = [...fixture.nativeElement.querySelectorAll('.model-picker__option')] as HTMLElement[];
        const flagged = rows.filter(row => row.querySelector('.model-picker__no-vision'));
        expect(flagged.length).toBe(1);
        expect(flagged[0].textContent).toContain('GPT-5.1');
        expect(flagged[0].querySelector('.model-picker__no-vision')?.getAttribute('aria-label')).toBe("Can't see images");
    });

    it('shows the no-vision icon on the trigger only for a selected text-only model', () => {
        const trigger = (): HTMLElement => fixture.nativeElement.querySelector('.model-picker__trigger');
        expect(trigger().querySelector('.model-picker__no-vision')).toBeNull();

        fixture.componentRef.setInput('selectedId', 'm2');
        fixture.detectChanges();
        expect(trigger().querySelector('.model-picker__no-vision')).toBeTruthy();
    });

    it('does not open when disabled', () => {
        fixture.componentRef.setInput('disabled', true);
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();

        expect(fixture.componentInstance.open()).toBe(false);
    });

    it('closes when clicking outside the picker', () => {
        fixture.componentInstance.toggle();
        fixture.detectChanges();
        expect(fixture.componentInstance.open()).toBe(true);

        document.body.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        fixture.detectChanges();

        expect(fixture.componentInstance.open()).toBe(false);
    });

    it('closes on an outside click that is stopped before it reaches the document (#398)', () => {
        const composer = document.createElement('div');
        composer.addEventListener('click', event => event.stopPropagation());
        const textarea = document.createElement('textarea');
        composer.append(fixture.nativeElement, textarea);
        document.body.appendChild(composer);
        fixture.componentInstance.toggle();
        fixture.detectChanges();

        textarea.click();
        fixture.detectChanges();

        expect(fixture.componentInstance.open()).toBe(false);
        composer.remove();
    });

    it('toggles a favorite from the star without selecting the model', () => {
        const spy = vi.fn().mockName('selected');
        fixture.componentInstance.selected.subscribe(spy);

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const star: HTMLButtonElement = fixture.nativeElement.querySelector('.model-picker__star');
        star.click();
        fixture.detectChanges();

        expect(spy).not.toHaveBeenCalled();
        expect(favorites.isFavorite('m1')).toBe(true);
    });

    it('shows a favorites sync failure inside the panel, including on a later open', () => {
        // The panel is a dropdown, so a write that fails after it closes has nowhere to
        // appear at the time. The message lives on the service, so it surfaces next open.
        favorites.error.set('Could not save favorites. Please try again.');
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const alert = fixture.nativeElement.querySelector('.model-picker__error');
        expect(alert).not.toBeNull();
        expect(alert.getAttribute('role')).toBe('alert');
        expect(alert.textContent.trim()).toBe('Could not save favorites. Please try again.');
    });

    it('shows no error notice when the last sync succeeded', () => {
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('.model-picker__error')).toBeNull();
    });

    it('opens in the favorites view and lists favorited models when there are any', () => {
        favorites.toggle('m2');
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        expect(fixture.componentInstance.viewMode()).toBe('favorites');
        const names = [...fixture.nativeElement.querySelectorAll('.model-picker__option-name')].map((n: Element) => n.textContent?.trim());
        expect(names).toEqual(['GPT-5.1']);
    });

    it('shows tier list then drills into models like vendor', () => {
        fixture.componentRef.setInput('selectedId', null);
        fixture.detectChanges();

        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        fixture.componentInstance.setViewMode('tier');
        fixture.detectChanges();

        const tiers = [...fixture.nativeElement.querySelectorAll('.model-picker__vendor')].map((n: Element) => n.textContent?.trim() ?? '');
        expect(tiers.some(text => text.includes('Tier 1'))).toBe(true);
        expect(tiers.some(text => text.includes('Tier 3'))).toBe(true);

        const tier1 = [...fixture.nativeElement.querySelectorAll('.model-picker__vendor')].find((n: Element) => n.textContent?.includes('Tier 1')) as HTMLButtonElement;
        expect(tier1.querySelector('.model-picker__vendor-count')?.textContent?.trim()).toBe('1 model');
        tier1.click();
        fixture.detectChanges();

        const names = [...fixture.nativeElement.querySelectorAll('.model-picker__option-name')].map((n: Element) => n.textContent?.trim());
        expect(names).toEqual(['GPT-4o Mini']);
        expect(fixture.nativeElement.querySelector('.model-picker__back')?.textContent).toContain('Tier 1');
    });

    function tabLabels(): string[] {
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();
        return [...fixture.nativeElement.querySelectorAll('.model-picker__tab')].map((n: Element) => n.textContent?.trim() ?? '');
    }

    it('offers the Tier tab and tier badges when the models carry tiers', () => {
        expect(tabLabels()).toContain('Tier');
        expect(fixture.nativeElement.querySelectorAll('.model-picker__tier').length).toBeGreaterThan(0);
    });

    // The API omits tiers where the deployment does not bill by them.
    it('has no Tier tab or tier badges when no model carries a tier', () => {
        fixture.componentRef.setInput('models', models.map(({ subscription_tier: _tier, ...rest }) => rest));
        fixture.detectChanges();

        expect(tabLabels()).not.toContain('Tier');
        expect(fixture.nativeElement.querySelectorAll('.model-picker__tier').length).toBe(0);
    });

    it('drills to the selected model tier when opening the tier tab', () => {
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        fixture.componentInstance.setViewMode('tier');
        fixture.detectChanges();

        expect(fixture.componentInstance.tierStep()).toBe('model');
        expect(fixture.componentInstance.activeTier()).toBe(1);
        const names = [...fixture.nativeElement.querySelectorAll('.model-picker__option-name')].map((n: Element) => n.textContent?.trim());
        expect(names).toEqual(['GPT-4o Mini']);
    });

    it('lists a locked model, says why, and opens the plans instead of choosing it', () => {
        const upsell = TestBed.inject(PlanUpsell);
        vi.spyOn(upsell, 'lockedModelNote').mockReturnValue('Opus is available on paid plans.');
        const openPlans = vi.spyOn(upsell, 'openPlans');
        const chosen: Model[] = [];
        fixture.componentInstance.selected.subscribe(model => chosen.push(model));
        fixture.componentRef.setInput('models', [
            ...models,
            { id: 'm4', name: 'opus', display_name: 'Opus', description: '', provider: 'openai', tool_support: true, subscription_tier: 'ultra', locked: true },
        ]);
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();

        const rows = [...fixture.nativeElement.querySelectorAll('.model-picker__row')] as HTMLElement[];
        const opus = rows.find(row => row.textContent?.includes('Opus'))!;
        expect(opus.querySelector('[role="option"]')?.getAttribute('aria-disabled')).toBe('true');
        expect(opus.querySelector('[data-testid="model-locked"]')?.getAttribute('aria-label')).toBe('Opus is available on paid plans.');
        expect(rows.filter(row => row.querySelector('[data-testid="model-locked"]'))).toHaveLength(1);

        (opus.querySelector('[role="option"]') as HTMLButtonElement).click();
        expect(chosen).toEqual([]);
        expect(openPlans).toHaveBeenCalledTimes(1);
    });
});

describe('ModelPickerComponent with provider connections (ADR 0x027)', () => {
    let fixture: ComponentFixture<ModelPickerComponent>;
    let favorites: FakeModelFavoritesService;
    let settings: ProfileSettingsModalService;
    const accountsSupplyKeys = signal(true);
    const models: Model[] = [
        { id: 'm1', name: 'gpt-5.1', display_name: 'GPT-5.1', description: '', provider: 'openai', tool_support: true },
        { id: 'm2', name: 'qwen3:4b', display_name: 'qwen3:4b', description: '', provider: 'ollama', tool_support: true, connection_id: 'c-desk', connection_name: 'Desk Ollama' },
        { id: 'm3', name: 'qwen3:4b', display_name: 'qwen3:4b', description: '', provider: 'ollama', tool_support: true, connection_id: 'c-attic', connection_name: 'Attic Ollama' },
    ];

    async function render(list: Model[]): Promise<HTMLElement> {
        await TestBed.configureTestingModule({
            imports: [ModelPickerComponent],
            providers: [
                provideZonelessChangeDetection(),
                ProfileSettingsModalService,
                { provide: ModelFavoritesService, useClass: FakeModelFavoritesService },
                { provide: ProviderKeysService, useValue: { accountsSupplyKeys } },
            ],
        }).compileComponents();
        favorites = TestBed.inject(ModelFavoritesService) as unknown as FakeModelFavoritesService;
        settings = TestBed.inject(ProfileSettingsModalService);
        fixture = TestBed.createComponent(ModelPickerComponent);
        fixture.componentRef.setInput('models', list);
        fixture.componentRef.setInput('selectedId', null);
        fixture.detectChanges();
        fixture.nativeElement.querySelector('.model-picker__trigger').click();
        fixture.detectChanges();
        return fixture.nativeElement as HTMLElement;
    }

    const texts = (el: HTMLElement, selector: string) =>
        [...el.querySelectorAll(selector)].map(e => e.textContent?.replace(/\s+/g, ' ').trim());

    beforeEach(() => accountsSupplyKeys.set(true));

    it('lists each server of the same kind as its own group, by name', async () => {
        const el = await render(models);
        expect(texts(el, '.model-picker__vendor-label')).toEqual(['GPT', 'Attic Ollama', 'Desk Ollama']);
    });

    it('opens a group with only that connection\'s models', async () => {
        const el = await render(models);
        fixture.componentInstance.chooseGroup('connection:c-desk');
        fixture.detectChanges();
        expect(fixture.componentInstance.providerModels().map(m => m.id)).toEqual(['m2']);
        expect(texts(el, '.model-picker__back')).toEqual(['← Desk Ollama']);
    });

    it('says which connection a model comes from where there is no group heading', async () => {
        const el = await render(models);
        favorites.toggle('m1');
        favorites.toggle('m2');
        favorites.toggle('m3');
        fixture.componentInstance.setViewMode('favorites');
        fixture.detectChanges();
        expect(texts(el, '.model-picker__source')).toEqual(['· Attic Ollama', '· Desk Ollama']);
    });

    it('says when there are no models, and leads to choosing them', async () => {
        const el = await render([]);
        expect(el.querySelector('[data-testid="model-picker-empty"]')?.textContent).toContain('No models yet');
        (el.querySelector('[data-testid="model-picker-manage"]') as HTMLButtonElement).click();
        expect(settings.openState()).toBe(true);
        expect(settings.activeTab()).toBe('providers');
        expect(fixture.componentInstance.open()).toBe(false);
    });

    it('offers no model choosing where the deployment supplies keys', async () => {
        accountsSupplyKeys.set(false);
        const el = await render(models);
        expect(el.querySelector('[data-testid="model-picker-manage"]')).toBeNull();
    });
});


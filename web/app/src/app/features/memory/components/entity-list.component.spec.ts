import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { AgentEntity } from '../../../core/models/agent-entity.model';
import { AgentEntityService } from '../../../core/services/agent-entity.service';
import { GLOBAL_PERSONALITY_FILTER } from '../helpers/memory-filter.helpers';
import { EntityListComponent } from './entity-list.component';

const ALEX: AgentEntity = {
  id: 'e-1',
  user_id: 'u-1',
  key: 'alex rivera',
  title: 'Alex Rivera',
  body: 'Works with [[Dana Lee]].',
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-02T00:00:00Z',
};

const PINNED: AgentEntity = {
  ...ALEX,
  id: 'e-2',
  key: 'garden',
  title: 'Garden',
  body: 'Tomatoes.',
  pinned_personality_id: 'p-1',
  pinned_personality_name: 'Iris',
};

function makeService() {
  return {
    list: vi.fn().mockReturnValue(of({ results: [ALEX, PINNED], total_count: 2, page: 1 })),
    updateBody: vi.fn((id: string, body: string) => of({ ...ALEX, id, body })),
    delete: vi.fn().mockReturnValue(of(undefined)),
    restore: vi.fn((id: string) => of({ ...ALEX, id })),
  };
}

async function setup(
  service = makeService(),
  initialQuery = '',
): Promise<{ fixture: ComponentFixture<EntityListComponent>; service: ReturnType<typeof makeService> }> {
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({
    imports: [EntityListComponent],
    providers: [{ provide: AgentEntityService, useValue: service }],
  }).compileComponents();
  const fixture = TestBed.createComponent(EntityListComponent);
  if (initialQuery) fixture.componentRef.setInput('initialQuery', initialQuery);
  fixture.detectChanges();
  await fixture.whenStable();
  fixture.detectChanges();
  return { fixture, service };
}

function cards(fixture: ComponentFixture<EntityListComponent>): HTMLElement[] {
  return Array.from((fixture.nativeElement as HTMLElement).querySelectorAll('[data-testid="entity-card"]'));
}

function buttonIn(el: HTMLElement, label: string): HTMLButtonElement {
  const btn = Array.from(el.querySelectorAll('button')).find(b => b.textContent?.trim() === label);
  if (!btn) throw new Error(`no ${label} button`);
  return btn as HTMLButtonElement;
}

describe('EntityListComponent', () => {
  it('lists entities with their scope and renders [[links]] as buttons', async () => {
    const { fixture } = await setup();
    const [alex, garden] = cards(fixture);
    expect(alex.querySelector('.entity-card__title')?.textContent).toContain('Alex Rivera');
    expect(alex.querySelector('.entity-card__scope')?.textContent).toContain('User (every personality)');
    expect(garden.querySelector('.entity-card__scope')?.textContent).toContain('Iris');
    expect(alex.querySelector('.entity-card__link')?.textContent?.trim()).toBe('Dana Lee');
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('2 entities');
  });

  it('follows a link by searching for that entity, listing it first', async () => {
    const { fixture, service } = await setup();
    const dana: AgentEntity = { ...ALEX, id: 'e-3', key: 'dana lee', title: 'Dana Lee', body: 'Pairs with [[Alex Rivera]].' };
    service.list.mockReturnValue(of({ results: [ALEX, dana], total_count: 2, page: 1 }));
    (cards(fixture)[0].querySelector('.entity-card__link') as HTMLButtonElement).click();
    fixture.detectChanges();
    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: 'Dana Lee' });
    expect(cards(fixture)[0].querySelector('.entity-card__title')?.textContent).toContain('Dana Lee');
  });

  it('opens searched for a followed [[link]] name, that page first and marked', async () => {
    const service = makeService();
    const dana: AgentEntity = { ...ALEX, id: 'e-3', key: 'dana lee', title: 'Dana Lee', body: 'Pairs with [[Alex Rivera]].' };
    service.list.mockReturnValue(of({ results: [ALEX, dana], total_count: 2, page: 1 }));
    const { fixture } = await setup(service, 'Dana Lee');
    expect(service.list).toHaveBeenCalledTimes(1);
    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: 'Dana Lee' });
    const [first, second] = cards(fixture);
    expect(first.querySelector('.entity-card__title')?.textContent).toContain('Dana Lee');
    expect(first.classList).toContain('entity-card--target');
    expect(second.classList).not.toContain('entity-card--target');
    expect((fixture.nativeElement.querySelector('[data-testid="entity-search"]') as HTMLInputElement).value).toBe('Dana Lee');

    // Another link followed while the list is open searches again.
    fixture.componentRef.setInput('initialQuery', 'Alex Rivera');
    fixture.detectChanges();
    await fixture.whenStable();
    expect(service.list).toHaveBeenCalledTimes(2);
    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: 'Alex Rivera' });
  });

  it('filters by personality or global only', async () => {
    const { fixture, service } = await setup();
    fixture.componentInstance.onPersonalityFilterChange(GLOBAL_PERSONALITY_FILTER);
    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: '', global_only: true });
    fixture.componentInstance.onPersonalityFilterChange('p-1');
    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: '', personality_id: 'p-1' });
  });

  it('edits an entity and blocks text over the limit', async () => {
    const { fixture, service } = await setup();
    buttonIn(cards(fixture)[0], 'Edit').click();
    fixture.detectChanges();

    const component = fixture.componentInstance;
    component.draft.set('x'.repeat(component.maxChars + 1));
    fixture.detectChanges();
    expect(buttonIn(cards(fixture)[0], 'Save').disabled).toBe(true);

    component.draft.set('Moved to Oslo.');
    fixture.detectChanges();
    buttonIn(cards(fixture)[0], 'Save').click();
    fixture.detectChanges();
    expect(service.updateBody).toHaveBeenCalledWith('e-1', 'Moved to Oslo.');
    expect(cards(fixture)[0].querySelector('.entity-card__body')?.textContent).toContain('Moved to Oslo.');
  });

  it('asks before deleting, then reloads', async () => {
    const { fixture, service } = await setup();
    buttonIn(cards(fixture)[1], 'Delete').click();
    fixture.detectChanges();
    expect(service.delete).not.toHaveBeenCalled();
    buttonIn(cards(fixture)[1], 'Delete').click();
    expect(service.delete).toHaveBeenCalledWith('e-2');
    expect(service.list).toHaveBeenCalledTimes(2);
  });

  it('shows archived pages with Restore and Delete forever instead of Edit', async () => {
    const { fixture, service } = await setup();
    const archivedCar: AgentEntity = { ...ALEX, id: 'e-9', key: 'old car', title: 'Old Car', archived_at: '2026-10-30T00:00:00Z' };
    service.list.mockReturnValue(of({ results: [archivedCar], total_count: 1, page: 1 }));
    const select = (fixture.nativeElement as HTMLElement).querySelector('[data-testid="entity-archived-filter"]') as HTMLSelectElement;
    select.value = 'archived';
    select.dispatchEvent(new Event('change'));
    fixture.detectChanges();

    expect(service.list).toHaveBeenLastCalledWith(1, 50, { query: '', archived: true });
    const [card] = cards(fixture);
    expect(card.querySelector('.entity-card__updated')?.textContent).toContain('Archived');
    expect(Array.from(card.querySelectorAll('.entity-card__actions button')).map(b => b.textContent?.trim())).toEqual([
      'Restore',
      'Delete forever',
    ]);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('1 archived entity');

    buttonIn(card, 'Restore').click();
    expect(service.restore).toHaveBeenCalledWith('e-9');
    expect(service.list).toHaveBeenCalledTimes(3);
  });

  it('shows why a restore failed on the row', async () => {
    const service = makeService();
    service.restore.mockReturnValue(throwError(() => new Error('Another entity has this name now')));
    const { fixture } = await setup(service);
    fixture.componentInstance.onArchivedChange(true);
    fixture.detectChanges();
    buttonIn(cards(fixture)[0], 'Restore').click();
    fixture.detectChanges();
    expect(cards(fixture)[0].querySelector('[role="alert"]')?.textContent).toContain('Another entity has this name now');
  });

  it('shows a load error', async () => {
    const service = makeService();
    service.list.mockReturnValue(throwError(() => new Error('boom')));
    const { fixture } = await setup(service);
    expect((fixture.nativeElement as HTMLElement).querySelector('[role="alert"]')?.textContent).toContain('boom');
  });
});

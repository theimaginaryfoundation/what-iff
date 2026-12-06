import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { AgentEntity } from '../../../core/models/agent-entity.model';
import { AgentEntityService } from '../../../core/services/agent-entity.service';
import { EntityLinkTextComponent } from './entity-link-text.component';

const REX: AgentEntity = {
  id: 'e-1',
  user_id: 'u-1',
  key: 'rex',
  title: 'Rex',
  body: 'A dog.',
  created_at: '2026-10-01T00:00:00Z',
  updated_at: '2026-10-01T00:00:00Z',
};

@Component({
  standalone: true,
  imports: [EntityLinkTextComponent],
  template: `<p><app-entity-link-text [text]="text()" /></p>`,
})
class HostComponent {
  readonly text = signal('');
}

async function render(text: string) {
  const resolve = vi.fn(() => of([REX]));
  TestBed.resetTestingModule();
  await TestBed.configureTestingModule({
    imports: [HostComponent],
    providers: [provideRouter([]), { provide: AgentEntityService, useValue: { resolve } }],
  }).compileComponents();
  const fixture = TestBed.createComponent(HostComponent);
  fixture.componentInstance.text.set(text);
  fixture.detectChanges();
  await fixture.whenStable();
  // The lookup answers in a microtask after the first render.
  await Promise.resolve();
  await Promise.resolve();
  fixture.detectChanges();
  return { fixture, el: fixture.nativeElement as HTMLElement, resolve };
}

describe('EntityLinkTextComponent', () => {
  it('shows text without links as it is, and asks the server nothing', async () => {
    const { el, resolve } = await render('Likes [tea] and coffee.');
    expect(el.querySelector('p')?.textContent).toBe('Likes [tea] and coffee.');
    expect(el.querySelector('.entity-link')).toBeNull();
    expect(resolve).not.toHaveBeenCalled();
  });

  it('links a known entity to its page and marks an unknown name', async () => {
    const { el, resolve } = await render('Walks [[Rex|the dog]] with [[Ghost]] daily.');
    expect(resolve).toHaveBeenCalledTimes(1);
    expect(resolve).toHaveBeenCalledWith(['Rex', 'Ghost']);
    expect(el.querySelector('p')?.textContent).toBe('Walks the dog with Ghost daily.');

    const link = el.querySelector<HTMLAnchorElement>('[data-testid="entity-link"]')!;
    expect(link.textContent).toBe('the dog');
    expect(link.getAttribute('href')).toBe('/memories?status=entities&entity=Rex');
    expect(link.classList).not.toContain('entity-link--pending');

    const missing = el.querySelector<HTMLElement>('[data-testid="entity-link-missing"]')!;
    expect(missing.textContent).toBe('Ghost');
    expect(missing.tagName).toBe('SPAN');
  });

  it('keeps [[...]] in inline code as text', async () => {
    const { el } = await render('Write `[[Rex]]` to link.');
    expect(el.querySelector('.entity-link')).toBeNull();
    expect(el.querySelector('p')?.textContent).toBe('Write `[[Rex]]` to link.');
  });
});

import { TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { AgentEntity } from '../models/agent-entity.model';
import { AgentEntityService } from './agent-entity.service';
import { ENTITY_LINK_CACHE_TTL_MS, EntityLinkResolverService } from './entity-link-resolver.service';

function entity(title: string, extra: Partial<AgentEntity> = {}): AgentEntity {
  return {
    id: `id-${title}`,
    user_id: 'u-1',
    key: title.toLowerCase(),
    title,
    body: `About ${title}.`,
    created_at: '2026-10-01T00:00:00Z',
    updated_at: '2026-10-01T00:00:00Z',
    ...extra,
  };
}

function setup(resolve = vi.fn((names: string[]) => of(names.filter(n => n !== 'Ghost').map(n => entity(n))))) {
  TestBed.resetTestingModule();
  TestBed.configureTestingModule({ providers: [{ provide: AgentEntityService, useValue: { resolve } }] });
  return { resolver: TestBed.inject(EntityLinkResolverService), resolve };
}

describe('EntityLinkResolverService', () => {
  it('batches the names asked for in one tick into one request', async () => {
    const { resolver, resolve } = setup();
    resolver.request(['Rex', 'Ghost']);
    resolver.request(['rex', 'Project Orchard']);
    expect(resolver.state('rex')).toEqual({ status: 'pending' });

    const states = await resolver.resolve(['Rex', 'Ghost', 'Project Orchard']);
    expect(resolve).toHaveBeenCalledTimes(1);
    expect(resolve).toHaveBeenCalledWith(['Rex', 'Ghost', 'Project Orchard']);
    expect(states.get('rex')).toEqual({ status: 'found', title: 'Rex', preview: 'About Rex.' });
    expect(states.get('ghost')).toEqual({ status: 'missing' });
    expect(resolver.state('project orchard').status).toBe('found');
  });

  it('answers from the cache until it is stale or invalidated', async () => {
    const { resolver, resolve } = setup();
    let now = 1_000;
    resolver.now = () => now;
    await resolver.resolve(['Rex']);
    await resolver.resolve(['REX']);
    expect(resolve).toHaveBeenCalledTimes(1);

    now += ENTITY_LINK_CACHE_TTL_MS;
    await resolver.resolve(['Rex']);
    expect(resolve).toHaveBeenCalledTimes(2);

    resolver.invalidate();
    expect(resolver.state('rex')).toEqual({ status: 'pending' });
    await resolver.resolve(['Rex']);
    expect(resolve).toHaveBeenCalledTimes(3);
  });

  it('prefers the shared page when a personality page has the same name', async () => {
    const pinned = entity('Garden', { id: 'pinned', body: 'Mine.', pinned_personality_id: 'p-1' });
    const global = entity('Garden', { id: 'global', body: 'Shared.' });
    const { resolver } = setup(vi.fn(() => of([pinned, global])));
    const states = await resolver.resolve(['Garden']);
    expect(states.get('garden')).toEqual({ status: 'found', title: 'Garden', preview: 'Shared.' });
  });

  it('shortens a long page to a preview', async () => {
    const { resolver } = setup(vi.fn(() => of([entity('Rex', { body: 'word '.repeat(100) })])));
    const state = (await resolver.resolve(['Rex'])).get('rex');
    expect(state?.status === 'found' && state.preview.length).toBeLessThanOrEqual(140);
    expect(state?.status === 'found' && state.preview.endsWith('…')).toBe(true);
  });

  it('marks names unknown when the lookup fails, without rejecting', async () => {
    const { resolver } = setup(vi.fn(() => throwError(() => new Error('offline'))));
    const states = await resolver.resolve(['Rex']);
    expect(states.get('rex')).toEqual({ status: 'unknown' });
  });

  it('splits more names than one request takes', async () => {
    const { resolver, resolve } = setup(vi.fn(() => of([])));
    const names = Array.from({ length: 250 }, (_, i) => `Name ${i}`);
    await resolver.resolve(names);
    expect(resolve).toHaveBeenCalledTimes(2);
    expect(resolve.mock.calls[0][0]).toHaveLength(200);
    expect(resolve.mock.calls[1][0]).toHaveLength(50);
  });
});

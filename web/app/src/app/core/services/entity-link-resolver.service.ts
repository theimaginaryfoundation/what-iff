import { Injectable, InjectionToken, inject, signal, untracked } from '@angular/core';

import { AgentEntity, MAX_ENTITY_RESOLVE_NAMES } from '../models/agent-entity.model';
import { EntityLinkState, normalizeEntityName } from '../utils/entity-links';
import { AgentEntityService } from './agent-entity.service';

/** How long a looked-up name is trusted before it is looked up again (an agent may have written it since). */
export const ENTITY_LINK_CACHE_TTL_MS = 60_000;

/** How many characters of an entity's text its link's tooltip shows. */
const PREVIEW_CHARS = 140;

const PENDING: EntityLinkState = { status: 'pending' };

/**
 * Whether file viewers turn [[Name]] into entity links. True in the app. The share site sets it
 * false (readOnlyViewerProviders): a visitor has no entities to look up and no Memories page to
 * open, so a shared file shows its [[Name]] text as written, and nothing is asked of the API.
 */
export const ENTITY_LINKS = new InjectionToken<boolean>('ENTITY_LINKS', { providedIn: 'root', factory: () => true });

interface Entry {
  state: EntityLinkState;
  at: number;
}

/**
 * Resolves [[Name]] entity links (issue #431) for every view that shows them. Names asked for in
 * the same tick, from any number of memory cards or a whole file, go to the server in one request
 * (POST /memory/entities/resolve), and answers are cached for a minute, so a page of memories
 * costs one request, not one per memory.
 */
@Injectable({ providedIn: 'root' })
export class EntityLinkResolverService {
  private readonly api = inject(AgentEntityService);
  private readonly entries = signal<ReadonlyMap<string, Entry>>(new Map());
  /** Names waiting for the next request, by key. */
  private readonly queued = new Map<string, string>();
  /** The request each key being looked up is in. */
  private readonly inflight = new Map<string, Promise<void>>();
  private flushScheduled = false;

  /** For tests: the clock. */
  now: () => number = () => Date.now();

  /** What is known about the key; reading it in a template or computed tracks changes. */
  state(key: string): EntityLinkState {
    return this.entries().get(key)?.state ?? PENDING;
  }

  /** Asks for the names to be looked up, unless they are known (and fresh) or already asked. */
  request(names: readonly string[]): void {
    const now = this.now();
    const entries = untracked(this.entries);
    for (const name of names) {
      const key = normalizeEntityName(name);
      if (!key || this.queued.has(key) || this.inflight.has(key)) continue;
      const entry = entries.get(key);
      if (entry && now - entry.at < ENTITY_LINK_CACHE_TTL_MS) continue;
      this.queued.set(key, name);
    }
    if (this.queued.size > 0 && !this.flushScheduled) {
      this.flushScheduled = true;
      queueMicrotask(() => this.flush());
    }
  }

  /** Looks up the names and resolves to each key's state once known. Never rejects. */
  async resolve(names: readonly string[]): Promise<ReadonlyMap<string, EntityLinkState>> {
    this.request(names);
    const keys = [...new Set(names.map(normalizeEntityName).filter(Boolean))];
    // A key queued this tick gets its request when the microtask runs; wait for that first.
    if (keys.some(key => this.queued.has(key))) await Promise.resolve();
    await Promise.all(keys.map(key => this.inflight.get(key)).filter((p): p is Promise<void> => !!p));
    const entries = untracked(this.entries);
    return new Map(keys.map(key => [key, entries.get(key)?.state ?? ({ status: 'unknown' } as EntityLinkState)]));
  }

  /** Forgets every answer, so links are looked up again (after an entity is changed in the UI). */
  invalidate(): void {
    this.entries.set(new Map());
  }

  private flush(): void {
    this.flushScheduled = false;
    const batch = [...this.queued];
    this.queued.clear();
    for (let i = 0; i < batch.length; i += MAX_ENTITY_RESOLVE_NAMES) {
      this.fetch(batch.slice(i, i + MAX_ENTITY_RESOLVE_NAMES));
    }
  }

  private fetch(batch: Array<[key: string, name: string]>): void {
    const promise = new Promise<void>(done => {
      this.api.resolve(batch.map(([, name]) => name)).subscribe({
        next: entities => {
          const byKey = new Map<string, AgentEntity>();
          for (const entity of entities) {
            const seen = byKey.get(entity.key);
            // A global page and a personality's page may share a name: the shared one represents it.
            if (!seen || (seen.pinned_personality_id && !entity.pinned_personality_id)) byKey.set(entity.key, entity);
          }
          this.store(batch.map(([key]) => [key, foundOrMissing(byKey.get(key))]));
          done();
        },
        error: () => {
          this.store(batch.map(([key]) => [key, { status: 'unknown' }]));
          done();
        },
      });
    });
    for (const [key] of batch) this.inflight.set(key, promise);
    void promise.then(() => {
      for (const [key] of batch) if (this.inflight.get(key) === promise) this.inflight.delete(key);
    });
  }

  private store(states: Array<[string, EntityLinkState]>): void {
    const at = this.now();
    this.entries.update(current => {
      const next = new Map(current);
      for (const [key, state] of states) next.set(key, { state, at });
      return next;
    });
  }
}

function foundOrMissing(entity: AgentEntity | undefined): EntityLinkState {
  if (!entity) return { status: 'missing' };
  const text = entity.body.trim().replace(/\s+/g, ' ');
  const preview = text.length > PREVIEW_CHARS ? `${text.slice(0, PREVIEW_CHARS - 1).trimEnd()}…` : text;
  return { status: 'found', title: entity.title, preview };
}

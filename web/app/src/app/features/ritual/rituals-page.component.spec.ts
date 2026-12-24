import { HttpErrorResponse } from '@angular/common/http';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Params, Router } from '@angular/router';
import { BehaviorSubject, of, throwError } from 'rxjs';

import { Ritual, RITUAL_SKILL_FIELD_DEFAULTS } from '../../core/models/ritual.model';
import { ChatService } from '../../core/services/chat.service';
import { ConfirmationService } from '../../core/services/confirmation.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { PersonalityService } from '../../core/services/personality.service';
import { RitualService } from '../../core/services/ritual.service';
import { RitualViewService } from '../../core/services/ritual-view.service';
import { ToolService } from '../../core/services/tool.service';
import { RitualFormComponent } from './components/ritual-form.component';
import { RitualsPageComponent } from './rituals-page.component';

const skill: Ritual = {
  ...RITUAL_SKILL_FIELD_DEFAULTS,
  id: 'r-1',
  slug: 'morning-brief',
  name: 'Morning brief',
  description: 'Start the day',
  content: 'Summarize priorities',
  hotkeys: '',
  personality_id: 'p-1',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};
const refused = (message: string) => throwError(() => new HttpErrorResponse({ status: 409, error: { message } }));

describe('RitualsPageComponent', () => {
  let fixture: ComponentFixture<RitualsPageComponent>;
  let params: BehaviorSubject<Params>;
  const page = { results: [], total_count: 0, page: 1 };
  const rituals = {
    listRituals: vi.fn(),
    getRitual: vi.fn(),
    createRitual: vi.fn(),
    deleteRitual: vi.fn(),
  };
  const chat = { createChat: vi.fn(), setLastChatId: vi.fn() };
  const confirmation = { confirm: vi.fn(async () => true), alert: vi.fn(async () => undefined) };
  const listPersonalities = vi.fn();

  beforeEach(async () => {
    vi.clearAllMocks();
    params = new BehaviorSubject<Params>({});
    rituals.listRituals.mockReturnValue(of({ results: [skill], total_count: 1, page: 1 }));
    listPersonalities.mockReturnValue(of(page));
    TestBed.configureTestingModule({
      imports: [RitualsPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        // Navigating merges into the query string, like the real router, so the page hears its own changes.
        {
          provide: Router,
          useValue: {
            navigate: vi.fn(async (_: unknown[], extras?: { queryParams?: Params; queryParamsHandling?: string }) => {
              const merged = { ...(extras?.queryParamsHandling === 'merge' ? params.value : {}), ...extras?.queryParams };
              params.next(Object.fromEntries(Object.entries(merged).filter(([, value]) => value !== null)));
              return true;
            }),
          },
        },
        { provide: ActivatedRoute, useValue: { queryParams: params } },
        { provide: RitualService, useValue: rituals },
        { provide: PersonalityService, useValue: { listPersonalities, changes$: of() } },
        { provide: MCPServerService, useValue: { listMCPServers: () => of(page) } },
        { provide: ToolService, useValue: { listTools: () => of([]) } },
        { provide: ChatService, useValue: chat },
        { provide: ConfirmationService, useValue: confirmation },
      ],
    });
  });

  async function render() {
    fixture = TestBed.createComponent(RitualsPageComponent);
    fixture.detectChanges();
    await fixture.whenStable();
  }
  const host = () => fixture.nativeElement as HTMLElement;
  const click = (label: string) => host().querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!.click();
  async function settle() {
    await fixture.whenStable();
    fixture.detectChanges();
  }

  it('keeps the text and gives the reason when a new skill is refused', async () => {
    await render();
    params.next({ create: '1' });
    await settle();
    expect(params.value).toEqual({});

    const form = () =>
      fixture.debugElement.query(d => d.componentInstance instanceof RitualFormComponent).componentInstance as RitualFormComponent;
    form().name.set('Weekly plan');
    form().description.set('Plan the week');
    form().content.set('Long instructions');
    fixture.detectChanges();
    rituals.createRitual.mockReturnValue(refused('That slug is taken'));
    form().submit();
    await settle();

    expect(host().querySelector('.skills-editor-modal [role="alert"]')?.textContent).toContain('That slug is taken');
    expect(form().content()).toBe('Long instructions');
  });

  it('says so when a skill could not be deleted', async () => {
    await render();
    rituals.deleteRitual.mockReturnValue(refused('A mode uses this skill'));
    click('Delete Morning brief');
    await settle();
    expect(confirmation.alert).toHaveBeenCalledWith(expect.objectContaining({ message: 'A mode uses this skill', type: 'danger' }));
    expect(host().textContent).toContain('Morning brief');
  });

  it('says so when a skill could not be called', async () => {
    await render();
    chat.createChat.mockReturnValue(refused('Personality not found'));
    host().querySelector<HTMLButtonElement>('.skills-page__call-btn')!.click();
    await settle();
    expect(confirmation.alert).toHaveBeenCalledWith(expect.objectContaining({ message: 'Personality not found', type: 'danger' }));
  });

  it('loads once for a search, after typing pauses', async () => {
    await render();
    rituals.listRituals.mockClear();
    vi.useFakeTimers();
    try {
      const search = host().querySelector<HTMLInputElement>('input[aria-label="Search skills"]')!;
      for (const typed of ['m', 'mo', 'morning ']) {
        search.value = typed;
        search.dispatchEvent(new Event('input'));
      }
      await vi.advanceTimersByTimeAsync(300);
      fixture.detectChanges();

      expect(rituals.listRituals).toHaveBeenCalledTimes(1);
      expect(rituals.listRituals).toHaveBeenCalledWith(1, 24, expect.objectContaining({ search: 'morning' }));
      expect(params.value).toEqual({ query: 'morning' });
      // The space typed before the next word stays.
      expect(search.value).toBe('morning ');
    } finally {
      vi.useRealTimers();
    }
  });

  it('follows a changed URL, and not one whose filters are the same', async () => {
    await render();
    TestBed.inject(RitualViewService).setFilters({ globalOnly: true }); // as the sidebar does, without the URL
    rituals.listRituals.mockClear();

    params.next({ create: '1' });
    expect(rituals.listRituals).not.toHaveBeenCalled();

    params.next({ query: 'brief' });
    expect(rituals.listRituals).toHaveBeenCalledTimes(1);
    expect(rituals.listRituals).toHaveBeenCalledWith(1, 24, expect.objectContaining({ search: 'brief' }));
  });

  it('names a personality beyond the first page of the list', async () => {
    const many = Array.from({ length: 101 }, (_, i) => ({ id: `other-${i}`, name: `Other ${i}` }));
    many[100] = { id: 'p-1', name: 'Vera' };
    listPersonalities.mockImplementation((p: number, limit: number) =>
      of({ results: many.slice((p - 1) * limit, p * limit), total_count: many.length, page: p }),
    );
    await render();
    expect(host().querySelector('.skills-page__card-persona-label')?.textContent?.trim()).toBe('VERA');
  });
});

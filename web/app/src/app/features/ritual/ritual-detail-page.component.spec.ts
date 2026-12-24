import { Component, provideZonelessChangeDetection } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter, Route, Router } from '@angular/router';
import { of, throwError } from 'rxjs';

import { routes } from '../../app.routes';
import { Ritual, RITUAL_SKILL_FIELD_DEFAULTS } from '../../core/models/ritual.model';
import { ChatService } from '../../core/services/chat.service';
import { MCPServerService } from '../../core/services/mcp-server.service';
import { PersonalityService } from '../../core/services/personality.service';
import { RitualService } from '../../core/services/ritual.service';
import { RitualDetailPageComponent } from './ritual-detail-page.component';

const ritual: Ritual = {
  ...RITUAL_SKILL_FIELD_DEFAULTS,
  id: 'r-1',
  slug: 'morning-brief',
  name: 'Morning brief',
  description: 'Start the day',
  content: 'Summarize priorities',
  hotkeys: '',
  personality_id: null,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};

describe('RitualDetailPageComponent', () => {
  let fixture: ComponentFixture<RitualDetailPageComponent>;
  const page = { results: [], total_count: 0, page: 1 };
  const ritualService = {
    getRitual: vi.fn(),
    updateRitual: vi.fn(),
    listSkillFiles: vi.fn(() => of([])),
    getAvailableRituals: vi.fn(() => of(page)),
  };

  function open() {
    TestBed.configureTestingModule({
      imports: [RitualDetailPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        { provide: ActivatedRoute, useValue: { snapshot: { paramMap: convertToParamMap({ id: 'r-1' }) } } },
        { provide: RitualService, useValue: ritualService },
        { provide: PersonalityService, useValue: { listAllPersonalities: () => of([]) } },
        { provide: MCPServerService, useValue: { listMCPServers: () => of(page) } },
        { provide: ChatService, useValue: { listAllChats: () => of({ chats: [], truncated: false }) } },
      ],
    });
    fixture = TestBed.createComponent(RitualDetailPageComponent);
    fixture.detectChanges();
  }
  const host = () => fixture.nativeElement as HTMLElement;

  it('keeps the edited skill on screen, with the reason, when a save is refused', async () => {
    ritualService.getRitual.mockReturnValue(of(ritual));
    ritualService.updateRitual.mockReturnValue(
      throwError(() => new HttpErrorResponse({ status: 409, error: { message: 'That slug is taken' } })),
    );
    open();
    await fixture.whenStable();
    const name = host().querySelector<HTMLInputElement>('input[placeholder="e.g., Source Analysis"]')!;
    name.value = 'Evening brief';
    name.dispatchEvent(new Event('input'));
    await fixture.whenStable();

    [...host().querySelectorAll('button')].find(b => b.textContent?.includes('Save Changes'))!.click();
    fixture.detectChanges();
    await fixture.whenStable();

    expect(ritualService.updateRitual).toHaveBeenCalledWith('r-1', expect.objectContaining({ name: 'Evening brief' }));
    expect(host().querySelector('[role="alert"]')?.textContent).toContain('That slug is taken');
    expect(host().querySelector<HTMLInputElement>('input[placeholder="e.g., Source Analysis"]')?.value).toBe('Evening brief');
  });

  it('says when the skill does not exist', () => {
    ritualService.getRitual.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 404 })));
    open();
    expect(host().querySelector('[role="alert"]')?.textContent).toContain('Skill not found.');
    expect(host().querySelector('app-ritual-form')).toBeNull();
  });
});

describe('/skills/new', () => {
  it('opens the create form of the skills list', async () => {
    @Component({ template: '' })
    class Blank {}
    const find = (list: Route[]): Route | undefined => {
      for (const route of list) {
        const found = route.path === 'skills' ? route : find(route.children ?? []);
        if (found) return found;
      }
      return undefined;
    };
    const skills = find(routes)!.children!.map(r => (r.redirectTo ? r : { path: r.path, component: Blank }));
    TestBed.configureTestingModule({
      providers: [provideZonelessChangeDetection(), provideRouter([{ path: 'skills', children: skills }])],
    });
    const router = TestBed.inject(Router);
    await router.navigateByUrl('/skills/new');
    expect(router.url).toBe('/skills?create=1');
  });
});

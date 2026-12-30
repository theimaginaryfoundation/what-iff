import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Router } from '@angular/router';
import { environment } from '@environments/environment';

import { ChatGroup } from '../../../core/models/chat-group.model';
import { ContextScope } from '../../../core/models/chat.model';
import { Personality } from '../../../core/models/personality.model';
import { makeTestPersonality } from '../../../core/models/personality.test-fixtures';
import { PersonalityService } from '../../../core/services/personality.service';
import { PersonaPickerDialogComponent } from './persona-picker-dialog.component';

const LIST_URL = `${environment.apiUrl}/personality?page=1&limit=100`;
const GROUPS_URL = `${environment.apiUrl}/chat-groups`;

function group(id: string, name: string, scope: ContextScope = 'account'): ChatGroup {
  return { id, name, context_scope: scope, thread_count: 0, archived_count: 0, hidden: false, created_at: '', updated_at: '' };
}

/**
 * #318: the app layout keeps one picker dialog mounted for the whole session, so these specs
 * drive a single instance through open/close cycles the way the layout does.
 */
describe('PersonaPickerDialogComponent', () => {
  let fixture: ComponentFixture<PersonaPickerDialogComponent>;
  let component: PersonaPickerDialogComponent;
  let httpMock: HttpTestingController;
  let personalities: PersonalityService;

  const vera = makeTestPersonality({ id: 'p-vera', name: 'Vera' });
  const card = makeTestPersonality({ id: 'p-card', name: 'Imported Card' });

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [PersonaPickerDialogComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        { provide: Router, useValue: { navigateByUrl: vi.fn() } },
      ],
    });
    httpMock = TestBed.inject(HttpTestingController);
    personalities = TestBed.inject(PersonalityService);
    fixture = TestBed.createComponent(PersonaPickerDialogComponent);
    component = fixture.componentInstance;
    fixture.detectChanges();
  });

  afterEach(() => httpMock.verify());

  function setOpen(open: boolean): void {
    fixture.componentRef.setInput('open', open);
    fixture.detectChanges();
  }

  function flushList(results: Personality[]): void {
    httpMock.expectOne(LIST_URL).flush({ results, total_count: results.length, page: 1 });
    fixture.detectChanges();
  }

  function rowNames(): string[] {
    return Array.from(fixture.nativeElement.querySelectorAll('[role="option"]') as NodeListOf<HTMLElement>).map(
      row => row.textContent ?? '',
    );
  }

  it('does not fetch until it is opened', () => {
    httpMock.expectNone(LIST_URL);
    setOpen(true);
    flushList([vera]);
    expect(rowNames().some(name => name.includes('Vera'))).toBe(true);
  });

  it('lists a personality imported after the first open without a page reload', () => {
    setOpen(true);
    flushList([vera]);
    setOpen(false);

    // Character-card import from the personalities page, while the dialog stays mounted.
    personalities.importSillyTavernCard('{"spec":"chara_card_v2"}').subscribe();
    httpMock.expectOne(`${environment.apiUrl}/personality/import/sillytavern`).flush({ personality: card, warnings: [], lore_files: [] });
    // Closed: the change is noted, the fetch waits for the next open.
    httpMock.expectNone(LIST_URL);

    setOpen(true);
    // Stale-while-revalidate: the previous list stays up (no loading flash) until the refetch lands.
    expect(component.loading()).toBe(false);
    expect(rowNames().some(name => name.includes('Vera'))).toBe(true);
    flushList([card, vera]);

    expect(component.personalities().map(p => p.id)).toEqual(['p-card', 'p-vera']);
    expect(rowNames().some(name => name.includes('Imported Card'))).toBe(true);
  });

  it('refetches when reopened even with no change seen here (created in another tab or by a tool)', () => {
    setOpen(true);
    flushList([vera]);
    setOpen(false);

    setOpen(true);
    flushList([vera, card]);
    expect(component.personalities().map(p => p.id)).toEqual(['p-vera', 'p-card']);
  });

  it('refetches while open when a personality is created', () => {
    setOpen(true);
    flushList([vera]);

    personalities.createPersonality({ name: 'Imported Card', system_prompt: 'sp' }).subscribe();
    httpMock.expectOne(req => req.method === 'POST' && req.url === `${environment.apiUrl}/personality`).flush(card);
    flushList([vera, card]);

    expect(component.personalities().map(p => p.id)).toEqual(['p-vera', 'p-card']);
  });

  it('drops a deleted personality from the list', () => {
    setOpen(true);
    flushList([vera, card]);

    personalities.deletePersonality('p-card').subscribe();
    httpMock.expectOne(req => req.method === 'DELETE').flush(null);
    flushList([vera]);

    expect(component.personalities().map(p => p.id)).toEqual(['p-vera']);
  });

  it('keeps the visible list when a background refresh fails', () => {
    setOpen(true);
    flushList([vera]);
    setOpen(false);

    setOpen(true);
    httpMock.expectOne(LIST_URL).flush('boom', { status: 500, statusText: 'Server Error' });
    fixture.detectChanges();

    expect(component.errorMessage()).toBeNull();
    expect(component.personalities().map(p => p.id)).toEqual(['p-vera']);
  });

  it('shows an error when the first load fails', () => {
    setOpen(true);
    expect(component.loading()).toBe(true);
    httpMock.expectOne(LIST_URL).flush('boom', { status: 500, statusText: 'Server Error' });
    fixture.detectChanges();

    expect(component.loading()).toBe(false);
    expect(component.errorMessage()).toContain('Failed to load personalities');
  });

  describe('new-thread form', () => {
    const garden = group('g-garden', 'Garden');
    const playTest = group('g-play', 'Play test', 'sandbox');

    function openForm(startFolder: ChatGroup | null = null): void {
      fixture.componentRef.setInput('threadForm', true);
      fixture.componentRef.setInput('startFolder', startFolder);
      setOpen(true);
      flushList([vera, card]);
    }

    async function flushGroups(results: ChatGroup[] = [garden, playTest]): Promise<void> {
      httpMock.expectOne(GROUPS_URL).flush({ results });
      // The list is shown once the load's own promise has settled.
      await new Promise(resolve => setTimeout(resolve, 0));
      fixture.detectChanges();
    }

    // Every open asks for the folders; a spec that is not about them leaves the request unanswered.
    afterEach(() => httpMock.match(GROUPS_URL));

    function el(selector: string): HTMLElement | null {
      return fixture.nativeElement.querySelector(selector);
    }

    function startButton(): HTMLButtonElement {
      return el('[data-testid="new-thread-start"] button') as HTMLButtonElement;
    }

    it('orders Thread Title, Choose a Personality, Folder, then Private, with only the buttons in the footer', () => {
      openForm();

      const parts = [
        'app-thread-title-field',
        '#new-thread-personality-heading',
        '[data-testid="new-thread-folder"]',
        '[data-testid="new-thread-sandbox"]',
      ].map(selector => el(selector) as HTMLElement);
      for (const [i, part] of parts.slice(1).entries()) {
        expect(parts[i].compareDocumentPosition(part) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      }
      expect(fixture.nativeElement.textContent).not.toContain('Privacy');
      // The footer's full-width top border is the line above the buttons, so Private sits above it.
      expect(el('footer [data-testid="new-thread-sandbox"]')).toBeNull();
      expect(el('footer [data-testid="new-thread-start"]')).not.toBeNull();
    });

    it('starts with the default thread name in the title', () => {
      openForm();

      expect((el('[data-testid="new-thread-title"]') as HTMLInputElement).value).toBe('New thread');
      expect(component.threadTitle()).toBe('New thread');
    });

    // A host output named like a DOM event also binds that native event, and `select` bubbles from text inputs.
    it.each([
      ['the title', '[data-testid="new-thread-title"]'],
      ['the personality search box', '.persona-picker__search'],
    ])('does not mark or pick a personality when text in %s is selected', (_name, selector) => {
      const picked: Personality[] = [];
      component.personalityPicked.subscribe(p => picked.push(p));
      openForm();

      (el(selector) as HTMLInputElement).dispatchEvent(new Event('select', { bubbles: true }));
      fixture.detectChanges();

      expect(picked).toEqual([]);
      expect(component.chosen()).toBeNull();
    });

    it('focuses the Thread Title when it opens, not the Close button', async () => {
      openForm();
      // ui-modal starts its focus trap on the next tick.
      await new Promise(resolve => setTimeout(resolve, 0));

      expect(document.activeElement).toBe(el('[data-testid="new-thread-title"]'));
    });

    it('nests no second modal dialog inside ui-modal', () => {
      openForm();

      expect(fixture.nativeElement.querySelectorAll('[role="dialog"]').length).toBe(1);
      expect(el('.persona-picker')?.getAttribute('role')).toBe('group');
      expect(el('.persona-picker [aria-modal]')).toBeNull();
    });

    it('reports the marked row as selected, not the highlighted one', () => {
      openForm();
      const options = () => Array.from(fixture.nativeElement.querySelectorAll('[role="option"]') as NodeListOf<HTMLElement>);
      expect(options().map(o => o.getAttribute('aria-selected'))).toEqual(['false', 'false']);

      options()[1].click();
      fixture.detectChanges();
      // Arrow back up: the highlight moves, the selection does not.
      (el('.persona-picker__search') as HTMLInputElement).dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowUp' }));
      fixture.detectChanges();

      expect(options().map(o => o.getAttribute('aria-selected'))).toEqual(['false', 'true']);
    });

    it('names the marked personality by the buttons, even when a search hides its row', () => {
      openForm();
      expect(el('[data-testid="new-thread-chosen"]')?.textContent?.trim()).toBe('');

      (fixture.nativeElement.querySelectorAll('[role="option"]')[1] as HTMLElement).click();
      fixture.detectChanges();
      const search = el('.persona-picker__search') as HTMLInputElement;
      search.value = 'Vera';
      search.dispatchEvent(new Event('input'));
      fixture.detectChanges();

      expect(el('[data-testid="new-thread-chosen"]')?.textContent).toContain('Imported Card');
    });

    it('puts Start thread before Cancel in the DOM (primary first)', () => {
      openForm();

      const labels = Array.from(fixture.nativeElement.querySelectorAll('footer ui-button') as NodeListOf<HTMLElement>).map(b =>
        b.textContent?.trim(),
      );
      expect(labels).toEqual(['Start thread', 'Cancel']);
    });

    it('only marks a personality on click; Start thread is what picks it', () => {
      const picked: Personality[] = [];
      component.personalityPicked.subscribe(p => picked.push(p));
      openForm();
      expect(startButton().disabled).toBe(true);

      (fixture.nativeElement.querySelectorAll('[role="option"]')[1] as HTMLElement).click();
      fixture.detectChanges();
      expect(picked).toEqual([]);
      expect(component.chosen()?.id).toBe('p-card');
      expect(startButton().disabled).toBe(false);

      startButton().click();
      expect(picked.map(p => p.id)).toEqual(['p-card']);
    });

    it('carries the Privacy choice and the Thread Title to the parent', () => {
      openForm();
      const input = el('[data-testid="new-thread-title"]') as HTMLInputElement;
      input.value = 'Q3 retro';
      input.dispatchEvent(new Event('input'));
      component.sandboxed.set(true);

      expect(component.threadTitle()).toBe('Q3 retro');
      expect(component.sandboxed()).toBe(true);
    });

    it('reopens fresh: no last pick, the title back to the default name, and Private unticked', () => {
      openForm();
      component.chosen.set(vera);
      component.threadTitle.set('Old title');
      component.sandboxed.set(true);
      setOpen(false);

      setOpen(true);
      flushList([vera, card]);

      expect(component.chosen()).toBeNull();
      expect(component.threadTitle()).toBe('New thread');
      expect(component.sandboxed()).toBe(false);
    });

    describe('Folder', () => {
      const select = () => el('[data-testid="new-thread-folder"]') as HTMLSelectElement;
      const box = () => el('[data-testid="new-thread-sandbox"] input') as HTMLInputElement;
      const privacyText = () => el('[data-testid="new-thread-sandbox"]')?.textContent ?? '';

      function choose(value: string): void {
        select().value = value;
        select().dispatchEvent(new Event('change'));
        fixture.detectChanges();
      }

      it('starts with no folder, or with the one it was opened from', async () => {
        openForm();
        await flushGroups();
        expect(component.folder()).toEqual({ kind: 'none' });
        setOpen(false);

        openForm(garden);
        await flushGroups();
        expect(component.folder()).toEqual({ kind: 'existing', group: garden });
        expect(select().value).toBe('g-garden');
        setOpen(false);

        // Opened from nowhere again: the last folder is not kept.
        openForm();
        await flushGroups();
        expect(component.folder()).toEqual({ kind: 'none' });
        expect(select().value).toBe('');
      });

      it('ticks and locks Private in a shared sandbox, says why, and gives back the choice made before', async () => {
        openForm();
        await flushGroups();
        expect(box().checked).toBe(false);

        choose('g-play');
        expect(box().checked).toBe(true);
        expect(box().disabled).toBe(true);
        expect(privacyText()).toContain('Always on in a shared sandbox');
        expect(privacyText()).toContain(
          'share its scratchpad with the other threads in “Play test” that have the same personality, nothing else',
        );

        choose('g-garden');
        expect(box().checked).toBe(false);
        expect(box().disabled).toBe(false);
        expect(privacyText()).toContain("Can't see your other memories");

        box().click();
        fixture.detectChanges();
        choose('g-play');
        choose('');
        expect(box().checked).toBe(true);
        expect(box().disabled).toBe(false);
        expect(component.sandboxed()).toBe(true);
      });

      it('locks Private for a shared sandbox that is still to be made', async () => {
        openForm();
        await flushGroups();

        choose('new:sandbox');

        expect(box().checked).toBe(true);
        expect(box().disabled).toBe(true);
        expect(privacyText()).toContain('Always on in a shared sandbox');
      });

      it('holds Start thread back until a new folder has a name', async () => {
        const picked: Personality[] = [];
        component.personalityPicked.subscribe(p => picked.push(p));
        openForm();
        await flushGroups();
        component.chosen.set(vera);
        choose('new:account');
        expect(startButton().disabled).toBe(true);

        const name = el('[data-testid="new-thread-folder-name"]') as HTMLInputElement;
        name.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
        expect(picked).toEqual([]);

        name.value = '   ';
        name.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        expect(startButton().disabled).toBe(true);

        name.value = 'Orchard';
        name.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        expect(startButton().disabled).toBe(false);
        expect(component.folder()).toEqual({ kind: 'new', scope: 'account', name: 'Orchard' });

        name.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
        expect(picked.map(p => p.id)).toEqual(['p-vera']);
      });
    });

    it('keeps the one-click pick for every other caller', () => {
      const picked: Personality[] = [];
      component.personalityPicked.subscribe(p => picked.push(p));
      setOpen(true);
      flushList([vera]);

      (fixture.nativeElement.querySelectorAll('[role="option"]')[0] as HTMLElement).click();

      expect(picked.map(p => p.id)).toEqual(['p-vera']);
      // Folders are the new-thread form's: nobody else asks for them.
      httpMock.expectNone(GROUPS_URL);
      expect(el('[data-testid="new-thread-folder"]')).toBeNull();
    });
  });
});

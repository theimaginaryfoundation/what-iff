import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ChatGroup } from '../../../../core/models/chat-group.model';
import { ThreadListService } from '../../../../core/services/thread-list.service';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { ThreadFolderStripComponent } from './thread-folder-strip.component';

function makeGroup(overrides: Partial<ChatGroup> = {}): ChatGroup {
  return {
    id: 'garden',
    name: 'Garden',
    context_scope: 'account',
    thread_count: 3,
    archived_count: 1,
    hidden: false,
    created_at: '2026-04-01T00:00:00Z',
    updated_at: '2026-04-01T00:00:00Z',
    ...overrides,
  };
}

const GAME = makeGroup({ id: 'game', name: 'Play test', context_scope: 'sandbox', thread_count: 0, archived_count: 0 });

describe('ThreadFolderStripComponent', () => {
  let fixture: ComponentFixture<ThreadFolderStripComponent>;
  let threads: ThreadListService;
  let http: HttpTestingController;

  const request = () => http.expectOne(req => req.url.endsWith('/chat-groups'));
  const chips = () => Array.from(fixture.nativeElement.querySelectorAll('ui-tag button') as NodeListOf<HTMLButtonElement>);
  /** What a screen reader reads: the text that is not hidden from it. */
  const names = () =>
    chips().map(chip => {
      const copy = chip.cloneNode(true) as HTMLElement;
      copy.querySelectorAll('[aria-hidden="true"]').forEach(hidden => hidden.remove());
      return copy.textContent?.trim();
    });
  const newFolder = () => fixture.nativeElement.querySelector('[data-testid="thread-folders-new"] button') as HTMLButtonElement;
  const settle = async () => {
    await new Promise(resolve => setTimeout(resolve));
    fixture.detectChanges();
  };

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [ThreadFolderStripComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting()],
    });
    threads = TestBed.inject(ThreadListService);
    http = TestBed.inject(HttpTestingController);
    fixture = TestBed.createComponent(ThreadFolderStripComponent);
    fixture.componentRef.setInput('tab', 'active');
    fixture.detectChanges();
  });

  it('offers only a new folder while there are none', async () => {
    request().flush({ results: [] });
    await settle();

    expect(chips()).toEqual([]);
    expect(newFolder().textContent?.trim()).toBe('New folder');
  });

  it('counts what the tab shows, and says in words what icon and number mean', async () => {
    request().flush({ results: [makeGroup(), GAME] });
    await settle();
    expect(names()).toEqual(['All threads', 'Garden, 3 threads', 'Play test, Shared sandbox, 0 threads']);
    expect(chips()[2].querySelector('.strip__count')?.textContent).toBe('0');

    fixture.componentRef.setInput('tab', 'archived');
    fixture.detectChanges();
    expect(names()).toEqual(['All threads', 'Garden, 1 archived thread', 'Play test, Shared sandbox, 0 archived threads']);

    fixture.componentRef.setInput('tab', 'jobs');
    fixture.detectChanges();
    expect(names()).toEqual(['All threads', 'Garden', 'Play test, Shared sandbox']);
    expect(fixture.nativeElement.querySelector('.strip__count')).toBeNull();
  });

  it('presses one chip at a time', async () => {
    request().flush({ results: [makeGroup(), GAME] });
    await settle();
    const pressed = () => chips().map(chip => chip.getAttribute('aria-pressed'));
    expect(pressed()).toEqual(['true', 'false', 'false']);

    chips()[1].click();
    fixture.detectChanges();
    expect(threads.selectedGroupId()).toBe('garden');
    expect(pressed()).toEqual(['false', 'true', 'false']);

    chips()[0].click();
    fixture.detectChanges();
    expect(threads.selectedGroupId()).toBeNull();
    expect(pressed()).toEqual(['true', 'false', 'false']);
  });

  it('shows a folder once it is made', async () => {
    request().flush({ results: [] });
    await settle();
    newFolder().click();
    const dialog = TestBed.inject(ThreadFoldersService).nameDialog();
    expect(dialog).toEqual(expect.objectContaining({ group: null, scope: 'account' }));

    dialog!.onCreated!(makeGroup());
    expect(threads.selectedGroupId()).toBe('garden');
  });

  it('brings the chosen chip into view when it opens on a folder', async () => {
    const scrolled: string[] = [];
    // jsdom has no scrollIntoView to spy on.
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this.textContent ?? '');
    };
    try {
      threads.setGroupFilter('game');
      request().flush({ results: [makeGroup(), GAME] });
      await settle();
      expect(scrolled.at(-1)).toContain('Play test');
    } finally {
      delete (Element.prototype as Partial<Element>).scrollIntoView;
    }
  });

  it('drops a filter on a folder that is no longer there', async () => {
    threads.setGroupFilter('deleted-elsewhere');
    fixture.detectChanges();
    expect(threads.selectedGroupId()).toBe('deleted-elsewhere');

    request().flush({ results: [makeGroup()] });
    await settle();
    expect(threads.selectedGroupId()).toBeNull();
    expect(chips()[0].getAttribute('aria-pressed')).toBe('true');
  });

  it('says so when the folders do not load, and tries again', async () => {
    vi.spyOn(console, 'error').mockReturnValue(undefined);
    request().flush(null, { status: 500, statusText: 'Server Error' });
    await settle();
    expect(fixture.nativeElement.querySelector('[role="alert"]').textContent).toContain("Your folders couldn't be loaded.");

    (fixture.nativeElement.querySelector('[aria-label="Retry loading folders"]') as HTMLButtonElement).click();
    request().flush({ results: [makeGroup()] });
    await settle();
    expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
    expect(chips().length).toBe(2);
  });
});

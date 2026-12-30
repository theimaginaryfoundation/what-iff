import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { environment } from '@environments/environment';

import { ChatGroup } from '../../../core/models/chat-group.model';
import { ContextScope } from '../../../core/models/chat.model';
import { ChatGroupService } from '../../../core/services/chat-group.service';
import { NewThreadFolderFieldComponent } from './new-thread-folder-field.component';
import { NewThreadFolder } from './new-thread-folder.helpers';

const GROUPS_URL = `${environment.apiUrl}/chat-groups`;

function group(id: string, name: string, scope: ContextScope = 'account'): ChatGroup {
  return { id, name, context_scope: scope, thread_count: 0, archived_count: 0, hidden: false, created_at: '', updated_at: '' };
}

describe('NewThreadFolderFieldComponent', () => {
  const garden = group('g-garden', 'Garden');
  const playTest = group('g-play', 'Play test', 'sandbox');

  let fixture: ComponentFixture<NewThreadFolderFieldComponent>;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [NewThreadFolderFieldComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    fixture = TestBed.createComponent(NewThreadFolderFieldComponent);
    fixture.detectChanges();
  });

  afterEach(() => http.verify());

  async function load(...groups: ChatGroup[]): Promise<void> {
    const loading = TestBed.inject(ChatGroupService).load();
    http.expectOne(GROUPS_URL).flush({ results: groups });
    await loading;
    fixture.detectChanges();
  }

  function select(): HTMLSelectElement {
    return fixture.nativeElement.querySelector('[data-testid="new-thread-folder"]');
  }

  function nameInput(): HTMLInputElement | null {
    return fixture.nativeElement.querySelector('[data-testid="new-thread-folder-name"]');
  }

  function choose(label: string): void {
    const option = [...select().options].find(item => item.text.trim() === label);
    expect(option, `option ${label}`).toBeDefined();
    select().value = option!.value;
    select().dispatchEvent(new Event('change'));
    fixture.detectChanges();
  }

  function setChoice(choice: NewThreadFolder): void {
    fixture.componentRef.setInput('choice', choice);
    fixture.detectChanges();
  }

  function shown(): string {
    return select().selectedOptions[0].text.trim();
  }

  it('lists folders and shared sandboxes in groups of their own', async () => {
    await load(garden, playTest);

    const groups = [...select().querySelectorAll('optgroup')].map(item => [
      item.label,
      ...[...item.children].map(o => o.textContent?.trim()),
    ]);
    expect(groups).toEqual([
      ['Folders', 'Garden'],
      ['Shared sandboxes', 'Play test'],
    ]);
    expect(shown()).toBe('No folder');
  });

  it('has no empty groups, and still offers to make one', async () => {
    await load();

    expect(select().querySelector('optgroup')).toBeNull();
    expect([...select().options].map(o => o.text.trim())).toEqual(['No folder', 'New folder…', 'New shared sandbox…']);
  });

  it('chooses a folder, a shared sandbox and none', async () => {
    await load(garden, playTest);

    choose('Garden');
    expect(fixture.componentInstance.choice()).toEqual({ kind: 'existing', group: garden });
    choose('Play test');
    expect(fixture.componentInstance.choice()).toEqual({ kind: 'existing', group: playTest });
    choose('No folder');
    expect(fixture.componentInstance.choice()).toEqual({ kind: 'none' });
  });

  it('asks for the name of a new one and keeps it when only the kind changes', async () => {
    await load(garden);
    expect(nameInput()).toBeNull();

    choose('New folder…');
    expect(nameInput()?.closest('label')?.textContent).toContain('Folder name');
    nameInput()!.value = 'Orchard';
    nameInput()!.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    expect(fixture.componentInstance.choice()).toEqual({ kind: 'new', scope: 'account', name: 'Orchard' });

    choose('New shared sandbox…');
    expect(fixture.componentInstance.choice()).toEqual({ kind: 'new', scope: 'sandbox', name: 'Orchard' });
    expect(nameInput()?.closest('label')?.textContent).toContain('Shared sandbox name');
    expect(nameInput()?.value).toBe('Orchard');

    choose('Garden');
    expect(nameInput()).toBeNull();
  });

  it('shows a folder it was opened with before the list has loaded, and keeps it after', async () => {
    setChoice({ kind: 'existing', group: garden });
    expect(shown()).toBe('Garden');

    await load(garden, playTest);
    expect(shown()).toBe('Garden');
  });

  it('falls back to no folder and says so when the chosen one is gone', async () => {
    setChoice({ kind: 'existing', group: garden });
    await load(playTest);
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.componentInstance.choice().kind).toBe('none');
    expect(shown()).toBe('No folder');
    expect(fixture.nativeElement.querySelector('[role="status"]').textContent).toContain('“Garden” no longer exists');

    choose('Play test');
    expect(fixture.nativeElement.querySelector('[role="status"]').textContent.trim()).toBe('');
  });

  it('says when the folders could not be loaded and loads them again on request', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const failing = TestBed.inject(ChatGroupService).load();
    http.expectOne(GROUPS_URL).flush('boom', { status: 500, statusText: 'Server Error' });
    await failing;
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('[role="status"]').textContent).toContain("couldn't be loaded");

    (fixture.nativeElement.querySelector('ui-button button') as HTMLButtonElement).click();
    http.expectOne(GROUPS_URL).flush({ results: [garden] });
    await vi.waitFor(() => expect(TestBed.inject(ChatGroupService).loaded()).toBe(true));
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('ui-button')).toBeNull();
    choose('Garden');
  });
});

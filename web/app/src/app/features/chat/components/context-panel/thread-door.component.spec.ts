import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { SandboxDoor, SandboxDoorItem, SandboxDoorPreview, SandboxDoorPreviewItem } from '../../../../core/models/sandbox-door.model';
import { ConfirmationService } from '../../../../core/services/confirmation.service';
import { RightPanelService } from '../../../../core/services/right-panel.service';
import { ContextPanelService } from '../../services/context-panel.service';
import { ThreadDoorService } from '../../services/thread-door.service';
import { ThreadDoorComponent } from './thread-door.component';

const URL = '/chat/chat-1/sandbox-door';

const NO_DOOR: SandboxDoor = { rule: '', audience: '', open: false, items: [] };

function item(partial: Partial<SandboxDoorItem>): SandboxDoorItem {
  return {
    id: 'i1',
    memory_id: 'm1',
    content: 'Marcus may bring his sister.',
    reason: 'unclear',
    private: false,
    status: 'waiting',
    created_at: '',
    ...partial,
  };
}

function tried(partial: Partial<SandboxDoorPreviewItem>): SandboxDoorPreviewItem {
  return { memory_id: 'm1', content: 'text', verdict: 'pass', reason: 'why', private: false, ruled: false, ...partial };
}

describe('ThreadDoorComponent', () => {
  let fixture: ComponentFixture<ThreadDoorComponent>;
  let http: HttpTestingController;
  let confirm: ReturnType<typeof vi.fn>;

  const card = () => fixture.nativeElement as HTMLElement;
  // The dialog is shown at the end of the page's body.
  const dialog = () => document.querySelector('[role=dialog]') as HTMLElement | null;
  const button = (root: ParentNode, text: string) =>
    Array.from(root.querySelectorAll('button')).find(b => b.textContent?.trim() === text || b.getAttribute('aria-label') === text)!;
  const request = (method: string, path = '', url = URL) => http.expectOne(r => r.method === method && r.url.endsWith(url + path));

  async function tryIt(items: SandboxDoorPreviewItem[], more: Partial<SandboxDoorPreview> = {}): Promise<void> {
    button(dialog()!, dialog()!.textContent?.includes('Try it again') ? 'Try it again' : 'Try it on my memories').click();
    request('POST', '/preview').flush({ items, ...more });
    await settle();
  }

  async function settle(): Promise<void> {
    await new Promise(resolve => setTimeout(resolve));
    await fixture.whenStable();
    fixture.detectChanges();
  }

  async function show(door: SandboxDoor): Promise<void> {
    fixture.detectChanges();
    request('GET').flush(door);
    await settle();
  }

  async function open(door: SandboxDoor): Promise<HTMLElement> {
    await show(door);
    (card().querySelector('[data-testid=thread-door-edit] button') as HTMLButtonElement).click();
    await settle();
    return dialog()!;
  }

  function type(selector: string, value: string): void {
    const field = dialog()!.querySelector(selector) as HTMLInputElement;
    field.value = value;
    field.dispatchEvent(new Event('input'));
    fixture.detectChanges();
  }

  beforeEach(() => {
    confirm = vi.fn().mockResolvedValue(true);
    TestBed.configureTestingModule({
      imports: [ThreadDoorComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(),
        provideHttpClientTesting(),
        ContextPanelService,
        { provide: RightPanelService, useValue: { setVisible: vi.fn() } },
        { provide: ConfirmationService, useValue: { confirm } },
      ],
    });
    http = TestBed.inject(HttpTestingController);
    fixture = TestBed.createComponent(ThreadDoorComponent);
    fixture.componentRef.setInput('chatId', 'chat-1');
  });

  afterEach(() => {
    http.verify();
    fixture.destroy();
  });

  it('says what the wall does, with and without a door', async () => {
    await show(NO_DOOR);
    expect(card().textContent).toContain('Nothing from your account comes in.');
    expect(card().textContent).toContain('Let some memories in…');
    expect(card().querySelector('[data-testid=thread-door-waiting]')).toBeNull();

    TestBed.inject(ContextPanelService).refreshFiles();
    await show({ rule: 'x', audience: '', open: true, items: [item({}), item({ id: 'i2', status: 'let_in' })] });
    expect(card().textContent).toContain('Memories your rule allows can come in.');
    expect(card().querySelector('[data-testid=thread-door-waiting]')?.textContent).toContain('1 waiting for you');
  });

  it('tries a rule before saving it, and saves the corrections with it', async () => {
    await open(NO_DOOR);
    expect(button(dialog()!, 'Save').disabled).toBe(true);
    type('#thread-door-rule', '  only the campaign ');
    expect(button(dialog()!, 'Save').disabled).toBe(true); // for whom?
    type('#thread-door-audience', 'four players');
    button(dialog()!, 'Try it on my memories').click();
    const preview = request('POST', '/preview');
    expect(preview.request.body).toEqual({ rule: 'only the campaign', audience: 'four players' });
    preview.flush({
      items: [
        tried({ memory_id: 'm1', content: 'The party sleeps in Saltmere.' }),
        tried({ memory_id: 'm2', content: 'Dominic sees a therapist.', verdict: 'ask', private: true }),
        tried({ memory_id: 'm3', content: 'Marcus is slow.', verdict: 'hold' }),
      ],
    });
    await settle();

    const headings = Array.from(dialog()!.querySelectorAll('h3')).map(h => h.textContent?.trim());
    expect(headings).toEqual(['Would come in (1)', "You'd be asked (1)", 'Stays out (1)']);
    expect(dialog()!.querySelector('[data-verdict=ask]')?.textContent).toContain('Private');
    const row = (verdict: string) => dialog()!.querySelector(`[data-verdict=${verdict}]`)!;
    button(row('pass'), 'Keep it out').click();
    button(row('ask'), 'Keep it out').click();
    button(row('hold'), 'Let it in').click();
    fixture.detectChanges();
    button(row('hold'), 'Let it in').click(); // taken back
    fixture.detectChanges();

    button(dialog()!, 'Save').click();
    const save = request('PUT');
    expect(save.request.body).toEqual({
      rule: 'only the campaign',
      audience: 'four players',
      open: true,
      rulings: [
        { memory_id: 'm1', content: 'The party sleeps in Saltmere.', allow: false, private: false },
        { memory_id: 'm2', content: 'Dominic sees a therapist.', allow: false, private: true },
      ],
    });
    save.flush({ rule: 'only the campaign', audience: 'four players', open: true, items: [] });
    await settle();
    expect(dialog()).toBeNull();
    expect(card().textContent).toContain('Memories your rule allows can come in.');
  });

  it('marks a result as old once the rule changed', async () => {
    await open({ ...NO_DOOR, rule: 'a', open: true });
    button(dialog()!, 'Try it on my memories').click();
    request('POST', '/preview').flush({ items: [] });
    await settle();
    expect(dialog()!.textContent).toContain('You have no memories to try it on yet.');
    expect(dialog()!.textContent).not.toContain('You changed this');
    type('#thread-door-rule', 'b');
    expect(dialog()!.textContent).toContain('You changed this since you tried it.');
  });

  it('takes answers about what waits, and takes them back', async () => {
    await open({ rule: 'x', audience: '', open: true, items: [item({ private: true })] });
    expect(dialog()!.textContent).toContain('Waiting for you (1)');
    button(dialog()!, 'Keep out: Marcus may bring his sister.').click();
    const put = request('PUT', '/items/i1');
    expect(put.request.body).toEqual({ content: 'Marcus may bring his sister.', allow: false });
    put.flush(item({ status: 'kept_out' }));
    await settle();
    expect(dialog()!.textContent).toContain('Your answers (1)');
    expect(dialog()!.textContent).toContain('You kept it out.');

    button(dialog()!, 'Take back your answer about: Marcus may bring his sister.').click();
    request('DELETE', '/items/i1').flush(null);
    await settle();
    expect(dialog()!.textContent).not.toContain('Your answers');
  });

  it('keeps the dialog and says why when saving fails', async () => {
    await open({ rule: 'x', audience: '', open: false, items: [] });
    button(dialog()!, 'Save').click();
    request('PUT').flush(
      { error: { code: 'conflict', message: 'A memory changed since it was shown.' } },
      { status: 409, statusText: 'Conflict' },
    );
    await settle();
    expect(dialog()!.querySelector('[role=alert]')?.textContent).toBeTruthy();
  });

  it('does not claim to know what comes in before it does', async () => {
    fixture.detectChanges();
    expect(card().textContent).toContain('Checking what may come in…');
    request('GET').flush(null, { status: 500, statusText: 'Server Error' });
    await settle();
    expect(card().textContent).toContain("isn't known");
    expect(card().textContent).not.toContain('Nothing from your account comes in');
    button(card(), 'Try again').click();
    await show(NO_DOOR);
    expect(card().textContent).toContain('Nothing from your account comes in.');
    expect(card().querySelector('[role=alert]')).toBeNull();
  });

  it('never saves the rule of one thread to another', async () => {
    await open(NO_DOOR);
    type('#thread-door-rule', 'anything about my family');
    fixture.componentRef.setInput('chatId', 'chat-2');
    fixture.detectChanges();
    request('GET', '', '/chat/chat-2/sandbox-door').flush(NO_DOOR);
    await settle();
    expect(dialog()).toBeNull();

    fixture.componentRef.setInput('chatId', 'chat-1');
    fixture.detectChanges();
    request('GET').flush(NO_DOOR);
    await settle();
    expect(dialog()).toBeNull(); // nor does it come back
  });

  it('takes back a yes that was given for other people', async () => {
    await open({
      rule: 'x',
      audience: 'Hannah',
      open: true,
      items: [
        item({ id: 'a', memory_id: 'ma', status: 'let_in', private: true }),
        item({ id: 'b', memory_id: 'mb', status: 'let_in' }),
        item({ id: 'c', memory_id: 'mc', status: 'kept_out' }),
      ],
    });
    const notice = () => dialog()!.querySelector('[data-testid=thread-door-lapsing]')?.textContent ?? '';
    await tryIt([tried({ memory_id: 'm1', content: 'one', verdict: 'ask' }), tried({ memory_id: 'm2', content: 'two', verdict: 'pass' })]);
    const row = (verdict: string) => dialog()!.querySelector(`[data-verdict=${verdict}]`)!;
    button(row('ask'), 'Let it in').click();
    button(row('pass'), 'Keep it out').click();
    fixture.detectChanges();
    expect(notice()).toBe('');

    type('#thread-door-rule', 'y');
    expect(notice()).toContain('1 memory you let in waits'); // the private one
    expect(dialog()!.querySelector('[data-testid=thread-door-voided]')).toBeNull();
    type('#thread-door-audience', 'everybody on Discord');
    expect(notice()).toContain('2 memories you let in wait');
    expect(dialog()!.querySelector('[data-testid=thread-door-voided]')?.textContent).toContain('1 memory you just let in no longer counts');
    expect(button(row('ask'), 'Let it in').getAttribute('aria-pressed')).toBe('false');
    button(dialog()!, 'Save').click();
    const save = request('PUT');
    expect(save.request.body.rulings).toEqual([{ memory_id: 'm2', content: 'two', allow: false, private: false }]);

    fixture.detectChanges();
    // While it is on its way the dialog stays, so a failure is seen.
    expect(button(dialog()!, 'Cancel').disabled).toBe(true);
    dialog()!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    save.flush(null, { status: 500, statusText: 'Server Error' });
    await settle();
    expect(dialog()!.querySelector('[role=alert]')).not.toBeNull();
    expect(confirm).not.toHaveBeenCalled();
  });

  it('keeps an answer only for the text it was about', async () => {
    await open({ rule: 'x', audience: 'a', open: true, items: [] });
    await tryIt([
      tried({ memory_id: 'm1', content: 'Dana was born in May.', verdict: 'ask' }),
      tried({ memory_id: 'm2', content: 'same', verdict: 'ask' }),
    ]);
    for (const row of dialog()!.querySelectorAll('[data-verdict=ask]')) button(row, 'Let it in').click();
    fixture.detectChanges();
    await tryIt([
      tried({ memory_id: 'm1', content: 'Dana was born in May and sees a therapist.', verdict: 'pass' }),
      tried({ memory_id: 'm2', content: 'same', verdict: 'pass' }),
    ]);
    expect(dialog()!.querySelector('[data-testid=thread-door-dropped]')?.textContent).toContain('1 of your answers is gone');
    const pressed = Array.from(dialog()!.querySelectorAll('[data-verdict=pass]')).map(r =>
      r.querySelector('[aria-pressed=true]')?.textContent?.trim(),
    );
    expect(pressed).toEqual([undefined, 'Let it in']); // the one that stands is still in sight
    button(dialog()!, 'Save').click();
    const save = request('PUT');
    expect(save.request.body.rulings.map((r: { memory_id: string }) => r.memory_id)).toEqual(['m2']);
    save.flush({ rule: 'x', audience: 'a', open: true, items: [] });
    await settle();
  });

  it('takes the last word about a memory that is on screen twice', async () => {
    const waits = item({ id: 'i1', memory_id: 'm1', content: 'one', private: true });
    await open({ rule: 'x', audience: 'a', open: true, items: [waits] });
    await tryIt([tried({ memory_id: 'm1', content: 'one', verdict: 'ask', private: true })]);
    button(dialog()!.querySelector('[data-verdict=ask]')!, 'Let it in').click();
    fixture.detectChanges();
    button(dialog()!, 'Keep out: one').click();
    request('PUT', '/items/i1').flush({ ...waits, status: 'kept_out' });
    await settle();
    expect(button(dialog()!.querySelector('[data-verdict=ask]')!, 'Let it in').getAttribute('aria-pressed')).toBe('false');
    button(dialog()!, 'Save').click();
    const save = request('PUT');
    expect(save.request.body.rulings).toEqual([]);
    save.flush({ rule: 'x', audience: 'a', open: true, items: [] });
    await settle();
  });

  it('does not let a slow load undo what was saved after it', async () => {
    await open({ rule: 'x', audience: 'a', open: true, items: [] });
    TestBed.inject(ContextPanelService).refreshFiles();
    fixture.detectChanges();
    const slow = request('GET');
    type('#thread-door-rule', 'y');
    button(dialog()!, 'Save').click();
    request('PUT').flush({ rule: 'y', audience: 'a', open: false, items: [] });
    await settle();
    slow.flush({ rule: 'x', audience: 'a', open: true, items: [] });
    await settle();
    expect(TestBed.inject(ThreadDoorService).door()?.rule).toBe('y');
  });

  it('does not bring the old thread back when an answer fails after leaving it', async () => {
    await open({ rule: 'x', audience: 'a', open: true, items: [item({ content: 'old' })] });
    button(dialog()!, 'Let in: old').click();
    const put = request('PUT', '/items/i1');
    fixture.componentRef.setInput('chatId', 'chat-2');
    fixture.detectChanges();
    request('GET', '', '/chat/chat-2/sandbox-door').flush(NO_DOOR);
    await settle();
    put.flush(null, { status: 409, statusText: 'Conflict' });
    await settle();
    expect(card().textContent).toContain('Nothing from your account comes in.');
  });

  it('says what could not be checked, and what checks', async () => {
    await open({ rule: 'x', audience: 'a', open: true, items: [] });
    await tryIt([tried({ verdict: 'unchecked', reason: '' })], { untested_model: 'tiny-local' });
    expect(dialog()!.textContent).toContain("Couldn't be checked (1)");
    expect(dialog()!.textContent).toContain('The model gave no answer about this one.');
    expect(dialog()!.querySelector('[data-testid=thread-door-untested]')?.textContent).toContain('tiny-local');
    button(dialog()!, 'Let it in').click();
    fixture.detectChanges();
    button(dialog()!, 'Save').click();
    const save = request('PUT');
    expect(save.request.body.rulings[0].private).toBe(true); // nothing says it is not
    save.flush({ rule: 'x', audience: 'a', open: true, items: [] });
    await settle();
  });

  it('keeps the focus near an answered memory', async () => {
    const waits = [item({ id: 'i1', content: 'one' }), item({ id: 'i2', content: 'two' })];
    await open({ rule: 'x', audience: 'a', open: true, items: [...waits, item({ id: 'i3', content: 'three', status: 'held' })] });
    const answer = async (label: string, id: string, status: SandboxDoorItem['status']) => {
      const pressed = button(dialog()!, label);
      pressed.focus();
      pressed.click();
      request('PUT', `/items/${id}`).flush(item({ id, content: label.split(': ')[1], status }));
      await settle();
    };
    await answer('Keep out: one', 'i1', 'kept_out');
    expect(document.activeElement?.getAttribute('aria-label')).toBe('Let in: two');
    await answer('Let in: two', 'i2', 'let_in');
    expect(document.activeElement?.id).toBe('thread-door-rule');

    expect(dialog()!.textContent).toContain('Stopped by the check (1)');
    await answer('Let in: three', 'i3', 'let_in');
    expect(dialog()!.textContent).not.toContain('Stopped by the check');
    expect(dialog()!.textContent).toContain('Your answers (3)');
  });

  it('shows what a memory says now when it changed under an answer', async () => {
    await open({ rule: 'x', audience: 'a', open: true, items: [item({ content: 'old' })] });
    button(dialog()!, 'Let in: old').click();
    request('PUT', '/items/i1').flush({ message: 'A memory changed since it was shown.' }, { status: 409, statusText: 'Conflict' });
    await settle();
    request('GET').flush({ rule: 'x', audience: 'a', open: true, items: [item({ content: 'new' })] });
    await settle();
    expect(button(dialog()!, 'Let in: new')).toBeTruthy();
    expect(dialog()!.querySelector('[role=alert]')?.textContent).toContain('changed');
  });

  it('asks before an accidental dismiss loses changes', async () => {
    await open({ rule: 'x', audience: '', open: true, items: [] });
    type('#thread-door-rule', 'y');
    confirm.mockResolvedValue(false);
    dialog()!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    await settle();
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(dialog()).not.toBeNull();
    button(dialog()!, 'Cancel').click();
    await settle();
    expect(dialog()).toBeNull();
  });
});

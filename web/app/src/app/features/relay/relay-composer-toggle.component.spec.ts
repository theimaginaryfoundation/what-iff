import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { Subject, of } from 'rxjs';

import { Chat } from '../../core/models/chat.model';
import { ContextPanelService } from '../chat/services/context-panel.service';
import { provideTestChatGroups } from '../../core/services/chat-groups.test-fixtures';
import { RelayComposerBinding, RelayComposerToggleComponent } from './relay-composer-toggle.component';

interface ChatState {
  bindings: RelayComposerBinding[];
  pending_binding_ids: string[];
}

const stateOf = (id: string, armed = false): ChatState => ({
  bindings: [{ id, status: 'active', allow_unrestricted: false }],
  pending_binding_ids: armed ? [id] : [],
});

/** The toggle loads with plain promises, which zoneless whenStable does not track. */
async function settle(): Promise<void> {
  for (let i = 0; i < 3; i++) await new Promise(r => setTimeout(r, 0));
}

describe('RelayComposerToggleComponent when the chat changes', () => {
  const activeChatId = signal<string | null>('chat-1');
  const activeChat = signal<Pick<Chat, 'id' | 'context_scope'>>({ id: 'chat-1', context_scope: 'sandbox' });
  let states: Record<string, Subject<ChatState>>;
  let save: Subject<void>;
  let fixture: ComponentFixture<RelayComposerToggleComponent<RelayComposerBinding>>;
  let component: RelayComposerToggleComponent<RelayComposerBinding>;

  async function answer(chatId: string, state: ChatState): Promise<void> {
    states[chatId].next(state);
    states[chatId].complete();
    await settle();
    fixture.detectChanges();
  }

  async function open(chatId: string | null): Promise<void> {
    activeChatId.set(chatId);
    fixture.detectChanges();
    await settle();
  }

  const labels = () => component.bindings().map(b => b.id);

  beforeEach(async () => {
    activeChatId.set('chat-1');
    activeChat.set({ id: 'chat-1', context_scope: 'sandbox' });
    states = { 'chat-1': new Subject(), 'chat-2': new Subject() };
    save = new Subject<void>();
    TestBed.configureTestingModule({
      imports: [RelayComposerToggleComponent],
      providers: [
        provideRouter([]),
        provideTestChatGroups(),
        {
          provide: ContextPanelService,
          useValue: { activeChatId, latestBreakdown: signal(null), activeChat },
        },
      ],
    });
    fixture = TestBed.createComponent<RelayComposerToggleComponent<RelayComposerBinding>>(RelayComposerToggleComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('source', {
      api: { available: () => of(true), chatState: (id: string) => states[id], setPostNextReply: () => save },
      platform: 'Relay',
      tab: 'relay',
      triggers: 'tags',
      label: (b: RelayComposerBinding) => b.id,
    });
    fixture.detectChanges();
    await settle();
  });

  it('drops the last chat’s channels at once, before the new chat has answered', async () => {
    await answer('chat-1', stateOf('b1', true));
    expect(fixture.nativeElement.querySelector('input')).toBeTruthy();

    await open('chat-2');
    fixture.detectChanges();
    expect(component.bindings()).toEqual([]);
    expect(component.pending().size).toBe(0);
    expect(fixture.nativeElement.querySelector('input')).toBeNull();
  });

  it('says that the channel is paused once the thread left a sandbox it was acknowledged for', async () => {
    const acknowledged = stateOf('b1');
    acknowledged.bindings[0].allow_unrestricted = true;
    await answer('chat-1', acknowledged);
    const note = () => (fixture.nativeElement as HTMLElement).querySelector('[data-testid="relay-paused-note"]');
    expect(note()).toBeNull();

    states['chat-1'] = new Subject();
    activeChat.set({ id: 'chat-1', context_scope: 'account' });
    fixture.detectChanges();
    await settle();
    await answer('chat-1', stateOf('b1'));
    expect(note()?.textContent).toContain('This thread is no longer sandboxed');
  });

  it('ignores an answer for a chat that is no longer open', async () => {
    await open('chat-2');
    await answer('chat-2', stateOf('b2'));
    await answer('chat-1', stateOf('b1', true));
    expect(labels()).toEqual(['b2']);
    expect(component.pending().size).toBe(0);
  });

  it('ignores a failure for a chat that is no longer open', async () => {
    await open('chat-2');
    await answer('chat-2', stateOf('b2'));
    states['chat-1'].error(new Error('late failure'));
    await settle();
    expect(labels()).toEqual(['b2']);
  });

  it.each(['saves', 'fails'])('leaves the open chat alone when a toggle in the last one %s late', async outcome => {
    await answer('chat-1', stateOf('b1'));
    const box = fixture.nativeElement.querySelector('input') as HTMLInputElement;
    box.checked = true;
    const toggled = component.toggle(component.bindings()[0], box);
    expect(component.saving()).toBe(true);

    await open('chat-2');
    await answer('chat-2', stateOf('b2'));
    expect(component.saving()).toBe(false);

    if (outcome === 'saves') {
      save.next();
      save.complete();
    } else {
      save.error(new Error('late failure'));
    }
    await toggled;
    expect(labels()).toEqual(['b2']);
    expect(component.pending().size).toBe(0);
    expect(component.error()).toBeNull();
    expect(component.saving()).toBe(false);
  });
});

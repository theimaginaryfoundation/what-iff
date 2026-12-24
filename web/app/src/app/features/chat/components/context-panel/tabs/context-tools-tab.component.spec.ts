import type { MockedObject } from 'vitest';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { Subject, of, throwError } from 'rxjs';

import { ChatService } from '../../../../../core/services/chat.service';
import { MCPServerService } from '../../../../../core/services/mcp-server.service';
import { RightPanelService } from '../../../../../core/services/right-panel.service';
import { ToolService } from '../../../../../core/services/tool.service';
import { RitualService } from '../../../../../core/services/ritual.service';
import { ContextPanelService } from '../../../services/context-panel.service';
import { ContextToolsTabComponent } from './context-tools-tab.component';

describe('ContextToolsTabComponent', () => {
  let fixture: ComponentFixture<ContextToolsTabComponent>;

  beforeEach(async () => {
    const chatService = {
      patchChat: vi.fn().mockName('ChatService.patchChat'),
    };
    chatService.patchChat.mockReturnValue(
      of({
        id: 'chat-1',
        user_id: 'user-1',
        name: 'Thread',
        disabled_tools: ['web_search'],
        created_at: '',
        updated_at: '',
      }),
    );
    const toolService = {
      listTools: vi.fn().mockName('ToolService.listTools'),
    };
    toolService.listTools.mockReturnValue(
      of([
        {
          name: 'web_search',
          description: 'Search the web for current information.',
          guide: 'Ask for recent results only, or limit it to certain sites.',
          group: 'activities',
        },
        {
          name: 'update_scratchpad',
          description: "Update this personality's working notes, which persist across conversations using the same personality.",
          group: 'memory',
        },
      ]),
    );
    const mcpService = {
      listActiveForChat: vi.fn().mockName('MCPServerService.listActiveForChat'),
      listAvailableForChat: vi.fn().mockName('MCPServerService.listAvailableForChat'),
      addToChat: vi.fn().mockName('MCPServerService.addToChat'),
      removeFromChat: vi.fn().mockName('MCPServerService.removeFromChat'),
    };
    mcpService.listActiveForChat.mockReturnValue(of([]));
    mcpService.listAvailableForChat.mockReturnValue(of({ results: [], total_count: 0, page: 1 }));
    mcpService.addToChat.mockReturnValue(of(void 0));
    mcpService.removeFromChat.mockReturnValue(of(void 0));

    const ritualService = {
      listLoadedSkills: vi.fn().mockName('RitualService.listLoadedSkills'),
      unloadSkill: vi.fn().mockName('RitualService.unloadSkill'),
    };
    ritualService.listLoadedSkills.mockReturnValue(
      of([{ id: 'skill-1', slug: 'pdf-forms', name: 'PDF Forms', description: 'Fill PDF forms.' }]),
    );
    ritualService.unloadSkill.mockReturnValue(of(void 0));

    await TestBed.configureTestingModule({
      imports: [ContextToolsTabComponent],
      providers: [
        provideZonelessChangeDetection(),
        ContextPanelService,
        { provide: RitualService, useValue: ritualService },
        {
          provide: RightPanelService,
          useValue: {
            setVisible: vi.fn().mockName('RightPanelService.setVisible'),
          },
        },
        { provide: ChatService, useValue: chatService },
        { provide: ToolService, useValue: toolService },
        { provide: MCPServerService, useValue: mcpService },
      ],
    }).compileComponents();

    // Open both sections, as a returning visitor who opened them would see them.
    localStorage.setItem('whatiff.contextTools.expandedGroups', JSON.stringify(['memory', 'activities']));
    fixture = TestBed.createComponent(ContextToolsTabComponent);
    fixture.componentRef.setInput('chat', {
      id: 'chat-1',
      user_id: 'user-1',
      name: 'Thread',
      disabled_tools: [],
      created_at: '',
      updated_at: '',
    });
    fixture.componentRef.setInput('toolCalls', [
      {
        id: 'tool-call-1',
        chat_message_id: 'message-1',
        tool_name: 'web_search',
        tool_input: '{"query":"Austin vs Seattle cost of living 2026"}',
        tool_output: '',
        tool_error: '',
        created_at: '2026-04-04T13:03:00Z',
        updated_at: '2026-04-04T13:03:00Z',
      },
    ]);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  });

  it('renders available tools with descriptions returned by the tools API', () => {
    expect(fixture.nativeElement.textContent).toContain('Available tools');
    expect(fixture.nativeElement.textContent).toContain('Tool call history');
    const labels = fixture.nativeElement.querySelectorAll('.tool-item');
    expect(labels.length).toBe(2);
    expect(fixture.nativeElement.textContent).toContain('Search the web for current information.');
    expect(fixture.nativeElement.textContent).toContain('Web Search');
    expect(fixture.nativeElement.textContent).toContain(
      "Update this personality's working notes, which persist across conversations using the same personality.",
    );
    expect(fixture.nativeElement.textContent).not.toContain('Austin vs Seattle cost of living 2026');
  });

  afterEach(() => localStorage.removeItem('whatiff.contextTools.expandedGroups'));

  it('shows what each tool can do as its tooltip', () => {
    const [scratchpad, webSearch] = Array.from(fixture.nativeElement.querySelectorAll('.tool-item')) as HTMLElement[];
    webSearch.dispatchEvent(new Event('mouseenter'));
    const tooltip = document.body.querySelector(`#${webSearch.getAttribute('aria-describedby')}`);
    expect(tooltip?.textContent).toBe('Ask for recent results only, or limit it to certain sites.');
    webSearch.dispatchEvent(new Event('mouseleave'));

    // A tool without a guide gets no tooltip.
    scratchpad.dispatchEvent(new Event('mouseenter'));
    expect(scratchpad.hasAttribute('aria-describedby')).toBe(false);
  });

  describe('tool groups', () => {
    function groupHeaders(): string[] {
      return Array.from(fixture.nativeElement.querySelectorAll('.tool-group__name') as NodeListOf<HTMLElement>).map(e =>
        e.textContent!.trim(),
      );
    }

    it('lists tools under their sections in a fixed order, unknown groups last', () => {
      const toolService = TestBed.inject(ToolService) as MockedObject<ToolService>;
      fixture.componentInstance.tools.set([
        { name: 'web_search', description: 'Search.', group: 'activities' },
        { name: 'mystery_tool', description: 'A build tool.' },
        { name: 'update_scratchpad', description: 'Notes.', group: 'memory' },
        { name: 'create_memory', description: 'Remember.', group: 'memory' },
      ]);
      fixture.detectChanges();
      expect(toolService.listTools).toHaveBeenCalled();
      expect(groupHeaders()).toEqual(['Memory', 'Activities', 'Other']);
      const memory = fixture.nativeElement.querySelector('[data-testid="tool-group-memory"]') as HTMLElement;
      expect(memory.querySelectorAll('.tool-item').length).toBe(2);
    });

    it('starts sections closed and remembers the ones opened', () => {
      localStorage.removeItem('whatiff.contextTools.expandedGroups');
      const fresh = TestBed.createComponent(ContextToolsTabComponent);
      fresh.componentInstance.tools.set([{ name: 'web_search', description: 'Search.', group: 'activities' }]);
      fresh.detectChanges();
      const toggle = fresh.nativeElement.querySelector('.tool-group__toggle') as HTMLButtonElement;
      expect(toggle.getAttribute('aria-expanded')).toBe('false');
      expect(fresh.nativeElement.querySelectorAll('.tool-item').length).toBe(0);

      toggle.click();
      fresh.detectChanges();
      expect(toggle.getAttribute('aria-expanded')).toBe('true');
      expect(fresh.nativeElement.querySelectorAll('.tool-item').length).toBe(1);
      expect(JSON.parse(localStorage.getItem('whatiff.contextTools.expandedGroups')!)).toEqual(['activities']);
      fresh.destroy();
    });

    it('shows how many tools in a section are on', () => {
      fixture.componentRef.setInput('chat', {
        id: 'chat-1',
        user_id: 'user-1',
        name: 'Thread',
        disabled_tools: ['web_search'],
        created_at: '',
        updated_at: '',
      });
      fixture.detectChanges();
      const counts = Array.from(fixture.nativeElement.querySelectorAll('.tool-group__count') as NodeListOf<HTMLElement>).map(e =>
        e.textContent!.trim(),
      );
      expect(counts).toEqual(['On', 'Off']);
    });

    it('turns a whole section off in one update', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      fixture.componentInstance.tools.set([
        { name: 'update_scratchpad', description: 'Notes.', group: 'memory' },
        { name: 'create_memory', description: 'Remember.', group: 'memory' },
        { name: 'web_search', description: 'Search.', group: 'activities' },
      ]);
      fixture.detectChanges();
      const box = fixture.nativeElement.querySelector('[data-testid="tool-group-toggle-memory"]') as HTMLInputElement;
      expect(box.checked).toBe(true);
      box.click();
      await fixture.whenStable();

      expect(chatService.patchChat).toHaveBeenCalledTimes(1);
      const patch = chatService.patchChat.mock.calls[0][1] as { disabled_tools: string[] };
      expect([...patch.disabled_tools].sort()).toEqual(['create_memory', 'update_scratchpad']);
    });

    it('puts the boxes back when the save fails', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      chatService.patchChat.mockReturnValueOnce(throwError(() => new Error('offline')));
      const box = fixture.nativeElement.querySelector('[data-testid="tool-group-toggle-memory"]') as HTMLInputElement;
      box.click();
      fixture.detectChanges();
      expect(fixture.componentInstance.isToolEnabled('update_scratchpad')).toBe(false);
      await new Promise(resolve => setTimeout(resolve));
      fixture.detectChanges();

      expect(box.checked).toBe(true);
      expect(fixture.componentInstance.isToolEnabled('update_scratchpad')).toBe(true);
      expect(fixture.componentInstance.error()).toBeTruthy();
    });

    it('sends a change made while a save is under way with the earlier one', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      const first = new Subject<unknown>();
      chatService.patchChat.mockReturnValueOnce(first);
      chatService.patchChat.mockReturnValueOnce(
        of({
          id: 'chat-1',
          user_id: 'user-1',
          name: 'Thread',
          disabled_tools: ['update_scratchpad', 'web_search'],
          created_at: '',
          updated_at: '',
        }),
      );

      const memory = fixture.componentInstance.setToolsEnabled([{ name: 'update_scratchpad' }], false);
      await new Promise(resolve => setTimeout(resolve));
      expect(chatService.patchChat).toHaveBeenCalledTimes(1);
      const activities = fixture.componentInstance.setToolsEnabled([{ name: 'web_search' }], false);
      expect(fixture.componentInstance.isToolEnabled('update_scratchpad')).toBe(false);
      expect(fixture.componentInstance.isToolEnabled('web_search')).toBe(false);

      // The first save answers with only its own change; the second must still carry both.
      first.next({
        id: 'chat-1',
        user_id: 'user-1',
        name: 'Thread',
        disabled_tools: ['update_scratchpad'],
        created_at: '',
        updated_at: '',
      });
      first.complete();
      await memory;
      await activities;
      expect(chatService.patchChat).toHaveBeenCalledTimes(2);
      const second = chatService.patchChat.mock.calls[1][1] as { disabled_tools: string[] };
      expect([...second.disabled_tools].sort()).toEqual(['update_scratchpad', 'web_search']);
    });

    it('hands the saved chat to the session, and clears the error of an earlier save', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      chatService.patchChat.mockReturnValueOnce(throwError(() => new Error('offline')));
      await fixture.componentInstance.toggleTool('web_search', false);
      expect(fixture.componentInstance.error()).toBe('offline');

      TestBed.inject(ContextPanelService).setActiveChat(fixture.componentInstance.chat());
      await fixture.componentInstance.toggleTool('web_search', false);
      expect(TestBed.inject(ContextPanelService).threadUpdate()?.disabled_tools).toEqual(['web_search']);
      expect(fixture.componentInstance.error()).toBeNull();
    });

    it('keeps another setting of the thread that changed while the tools were saving', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      const context = TestBed.inject(ContextPanelService);
      const answer = new Subject<unknown>();
      chatService.patchChat.mockReturnValueOnce(answer);
      const chat = fixture.componentInstance.chat()!;
      context.setActiveChat({ ...chat, context_depth: null });
      const saved = fixture.componentInstance.toggleTool('web_search', false);
      await new Promise(resolve => setTimeout(resolve));
      context.setActiveChat({ ...chat, context_depth: 'extended' });
      answer.next({ ...chat, context_depth: null, disabled_tools: ['web_search'] });
      answer.complete();
      await saved;

      expect(context.threadUpdate()).toMatchObject({ context_depth: 'extended', disabled_tools: ['web_search'] });
    });

    it('hands over a save that finishes after the tab closed, unless another thread is open', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      const context = TestBed.inject(ContextPanelService);
      const answers = [new Subject<unknown>(), new Subject<unknown>()];
      chatService.patchChat.mockReturnValueOnce(answers[0]).mockReturnValueOnce(answers[1]);
      const chat = fixture.componentInstance.chat()!;
      context.setActiveChat(chat);
      const first = fixture.componentInstance.toggleTool('web_search', false);
      await new Promise(resolve => setTimeout(resolve));
      const second = fixture.componentInstance.toggleTool('update_scratchpad', false);
      fixture.destroy();
      answers[0].next({ ...chat, disabled_tools: ['web_search'] });
      answers[0].complete();
      await first;
      expect(context.threadUpdate()?.disabled_tools).toEqual(['web_search']);

      context.setActiveChat({ ...chat, id: 'chat-2' });
      await new Promise(resolve => setTimeout(resolve));
      answers[1].next({ ...chat, disabled_tools: ['web_search', 'update_scratchpad'] });
      answers[1].complete();
      await second;
      expect(context.activeChat()?.id).toBe('chat-2');
      expect(context.threadUpdate()?.disabled_tools).toEqual(['web_search']);
    });

    it('still sends a change that was waiting when the person moved to another thread', async () => {
      const chatService = TestBed.inject(ChatService) as unknown as { patchChat: ReturnType<typeof vi.fn> };
      const first = new Subject<unknown>();
      chatService.patchChat.mockReturnValueOnce(first);
      const saved = fixture.componentInstance.toggleTool('update_scratchpad', false);
      await new Promise(resolve => setTimeout(resolve));
      const waiting = fixture.componentInstance.toggleTool('web_search', false);

      fixture.componentRef.setInput('chat', {
        id: 'chat-2',
        user_id: 'u',
        name: 'Other',
        disabled_tools: [],
        created_at: '',
        updated_at: '',
      });
      fixture.detectChanges();
      first.next({ id: 'chat-1', disabled_tools: ['update_scratchpad'] });
      first.complete();
      await saved;
      await waiting;

      expect(chatService.patchChat).toHaveBeenCalledTimes(2);
      expect(chatService.patchChat).toHaveBeenLastCalledWith('chat-1', { disabled_tools: ['update_scratchpad', 'web_search'] });
      expect(fixture.componentInstance.isToolEnabled('web_search')).toBe(true);
      expect(TestBed.inject(ContextPanelService).threadUpdate()).toBeNull();
    });
  });

  it('asks for the tools of the thread it shows', () => {
    const toolService = TestBed.inject(ToolService) as MockedObject<ToolService>;
    expect(toolService.listTools).toHaveBeenCalledWith('chat-1');
  });

  it('does not reload the tools list when only disabled_tools changes', async () => {
    const toolService = TestBed.inject(ToolService) as MockedObject<ToolService>;
    toolService.listTools.mockClear();

    fixture.componentRef.setInput('chat', {
      id: 'chat-1',
      user_id: 'user-1',
      name: 'Thread',
      disabled_tools: ['web_search'],
      created_at: '',
      updated_at: '',
    });
    fixture.detectChanges();
    await fixture.whenStable();

    expect(toolService.listTools).not.toHaveBeenCalled();
    expect(fixture.nativeElement.textContent).not.toContain('Loading tools…');
  });

  it('lists the skills the agent loaded and unloads one on request', async () => {
    const ritualService = TestBed.inject(RitualService) as unknown as {
      listLoadedSkills: ReturnType<typeof vi.fn>;
      unloadSkill: ReturnType<typeof vi.fn>;
    };
    expect(ritualService.listLoadedSkills).toHaveBeenCalledWith('chat-1');
    expect(fixture.nativeElement.textContent).toContain('Loaded skills');
    expect(fixture.nativeElement.textContent).toContain('PDF Forms');
    expect(fixture.nativeElement.textContent).toContain('pdf-forms');

    ritualService.listLoadedSkills.mockReturnValue(of([]));
    const unload = Array.from(fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>).find(
      b => b.textContent?.trim() === 'Unload',
    );
    expect(unload).toBeDefined();
    unload!.click();
    await fixture.whenStable();
    fixture.detectChanges();

    expect(ritualService.unloadSkill).toHaveBeenCalledWith('chat-1', 'skill-1');
    expect(fixture.nativeElement.textContent).toContain('No skills loaded in this thread.');
  });

  it('reads every page of MCP servers, so any of them can be found', async () => {
    const mcpService = TestBed.inject(MCPServerService) as unknown as { listAvailableForChat: ReturnType<typeof vi.fn> };
    const server = (n: number) => ({ id: `srv-${n}`, name: `Server ${n}`, server_url: '', status: 'active' });
    mcpService.listAvailableForChat.mockImplementation((_chat: string, page: number, limit: number) =>
      of({
        results: Array.from({ length: 130 }, (_, i) => server(i)).slice((page - 1) * limit, page * limit),
        total_count: 130,
        page,
      }),
    );
    const other = TestBed.createComponent(ContextToolsTabComponent);
    other.componentRef.setInput('chat', { id: 'chat-2', user_id: 'user-1', name: 'Other', created_at: '', updated_at: '' });
    other.detectChanges();
    await vi.waitFor(() => expect(other.componentInstance.available().length).toBe(130));
    expect(mcpService.listAvailableForChat.mock.calls.filter(call => call[0] === 'chat-2').map(call => call[1])).toEqual([1, 2]);
  });

  describe('answers that arrive after switching threads', () => {
    type Mocks = Record<string, ReturnType<typeof vi.fn>>;
    const show = (id: string | null) => {
      fixture.componentRef.setInput('chat', id && { id, user_id: 'user-1', name: id, disabled_tools: [], created_at: '', updated_at: '' });
      fixture.detectChanges();
    };
    /** Lets the promises behind an answer run. */
    const settle = () => new Promise(resolve => setTimeout(resolve, 0));
    const server = { id: 'srv-late', name: 'Late server', description: '', server_url: '', status: 'active' };
    let component: ContextToolsTabComponent;
    let tools: Record<string, Subject<unknown>>;
    let skills: Record<string, Subject<unknown>>;
    let servers: Record<string, Subject<unknown>>;

    beforeEach(() => {
      component = fixture.componentInstance;
      const perThread = () => ({ 'chat-2': new Subject<unknown>(), 'chat-3': new Subject<unknown>() });
      [tools, skills, servers] = [perThread(), perThread(), perThread()];
      (TestBed.inject(ToolService) as unknown as Mocks)['listTools'].mockImplementation((id?: string) => (id ? tools[id] : of([])));
      (TestBed.inject(RitualService) as unknown as Mocks)['listLoadedSkills'].mockImplementation((id: string) => skills[id]);
      (TestBed.inject(MCPServerService) as unknown as Mocks)['listActiveForChat'].mockImplementation((id: string) => servers[id]);
      show('chat-2');
    });

    const answer = (id: string, name: string) => {
      tools[id].next([{ name, description: '' }]);
      skills[id].next([{ id: name, slug: name, name, description: '' }]);
      servers[id].next([{ ...server, id: name, name }]);
      for (const source of [tools, skills, servers]) source[id].complete();
    };
    const rows = () => [component.tools()[0]?.name, component.loadedSkills()[0]?.name, component.connected()[0]?.name];
    const loading = () => [component.toolsLoading(), component.skillsLoading(), component.mcpLoading()];

    it('keeps the rows and the loading state of the thread shown', async () => {
      show('chat-3');
      answer('chat-2', 'late');
      await settle();
      expect(rows()).not.toContain('late');
      expect(loading()).toEqual([true, true, true]);

      answer('chat-3', 'current');
      await settle();
      expect(rows()).toEqual(['current', 'current', 'current']);
      expect(loading()).toEqual([false, false, false]);
    });

    it('does not show the errors of the thread left', async () => {
      show('chat-3');
      for (const source of [tools, skills, servers]) source['chat-2'].error(new Error('late failure'));
      await settle();
      expect(component.error()).toBeNull();
      expect(loading()).toEqual([true, true, true]);

      skills['chat-3'].error(new Error('own failure'));
      await settle();
      expect(component.error()).toBe('own failure');
      expect(component.skillsLoading()).toBe(false);
    });

    it('stops loading when no thread is shown any more', async () => {
      show(null);
      await settle();
      expect(loading()).toEqual([false, false, false]);
    });

    it.each(['attach', 'detach', 'unloadSkill'] as const)('leaves the thread shown alone when %s ends late', async action => {
      const done = new Subject<void>();
      const mcp = TestBed.inject(MCPServerService) as unknown as Mocks;
      const ritual = TestBed.inject(RitualService) as unknown as Mocks;
      for (const save of [mcp['addToChat'], mcp['removeFromChat'], ritual['unloadSkill']]) save.mockReturnValue(done);
      const start = () => component[action](server as never);

      const saved = start();
      show('chat-3');
      mcp['listActiveForChat'].mockClear();
      ritual['listLoadedSkills'].mockClear();
      done.next();
      done.complete();
      await saved;
      expect(mcp['listActiveForChat']).not.toHaveBeenCalled();
      expect(ritual['listLoadedSkills']).not.toHaveBeenCalled();

      const failing = new Subject<void>();
      for (const save of [mcp['addToChat'], mcp['removeFromChat'], ritual['unloadSkill']]) save.mockReturnValue(failing);
      const failed = start();
      show('chat-2');
      failing.error(new Error('late failure'));
      await failed;
      expect(component.error()).toBeNull();
    });
  });

  it('switches to loaded tool call history', () => {
    const historyTab = fixture.nativeElement.querySelectorAll('.context-tabs button')[1] as HTMLButtonElement;
    historyTab.click();
    fixture.detectChanges();

    expect(fixture.nativeElement.textContent).toContain('Web Search');
    expect(fixture.nativeElement.textContent).toContain('Search: "Austin vs Seattle cost of living 2026"');
    expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(0);
  });

  describe('panel search', () => {
    function search(text: string): void {
      const input = fixture.nativeElement.querySelector('#context-panel-search') as HTMLInputElement;
      input.value = text;
      input.dispatchEvent(new Event('input'));
      fixture.detectChanges();
    }

    function seedServers(): void {
      fixture.componentInstance.connected.set([{ id: 's1', name: 'GitHub', description: 'Repos and issues' } as never]);
      fixture.componentInstance.available.set([{ id: 's2', name: 'Calendar', description: 'Events' } as never]);
      fixture.detectChanges();
    }

    it('labels the search box and exposes it as a search landmark', () => {
      const input = fixture.nativeElement.querySelector('#context-panel-search') as HTMLInputElement;
      expect(fixture.nativeElement.querySelector('[role="search"]')).not.toBeNull();
      expect(fixture.nativeElement.querySelector('label[for="context-panel-search"]')?.textContent).toContain(
        'Search tools, skills and MCP servers',
      );
      expect(input.type).toBe('search');
      expect(fixture.nativeElement.querySelector('[role="status"]')).not.toBeNull();
    });

    it('filters tools, skills and MCP servers together, ignoring case', () => {
      seedServers();

      search('PDF');
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(0);
      expect(fixture.nativeElement.textContent).toContain('PDF Forms');
      expect(fixture.nativeElement.textContent).not.toContain('GitHub');

      search('github');
      expect(fixture.nativeElement.textContent).toContain('GitHub');
      expect(fixture.nativeElement.textContent).not.toContain('Calendar');
      expect(fixture.nativeElement.textContent).not.toContain('PDF Forms');

      search('WEB');
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(1);
    });

    it('opens the sections with a match while searching', () => {
      localStorage.removeItem('whatiff.contextTools.expandedGroups');
      fixture.componentInstance.expandedGroups.set(new Set());
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(0);

      search('web');
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(1);
      expect(fixture.nativeElement.querySelectorAll('.tool-group').length).toBe(1);
    });

    it('keeps a section header click from saving anything while searching', () => {
      search('web');
      const toggle = fixture.nativeElement.querySelector('.tool-group__toggle') as HTMLButtonElement;
      expect(toggle.getAttribute('aria-disabled')).toBe('true');
      toggle.click();
      fixture.detectChanges();
      expect(JSON.parse(localStorage.getItem('whatiff.contextTools.expandedGroups')!)).toEqual(['memory', 'activities']);

      search('');
      expect(fixture.nativeElement.querySelector('[data-testid="tool-group-activities"] .tool-item')).not.toBeNull();
    });

    it('counts and toggles the whole section while a search shows only some of it', () => {
      fixture.componentInstance.tools.set([
        { name: 'web_search', description: 'Search.', group: 'activities' },
        { name: 'generate_image', description: 'Draw a picture.', group: 'activities' },
      ]);
      fixture.componentRef.setInput('chat', {
        id: 'chat-1',
        user_id: 'user-1',
        name: 'Thread',
        disabled_tools: ['web_search'],
        created_at: '',
        updated_at: '',
      });
      search('picture');
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(1);
      expect(fixture.nativeElement.querySelector('.tool-group__count').textContent.trim()).toBe('1 of 2 on');
      const box = fixture.nativeElement.querySelector('[data-testid="tool-group-toggle-activities"]') as HTMLInputElement;
      expect(box.indeterminate).toBe(true);
    });

    it('opens the MCP section while searching and announces the result counts', () => {
      seedServers();
      const mcp = fixture.nativeElement.querySelectorAll('details')[1] as HTMLDetailsElement;
      expect(mcp.open).toBe(false);

      search('git');
      expect(mcp.open).toBe(true);
      expect(fixture.nativeElement.querySelector('[role="status"]').textContent).toBe('1 result: 0 tools, 0 skills, 1 MCP server');
    });

    it('announces and shows an empty state, and hides the empty sections', () => {
      search('zzz');
      expect(fixture.nativeElement.querySelector('[role="status"]').textContent).toBe('No results for zzz');
      expect(fixture.nativeElement.textContent).toContain('Nothing matches "zzz".');
      expect(fixture.nativeElement.querySelectorAll('details').length).toBe(0);
    });

    it('clears with Escape and restores everything', () => {
      search('zzz');
      const input = fixture.nativeElement.querySelector('#context-panel-search') as HTMLInputElement;
      input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
      fixture.detectChanges();

      expect(fixture.componentInstance.searchText()).toBe('');
      expect(fixture.nativeElement.querySelectorAll('.tool-item').length).toBe(2);
      expect(fixture.nativeElement.querySelectorAll('details').length).toBe(2);
    });

    it('hides the search box on the history tab and ignores the query there', () => {
      search('zzz');
      (fixture.nativeElement.querySelectorAll('.context-tabs button')[1] as HTMLButtonElement).click();
      fixture.detectChanges();

      expect(fixture.nativeElement.querySelector('#context-panel-search')).toBeNull();
      expect(fixture.nativeElement.textContent).toContain('PDF Forms');
    });
  });
});

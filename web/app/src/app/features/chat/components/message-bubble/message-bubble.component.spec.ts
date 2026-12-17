import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Router } from '@angular/router';
import { provideMarkdown } from 'ngx-markdown';

import { MessageBubbleComponent } from './message-bubble.component';
import { FileWorkspaceService } from '../../../file-workspace/file-workspace.service';
import { ChatMessage } from '../../../../core/models/message.model';
import { CHAT_PENDING_ASSISTANT_MESSAGE_ID } from '../../chat.constants';
import { formatThreadReferences } from '../../helpers/thread-reference.helpers';

describe('MessageBubbleComponent', () => {
  let fixture: ComponentFixture<MessageBubbleComponent>;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [MessageBubbleComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting(), provideMarkdown()],
    }).compileComponents();

    fixture = TestBed.createComponent(MessageBubbleComponent);
    fixture.componentRef.setInput('message', message('User'));
    fixture.componentRef.setInput('displayContent', 'Hello');
    fixture.detectChanges();
  });

  describe('attached-thread block in user messages', () => {
    const ID_A = '11111111-1111-4111-8111-111111111111';
    const ID_B = '22222222-2222-4222-8222-222222222222';
    const block = formatThreadReferences([
      { id: ID_A, name: 'Trip "plans"' },
      { id: ID_B, name: 'Budget' },
    ]);

    it('renders the leading reference lines as thread chips and the rest as the message', () => {
      fixture.componentRef.setInput('displayContent', `${block}What did we decide?`);
      fixture.detectChanges();
      const root: HTMLElement = fixture.nativeElement;
      const chips = [...root.querySelectorAll('.bubble__thread-ref')] as HTMLAnchorElement[];

      expect(chips.map(c => c.querySelector('.bubble__thread-ref-name')?.textContent)).toEqual(['Trip "plans"', 'Budget']);
      expect(chips[0].getAttribute('href')).toBe(`/chat/${ID_A}`);
      expect(fixture.componentInstance.bodyContent()).toBe('What did we decide?');
    });

    it('navigates in-app when a chip is clicked', () => {
      const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
      fixture.componentRef.setInput('displayContent', `${block}Hi`);
      fixture.detectChanges();

      (fixture.nativeElement.querySelector('.bubble__thread-ref') as HTMLAnchorElement).click();

      expect(navigate).toHaveBeenCalledWith(`/chat/${ID_A}`);
    });

    it('leaves assistant messages and non-matching text untouched', () => {
      fixture.componentRef.setInput('message', message('Assistant'));
      fixture.componentRef.setInput('displayContent', `${block}Hi`);
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('.bubble__thread-refs')).toBeNull();

      fixture.componentRef.setInput('message', message('User'));
      fixture.componentRef.setInput('displayContent', '[Referenced thread "x"] not really');
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelector('.bubble__thread-refs')).toBeNull();
      expect(fixture.componentInstance.bodyContent()).toBe('[Referenced thread "x"] not really');
    });
  });

  describe('image attachment fidelity', () => {
    const attachments = [
      {
        id: 'img-1',
        user_id: 'u1',
        name: 'photo.png',
        file_type: 'image/png',
        created_at: '2024-01-01T00:00:00Z',
      },
    ];

    it('loads the full-resolution image in user turns, not the 256px thumbnail', () => {
      const httpMock = TestBed.inject(HttpTestingController);
      fixture.componentRef.setInput('message', { ...message('User'), attachments });
      fixture.detectChanges();

      httpMock.expectNone(req => req.urlWithParams.includes('/image-gallery/img-1?size=thumbnail'));
      httpMock.expectOne(req => req.urlWithParams.includes('/image-gallery/img-1?size=full')).flush(new Blob(['x'], { type: 'image/png' }));
      expect(fixture.nativeElement.querySelector('.message-images--full')).toBeTruthy();
      httpMock.verify();
    });

    it('loads the full-resolution image in assistant turns too, not the 256px thumbnail', () => {
      const httpMock = TestBed.inject(HttpTestingController);
      fixture.componentRef.setInput('message', { ...message('Assistant'), attachments });
      fixture.detectChanges();

      httpMock.expectNone(req => req.urlWithParams.includes('/image-gallery/img-1?size=thumbnail'));
      httpMock.expectOne(req => req.urlWithParams.includes('/image-gallery/img-1?size=full')).flush(new Blob(['x'], { type: 'image/png' }));
      expect(fixture.nativeElement.querySelector('.message-images--full')).toBeTruthy();
      httpMock.verify();
    });
  });

  it('shows model/mood hint for assistant messages when present', () => {
    fixture.componentRef.setInput('message', {
      ...message('Assistant'),
      generation_model: 'claude-sonnet',
      generation_mood_name: 'Focus',
    });
    fixture.componentRef.setInput('displayContent', 'Hi');
    fixture.detectChanges();

    const hint = fixture.nativeElement.querySelector('.bubble__hint');
    expect(hint?.textContent?.trim()).toBe('[claude-sonnet:Focus]');
    expect(fixture.nativeElement.querySelector('.bubble__meta')?.classList).toContain('bubble__meta--assistant');
  });

  it('shows model reasoning in a collapsed disclosure for assistant messages only', () => {
    // No reasoning → no disclosure.
    fixture.componentRef.setInput('message', { ...message('Assistant') });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.bubble__reasoning')).toBeNull();

    fixture.componentRef.setInput('message', {
      ...message('Assistant'),
      model_reasoning: '  First I weighed X.\n\nThen Y.  ',
    });
    fixture.detectChanges();
    const details = fixture.nativeElement.querySelector('details.bubble__reasoning') as HTMLDetailsElement;
    expect(details).not.toBeNull();
    expect(details.open).toBe(false);
    expect(details.querySelector('summary')?.textContent).toContain('Thought process');
    expect(details.querySelector('.bubble__reasoning-text')?.textContent).toBe('First I weighed X.\n\nThen Y.');
    // Sits above the reply body.
    expect(details.nextElementSibling?.classList).toContain('bubble__body');

    // User messages never show it, even if the field is somehow present.
    fixture.componentRef.setInput('message', { ...message('User'), model_reasoning: 'nope' });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.bubble__reasoning')).toBeNull();
  });

  describe('saved Advanced run (agent_run)', () => {
    const details = () => fixture.nativeElement.querySelector('details.bubble__reasoning') as HTMLDetailsElement | null;

    it('shows the working notes per step, the plan and the stop reason in the collapsed disclosure', () => {
      const toolCall = (id: string, tool_name: string, tool_error: string) => ({
        id,
        chat_message_id: 'm',
        tool_name,
        tool_input: '{}',
        tool_output: '{}',
        tool_error,
        step: 1,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      });
      fixture.componentRef.setInput('message', {
        ...message('Assistant'),
        tool_calls: [toolCall('tc-1', 'web_search', ''), toolCall('tc-2', 'fetch_url', 'timeout'), toolCall('tc-3', 'save_memory', '')],
        agent_run: {
          version: 1,
          steps: [
            {
              step: 1,
              events: [
                { kind: 'reasoning', text: 'Weigh the options.' },
                { kind: 'text', text: 'Searching now.' },
                { kind: 'tool_call', tool_call_id: 'tc-1' },
                { kind: 'tool_call', tool_call_id: 'tc-2' },
              ],
            },
            { step: 2, events: [{ kind: 'text', text: 'Found it.' }] },
          ],
          plan: [
            { content: 'Search', status: 'completed' },
            { content: 'Summarise', status: 'in_progress' },
          ],
          end_reason: 'step_limit',
        },
      });
      fixture.detectChanges();

      const box = details()!;
      expect(box.open).toBe(false);
      expect(box.querySelector('summary')?.textContent).toContain('Working notes');
      expect(box.nextElementSibling?.classList).toContain('bubble__body');
      const steps = [...box.querySelectorAll('.agent-run__step')];
      expect(steps.map(s => s.querySelector('.agent-run__step-title')?.textContent?.trim())).toEqual(['Step 1', 'Step 2']);
      const firstNotes = [...steps[0].querySelectorAll('.agent-run__note')];
      expect(firstNotes.map(n => n.textContent)).toEqual(['Weigh the options.', 'Searching now.']);
      expect(firstNotes[0].classList).toContain('agent-run__note--reasoning');
      expect(firstNotes[1].classList).toContain('agent-run__note--text');
      const tools = [...steps[0].querySelectorAll('.agent-run__tool')];
      expect(tools.map(t => t.querySelector('.agent-run__tool-name')?.textContent)).toEqual(['web search', 'fetch url']);
      expect(tools[0].querySelector('.agent-run__tool-error')).toBeNull();
      expect(tools[1].classList).toContain('agent-run__tool--error');
      expect(tools[1].querySelector('.agent-run__tool-error')?.textContent).toBe('failed');
      expect(steps[0].lastElementChild).toBe(tools[1]);
      const plan = [...box.querySelectorAll('.agent-run__plan li')];
      expect(plan.map(li => li.querySelector('.advanced-run__content')?.textContent)).toEqual(['Search', 'Summarise']);
      expect(plan[1].classList).toContain('advanced-run__item--in_progress');
      expect(box.querySelector('.agent-run__stop')?.textContent).toBe('Stopped: step limit reached');

      const opened: unknown[] = [];
      fixture.componentInstance.openToolCall.subscribe(call => opened.push(call));
      (tools[1] as HTMLButtonElement).click();
      expect(opened).toEqual([expect.objectContaining({ id: 'tc-2' })]);
    });

    it('shows a generic stop label for an unknown end reason and none for a finished run', () => {
      fixture.componentRef.setInput('message', { ...message('Assistant'), agent_run: { end_reason: 'brand_new' } });
      fixture.detectChanges();
      expect(details()?.querySelector('.agent-run__stop')?.textContent).toBe('Stopped before finishing');

      fixture.componentRef.setInput('message', {
        ...message('Assistant'),
        agent_run: { steps: [{ step: 1, events: [{ kind: 'text', text: 'Done.' }] }], end_reason: 'done' },
      });
      fixture.detectChanges();
      expect(details()?.querySelector('.agent-run__stop')).toBeNull();
      expect(details()?.querySelector('.agent-run__plan')).toBeNull();
    });

    it('needs no model_reasoning, and hides the disclosure when the run has nothing to show or the message is a user one', () => {
      fixture.componentRef.setInput('message', { ...message('Assistant'), agent_run: { steps: [], end_reason: 'done' } });
      fixture.detectChanges();
      expect(details()).toBeNull();

      const run = { steps: [{ step: 1, events: [{ kind: 'text', text: 'x' }] }] };
      fixture.componentRef.setInput('message', { ...message('User'), agent_run: run });
      fixture.detectChanges();
      expect(details()).toBeNull();
    });

    it('replaces a live pending reasoning view without leaving the old text behind', () => {
      fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), model_reasoning: '— Step 1 —\nThinking live' });
      fixture.componentRef.setInput('displayContent', '');
      fixture.detectChanges();
      expect(details()?.querySelector('summary')?.textContent).toContain('Thinking…');

      fixture.componentRef.setInput('message', {
        ...message('Assistant'),
        agent_run: { steps: [{ step: 1, events: [{ kind: 'reasoning', text: 'Thinking live' }] }], end_reason: 'done' },
      });
      fixture.componentRef.setInput('displayContent', 'Final answer');
      fixture.detectChanges();
      expect(fixture.nativeElement.querySelectorAll('details.bubble__reasoning').length).toBe(1);
      expect(details()?.open).toBe(false);
      expect(details()?.querySelector('summary')?.textContent).toContain('Working notes');
      expect(details()?.textContent).not.toContain('— Step 1 —');
      expect(details()?.querySelector('.agent-run__note')?.textContent).toBe('Thinking live');
    });
  });

  it('shows live reasoning open while thinking, then settles collapsed once the reply streams', () => {
    fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), model_reasoning: 'Considering it' });
    fixture.componentRef.setInput('displayContent', '');
    fixture.detectChanges();

    const details = () => fixture.nativeElement.querySelector('details.bubble__reasoning') as HTMLDetailsElement;
    expect(details().open).toBe(true);
    expect(details().classList).toContain('bubble__reasoning--live');
    expect(details().querySelector('summary')?.textContent).toContain('Thinking…');
    // The typing dots stay: the reply itself hasn't started.
    expect(fixture.nativeElement.querySelector('.bubble__pending-dots')).not.toBeNull();

    fixture.componentRef.setInput('displayContent', 'Here is my answer');
    fixture.detectChanges();
    expect(details().open).toBe(false);
    expect(details().classList).not.toContain('bubble__reasoning--live');
    expect(details().querySelector('summary')?.textContent).toContain('Thought process');
  });

  it('follows live reasoning to its newest line until the reader scrolls up, and picks up again at the bottom', () => {
    fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), model_reasoning: 'Step one' });
    fixture.componentRef.setInput('displayContent', '');
    fixture.detectChanges();

    // jsdom has no layout: give the box a fixed 100px viewport over growing content.
    const box = fixture.nativeElement.querySelector('.bubble__reasoning-text') as HTMLElement;
    let contentHeight = 300;
    Object.defineProperty(box, 'clientHeight', { configurable: true, get: () => 100 });
    Object.defineProperty(box, 'scrollHeight', { configurable: true, get: () => contentHeight });
    const stream = (text: string, height: number) => {
      contentHeight = height;
      fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), model_reasoning: text });
      fixture.detectChanges();
    };

    stream('Step one. Step two.', 400);
    expect(box.scrollTop).toBe(400);

    // The reader scrolls up to re-read: new chunks no longer pull them down.
    box.scrollTop = 120;
    box.dispatchEvent(new Event('scroll'));
    stream('Step one. Step two. Step three.', 500);
    expect(box.scrollTop).toBe(120);

    // Back at the bottom, it follows again.
    box.scrollTop = 400;
    box.dispatchEvent(new Event('scroll'));
    stream('Step one. Step two. Step three. Step four.', 600);
    expect(box.scrollTop).toBe(600);
  });

  it('labels the speaker and emits copy events', () => {
    const spy = vi.fn().mockName('copy');
    fixture.componentInstance.copy.subscribe(spy);

    const copyBtn = fixture.nativeElement.querySelector('.bubble__copy') as HTMLButtonElement;
    copyBtn.click();

    expect(fixture.nativeElement.querySelector('article').getAttribute('aria-label')).toBe('User message');
    expect(fixture.nativeElement.querySelector('article').classList).toContain('bubble--user');
    expect(spy).toHaveBeenCalled();
  });

  it('shows a Context button only for assistant messages with a breakdown, and emits it', () => {
    // No breakdown → no button.
    fixture.componentRef.setInput('message', { ...message('Assistant') });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.bubble__context')).toBeNull();

    fixture.componentRef.setInput('message', {
      ...message('Assistant'),
      context_breakdown: {
        segments: [{ kind: 'history_turn', segments: 1, tokens: 100, cacheable: false }],
        total_tokens: 100,
        budget_tokens: 30000,
        captured_at: '2026-08-17T12:00:00Z',
      },
    });
    fixture.detectChanges();

    const spy = vi.fn().mockName('showContext');
    fixture.componentInstance.showContext.subscribe(spy);
    const btn = fixture.nativeElement.querySelector('.bubble__context') as HTMLButtonElement;
    expect(btn).toBeTruthy();
    btn.click();
    expect(spy).toHaveBeenCalled();
  });

  it('places Context before the model and personality hint', () => {
    fixture.componentRef.setInput('message', {
      ...message('Assistant'),
      generation_model: 'claude-sonnet',
      generation_mood_name: 'Focus',
      context_breakdown: {
        segments: [{ kind: 'history_turn', segments: 1, tokens: 100, cacheable: false }],
        total_tokens: 100,
        budget_tokens: 30000,
        captured_at: '2026-08-17T12:00:00Z',
      },
    });
    fixture.detectChanges();

    const labels = Array.from(fixture.nativeElement.querySelector('.bubble__meta-end')?.children ?? [], (element: Element) =>
      element.textContent?.trim(),
    );
    expect(labels).toEqual(['Context', '[claude-sonnet:Focus]']);
  });

  it('shows skill name pills for user messages with rituals', () => {
    fixture.componentRef.setInput('message', {
      ...message('User'),
      rituals: [
        {
          id: 'r1',
          name: 'Morning brief',
          description: '',
          content: '',
          hotkeys: '',
          personality_id: null,
          created_at: '',
          updated_at: '',
        },
      ],
    });
    fixture.componentRef.setInput('displayContent', 'Hi');
    fixture.detectChanges();

    const pills = fixture.nativeElement.querySelectorAll('.bubble__skill-pill');
    expect(pills.length).toBe(1);
    expect(pills[0].textContent?.trim()).toBe('Morning brief');
  });

  it('shows the queued-behind-an-earlier-turn status instead of the dots', () => {
    fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), pending_status: 'Waiting for the previous reply…' });
    fixture.componentRef.setInput('displayContent', '');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.bubble__pending-status')?.textContent).toContain('Waiting for the previous reply…');
    expect(fixture.nativeElement.querySelector('.bubble__pending-dots')).toBeNull();
  });

  it("marks a job's run as live on its pending reply, and only there", () => {
    const run = { agent_job_id: '33333333-3333-4333-8333-333333333333', title: 'Forecast' };
    fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), pending_label: 'Job running', job_run: run });
    fixture.componentRef.setInput('displayContent', 'Checking the forecast');
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.bubble__job-name')?.textContent).toContain('Job running');

    fixture.componentRef.setInput('message', { ...message('Assistant'), pending_label: 'Job running', job_run: run });
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('.bubble__job-name')?.textContent).toBe('Forecast');
  });

  describe('job chip (ADR 0x040)', () => {
    const JOB_ID = '33333333-3333-4333-8333-333333333333';
    const run = { agent_job_id: JOB_ID, title: 'Weekly meal planning', prompt: "Plan this week's meals." };
    const root = () => fixture.nativeElement as HTMLElement;
    const chip = () => root().querySelector('.bubble__job') as HTMLDetailsElement | null;

    it('names a running job and holds its prompt and link, collapsed', () => {
      fixture.componentRef.setInput('message', { ...pendingAssistantMessage(), pending_label: 'Job running', job_run: run });
      fixture.componentRef.setInput('displayContent', '');
      fixture.detectChanges();

      expect(chip()?.classList).toContain('bubble__job--live');
      expect(chip()?.open).toBe(false);
      expect(root().querySelector('.bubble__job-name')?.textContent).toBe('Job running · Weekly meal planning');
      expect(root().querySelector('.bubble__job-prompt')?.textContent).toBe("Plan this week's meals.");
      expect(root().querySelector('.bubble__job-open')?.getAttribute('href')).toBe(`/agent-jobs/${JOB_ID}`);
    });

    // A webhook background run or the welcome is followed like a job's run but names no job.
    it('shows no chip on a pending reply that names no job', () => {
      fixture.componentRef.setInput('message', pendingAssistantMessage());
      fixture.componentRef.setInput('displayContent', '');
      fixture.detectChanges();

      expect(chip()).toBeNull();
    });

    it('names the job on a saved job reply, with its prompt and link', () => {
      fixture.componentRef.setInput('message', { ...message('Assistant'), job_run: run });
      fixture.detectChanges();

      expect(chip()?.classList).not.toContain('bubble__job--live');
      expect(root().querySelector('.bubble__job-name')?.textContent).toBe('Weekly meal planning');
      expect(root().querySelector('.bubble__job-prompt')?.textContent).toBe("Plan this week's meals.");
      expect(root().querySelector('.bubble__job-open')?.getAttribute('href')).toBe(`/agent-jobs/${JOB_ID}`);
    });

    it('opens the job in-app', () => {
      const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
      fixture.componentRef.setInput('message', { ...message('Assistant'), job_run: run });
      fixture.detectChanges();

      (root().querySelector('.bubble__job-open') as HTMLAnchorElement).click();

      expect(navigate).toHaveBeenCalledWith(`/agent-jobs/${JOB_ID}`);
    });

    it('calls an untitled job a scheduled job', () => {
      fixture.componentRef.setInput('message', { ...message('Assistant'), job_run: { agent_job_id: JOB_ID } });
      fixture.detectChanges();

      expect(root().querySelector('.bubble__job-name')?.textContent).toBe('Scheduled job');
      expect(root().querySelector('.bubble__job-prompt')).toBeNull();
    });

    it('leaves other replies and user messages unmarked', () => {
      fixture.componentRef.setInput('message', message('Assistant'));
      fixture.detectChanges();
      expect(chip()).toBeNull();

      fixture.componentRef.setInput('message', { ...message('User'), job_run: run });
      fixture.detectChanges();
      expect(chip()).toBeNull();
    });
  });

  it('renders typing dots for the pending assistant placeholder without copy chrome', () => {
    fixture.componentRef.setInput('message', pendingAssistantMessage());
    fixture.componentRef.setInput('displayContent', '');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('article').getAttribute('aria-label')).toBe('Assistant is composing a reply');
    expect(fixture.nativeElement.querySelector('.bubble__pending-dots')).toBeTruthy();
    expect(fixture.nativeElement.querySelector('.bubble__copy')).toBeNull();
  });

  it('renders streamed placeholder content once available', () => {
    fixture.componentRef.setInput('message', pendingAssistantMessage());
    fixture.componentRef.setInput('displayContent', 'Partial streamed text');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.bubble__pending-dots')).toBeNull();
    expect(fixture.componentInstance.showPendingDots()).toBe(false);
    expect(fixture.nativeElement.querySelector('app-message-content')).toBeTruthy();
  });

  describe('pre-tool narration (final_round_offset + preamble_commentary)', () => {
    const narration = 'Let me look that up in your notes.\n\n';
    const answer = 'Your tomatoes go in the south bed next week.';
    // A GPT-5 reply: the vendor labelled the text before the tool call commentary.
    const reply = (extra: Partial<ChatMessage> = {}): ChatMessage => ({
      ...message('Assistant'),
      message: narration + answer,
      final_round_offset: new TextEncoder().encode(narration).length,
      preamble_commentary: true,
      ...extra,
    });
    const notes = (): HTMLDetailsElement | null => fixture.nativeElement.querySelector('.bubble__narration');

    it('folds vendor commentary before the last tool call into collapsed progress notes', () => {
      fixture.componentRef.setInput('message', reply());
      fixture.componentRef.setInput('displayContent', narration + answer);
      fixture.detectChanges();

      expect(notes()).toBeTruthy();
      expect(notes()!.open).toBe(false);
      expect(notes()!.querySelector('summary')?.textContent).toContain('Progress notes');
      expect(fixture.componentInstance.narration()).toBe('Let me look that up in your notes.');
      expect(fixture.componentInstance.bodyContent()).toBe(answer);
    });

    it('hands Copy the saved reply, whole (the page picks the final answer)', () => {
      const saved = reply();
      fixture.componentRef.setInput('message', saved);
      fixture.componentRef.setInput('displayContent', saved.message);
      fixture.detectChanges();
      const copied = vi.fn();
      fixture.componentInstance.copy.subscribe(copied);

      (fixture.nativeElement.querySelector('.bubble__copy') as HTMLButtonElement).click();

      expect(copied).toHaveBeenCalledWith(saved);
      expect(copied.mock.calls[0][0].message).toBe(narration + answer);
    });

    it('shows the notes open while a saved reply types in, collapsed once the answer starts', () => {
      fixture.componentRef.setInput('message', reply());
      fixture.componentRef.setInput('displayContent', 'Let me look');
      fixture.detectChanges();
      expect(notes()!.open).toBe(true);
      expect(fixture.componentInstance.bodyContent()).toBe('');

      fixture.componentRef.setInput('displayContent', narration + 'Your');
      fixture.detectChanges();
      expect(notes()!.open).toBe(false);
      expect(fixture.componentInstance.bodyContent()).toBe('Your');
    });

    it('shows a reply whose text between tool calls is not commentary whole, as GLM writes them', () => {
      const analysis = 'The cause is the stale cache.\n\nOptions: (a) clear it, (b) shorten the TTL. I recommend (b).\n\n';
      const glm: ChatMessage = {
        ...message('Assistant'),
        message: analysis + 'Filed.',
        final_round_offset: new TextEncoder().encode(analysis).length,
      };
      fixture.componentRef.setInput('message', glm);
      fixture.componentRef.setInput('displayContent', glm.message);
      fixture.detectChanges();

      expect(notes()).toBeNull();
      expect(fixture.componentInstance.narration()).toBe('');
      expect(fixture.componentInstance.bodyContent()).toBe(analysis + 'Filed.');
    });

    it('keeps everything as the body without the commentary label or an offset, for users, and on the live placeholder', () => {
      for (const m of [
        reply({ preamble_commentary: undefined }),
        reply({ preamble_commentary: false }),
        reply({ final_round_offset: undefined }),
        reply({ final_round_offset: 0 }),
        reply({ origin: 'User' }),
        reply({ id: CHAT_PENDING_ASSISTANT_MESSAGE_ID }),
      ]) {
        fixture.componentRef.setInput('message', m);
        fixture.componentRef.setInput('displayContent', narration + answer);
        fixture.detectChanges();
        expect(notes()).toBeNull();
        expect(fixture.componentInstance.bodyContent()).toBe(narration + answer);
      }
    });
  });
});

describe('MessageBubbleComponent comment links (ADR 0x046)', () => {
  it('shows the comment a message is about, and opens the file at its thread', async () => {
    await TestBed.configureTestingModule({
      imports: [MessageBubbleComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting(), provideMarkdown()],
    }).compileComponents();
    const fixture = TestBed.createComponent(MessageBubbleComponent);
    const requestOpen = vi.spyOn(TestBed.inject(FileWorkspaceService), 'requestOpen').mockImplementation(() => undefined);
    fixture.componentRef.setInput('message', {
      ...message('User'),
      comment_refs: [{ file_id: 'f-1', file_name: 'plan.md', thread_id: 't1', comment_id: 'c2', quote: 'major features' }],
    });
    fixture.componentRef.setInput('displayContent', '@Iris can you list them?');
    fixture.detectChanges();
    const link = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('.bubble__comment-ref')!;
    expect(link.querySelector('.bubble__comment-file')?.textContent?.trim()).toBe('on plan.md');
    expect(link.querySelector('.bubble__comment-quote')?.textContent?.trim()).toBe('“major features”');
    link.click();
    expect(requestOpen).toHaveBeenCalledWith('f-1', { comment: 't1' });
  });
});

describe('MessageBubbleComponent branching', () => {
    let fixture: ComponentFixture<MessageBubbleComponent>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [MessageBubbleComponent],
            providers: [provideZonelessChangeDetection(), provideMarkdown()],
        }).compileComponents();
        fixture = TestBed.createComponent(MessageBubbleComponent);
        fixture.componentRef.setInput('displayContent', 'Hello');
    });

    it('offers "What if…" on user messages and "Branch" on replies, emitting the message', () => {
        const spy = vi.fn();
        fixture.componentInstance.branch.subscribe(spy);

        fixture.componentRef.setInput('message', message('User'));
        fixture.detectChanges();
        const userBtn = fixture.nativeElement.querySelector('.bubble__branch') as HTMLButtonElement;
        expect(userBtn.textContent).toContain('What if…');
        userBtn.click();
        expect(spy).toHaveBeenCalledWith(expect.objectContaining({ id: 'm1', origin: 'User' }));

        fixture.componentRef.setInput('message', message('Assistant'));
        fixture.detectChanges();
        expect((fixture.nativeElement.querySelector('.bubble__branch') as HTMLElement).textContent).toContain('Branch');
    });

    it('hides the branch action when disabled or for optimistic/placeholder rows', () => {
        fixture.componentRef.setInput('message', message('User'));
        fixture.componentRef.setInput('branchingEnabled', false);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branch')).toBeNull();

        fixture.componentRef.setInput('branchingEnabled', true);
        fixture.componentRef.setInput('message', { ...message('User'), id: 'temp-123' });
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branch')).toBeNull();

        fixture.componentRef.setInput('message', { ...message('User'), id: 'error-9' });
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branch')).toBeNull();

        fixture.componentRef.setInput('message', pendingAssistantMessage());
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branch')).toBeNull();
    });

    it('shows a branch marker listing branches and opens one', () => {
        const spy = vi.fn();
        fixture.componentInstance.openBranch.subscribe(spy);
        fixture.componentRef.setInput('message', message('Assistant'));
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branches')).toBeNull();

        const branches = [
            { id: 'b1', name: 'What if: Lisbon', forked_from_message_id: 'm1', created_at: '2026-01-02T00:00:00Z' },
            { id: 'b2', name: 'What if: Porto', forked_from_message_id: 'm1', created_at: '2026-01-01T00:00:00Z' },
        ];
        fixture.componentRef.setInput('branches', branches);
        fixture.detectChanges();

        const marker = fixture.nativeElement.querySelector('.bubble__branches') as HTMLElement;
        expect(marker.querySelector('summary')?.textContent).toContain('2 branches');
        const items = marker.querySelectorAll('.bubble__branches-item');
        expect(items.length).toBe(2);
        (items[1] as HTMLButtonElement).click();
        expect(spy).toHaveBeenCalledWith(branches[1]);

        fixture.componentRef.setInput('branches', [branches[0]]);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.bubble__branches summary')?.textContent).toContain('1 branch');
    });
});

function message(origin: ChatMessage['origin']): ChatMessage {
  return {
    id: 'm1',
    chat_id: 'c1',
    message: 'Hello',
    origin,
    sent_at: '2024-01-01T00:00:00Z',
  };
}

function pendingAssistantMessage(): ChatMessage {
  return {
    id: CHAT_PENDING_ASSISTANT_MESSAGE_ID,
    chat_id: 'c1',
    message: '',
    origin: 'Assistant',
    sent_at: '1970-01-01T00:00:00.000Z',
    generation_personality: 'Kai',
    generation_expression_key: 'thinking',
  };
}

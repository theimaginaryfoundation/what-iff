import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ToolCall } from '../../../../core/models/toolcall.model';
import { ToolCallComponent } from './tool-call.component';

describe('ToolCallComponent', () => {
  let fixture: ComponentFixture<ToolCallComponent>;

  const toolCall: ToolCall = {
    id: 'tool-1',
    chat_message_id: 'message-1',
    tool_name: 'Web_Search',
    tool_input: '{"query":"Angular"}',
    tool_output: 'Found the result',
    tool_error: '',
    created_at: '2026-08-01T12:00:00Z',
    updated_at: '2026-08-01T12:00:00Z',
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ToolCallComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();

    fixture = TestBed.createComponent(ToolCallComponent);
    fixture.componentRef.setInput('toolCall', toolCall);
  });

  it('creates', () => {
    expect(fixture.componentInstance).toBeTruthy();
  });

  it('keeps the detail panel collapsed until the toggle is clicked', () => {
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    const toggle = host.querySelector('.tool-call__toggle') as HTMLButtonElement;

    expect(host.querySelector('.tool-call__panel')).toBeNull();
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(host.querySelector('.tool-call__name')?.textContent).toBe('web search');
    expect(host.querySelector('.tool-call__summary')?.textContent).toBe('“Angular” · Found the result');
    expect(host.textContent).toContain('Complete');

    toggle.click();
    fixture.detectChanges();

    expect(host.querySelector('.tool-call__panel')).not.toBeNull();
    expect(panelText(host)).toContain('Searched for “Angular”');
    expect(panelText(host)).toContain('Found the result');
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
  });

  it("points at a connector's form rather than calling it failed", () => {
    fixture.componentRef.setInput('toolCall', {
      ...toolCall,
      tool_output: '',
      tool_error: 'An interactive form has been shown to the user.',
      app: { server_id: 's', resource_uri: 'ui://github/issue-write', tool_name: 'issue_write' },
    });
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.tool-call__status')?.textContent).toBe('See below');
    expect(host.querySelector('.tool-call__status-dot--error')).toBeNull();
  });

  it('renders the failed state and error output branch', () => {
    fixture.componentRef.setInput('toolCall', {
      ...toolCall,
      tool_output: '',
      tool_error: 'Network unavailable',
    });
    fixture.componentInstance.expanded.set(true);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.tool-call__status-dot--error')).not.toBeNull();
    expect(host.textContent).toContain('Failed');
    expect(host.querySelector('.payload__error')?.textContent).toContain('Network unavailable');
  });

  it('shows JSON output to be read, not as JSON', () => {
    fixture.componentRef.setInput('toolCall', { ...toolCall, tool_output: '{"memories":[{"id":"m1","content":"Likes foxes."}]}' });
    fixture.componentInstance.expanded.set(true);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.tool-call__summary')?.textContent).toBe('1 memory for “Angular”');
    expect(panelText(host)).toContain('Likes foxes.');
    expect(panelText(host)).not.toContain('{');
  });

  it('renders a live call as running until it settles', () => {
    fixture.componentRef.setInput('toolCall', { ...toolCall, tool_output: '' });
    fixture.componentRef.setInput('status', 'running');
    fixture.componentInstance.expanded.set(true);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.tool-call__status-dot--running')).not.toBeNull();
    expect(host.querySelector('.tool-call__status')?.textContent).toBe('Running…');
    expect(host.querySelector('.tool-call__summary')?.textContent).toBe('“Angular”');
    expect(panelText(host)).toContain('Waiting for result…');
    expect(host.querySelector('.tool-call__details')).toBeNull();

    fixture.componentRef.setInput('toolCall', toolCall);
    fixture.componentRef.setInput('status', 'complete');
    fixture.detectChanges();
    expect(host.querySelector('.tool-call__status-dot--running')).toBeNull();
    expect(host.querySelector('.tool-call__status')?.textContent).toBe('Complete');
  });

  it('emits the tool call from the expanded detail action', () => {
    let emitted: ToolCall | undefined;
    fixture.componentInstance.openDetail.subscribe(value => (emitted = value));
    fixture.componentInstance.expanded.set(true);
    fixture.detectChanges();

    (fixture.nativeElement.querySelector('.tool-call__details') as HTMLButtonElement).click();
    expect(emitted).toEqual(toolCall);
  });
});

function panelText(host: HTMLElement): string {
  return host.querySelector('.tool-call__panel')?.textContent ?? '';
}

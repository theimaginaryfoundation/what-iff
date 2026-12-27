import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ToolCall } from '../../../../core/models/toolcall.model';
import { ToolPayloadComponent } from './tool-payload.component';
import { replaceForTest } from '../../../../core/utils/replace-property.test-fixtures';

describe('ToolPayloadComponent', () => {
  let fixture: ComponentFixture<ToolPayloadComponent>;
  let host: HTMLElement;

  const base: ToolCall = {
    id: 'tool-1',
    chat_message_id: 'message-1',
    tool_name: 'some_tool',
    tool_input: '',
    tool_output: '',
    tool_error: '',
    created_at: '2026-08-01T12:00:00Z',
    updated_at: '2026-08-01T12:00:00Z',
  };

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [ToolPayloadComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();
    fixture = TestBed.createComponent(ToolPayloadComponent);
    host = fixture.nativeElement as HTMLElement;
  });

  function show(call: Partial<ToolCall>, status: 'running' | 'complete' | 'error' | null = null): void {
    fixture.componentRef.setInput('toolCall', { ...base, ...call });
    fixture.componentRef.setInput('status', status);
    fixture.detectChanges();
  }
  const rawButton = () => host.querySelector('[data-testid="tool-payload-raw"]') as HTMLButtonElement;
  const text = (selector: string) => Array.from(host.querySelectorAll(selector)).map(el => el.textContent?.replace(/\s+/g, ' ').trim());

  it('shows web results as links that open apart from the app', () => {
    show({
      tool_name: 'web_search',
      tool_input: '{"query":"foxes"}',
      tool_output: '{"query":"foxes","results":[{"title":"Red fox","url":"https://a.example/fox","snippet":"A fox."}]}',
    });
    const link = host.querySelector('a.payload__title') as HTMLAnchorElement;

    expect(host.textContent).toContain('Searched for “foxes”');
    expect(link.textContent).toBe('Red fox');
    expect(link.getAttribute('href')).toBe('https://a.example/fox');
    expect(link.target).toBe('_blank');
    expect(link.rel).toBe('noopener noreferrer');
    expect(text('.payload__meta')).toEqual(['a.example']);
  });

  it('shows markup and images in a result as text, and loads nothing', () => {
    const nasty = '<img src="https://evil.example/x.png" onerror="alert(1)"><script>alert(1)</script> ![pixel](https://evil.example/p.png)';
    for (const call of [
      { tool_name: 'fetch_page', tool_output: JSON.stringify({ url: 'https://evil.example', title: nasty, content: nasty }) },
      {
        tool_name: 'find_context',
        tool_output: JSON.stringify({ answer: nasty, memories: [nasty], chunks: [{ name: nasty, text: nasty }] }),
      },
      { tool_name: 'web_search', tool_output: JSON.stringify({ results: [{ title: nasty, url: 'javascript:alert(1)', snippet: nasty }] }) },
      { tool_name: 'update_memory', tool_output: JSON.stringify({ before: nasty, content: `${nasty} more` }) },
      { tool_name: 'agent_file_read', tool_output: JSON.stringify({ content: nasty }) },
      { tool_name: 'Load Memory', tool_output: `Retrieved memories:\n\n ${nasty}` },
      { tool_name: 'mcp_1_x', tool_output: `${nasty}\n\nStructured content:\n${JSON.stringify({ html: nasty })}` },
      {
        tool_name: 'anything',
        tool_output: JSON.stringify({ image_url: 'https://evil.example/p.png', items: [{ name: nasty }], note: nasty }),
      },
      { tool_name: 'anything', tool_output: '', tool_error: nasty },
    ]) {
      show(call);
      const loads = 'img, picture, video, audio, source, iframe, object, embed, script, link, svg, [style*="url("], [srcset], [src]';
      expect(host.querySelector(loads)).toBeNull();
      expect(host.querySelector('a[href^="javascript"], a:not([rel="noopener noreferrer"]), a:not([target="_blank"])')).toBeNull();
      expect(host.textContent).toContain('onerror="alert(1)"');
    }
  });

  it('shows a changed memory with the approval card diff', () => {
    show({ tool_name: 'update_memory', tool_output: '{"success":true,"before":"Stays a week.","content":"Stays seven days."}' });
    expect(host.querySelector('app-agent-prompt-changes .line--removed')?.textContent).toContain('Stays a week.');
    expect(host.querySelector('app-agent-prompt-changes .line--added')?.textContent).toContain('Stays seven days.');
  });

  it('opens connector data on request', () => {
    show({ tool_name: 'mcp_1_x', tool_output: 'Done.\n\nStructured content:\n{"a":1}' });
    const fold = host.querySelector('.payload__fold') as HTMLButtonElement;
    expect(host.querySelector('pre')).toBeNull();
    fold.click();
    fixture.detectChanges();
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    expect(host.querySelector('pre')?.textContent).toBe('{\n  "a": 1\n}');
  });

  it('shows an error by its message, and a form waiting for the person as plain text', () => {
    show({ tool_error: '{"message":"Taken.","code":"conflict"}' });
    expect(text('.payload__error')).toEqual(['Taken.']);
    expect(text('h4')).toEqual(['Error']);

    show({ tool_error: 'A form has been shown.', app: { server_id: 's', resource_uri: 'ui://x', tool_name: 'x' } });
    expect(host.querySelector('.payload__error')).toBeNull();
    expect(host.textContent).toContain('A form has been shown.');
  });

  it('shows the exact data under Raw and copies it as it was saved', async () => {
    const saved = '{"id":"m1","big":12345678901234567890,"gone":null}';
    show({ tool_input: '{"q":1}', tool_output: saved });
    const write = vi.fn().mockResolvedValue(undefined);
    replaceForTest(navigator, 'clipboard', { value: { writeText: write } });
    expect(rawButton().getAttribute('aria-pressed')).toBe('false');
    rawButton().click();
    fixture.detectChanges();

    expect(rawButton().getAttribute('aria-pressed')).toBe('true');
    expect(text('h4')).toEqual(['Input', 'Output']);
    expect(host.querySelectorAll('pre')[1].textContent).toBe('{\n  "id": "m1",\n  "big": 12345678901234567890,\n  "gone": null\n}');

    (host.querySelector('[aria-label="Copy output"]') as HTMLButtonElement).click();
    await fixture.whenStable();
    expect(write).toHaveBeenCalledWith(saved);
    expect(host.querySelector('[aria-live]')?.textContent).toBe('Output copied');

    rawButton().click();
    fixture.detectChanges();
    expect(host.querySelector('pre')).toBeNull();
  });

  it('waits for a running call, and shows a cut-off preview without an error', () => {
    show({ tool_name: 'web_search', tool_input: '{"query":"fo…' }, 'running');
    expect(host.textContent).toContain('Searched for “fo…”');
    expect(host.textContent).toContain('Waiting for result…');

    show({ tool_name: 'web_search', tool_output: '{"results":[{"title":"One","url":"https://a.example"},{"title":"Tw…' }, 'complete');
    expect(text('.payload__title')).toEqual(['One', 'Tw…']);
    expect(host.querySelector('.payload__error')).toBeNull();
    expect(host.textContent).toContain('This is the start of the result.');
  });

  it('says something when there is nothing to show', () => {
    show({});
    expect(host.textContent).toContain('No output');
    show({ tool_output: '{"success":true,"id":"m1"}' });
    expect(host.textContent).toContain('Done.');
    show({ tool_output: '{}' });
    expect(host.textContent).toContain('Raw has the full result.');
  });
});

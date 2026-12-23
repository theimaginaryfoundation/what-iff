import { provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { ToolCallDetailModalComponent } from './tool-call-detail-modal.component';

describe('ToolCallDetailModalComponent', () => {
  it('names the tool, shows the whole call, and closes', async () => {
    await TestBed.configureTestingModule({
      imports: [ToolCallDetailModalComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();
    const fixture = TestBed.createComponent(ToolCallDetailModalComponent);
    fixture.componentRef.setInput('isOpen', true);
    fixture.componentRef.setInput('toolCall', {
      id: 't',
      chat_message_id: 'm',
      tool_name: 'create_agent_job',
      tool_input: '{"title":"Brief"}',
      tool_output: '{"status":"active"}',
      tool_error: '',
      created_at: '2026-08-01T12:00:00Z',
      updated_at: '2026-08-01T12:00:00Z',
    });
    let closed = 0;
    fixture.componentInstance.closeModal.subscribe(() => closed++);
    fixture.detectChanges();
    const dialog = (fixture.nativeElement as HTMLElement).querySelector('[role="dialog"]') as HTMLElement;

    expect(dialog.querySelector(`#${dialog.getAttribute('aria-labelledby')}`)?.textContent).toBe('Create Agent Job');
    expect(dialog.textContent).toContain('create_agent_job');
    expect(dialog.textContent).toContain('Brief');
    expect(dialog.textContent).toContain('active');
    expect(dialog.querySelector('.clamp--capped')).toBeNull();

    (dialog.querySelector('[aria-label="Close"]') as HTMLButtonElement).click();
    expect(closed).toBe(1);
  });
});

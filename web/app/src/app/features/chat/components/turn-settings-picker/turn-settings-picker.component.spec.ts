import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';

import { TurnSettingsPickerComponent } from './turn-settings-picker.component';

/** The reasoning and agent-loop radios (the context-depth group is tested on its own). */
const TURN_RADIOS = 'input[type=radio]:not([name$="-depth"])';
const TURN_RADIOS_CHECKED = 'input[type=radio]:not([name$="-depth"]):checked';
const DEPTH_RADIOS = 'input[type=radio][name$="-depth"]';

describe('TurnSettingsPickerComponent', () => {
    let fixture: ComponentFixture<TurnSettingsPickerComponent>;
    let host: HTMLElement;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [TurnSettingsPickerComponent],
            providers: [provideZonelessChangeDetection()],
        }).compileComponents();

        fixture = TestBed.createComponent(TurnSettingsPickerComponent);
        host = fixture.nativeElement as HTMLElement;
    });

    function trigger(): HTMLButtonElement {
        return host.querySelector('.turn-settings__trigger') as HTMLButtonElement;
    }

    function open(): void {
        trigger().click();
        fixture.detectChanges();
    }

    /** An element's text with its child elements' text joined by spaces, whitespace collapsed. */
    function text(el: Element | null | undefined): string | undefined {
        if (!el) return undefined;
        const parts: string[] = [];
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        while (walker.nextNode()) parts.push(walker.currentNode.textContent ?? '');
        return parts.join(' ').replace(/\s+/g, ' ').trim();
    }

    function optionLabels(): (string | undefined)[] {
        return [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS)].map(radio => {
            const label = radio.closest('label')!;
            return text(label.querySelector('.turn-settings__option-label') ?? label);
        });
    }

    it('shows the thread effort and loop, and emits the thread changes', () => {
        fixture.componentRef.setInput('reasoningSupport', 'optional');
        fixture.componentRef.setInput('threadReasoningEffort', 'high');
        fixture.componentRef.setInput('threadAgentLoop', 'advanced');
        fixture.detectChanges();
        expect(trigger().textContent).toContain('High · Advanced');
        expect(trigger().textContent).not.toContain('set by');

        const efforts: unknown[] = [];
        const loops: unknown[] = [];
        fixture.componentInstance.reasoningEffortChange.subscribe(value => efforts.push(value));
        fixture.componentInstance.agentLoopChange.subscribe(value => loops.push(value));
        open();

        const radios = [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS)];
        const labels = radios.map(radio => {
            const label = radio.closest('label')!;
            return (label.querySelector('.turn-settings__option-label') ?? label).textContent?.trim();
        });
        expect(labels.map(label => label?.replace(/\s+/g, ' '))).toEqual([
            'Inherit (model default)',
            'Off',
            'Low',
            'Medium',
            'High',
            'Inherit',
            'Standard',
            'Advanced',
        ]);
        radios[0].click();
        radios[6].click();
        radios[5].click();
        expect(efforts).toEqual([null]);
        expect(loops).toEqual(['standard', null]);
    });

    it('hides the reasoning part when the model has no effort control', () => {
        fixture.componentRef.setInput('reasoningSupport', 'none');
        fixture.componentRef.setInput('threadReasoningEffort', 'high');
        fixture.detectChanges();
        expect(trigger().textContent).toContain('Standard');
        open();
        const legends = [...host.querySelectorAll('legend')].map(legend => legend.textContent?.trim());
        expect(legends).toEqual(['Agent loop', 'Context depth']);
    });

    it('offers Off / On for a toggle model and checks On for any level', () => {
        fixture.componentRef.setInput('reasoningSupport', 'toggle');
        fixture.componentRef.setInput('threadReasoningEffort', 'low');
        fixture.detectChanges();
        expect(trigger().textContent).toContain('On');
        open();
        const checked = host.querySelector<HTMLInputElement>(TURN_RADIOS_CHECKED);
        expect(checked?.closest('label')?.textContent?.trim()).toBe('On');
    });

    it('shows the mode value as effective and says the mode set it', () => {
        fixture.componentRef.setInput('reasoningSupport', 'optional');
        fixture.componentRef.setInput('threadReasoningEffort', 'low');
        fixture.componentRef.setInput('activeMode', { name: 'Deep work', reasoning_effort: 'high', agent_loop: null });
        fixture.detectChanges();

        expect(trigger().textContent).toContain('High');
        expect(trigger().textContent).toContain('set by mode');
        expect(trigger().getAttribute('aria-label')).toContain('set by the Deep work mode');

        open();
        expect(host.querySelector('.turn-settings__mode-note')?.textContent).toContain('Deep work mode sets High');
        // The popover still edits the thread's own value.
        const checked = host.querySelector<HTMLInputElement>(TURN_RADIOS_CHECKED);
        expect(checked?.closest('label')?.textContent?.trim()).toBe('Low');
    });

    it('closes on an outside click but not on a click inside the panel', () => {
        // Attached, so the click inside the panel really reaches the document listener.
        document.body.appendChild(host);
        fixture.detectChanges();
        open();
        expect(host.querySelector('[role=dialog]')).not.toBeNull();
        expect(trigger().getAttribute('aria-expanded')).toBe('true');
        expect(trigger().getAttribute('aria-controls')).toBe(fixture.componentInstance.panelId);

        host.querySelector<HTMLElement>('[role=dialog]')!.click();
        fixture.detectChanges();
        expect(host.querySelector('[role=dialog]')).not.toBeNull();

        const outside = document.createElement('div');
        document.body.appendChild(outside);
        outside.click();
        fixture.detectChanges();
        outside.remove();
        expect(host.querySelector('[role=dialog]')).toBeNull();
        expect(trigger().getAttribute('aria-controls')).toBeNull();
        host.remove();
    });

    it('closes on an outside click that is stopped before it reaches the document (#398)', () => {
        // The chat composer stops clicks on its textarea and controls row from bubbling.
        const composer = document.createElement('div');
        composer.addEventListener('click', event => event.stopPropagation());
        const textarea = document.createElement('textarea');
        composer.append(host, textarea);
        document.body.appendChild(composer);
        fixture.detectChanges();
        open();

        host.querySelector<HTMLElement>('[role=dialog]')!.click();
        fixture.detectChanges();
        expect(host.querySelector('[role=dialog]')).not.toBeNull();

        textarea.click();
        fixture.detectChanges();
        expect(host.querySelector('[role=dialog]')).toBeNull();
        composer.remove();
    });

    it('stops listening for outside clicks once destroyed', () => {
        const remove = vi.spyOn(document, 'removeEventListener');
        fixture.detectChanges();
        fixture.destroy();
        expect(remove).toHaveBeenCalledWith('click', expect.any(Function), true);
        remove.mockRestore();
    });

    it('closes on Escape and returns focus to the trigger', () => {
        document.body.appendChild(host);
        fixture.detectChanges();
        open();

        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
        fixture.detectChanges();

        expect(host.querySelector('[role=dialog]')).toBeNull();
        expect(document.activeElement).toBe(trigger());
        host.remove();
    });

    it('ignores Escape while closed', () => {
        fixture.detectChanges();
        const focus = vi.spyOn(trigger(), 'focus');
        fixture.componentInstance.onEscape();
        expect(focus).not.toHaveBeenCalled();
        expect(fixture.componentInstance.open()).toBe(false);
    });

    it('does not open while disabled', () => {
        fixture.componentRef.setInput('disabled', true);
        fixture.detectChanges();
        expect(trigger().disabled).toBe(true);
        fixture.componentInstance.toggle();
        fixture.detectChanges();
        expect(host.querySelector('[role=dialog]')).toBeNull();
    });

    it('toggles closed from the trigger', () => {
        fixture.detectChanges();
        open();
        open();
        expect(host.querySelector('[role=dialog]')).toBeNull();
    });

    it('offers Low / Medium / High for an always-on model and runs a stored Off as Low', () => {
        fixture.componentRef.setInput('reasoningSupport', 'always');
        fixture.componentRef.setInput('threadReasoningEffort', 'off');
        fixture.detectChanges();
        expect(trigger().textContent).toContain('Low');

        const efforts: unknown[] = [];
        fixture.componentInstance.reasoningEffortChange.subscribe(value => efforts.push(value));
        open();
        const radios = [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS)];
        const labels = radios.slice(0, 4).map(radio => text(radio.closest('label')));
        expect(labels).toEqual(['Inherit (model default)', 'Low', 'Medium', 'High']);
        expect(radios[1].checked).toBe(true);
        radios[3].click();
        expect(efforts).toEqual(['high']);
    });

    it('labels an unset effort as the model default and does not highlight it', () => {
        fixture.componentRef.setInput('reasoningSupport', 'optional');
        fixture.detectChanges();
        expect(trigger().textContent?.trim()).toBe('Default');
        expect(trigger().classList).not.toContain('turn-settings__trigger--active');
        expect(trigger().getAttribute('aria-label')).toBe('Thread settings: reasoning Model default, agent loop Standard');
        expect(fixture.componentInstance.triggerTooltip()).toBe('Reasoning effort, agent loop and context depth for this thread');

        open();
        const checked = [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS_CHECKED)];
        expect(checked.map(radio => text(radio.closest('label')))).toEqual(['Inherit (model default)', 'Inherit Standard']);
    });

    it('highlights the trigger for an advanced loop even without an effort control', () => {
        fixture.componentRef.setInput('threadAgentLoop', 'advanced');
        fixture.detectChanges();
        expect(trigger().textContent?.trim()).toBe('Advanced');
        expect(trigger().classList).toContain('turn-settings__trigger--active');
        expect(trigger().getAttribute('aria-label')).toBe('Thread settings: agent loop Advanced');
    });

    it('notes a mode-set agent loop and explains the override in the tooltip', () => {
        fixture.componentRef.setInput('reasoningSupport', 'none');
        fixture.componentRef.setInput('activeMode', { name: 'Research', agent_loop: 'advanced' });
        fixture.detectChanges();

        expect(trigger().textContent).toContain('set by mode');
        const tooltip = fixture.componentInstance.triggerTooltip();
        expect(tooltip).toContain('The Research mode sets this while it\'s active');
        expect(tooltip).toContain('applies when the mode is off');

        const loops: unknown[] = [];
        fixture.componentInstance.agentLoopChange.subscribe(value => loops.push(value));
        open();
        expect(host.querySelector('.turn-settings__mode-note')?.textContent).toContain('Research mode sets Advanced');
        // The thread's own loop (unset → Inherit) stays checked; picking edits the thread.
        const radios = [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS)];
        expect(radios[0].checked).toBe(true);
        radios[2].click();
        expect(loops).toEqual(['advanced']);
    });

    it('does not credit the mode for an effort the model cannot show', () => {
        fixture.componentRef.setInput('reasoningSupport', 'none');
        fixture.componentRef.setInput('activeMode', { name: 'Deep work', reasoning_effort: 'high' });
        fixture.detectChanges();
        expect(trigger().textContent).not.toContain('set by');
        expect(trigger().classList).not.toContain('turn-settings__trigger--active');
    });

    it('falls back to generic wording for an unnamed mode', () => {
        fixture.componentRef.setInput('reasoningSupport', 'optional');
        fixture.componentRef.setInput('activeMode', { name: '  ', reasoning_effort: 'low' });
        fixture.detectChanges();
        expect(trigger().getAttribute('aria-label')).toContain('set by the active mode');
        expect(fixture.componentInstance.modeOverrideTooltip()).toContain('The active mode sets this');
        open();
        expect(host.querySelector('.turn-settings__mode-note')?.textContent).toContain('This mode sets Low');
    });

    describe('inherited values', () => {
        it('shows a personality value as effective, says where it comes from, and offers Inherit', () => {
            fixture.componentRef.setInput('reasoningSupport', 'optional');
            fixture.componentRef.setInput('inherited', {
                personality: { reasoning_effort: 'high', agent_loop: 'advanced' },
                account: { reasoning_effort: 'low' },
            });
            fixture.detectChanges();

            expect(text(trigger())).toBe('High · Advanced · from personality');
            expect(trigger().getAttribute('aria-label')).toBe('Thread settings: reasoning High, agent loop Advanced, from personality');
            expect(fixture.componentInstance.triggerTooltip()).toContain("uses its personality's setting");

            open();
            expect(optionLabels()).toEqual(['Inherit (High, from personality)', 'Off', 'Low', 'Medium', 'High', 'Inherit', 'Standard', 'Advanced']);
            const checked = [...host.querySelectorAll<HTMLInputElement>(TURN_RADIOS_CHECKED)];
            expect(checked.map(radio => text(radio.closest('label')))).toEqual([
                'Inherit (High, from personality)',
                'Inherit Advanced, from personality',
            ]);
        });

        it('falls back to the account default, and the thread value wins over both', () => {
            fixture.componentRef.setInput('reasoningSupport', 'optional');
            fixture.componentRef.setInput('inherited', { personality: null, account: { reasoning_effort: 'off', agent_loop: 'standard' } });
            fixture.detectChanges();
            expect(text(trigger())).toBe('Off · account default');
            expect(fixture.componentInstance.triggerTooltip()).toContain('your account default');

            fixture.componentRef.setInput('threadReasoningEffort', 'medium');
            fixture.detectChanges();
            expect(text(trigger())).toBe('Medium');
            open();
            // The Inherit hint still says what clearing the thread's value would give.
            expect(optionLabels()[0]).toBe('Inherit (Off, account default)');
        });

        it('names no source when the thread sets part of what is shown', () => {
            fixture.componentRef.setInput('reasoningSupport', 'optional');
            fixture.componentRef.setInput('threadReasoningEffort', 'low');
            fixture.componentRef.setInput('inherited', { personality: { agent_loop: 'advanced' } });
            fixture.detectChanges();
            expect(text(trigger())).toBe('Low · Advanced');
        });

        it('keeps "set by mode" over an inherited value', () => {
            fixture.componentRef.setInput('reasoningSupport', 'optional');
            fixture.componentRef.setInput('activeMode', { name: 'Deep work', reasoning_effort: 'high' });
            fixture.componentRef.setInput('inherited', { personality: { reasoning_effort: 'low' } });
            fixture.detectChanges();
            expect(text(trigger())).toBe('High · set by mode');
        });

        it('uses only the thread value in a sandboxed thread, ignoring mode, personality and account', () => {
            fixture.componentRef.setInput('reasoningSupport', 'optional');
            fixture.componentRef.setInput('activeMode', { name: 'Deep work', reasoning_effort: 'high', agent_loop: 'advanced' });
            fixture.componentRef.setInput('inherited', {
                personality: { reasoning_effort: 'medium', agent_loop: 'advanced' },
                account: { reasoning_effort: 'low' },
                sandboxed: true,
            });
            fixture.detectChanges();
            expect(text(trigger())).toBe('Default');

            open();
            expect(host.querySelector('.turn-settings__mode-note')).toBeNull();
            expect(optionLabels()).toEqual(['Model default', 'Off', 'Low', 'Medium', 'High', 'Default', 'Standard', 'Advanced']);

            fixture.componentRef.setInput('threadAgentLoop', 'advanced');
            fixture.detectChanges();
            expect(text(trigger())).toBe('Default · Advanced');
        });
    });

    describe('context depth', () => {
        function depthLabels(): (string | undefined)[] {
            return [...host.querySelectorAll<HTMLInputElement>(DEPTH_RADIOS)].map(radio =>
                text(radio.closest('label')!.querySelector('.turn-settings__option-label')),
            );
        }

        it('defaults to Standard without changing the trigger, and emits the thread choice', () => {
            fixture.detectChanges();
            expect(text(trigger())).toBe('Standard');
            expect(trigger().getAttribute('aria-label')).not.toContain('context depth');

            const depths: unknown[] = [];
            fixture.componentInstance.contextDepthChange.subscribe(value => depths.push(value));
            open();
            expect(depthLabels()).toEqual(['Inherit', 'Standard', 'Extended']);
            const radios = [...host.querySelectorAll<HTMLInputElement>(DEPTH_RADIOS)];
            expect(radios[0].checked).toBe(true);
            expect(text(radios[0].closest('label'))).toContain('Standard');
            radios[2].click();
            radios[0].click();
            expect(depths).toEqual(['extended', null]);
        });

        it('shows an extended thread on the trigger and highlights it', () => {
            fixture.componentRef.setInput('threadContextDepth', 'extended');
            fixture.detectChanges();
            expect(text(trigger())).toBe('Standard · Extended');
            expect(trigger().classList).toContain('turn-settings__trigger--active');
            expect(trigger().getAttribute('aria-label')).toContain('context depth Extended');
        });

        it("inherits the personality's depth and says so", () => {
            fixture.componentRef.setInput('personalityContextDepth', 'extended');
            fixture.detectChanges();
            expect(text(trigger())).toBe('Standard · Extended');
            open();
            const inherit = host.querySelector<HTMLInputElement>(DEPTH_RADIOS)!;
            expect(inherit.checked).toBe(true);
            expect(text(inherit.closest('label'))).toContain('Extended, from personality');
        });

        it("ignores the personality's depth in a sandboxed thread", () => {
            fixture.componentRef.setInput('personalityContextDepth', 'extended');
            fixture.componentRef.setInput('inherited', { sandboxed: true });
            fixture.detectChanges();
            expect(text(trigger())).toBe('Standard');
            open();
            expect(depthLabels()[0]).toBe('Default');
        });
    });
});

import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { JobViewFilters } from '../../../core/services/job-view.service';
import { JobFilterBarComponent } from './job-filter-bar.component';

describe('JobFilterBarComponent', () => {
    let fixture: ComponentFixture<JobFilterBarComponent>;

    const filters: JobViewFilters = { search: '', statuses: ['active', 'failed'], scheduleType: '' };

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [JobFilterBarComponent],
            providers: [provideZonelessChangeDetection()],
        }).compileComponents();

        fixture = TestBed.createComponent(JobFilterBarComponent);
        fixture.componentRef.setInput('filters', filters);
    });

    it('creates', () => {
        expect(fixture.componentInstance).toBeTruthy();
    });

    it('renders every status box and schedule option from the @for blocks', () => {
        fixture.detectChanges();
        const selects = fixture.nativeElement.querySelectorAll('select') as NodeListOf<HTMLSelectElement>;

        expect(statusBoxes().map(box => [box.closest('label')!.textContent!.trim(), box.checked])).toEqual([
            ['Active', true],
            ['Needs setup', false],
            ['Failed', true],
            ['Paused', false],
            ['Complete', false],
        ]);
        expect(Array.from(selects[0].options).map(option => option.text)).toEqual([
            'All schedule types',
            'One-off',
            'Recurring',
            'Repeats',
        ]);
    });

    it('adds or takes away one status at a time', () => {
        const emitted: unknown[] = [];
        fixture.componentInstance.filtersChanged.subscribe(change => emitted.push(change));
        fixture.detectChanges();
        statusBoxes()[1].click();
        statusBoxes()[2].click();
        expect(emitted).toEqual([{ statuses: ['active', 'needs_values', 'failed'] }, { statuses: ['active'] }]);
    });

    function statusBoxes(): HTMLInputElement[] {
        return Array.from(fixture.nativeElement.querySelectorAll('fieldset input[type=checkbox]'));
    }

    it('renders both loading labels', () => {
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Filters auto-apply');

        fixture.componentRef.setInput('loading', true);
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Refreshing jobs...');
    });
});

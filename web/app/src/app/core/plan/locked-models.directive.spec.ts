import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';

import { LockedModelsDirective, injectModelOptionLabel } from './locked-models.directive';
import { PlanUpsell } from './plan-upsell';

@Component({
  standalone: true,
  imports: [FormsModule, LockedModelsDirective],
  template: `
    <select [uiLockedModels]="models" [ngModel]="value()" (ngModelChange)="value.set($event)">
      @for (m of models; track m.id) {
        <option [value]="m.id">{{ m.id }}</option>
      }
    </select>
  `,
})
class HostComponent {
  readonly models = [{ id: 'open' }, { id: 'other' }, { id: 'big', locked: true }];
  readonly value = signal('open');
}

describe('LockedModelsDirective', () => {
  const openPlans = vi.fn();

  async function setup() {
    openPlans.mockReset();
    await TestBed.configureTestingModule({
      imports: [HostComponent],
      providers: [
        {
          provide: PlanUpsell,
          useValue: { openPlans, lockedModelNote: () => '', lockedOptionLabel: (label: string) => `${label} (upgrade)` },
        },
      ],
    }).compileComponents();
    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    await fixture.whenStable();
    const select = fixture.nativeElement.querySelector('select') as HTMLSelectElement;
    const choose = (value: string) => {
      select.dispatchEvent(new Event('focus'));
      select.value = value;
      select.dispatchEvent(new Event('input'));
      select.dispatchEvent(new Event('change'));
    };
    return { host: fixture.componentInstance, select, choose };
  }

  it('lets a model the plan includes through', async () => {
    const { host, choose } = await setup();
    choose('other');
    expect(host.value()).toBe('other');
    expect(openPlans).not.toHaveBeenCalled();
  });

  it('puts the previous value back and opens the plans for a locked one', async () => {
    const { host, select, choose } = await setup();
    choose('other');
    choose('big');
    expect(host.value()).toBe('other');
    expect(select.value).toBe('other');
    expect(openPlans).toHaveBeenCalledTimes(1);
  });

  it('marks locked options in text, since an option has no tooltip', () => {
    TestBed.configureTestingModule({
      providers: [{ provide: PlanUpsell, useValue: { lockedOptionLabel: (label: string) => `${label} (upgrade)` } }],
    });
    const label = TestBed.runInInjectionContext(injectModelOptionLabel);
    expect(label('Claude Opus', true)).toBe('Claude Opus (upgrade)');
    expect(label('GPT', undefined)).toBe('GPT');
  });
});

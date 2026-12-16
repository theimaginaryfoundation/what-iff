import { Directive, ElementRef, OnDestroy, OnInit, inject, input } from '@angular/core';

import { PlanUpsell } from './plan-upsell';

/** What the directive needs to know of an option's model. */
export interface LockableOption {
  id: string;
  locked?: boolean;
}

/**
 * Option text for a model in a `<select>`, marking one the plan does not include in the build's own
 * words. Call it where `inject` works, such as a field initializer.
 */
export function injectModelOptionLabel(): (label: string, locked: boolean | undefined) => string {
  const upsell = inject(PlanUpsell);
  return (label, locked) => (locked ? upsell.lockedOptionLabel(label) : label);
}

/**
 * Keeps a locked model from being chosen in a native `<select>` of models. The options stay
 * selectable rather than `disabled`, since a disabled option can't explain itself: choosing one puts
 * the previous value back and opens the plan screen. Works with `ngModel`, `formControlName` and a
 * plain `(change)`, all of which listen for the same event after this does.
 */
@Directive({ selector: 'select[uiLockedModels]', standalone: true })
export class LockedModelsDirective implements OnInit, OnDestroy {
  readonly uiLockedModels = input.required<readonly LockableOption[]>();

  private readonly select = inject<ElementRef<HTMLSelectElement>>(ElementRef).nativeElement;
  private readonly upsell = inject(PlanUpsell);
  private previous = '';

  // The value before the change is read as the user reaches for the control: forms write to it
  // without an event.
  private readonly remember = (): void => {
    this.previous = this.select.value;
  };

  private readonly guard = (event: Event): void => {
    const chosen = this.uiLockedModels().find(model => model.id === this.select.value);
    if (!chosen?.locked) {
      this.remember();
      return;
    }
    event.stopImmediatePropagation();
    this.select.value = this.previous;
    this.upsell.openPlans();
  };

  ngOnInit(): void {
    for (const type of ['focus', 'pointerdown', 'keydown']) {
      this.select.addEventListener(type, this.remember, { capture: true });
    }
    this.select.addEventListener('change', this.guard, { capture: true });
    // ngModel and formControl listen for `input` too on some controls; a select fires it first.
    this.select.addEventListener('input', this.blockInput, { capture: true });
  }

  private readonly blockInput = (event: Event): void => {
    if (this.uiLockedModels().find(model => model.id === this.select.value)?.locked) {
      event.stopImmediatePropagation();
    }
  };

  ngOnDestroy(): void {
    for (const type of ['focus', 'pointerdown', 'keydown']) {
      this.select.removeEventListener(type, this.remember, { capture: true });
    }
    this.select.removeEventListener('change', this.guard, { capture: true });
    this.select.removeEventListener('input', this.blockInput, { capture: true });
  }
}

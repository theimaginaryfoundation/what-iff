import {
  AfterViewInit,
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  Renderer2,
  computed,
  inject,
  input,
  signal,
  viewChild,
} from '@angular/core';

import { EyeIconComponent, EyeOffIconComponent } from '../icons';
import { TooltipDirective } from '../tooltip/tooltip.directive';

/**
 * Wraps one password `<input>` and adds a show/hide (eye) toggle inside it.
 *
 * Usage: put the consumer's own input inside, with `type="password"` and its
 * usual bindings (`formControlName`, `autocomplete`, classes):
 *
 * ```html
 * <ui-password-field label="new password">
 *   <input type="password" id="newPassword" formControlName="new_password" autocomplete="new-password" />
 * </ui-password-field>
 * ```
 *
 * The component owns the input's `type` from then on, so don't bind `[type]`
 * on it. Toggling only flips `type` between `password` and `text`: the value,
 * the caret and focus stay put (the button doesn't take focus on mouse down),
 * and password-manager autofill keeps working because the input element and
 * its `autocomplete` are untouched. It also reserves room at the input's end
 * so typed text never runs under the icon.
 */
@Component({
  selector: 'ui-password-field',
  standalone: true,
  imports: [EyeIconComponent, EyeOffIconComponent, TooltipDirective],
  templateUrl: './password-field.component.html',
  styleUrl: './password-field.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PasswordFieldComponent implements AfterViewInit {
  /** What the field holds, for the toggle's accessible name ("Show {label}" / "Hide {label}"). */
  readonly label = input('password');

  /** True while the password is shown as plain text. Starts masked. */
  readonly visible = signal(false);
  readonly toggleLabel = computed(() => `${this.visible() ? 'Hide' : 'Show'} ${this.label()}`);

  private readonly host: ElementRef<HTMLElement> = inject(ElementRef);
  private readonly renderer = inject(Renderer2);
  private readonly toggleButton = viewChild.required<ElementRef<HTMLButtonElement>>('toggleButton');

  ngAfterViewInit(): void {
    const field = this.input();
    if (!field) {
      return;
    }
    this.renderer.setStyle(field, 'padding-inline-end', '2.75rem');
    if (field.id) {
      this.renderer.setAttribute(this.toggleButton().nativeElement, 'aria-controls', field.id);
    }
    this.applyType();
  }

  toggle(): void {
    this.visible.update(shown => !shown);
    this.applyType();
  }

  private input(): HTMLInputElement | null {
    return this.host.nativeElement.querySelector('input');
  }

  private applyType(): void {
    const field = this.input();
    if (field) {
      this.renderer.setProperty(field, 'type', this.visible() ? 'text' : 'password');
    }
  }
}

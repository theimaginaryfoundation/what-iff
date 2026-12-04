import { ChangeDetectionStrategy, Component, provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { FormControl, ReactiveFormsModule } from '@angular/forms';

import { PasswordFieldComponent } from './password-field.component';

@Component({
  standalone: true,
  imports: [PasswordFieldComponent, ReactiveFormsModule],
  changeDetection: ChangeDetectionStrategy.Eager,
  template: `
    <ui-password-field label="new password">
      <input type="password" id="newPassword" [formControl]="control" autocomplete="new-password" />
    </ui-password-field>
  `,
})
class HostComponent {
  readonly control = new FormControl('s3cret-value');
}

describe('PasswordFieldComponent', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [HostComponent],
      providers: [provideZonelessChangeDetection()],
    });
  });

  function render() {
    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    const root = fixture.nativeElement as HTMLElement;
    return {
      fixture,
      input: root.querySelector('input') as HTMLInputElement,
      toggle: root.querySelector('button') as HTMLButtonElement,
    };
  }

  it('starts masked with a labelled, unpressed toggle tied to the input', () => {
    const { input, toggle } = render();

    expect(input.type).toBe('password');
    expect(toggle.type).toBe('button');
    expect(toggle.getAttribute('aria-label')).toBe('Show new password');
    expect(toggle.getAttribute('aria-pressed')).toBe('false');
    expect(toggle.getAttribute('aria-controls')).toBe('newPassword');
  });

  it('reserves room for the toggle at the end of the input', () => {
    const { input } = render();

    expect(input.style.paddingInlineEnd).toBe('2.75rem');
  });

  it('shows and hides the password without touching the value or autocomplete', () => {
    const { fixture, input, toggle } = render();

    toggle.click();
    fixture.detectChanges();

    expect(input.type).toBe('text');
    expect(input.value).toBe('s3cret-value');
    expect(fixture.componentInstance.control.value).toBe('s3cret-value');
    expect(input.getAttribute('autocomplete')).toBe('new-password');
    expect(toggle.getAttribute('aria-label')).toBe('Hide new password');
    expect(toggle.getAttribute('aria-pressed')).toBe('true');

    toggle.click();
    fixture.detectChanges();

    expect(input.type).toBe('password');
    expect(input.value).toBe('s3cret-value');
    expect(toggle.getAttribute('aria-label')).toBe('Show new password');
  });

  it('keeps focus in the input when the toggle is pressed with a mouse', () => {
    const { fixture, input, toggle } = render();
    document.body.appendChild(fixture.nativeElement);
    input.focus();

    const mousedown = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
    toggle.dispatchEvent(mousedown);
    toggle.click();
    fixture.detectChanges();

    expect(mousedown.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(input);
    fixture.nativeElement.remove();
  });
});

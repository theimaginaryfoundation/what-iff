import { Component, provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { TapRevealDirective } from './tap-reveal.directive';

@Component({
  standalone: true,
  imports: [TapRevealDirective],
  template: `<div id="box" [appTapReveal]="enabled()">
      <p id="text">Hello</p>
      <a id="link" href="#x">link</a>
    </div>
    <p id="other">elsewhere</p>`,
})
class HostComponent {
  enabled = signal(true);
}

describe('TapRevealDirective', () => {
  let fixture: ComponentFixture<HostComponent>;
  const box = () => fixture.nativeElement.querySelector('#box') as HTMLElement;
  const tap = (id: string) => {
    (fixture.nativeElement.querySelector(id) as HTMLElement).click();
    fixture.detectChanges();
  };

  function touchScreen(matches: boolean): void {
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: matches && query === '(hover: none)',
      addEventListener() {},
      removeEventListener() {},
    }));
  }

  beforeEach(async () => {
    await TestBed.configureTestingModule({ imports: [HostComponent], providers: [provideZonelessChangeDetection()] }).compileComponents();
    fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
  });

  afterEach(() => vi.unstubAllGlobals());

  it('reveals on a tap and hides on a second tap, on a touch screen', () => {
    touchScreen(true);
    tap('#text');
    expect(box().classList.contains('is-revealed')).toBe(true);
    tap('#text');
    expect(box().classList.contains('is-revealed')).toBe(false);
  });

  it('hides when something else is pressed', () => {
    touchScreen(true);
    tap('#text');
    document.querySelector('#other')!.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    fixture.detectChanges();
    expect(box().classList.contains('is-revealed')).toBe(false);
  });

  it('leaves links alone', () => {
    touchScreen(true);
    tap('#link');
    expect(box().classList.contains('is-revealed')).toBe(false);
  });

  it('does nothing with a mouse, or when turned off', () => {
    touchScreen(false);
    tap('#text');
    expect(box().classList.contains('is-revealed')).toBe(false);

    touchScreen(true);
    fixture.componentInstance.enabled.set(false);
    fixture.detectChanges();
    tap('#text');
    expect(box().classList.contains('is-revealed')).toBe(false);
  });
});

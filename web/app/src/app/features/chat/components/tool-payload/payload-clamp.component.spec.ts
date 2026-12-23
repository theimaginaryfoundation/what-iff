import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { PayloadClampComponent } from './payload-clamp.component';

describe('PayloadClampComponent', () => {
  let fixture: ComponentFixture<PayloadClampComponent>;
  let host: HTMLElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [PayloadClampComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();
    fixture = TestBed.createComponent(PayloadClampComponent);
    host = fixture.nativeElement as HTMLElement;
    fixture.componentRef.setInput('label', 'result');
    fixture.detectChanges();
  });

  const box = () => host.querySelector('.clamp') as HTMLElement;

  it('offers nothing when the content fits', () => {
    expect(host.querySelector('button')).toBeNull();
    expect(box().classList).not.toContain('clamp--fade');
  });

  it('fades long content, and opens and closes it', () => {
    fixture.componentInstance.overflows.set(true);
    fixture.detectChanges();
    const button = host.querySelector('button') as HTMLButtonElement;
    expect(box().classList).toContain('clamp--fade');
    expect(button.textContent?.trim()).toBe('Show all of the result');

    button.click();
    fixture.detectChanges();
    expect(box().classList).not.toContain('clamp--capped');
    expect(button.getAttribute('aria-expanded')).toBe('true');
  });

  it('drops the toggle on closing when the content shrank to fit meanwhile', () => {
    fixture.componentInstance.overflows.set(true);
    fixture.detectChanges();
    const button = host.querySelector('button') as HTMLButtonElement;
    button.click();
    fixture.detectChanges();
    button.click(); // here the content has no height, so it fits
    fixture.detectChanges();
    expect(host.querySelector('button')).toBeNull();
    expect(box().classList).not.toContain('clamp--fade');
  });

  it('opens when the browser scrolls a hidden part into view', () => {
    fixture.componentInstance.overflows.set(true);
    box().dispatchEvent(new Event('scroll'));
    fixture.detectChanges();
    expect(box().classList).not.toContain('clamp--capped');
  });

  it('leaves content alone where it is not capped', () => {
    fixture.componentInstance.overflows.set(true);
    fixture.componentRef.setInput('capped', false);
    fixture.detectChanges();
    expect(box().classList).not.toContain('clamp--capped');
    expect(host.querySelector('button')).toBeNull();
  });
});

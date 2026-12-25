import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';

import { IntroStartersComponent } from './intro-starters.component';
import { INTRO_STARTERS, StarterPrompt, introWelcomeLine } from './intro-starters';

describe('IntroStartersComponent', () => {
  let fixture: ComponentFixture<IntroStartersComponent>;

  const buttons = (): HTMLButtonElement[] => Array.from(fixture.nativeElement.querySelectorAll('.intro__chips button'));

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [IntroStartersComponent],
      providers: [provideZonelessChangeDetection()],
    }).compileComponents();
    fixture = TestBed.createComponent(IntroStartersComponent);
    fixture.componentRef.setInput('welcomeLine', introWelcomeLine('Guide'));
    fixture.componentRef.setInput('starters', INTRO_STARTERS);
  });

  it('shows the welcome line and one chip per starter', async () => {
    await fixture.whenStable();
    const text = fixture.nativeElement.textContent as string;
    expect(text).toContain('Guide is here to help you find your feet');
    expect(buttons().map(b => b.textContent?.trim())).toEqual(INTRO_STARTERS.map(s => s.label));
  });

  it('emits the chosen starter', async () => {
    const chosen: StarterPrompt[] = [];
    fixture.componentInstance.choose.subscribe(s => chosen.push(s));
    await fixture.whenStable();
    buttons()[1].click();
    expect(chosen).toEqual([INTRO_STARTERS[1]]);
  });

  it('disables the chips and explains why while setup is unfinished', async () => {
    const chosen: StarterPrompt[] = [];
    fixture.componentInstance.choose.subscribe(s => chosen.push(s));
    fixture.componentRef.setInput('disabled', true);
    fixture.componentRef.setInput('disabledHint', 'Add a key first.');
    await fixture.whenStable();
    buttons()[0].click();
    expect(chosen).toEqual([]);
    expect(fixture.nativeElement.textContent).toContain('Add a key first.');
  });

  it('falls back to a generic name in the welcome line', () => {
    expect(introWelcomeLine('  ')).toContain('Your guide is here');
    expect(introWelcomeLine(null)).toContain('Your guide is here');
  });
});

import { provideZonelessChangeDetection, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { AuthService } from '../../../core/services/auth.service';
import { PersonalityWelcomeComponent } from './personality-welcome.component';

describe('PersonalityWelcomeComponent', () => {
  let fixture: ComponentFixture<PersonalityWelcomeComponent>;
  let host: HTMLElement;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [PersonalityWelcomeComponent],
      providers: [provideZonelessChangeDetection(), { provide: AuthService, useValue: { currentUser: signal(null) } }],
    }).compileComponents();
    fixture = TestBed.createComponent(PersonalityWelcomeComponent);
    host = fixture.nativeElement as HTMLElement;
    fixture.detectChanges();
  });

  it('explains the app before asking for a personality', () => {
    expect(host.querySelector('h2')?.textContent).toContain('What if your AI could grow with you?');
    expect(host.querySelectorAll('.welcome__highlight').length).toBe(3);
  });

  it('emits the chosen way to start', () => {
    const emitted: string[] = [];
    fixture.componentInstance.generate.subscribe(() => emitted.push('generate'));
    fixture.componentInstance.createManually.subscribe(() => emitted.push('create'));
    fixture.componentInstance.importData.subscribe(() => emitted.push('import'));

    (host.querySelector('.welcome__primary') as HTMLButtonElement).click();
    (host.querySelector('.welcome__secondary') as HTMLButtonElement).click();
    (host.querySelector('.welcome__inline-action') as HTMLButtonElement).click();

    expect(emitted).toEqual(['generate', 'create', 'import']);
  });

  it('offers the starter chooser only when the account may start over', () => {
    expect(host.querySelector('[data-testid="welcome-choose-starter"]')).toBeNull();

    fixture.componentRef.setInput('canChooseStarter', true);
    fixture.detectChanges();
    let chosen = false;
    fixture.componentInstance.chooseStarter.subscribe(() => (chosen = true));
    (host.querySelector('[data-testid="welcome-choose-starter"]') as HTMLButtonElement).click();
    expect(chosen).toBe(true);
  });

  it('offers remote sync only when the server runs it', () => {
    expect(host.querySelector('[data-testid="welcome-remote-sync"]')).toBeNull();

    fixture.componentRef.setInput('remoteSyncAvailable', true);
    fixture.detectChanges();
    const offer = host.querySelector('[data-testid="welcome-remote-sync"]') as HTMLElement;
    expect(offer.textContent).toContain('whatiff.chat');
    let opened = false;
    fixture.componentInstance.openRemoteSync.subscribe(() => (opened = true));
    (offer.querySelector('button') as HTMLButtonElement).click();
    expect(opened).toBe(true);
  });

  it('links to the getting started guide in a new tab', () => {
    const link = host.querySelector('.welcome__guide') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toBe('/guides/getting-started');
    expect(link.target).toBe('_blank');
    expect(link.rel).toContain('noopener');
  });
});

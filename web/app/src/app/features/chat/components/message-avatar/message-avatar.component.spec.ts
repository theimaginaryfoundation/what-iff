import { provideHttpClient, withXhr } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { environment } from '../../../../../environments/environment';
import { MessageAvatarComponent } from './message-avatar.component';

describe('MessageAvatarComponent', () => {
  let fixture: ComponentFixture<MessageAvatarComponent>;
  let host: HTMLElement;

  async function render(inputs: Record<string, unknown>): Promise<void> {
    fixture = TestBed.createComponent(MessageAvatarComponent);
    fixture.componentRef.setInput('name', 'Atlas Reed');
    for (const [key, value] of Object.entries(inputs)) fixture.componentRef.setInput(key, value);
    await fixture.whenStable();
    host = fixture.nativeElement;
    document.body.append(host);
  }

  const trigger = () => host.querySelector<HTMLButtonElement>('button')!;
  const popout = () => host.querySelector<HTMLElement>('.message-avatar__popout');

  async function pointer(type: string, pointerType: string): Promise<void> {
    host.querySelector('.message-avatar')!.dispatchEvent(Object.assign(new Event(type), { pointerType }));
    await fixture.whenStable();
  }

  async function click(): Promise<void> {
    trigger().click();
    await fixture.whenStable();
  }

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [MessageAvatarComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(withXhr()), provideHttpClientTesting()],
    });
  });

  afterEach(() => fixture.destroy());

  it('opens from the button with the name, label and reason, and says so to assistive tech', async () => {
    await render({ expressionKey: 'curious', expressionLabel: 'asking or exploring', expressionReason: 'It opens a new plan.' });
    expect(popout()).toBeNull();
    expect(trigger().getAttribute('aria-label')).toBe('Why Atlas Reed chose curious');
    expect(trigger().getAttribute('aria-expanded')).toBe('false');

    await click();
    expect(trigger().getAttribute('aria-expanded')).toBe('true');
    expect(trigger().getAttribute('aria-controls')).toBe(popout()!.id);
    expect(popout()!.closest('[aria-hidden]')).toBeNull();
    const text = popout()!.textContent!.replace(/\s+/g, ' ');
    expect(text).toContain('Atlas Reed chose curious');
    expect(text).toContain('asking or exploring');
    expect(text).toContain('It opens a new plan.');

    await click();
    expect(popout()).toBeNull();
  });

  it('shows a reason of the full stored length uncut', async () => {
    const reason = 'x'.repeat(512);
    await render({ expressionKey: 'curious', expressionReason: reason });
    await click();
    expect(popout()!.textContent).toContain(reason);
  });

  // The personality is the one choosing; how the pick runs is explained in the guide.
  it('does not explain the pick in system terms', async () => {
    await render({ expressionKey: 'curious', expressionReason: 'It opens a new plan.' });
    await click();
    expect(host.textContent).not.toMatch(/separate step|picked|classif|recorded/i);
    expect(fixture.componentInstance.keyTooltip()).toBe('Atlas Reed chose curious for this reply');
  });

  it('says so, without making one up, when no reason was stored', async () => {
    await render({ expressionKey: 'curious', expressionReason: '  ' });
    await click();
    expect(popout()!.textContent).toContain("Atlas Reed didn't say why this time.");
  });

  it('leaves out a label that only repeats the name', async () => {
    await render({ expressionKey: 'curious', expressionLabel: 'Curious' });
    await click();
    expect(host.querySelector('.message-avatar__popout-label')).toBeNull();
  });

  it('follows a mouse, but stays once clicked, and closes on Escape with focus on the button', async () => {
    await render({ expressionKey: 'curious' });
    await pointer('pointerenter', 'mouse');
    expect(popout()).not.toBeNull();
    await pointer('pointerleave', 'mouse');
    expect(popout()).toBeNull();

    await pointer('pointerenter', 'mouse');
    trigger().focus();
    await click();
    await pointer('pointerleave', 'mouse');
    expect(popout()).not.toBeNull();

    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await fixture.whenStable();
    expect(popout()).toBeNull();
    expect(document.activeElement).toBe(trigger());
  });

  // A tap also sends pointerenter; counting it as hover would leave the popout open after the closing tap.
  it('opens and closes on taps', async () => {
    await render({ expressionKey: 'curious' });
    await pointer('pointerenter', 'touch');
    expect(popout()).toBeNull();
    await click();
    expect(popout()).not.toBeNull();
    await click();
    expect(popout()).toBeNull();
  });

  it('closes on a press outside and on scroll', async () => {
    await render({ expressionKey: 'curious' });
    for (const event of ['pointerdown', 'scroll']) {
      await click();
      popout()!.dispatchEvent(new Event(event, { bubbles: true }));
      await fixture.whenStable();
      expect(popout()).not.toBeNull();
      document.body.dispatchEvent(new Event(event, { bubbles: true }));
      await fixture.whenStable();
      expect(popout()).toBeNull();
    }
  });

  it('is not a button with nothing to explain: no expression, or a reply still being written', async () => {
    await render({ expressionKey: null });
    expect(trigger()).toBeNull();
    fixture.componentRef.setInput('expressionKey', 'thinking');
    fixture.componentRef.setInput('pending', true);
    await fixture.whenStable();
    expect(trigger()).toBeNull();
    expect(host.querySelector('.message-avatar__key')!.textContent).toContain('thinking');
    await pointer('pointerenter', 'mouse');
    expect(popout()!.textContent!.trim()).toMatch(/Atlas Reed$/);
  });

  it('shows initials when the portrait cannot be loaded, and does not ask for it again on opening', async () => {
    const missing = `${environment.apiUrl}/image-gallery/missing`;
    await render({ expressionKey: 'curious', expressionImageUrl: missing });
    const http = TestBed.inject(HttpTestingController);
    http.expectOne(missing).flush(null, { status: 404, statusText: 'Not Found' });
    await click();
    expect(host.querySelector('img')).toBeNull();
    expect(host.querySelector('.message-avatar__popout-image')!.textContent!.trim()).toBe('AR');
    http.verify();
  });
});

import { Component, input, provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { describe, expect, it, vi } from 'vitest';

import { ShareApiService } from './share-api.service';
import { SharedFileViewComponent } from './shared-file-view.component';
import { SharedPageComponent } from './shared-page.component';
import { SharedWebAppComponent } from './shared-web-app.component';

@Component({ selector: 'share-file-view', standalone: true, template: 'file:{{ view().name }}' })
class FakeFileView {
  readonly shareKey = input('');
  readonly view = input.required<{ name: string }>();
}
@Component({ selector: 'share-web-app', standalone: true, template: 'app' })
class FakeWebApp {
  readonly shareKey = input('');
  readonly view = input<unknown>();
}

async function setup(api: Partial<ShareApiService>) {
  await TestBed.configureTestingModule({
    imports: [SharedPageComponent],
    providers: [provideZonelessChangeDetection(), { provide: ShareApiService, useValue: api }],
  })
    .overrideComponent(SharedPageComponent, {
      remove: { imports: [SharedFileViewComponent, SharedWebAppComponent] },
      add: { imports: [FakeFileView, FakeWebApp] },
    })
    .compileComponents();
  const fixture = TestBed.createComponent(SharedPageComponent);
  fixture.componentRef.setInput('key', 'k'.repeat(22));
  const settle = async () => {
    for (let i = 0; i < 3; i++) {
      fixture.detectChanges();
      await fixture.whenStable();
      await new Promise(r => setTimeout(r));
    }
    fixture.detectChanges();
  };
  await settle();
  return { fixture, el: fixture.nativeElement as HTMLElement, settle };
}

describe('SharedPageComponent', () => {
  it('asks for the passcode, says how many tries are left, and opens the share once it is right', async () => {
    const open = vi
      .fn()
      .mockResolvedValueOnce({ state: 'locked' })
      .mockResolvedValue({ state: 'open', view: { name: 'notes.md', web_app: false } });
    const unlock = vi.fn().mockResolvedValueOnce({ state: 'wrong', attemptsLeft: 4 }).mockResolvedValue({ state: 'unlocked' });
    const { el, settle } = await setup({ open, unlock });
    const input = el.querySelector('#share-passcode') as HTMLInputElement;
    const submit = () => el.querySelector('form')!.dispatchEvent(new Event('submit'));

    input.value = 'nope';
    input.dispatchEvent(new Event('input'));
    await settle();
    submit();
    await settle();
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('4 tries left');

    input.value = '  Abc123Def456\n';
    input.dispatchEvent(new Event('input'));
    await settle();
    submit();
    await settle();
    expect(unlock).toHaveBeenLastCalledWith('k'.repeat(22), 'Abc123Def456');
    expect(el.textContent).toContain('file:notes.md');
  });

  it('says how long a ban lasts, and when a link does not work', async () => {
    const { el, settle } = await setup({
      open: vi.fn().mockResolvedValue({ state: 'locked' }),
      unlock: vi.fn().mockResolvedValue({ state: 'banned', retryAfterSeconds: 3600 }),
    });
    const input = el.querySelector('#share-passcode') as HTMLInputElement;
    input.value = 'x';
    input.dispatchEvent(new Event('input'));
    await settle();
    el.querySelector('form')!.dispatchEvent(new Event('submit'));
    await settle();
    expect(el.textContent).toContain('Too many tries');
    expect(el.textContent).toContain('in 60 minutes');

    TestBed.resetTestingModule();
    const missing = await setup({ open: vi.fn().mockResolvedValue({ state: 'missing' }) });
    expect(missing.el.textContent).toContain('This link does not work');
  });

  it('a ban of whole minutes reads as exactly that many, even when the clock ticks while it is set', async () => {
    // Each read of the clock moves it on by 1 ms: two reads (one for "now", one for the ban's end)
    // used to put the end 1 ms past 60 minutes, which rounded up to 61.
    let t = 1_700_000_000_000;
    const spy = vi.spyOn(Date, 'now').mockImplementation(() => t++);
    try {
      const { el, settle } = await setup({
        open: vi.fn().mockResolvedValue({ state: 'locked' }),
        unlock: vi.fn().mockResolvedValue({ state: 'banned', retryAfterSeconds: 3600 }),
      });
      const input = el.querySelector('#share-passcode') as HTMLInputElement;
      input.value = 'x';
      input.dispatchEvent(new Event('input'));
      await settle();
      el.querySelector('form')!.dispatchEvent(new Event('submit'));
      await settle();
      expect(el.textContent).toContain('in 60 minutes');
    } finally {
      spy.mockRestore();
    }
  });

  it('counts a ban down, and offers the passcode again once it is over', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval', 'Date'] });
    try {
      const { el, settle } = await setup({
        open: vi.fn().mockResolvedValue({ state: 'locked' }),
        unlock: vi.fn().mockResolvedValue({ state: 'banned', retryAfterSeconds: 120 }),
      });
      const input = el.querySelector('#share-passcode') as HTMLInputElement;
      input.value = 'x';
      input.dispatchEvent(new Event('input'));
      await settle();
      el.querySelector('form')!.dispatchEvent(new Event('submit'));
      await settle();
      expect(el.textContent).toContain('in 2 minutes');
      vi.advanceTimersByTime(60_000);
      await settle();
      expect(el.textContent).toContain('in 1 minute');
      vi.advanceTimersByTime(90_000);
      await settle();
      expect(el.querySelector('#share-passcode')).not.toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it('offers to try again when the share cannot be opened, and says when the browser kept the share closed', async () => {
    const open = vi.fn().mockResolvedValueOnce({ state: 'error' }).mockResolvedValue({ state: 'locked' });
    const { el, settle } = await setup({ open, unlock: vi.fn().mockResolvedValue({ state: 'unlocked' }) });
    expect(el.textContent).toContain('Something went wrong');
    ([...el.querySelectorAll('button')].find(b => b.textContent?.trim() === 'Try again') as HTMLButtonElement).click();
    await settle();
    const input = el.querySelector('#share-passcode') as HTMLInputElement;
    input.value = 'Abc123Def456';
    input.dispatchEvent(new Event('input'));
    await settle();
    el.querySelector('form')!.dispatchEvent(new Event('submit'));
    await settle();
    // Unlocked, yet still locked: the cookie did not stick.
    expect(el.querySelector('[role="alert"]')?.textContent).toContain('Allow cookies for this site');
    expect(input.getAttribute('aria-invalid')).toBe('true');
  });
});

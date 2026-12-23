import { TestBed } from '@angular/core/testing';

import { MemoryProvenanceBadgeComponent } from './memory-provenance-badge.component';

describe('MemoryProvenanceBadgeComponent', () => {
  function render(provenance: 'user' | 'external' | null, speaker: string | null = null): HTMLElement {
    const fixture = TestBed.createComponent(MemoryProvenanceBadgeComponent);
    fixture.componentRef.setInput('provenance', provenance);
    fixture.componentRef.setInput('speaker', speaker);
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  it('names the speaker of an external memory', () => {
    expect(render('external', 'alice').textContent?.trim()).toBe('External · alice');
  });

  it('says External when the speaker is unknown', () => {
    expect(render('external').textContent?.trim()).toBe('External');
  });

  it('says the memory came from a relay thread: Discord, Buzz or Slack', () => {
    const fixture = TestBed.createComponent(MemoryProvenanceBadgeComponent);
    fixture.componentRef.setInput('provenance', 'external');
    fixture.componentRef.setInput('speaker', 'alice');
    fixture.detectChanges();
    expect(fixture.componentInstance.hint()).toBe(
      'Learned from alice, in a Discord, Buzz or Slack thread, not from you. Unverified: the persona treats it that way too.',
    );
  });

  it('names the platform when it is known', () => {
    const fixture = TestBed.createComponent(MemoryProvenanceBadgeComponent);
    fixture.componentRef.setInput('provenance', 'external');
    fixture.componentRef.setInput('speaker', 'alice');
    fixture.componentRef.setInput('platform', 'Slack');
    fixture.detectChanges();
    expect(fixture.componentInstance.hint()).toBe(
      'Learned from alice, in a Slack thread, not from you. Unverified: the persona treats it that way too.',
    );
  });

  it('renders nothing for your own memories', () => {
    expect(render('user', 'alice').querySelector('.provenance-badge')).toBeNull();
    expect(render(null).querySelector('.provenance-badge')).toBeNull();
  });
});

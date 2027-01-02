import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { ThreadLineage } from '../../../../core/models/chat.model';
import { ThreadLineageComponent } from './thread-lineage.component';

describe('ThreadLineageComponent', () => {
  function render(parent: ThreadLineage['parent']): HTMLElement {
    TestBed.configureTestingModule({ imports: [ThreadLineageComponent], providers: [provideRouter([])] });
    const fixture = TestBed.createComponent(ThreadLineageComponent);
    fixture.componentRef.setInput('lineage', { parent, branches: [] });
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  it('links a fork to the thread it came from', () => {
    const el = render({ id: 'p1', name: 'Kyoto', deleted: false });
    expect(el.textContent?.replace(/\s+/g, ' ').trim()).toBe('From Kyoto');
    expect(el.querySelector('nav')?.getAttribute('aria-label')).toBe('Forked from');
    expect(el.querySelector('a')?.getAttribute('href')).toBe('/chat/p1');
    expect(el.querySelector('a')?.textContent?.trim()).toBe('Kyoto');
  });

  it('says so, without a link, when that thread was deleted', () => {
    const el = render({ id: 'p1', deleted: true });
    expect(el.textContent).toContain('a deleted thread');
    expect(el.querySelector('a')).toBeNull();
  });

  it('shows nothing on a thread that is not a fork', () => {
    expect(render(null).querySelector('nav')).toBeNull();
  });
});

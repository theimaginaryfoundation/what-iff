import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { ThreadLineage } from '../../thread-actions';
import { ThreadLineageComponent } from './thread-lineage.component';

describe('ThreadLineageComponent', () => {
  function render(parent: ThreadLineage['parent']): HTMLElement {
    TestBed.configureTestingModule({ imports: [ThreadLineageComponent], providers: [provideRouter([])] });
    const fixture = TestBed.createComponent(ThreadLineageComponent);
    fixture.componentRef.setInput('lineage', { parent });
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  it('links a branch to the thread it came from', () => {
    const el = render({ id: 'p1', name: 'Kyoto', deleted: false });
    expect(el.textContent).toContain('Branched from');
    expect(el.querySelector('a')?.getAttribute('href')).toBe('/chat/p1');
    expect(el.querySelector('a')?.textContent?.trim()).toBe('Kyoto');
  });

  it('says so, without a link, when that thread was deleted', () => {
    const el = render({ id: 'p1', name: '', deleted: true });
    expect(el.textContent).toContain('a deleted thread');
    expect(el.querySelector('a')).toBeNull();
  });

  it('shows nothing on a thread that is not a branch', () => {
    expect(render(null).querySelector('nav')).toBeNull();
  });
});

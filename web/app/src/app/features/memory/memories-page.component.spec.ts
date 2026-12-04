import { NO_ERRORS_SCHEMA, provideZonelessChangeDetection } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Params, Router } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { MemoriesPageComponent } from './memories-page.component';
import { MemoriesListTabComponent } from './memories-list-tab.component';
import { MemoryMergeHistoryPageComponent } from './memory-merge-history-page.component';
import { CompactionLogPageComponent } from './compaction-log-page.component';

describe('MemoriesPageComponent', () => {
  let queryParams: BehaviorSubject<Params>;
  let navigate: ReturnType<typeof vi.fn>;

  beforeEach(async () => {
    queryParams = new BehaviorSubject<Params>({});
    navigate = vi.fn().mockName('navigate').mockResolvedValue(true);
    await TestBed.configureTestingModule({
      imports: [MemoriesPageComponent],
      providers: [
        provideZonelessChangeDetection(),
        { provide: ActivatedRoute, useValue: { queryParams } },
        { provide: Router, useValue: { navigate } },
      ],
    })
      // Tabs load their own data; stub them out so this spec covers only the shell.
      .overrideComponent(MemoriesPageComponent, {
        remove: { imports: [MemoriesListTabComponent, MemoryMergeHistoryPageComponent, CompactionLogPageComponent] },
        add: { schemas: [NO_ERRORS_SCHEMA] },
      })
      .compileComponents();
  });

  it('creates with memories tab active by default', () => {
    const fixture = TestBed.createComponent(MemoriesPageComponent);
    expect(fixture.componentInstance).toBeTruthy();
    expect(fixture.componentInstance.activeTab()).toBe('memories');
  });

  it('switches to the Memories tab and drops the tab param when Add memory (?create=1) arrives', () => {
    queryParams.next({ tab: 'compaction-log' });
    const fixture = TestBed.createComponent(MemoriesPageComponent);
    fixture.detectChanges();
    expect(fixture.componentInstance.activeTab()).toBe('compaction-log');

    queryParams.next({ tab: 'compaction-log', create: '1' });
    expect(fixture.componentInstance.activeTab()).toBe('memories');
    expect(navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { tab: null }, queryParamsHandling: 'merge', replaceUrl: true }));
  });

  it('renders a help hint next to the page title', () => {
    const fixture = TestBed.createComponent(MemoriesPageComponent);
    fixture.detectChanges();
    const trigger = (fixture.nativeElement as HTMLElement).querySelector('h1 ui-help-hint button');
    expect(trigger?.getAttribute('aria-label')).toBe('What is memory?');
  });
});

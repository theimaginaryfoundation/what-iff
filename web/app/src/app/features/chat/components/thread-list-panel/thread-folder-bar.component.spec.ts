import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { ChatGroup } from '../../../../core/models/chat-group.model';
import { NewThreadDialogService } from '../../../../core/services/new-thread-dialog.service';
import { ThreadFoldersService } from '../../services/thread-folders.service';
import { ThreadFolderBarComponent } from './thread-folder-bar.component';

const GARDEN: ChatGroup = {
  id: 'garden',
  name: 'Garden',
  context_scope: 'account',
  thread_count: 3,
  archived_count: 1,
  hidden: false,
  created_at: '2026-04-01T00:00:00Z',
  updated_at: '2026-04-01T00:00:00Z',
};

describe('ThreadFolderBarComponent', () => {
  let fixture: ComponentFixture<ThreadFolderBarComponent>;
  const button = (name: string) => {
    const buttons = Array.from(fixture.nativeElement.querySelectorAll('button') as NodeListOf<HTMLButtonElement>);
    return buttons.find(item => (item.getAttribute('aria-label') ?? item.textContent?.trim()) === name)!;
  };

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [ThreadFolderBarComponent],
      providers: [provideZonelessChangeDetection(), provideHttpClient(), provideHttpClientTesting()],
    });
    fixture = TestBed.createComponent(ThreadFolderBarComponent);
    fixture.componentRef.setInput('folder', GARDEN);
    fixture.detectChanges();
  });

  it('starts a thread in the folder, renames it and asks to delete it', () => {
    const removed: ChatGroup[] = [];
    fixture.componentInstance.remove.subscribe(folder => removed.push(folder));

    button('New thread here').click();
    const dialog = TestBed.inject(NewThreadDialogService);
    expect(dialog.open()).toBe(true);
    expect(dialog.group()).toEqual(GARDEN);

    button('Rename folder Garden').click();
    expect(TestBed.inject(ThreadFoldersService).nameDialog()?.group).toEqual(GARDEN);

    button('Delete folder Garden').click();
    expect(removed).toEqual([GARDEN]);
  });

  it('explains a shared sandbox, and only that', () => {
    const text = () => fixture.nativeElement.textContent as string;
    expect(text()).not.toContain('sandboxed');

    fixture.componentRef.setInput('folder', { ...GARDEN, context_scope: 'sandbox' });
    fixture.detectChanges();
    expect(text()).toContain('Threads here are sandboxed, and those with the same personality share one scratchpad.');
    expect(fixture.nativeElement.querySelector('[role="group"]').getAttribute('aria-label')).toBe('Shared sandbox Garden');
    expect(button('Delete shared sandbox Garden')).toBeTruthy();
  });
});

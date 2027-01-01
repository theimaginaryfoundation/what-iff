import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideRouter } from '@angular/router';
import { of, Subject, throwError } from 'rxjs';

import { FileAttachment } from '../../../core/models/file-attachment.model';
import { ConfirmationService } from '../../../core/services/confirmation.service';
import { FileAttachmentService } from '../../../core/services/file-attachment.service';
import { PersonalityAttachmentsListComponent } from './personality-attachments-list.component';

function attachment(overrides: Partial<FileAttachment>): FileAttachment {
  return {
    id: 'a-1',
    user_id: 'u-1',
    name: 'lore.md',
    file_type: 'text/markdown',
    created_at: '2026-01-01T00:00:00Z',
    ...overrides,
  };
}

describe('PersonalityAttachmentsListComponent', () => {
  let fixture: ComponentFixture<PersonalityAttachmentsListComponent>;
  let listFileAttachments: ReturnType<typeof vi.fn>;
  let upload: ReturnType<typeof vi.fn>;

  beforeEach(async () => {
    listFileAttachments = vi
      .fn()
      .mockReturnValue(of({ results: [attachment({ id: 'doc-1', name: 'lore.md' })], total_count: 1, page: 1, page_size: 40 }));

    await TestBed.configureTestingModule({
      imports: [PersonalityAttachmentsListComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideRouter([]),
        {
          provide: FileAttachmentService,
          useValue: {
            listFileAttachments,
            uploadPersonalityFileAttachment: (upload = vi.fn()),
            deleteFileAttachment: vi.fn(),
          },
        },
        { provide: ConfirmationService, useValue: { confirm: async () => true, alert: async () => undefined } },
      ],
    }).compileComponents();

    fixture = TestBed.createComponent(PersonalityAttachmentsListComponent);
  });

  it('lists only reference docs, so a personality portrait (an image pinned to it) is not shown', async () => {
    fixture.componentRef.setInput('personalityId', 'p-1');
    fixture.detectChanges();
    await fixture.whenStable();

    // docs_only is the contract that keeps images (the uploaded portrait, expression images)
    // out of this list and out of its slot count; the backend applies it as "not image/*".
    expect(listFileAttachments).toHaveBeenCalledTimes(1);
    expect(listFileAttachments).toHaveBeenCalledWith(1, 40, { personality_id: 'p-1', docs_only: true });
    expect(fixture.nativeElement.textContent).toContain('lore.md');
    expect(fixture.componentInstance.remaining()).toBe(39);
  });

  it('links each doc to the gallery file viewer, so its contents can be read (#43)', async () => {
    fixture.componentRef.setInput('personalityId', 'p-1');
    fixture.detectChanges();
    await fixture.whenStable();

    const view = (fixture.nativeElement as HTMLElement).querySelector<HTMLAnchorElement>('a[aria-label="View lore.md"]');
    expect(view).not.toBeNull();
    expect(view!.getAttribute('href')).toBe('/gallery?file=doc-1');
  });

  async function choose(...files: File[]) {
    fixture.componentRef.setInput('personalityId', 'p-1');
    fixture.detectChanges();
    await fixture.whenStable();
    const input = (fixture.nativeElement as HTMLElement).querySelector<HTMLInputElement>('input[type="file"]')!;
    Object.defineProperty(input, 'files', { value: files, configurable: true });
    input.dispatchEvent(new Event('change'));
    await fixture.whenStable();
    fixture.detectChanges();
  }

  it.each(['a.jsonl', 'a.tsv', 'a.yaml', 'a.yml', 'a.jsx', 'a.tsx', 'a.mjs', 'a.mts', 'a.scss', 'a.sass', 'a.ipynb', 'a.md'])(
    'takes %s',
    async name => {
      upload.mockReturnValueOnce(of(attachment({ id: 'doc-2', name })));
      await choose(new File(['x'], name));
      expect(upload).toHaveBeenCalledTimes(1);
      expect(fixture.componentInstance.errorMessage()).toBeNull();
    },
  );

  it.each(['a.png', 'a.jpg', 'a.jpeg', 'a.gif', 'a.webp', 'a.zip', 'a.tar', 'a.tgz', 'a.csv', 'a.xml'])(
    'refuses %s, which is not reference reading',
    async name => {
      await choose(new File(['x'], name));
      expect(upload).not.toHaveBeenCalled();
      expect(fixture.componentInstance.errorMessage()).toContain('is not supported');
    },
  );

  it('takes diagrams, and says why one could not be added, with Retry and Discard', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // Other types are refused before anything is uploaded; the diagram types below are taken.
    await choose(new File(['x'], 'tool.exe'));
    expect(upload).not.toHaveBeenCalled();

    const reason = "Visio files are converted in the diagram editor, which this server doesn't have.";
    upload.mockReturnValueOnce(throwError(() => new Error(reason)));
    await choose(new File(['vsdx'], 'Network.vsdx'));
    const text = () => (fixture.nativeElement as HTMLElement).textContent ?? '';
    expect(text()).toContain(`Failed to upload "Network.vsdx": ${reason}`);
    expect(fixture.componentInstance.pending()).toMatchObject([{ isUploading: false, uploadError: reason }]);

    // Retry uploads it again; it is listed once that works.
    upload.mockReturnValueOnce(of(attachment({ id: 'doc-2', name: 'Network.drawio' })));
    const retry = [...(fixture.nativeElement as HTMLElement).querySelectorAll('button')].find(b => b.textContent?.trim() === 'Retry')!;
    retry.click();
    fixture.detectChanges();
    expect(upload).toHaveBeenCalledTimes(2);
    expect(fixture.componentInstance.pending()).toEqual([]);
    expect(text()).toContain('Network.drawio');

    // Discard drops a failed one.
    upload.mockReturnValueOnce(throwError(() => new Error('nope')));
    await choose(new File(['x'], 'Other.drawio'));
    (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('button[aria-label="Discard Other.drawio"]')!.click();
    fixture.detectChanges();
    expect(fixture.componentInstance.pending()).toEqual([]);
  });

  describe('uploading several files at once', () => {
    function pendingUpload() {
      const answer = new Subject<FileAttachment>();
      upload.mockReturnValueOnce(answer);
      return answer;
    }
    const rows = () => fixture.componentInstance.pending().map(p => p.file?.name);
    const names = () => fixture.componentInstance.attachments().map(a => a.name);

    it('clears each row as its own upload finishes, in any order', async () => {
      const [a, b, c] = [pendingUpload(), pendingUpload(), pendingUpload()];
      await choose(new File(['a'], 'a.md'), new File(['b'], 'b.md'), new File(['c'], 'c.md'));

      a.next(attachment({ id: 'a', name: 'a.md' }));
      expect(rows()).toEqual(['b.md', 'c.md']);
      c.next(attachment({ id: 'c', name: 'c.md' }));
      expect(rows()).toEqual(['b.md']);
      b.next(attachment({ id: 'b', name: 'b.md' }));
      expect(rows()).toEqual([]);
      expect(names()).toEqual(['lore.md', 'a.md', 'c.md', 'b.md']);
    });

    it('marks the file that failed, not a neighbour that moved into its place', async () => {
      vi.spyOn(console, 'error').mockImplementation(() => undefined);
      const [a, b] = [pendingUpload(), pendingUpload()];
      await choose(new File(['a'], 'a.md'), new File(['b'], 'b.md'));

      a.next(attachment({ id: 'a', name: 'a.md' }));
      b.error(new Error('too slow'));
      expect(fixture.componentInstance.pending()).toMatchObject([{ isUploading: false, uploadError: 'too slow' }]);
      expect(rows()).toEqual(['b.md']);
    });

    it('does not add an upload to another personality opened meanwhile', async () => {
      const a = pendingUpload();
      await choose(new File(['a'], 'a.md'));
      fixture.componentRef.setInput('personalityId', 'p-2');
      fixture.detectChanges();

      a.next(attachment({ id: 'a', name: 'a.md' }));
      expect(names()).toEqual(['lore.md']);
    });
  });
});

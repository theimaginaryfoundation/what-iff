import { HttpErrorResponse } from '@angular/common/http';
import { provideZonelessChangeDetection } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { of, throwError } from 'rxjs';

import { Ritual, RITUAL_FILE_MAX_BYTES, RITUAL_SKILL_FIELD_DEFAULTS, RitualFile } from '../../../core/models/ritual.model';
import { RitualService } from '../../../core/services/ritual.service';
import { RitualFilesPanelComponent } from './ritual-files-panel.component';

const skill: Ritual = {
  ...RITUAL_SKILL_FIELD_DEFAULTS,
  id: 'r-1',
  slug: 'pdf-forms',
  name: 'PDF forms',
  description: 'Fill in forms',
  content: 'Fill them in',
  hotkeys: '',
  personality_id: null,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
};
const bundled = (id: string, path: string) => ({ id, path, file_type: 'text/markdown' }) as RitualFile;

describe('RitualFilesPanelComponent', () => {
  let fixture: ComponentFixture<RitualFilesPanelComponent>;
  const service = { listSkillFiles: vi.fn(), uploadSkillFile: vi.fn(), deleteSkillFile: vi.fn(), importBundle: vi.fn() };

  beforeEach(async () => {
    vi.clearAllMocks();
    service.listSkillFiles.mockReturnValue(of([bundled('f-1', 'references/a.md')]));
    TestBed.configureTestingModule({
      imports: [RitualFilesPanelComponent],
      providers: [provideZonelessChangeDetection(), { provide: RitualService, useValue: service }],
    });
    fixture = TestBed.createComponent(RitualFilesPanelComponent);
    fixture.componentRef.setInput('ritual', skill);
    await settle();
  });

  const host = () => fixture.nativeElement as HTMLElement;
  const paths = () => [...host().querySelectorAll('.files-panel__path')].map(p => p.textContent);
  const alertText = () => host().querySelector('[role="alert"]')?.textContent;
  async function settle() {
    fixture.detectChanges();
    await new Promise(resolve => setTimeout(resolve)); // the panel's own promise chain
    fixture.detectChanges();
  }
  async function choose(label: string, file: File) {
    const input = host().querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)!;
    Object.defineProperty(input, 'files', { value: [file], configurable: true });
    input.dispatchEvent(new Event('change'));
    await settle();
  }

  it('files an added document under references/, in path order', async () => {
    service.uploadSkillFile.mockReturnValue(of(bundled('f-0', 'references/0.md')));
    const file = new File(['x'], '0.md');
    await choose('File to add to the bundle', file);
    expect(service.uploadSkillFile).toHaveBeenCalledWith('r-1', file, 'references/0.md');
    expect(paths()).toEqual(['references/0.md', 'references/a.md']);
  });

  it('refuses a file over the limit without uploading it', async () => {
    const file = new File(['x'], 'big.pdf');
    Object.defineProperty(file, 'size', { value: RITUAL_FILE_MAX_BYTES + 1 });
    await choose('File to add to the bundle', file);
    expect(service.uploadSkillFile).not.toHaveBeenCalled();
    expect(alertText()).toContain('big.pdf is larger than 10 MB.');
  });

  it('hands the replaced skill to the editor and lists the new files after a bundle import', async () => {
    const replaced = { ...skill, content: 'New instructions' };
    const imported = vi.fn();
    fixture.componentInstance.imported.subscribe(imported);
    service.importBundle.mockReturnValue(of({ ritual: replaced, warnings: ['Skipped .DS_Store.'], files_imported: 1 }));
    service.listSkillFiles.mockReturnValue(of([bundled('f-2', 'scripts/fill.py')]));

    await choose('Replace this skill from a SKILL.md bundle', new File(['zip'], 'pdf-forms.zip'));

    expect(service.importBundle).toHaveBeenCalledWith(expect.any(File), null, 'r-1');
    expect(imported).toHaveBeenCalledWith(replaced);
    expect(paths()).toEqual(['scripts/fill.py']);
    expect(host().querySelector('[role="status"]')?.textContent).toContain('Replaced from bundle: 1 file(s). Skipped .DS_Store.');
  });

  it('keeps the list and gives the reason when a file cannot be removed', async () => {
    service.deleteSkillFile.mockReturnValue(
      throwError(() => new HttpErrorResponse({ status: 409, error: { message: 'The file is in use' } })),
    );
    host().querySelector<HTMLButtonElement>('button[aria-label="Remove references/a.md"]')!.click();
    await settle();
    expect(alertText()).toContain('The file is in use');
    expect(paths()).toEqual(['references/a.md']);
  });
});

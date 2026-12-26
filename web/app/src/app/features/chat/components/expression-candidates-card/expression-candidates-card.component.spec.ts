import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideZonelessChangeDetection } from '@angular/core';
import { provideHttpClient, withXhr } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { Subject, of, throwError } from 'rxjs';

import { ExpressionCandidatesCardComponent } from './expression-candidates-card.component';
import { applyExpressions, cardSummary, parseGenerateExpressionsOutput } from './expression-candidates-card.helpers';
import { ImageGalleryService } from '../../../../core/services/image-gallery.service';
import { PersonalityMediaJobService } from '../../../../core/services/personality-media-job.service';
import { PersonalityService } from '../../../../core/services/personality.service';
import { Job } from '../../../../core/models/job.model';
import { PersonalityExpression } from '../../../../core/models/personality.model';
import { ToolCallView } from '../../../../core/models/toolcall.model';

const KEYS = ['smug', 'in-love', 'happy', 'content', 'sad', 'angry', 'surprised', 'confused', 'thinking'];
const img = (i: number) => `img-${i}`;

function readyOutput(overrides: Record<string, unknown> = {}): string {
  return JSON.stringify({
    status: 'ready',
    personality_id: 'p-1',
    personality_name: 'Vix',
    job_id: 'job-1',
    candidates: KEYS.map((k, i) => ({ candidate_id: img(i), expression: k, replaces_existing: k === 'happy' })),
    instruction: 'ask the user',
    ...overrides,
  });
}

function call(output: string): ToolCallView {
  return {
    id: 'tc-1',
    chat_message_id: 'm-1',
    tool_name: 'generate_expressions',
    tool_input: '{}',
    tool_output: output,
    tool_error: '',
    created_at: '',
    updated_at: '',
  };
}

const expr = (key: string, imageId: string): PersonalityExpression =>
  ({ id: key, expression_key: key, image_id: imageId, created_at: '', updated_at: '' }) as unknown as PersonalityExpression;

describe('expression candidates card helpers', () => {
  it('only takes ready or pending outputs that name a personality and a job', () => {
    expect(parseGenerateExpressionsOutput(readyOutput())?.candidates?.length).toBe(9);
    expect(parseGenerateExpressionsOutput(JSON.stringify({ status: 'pending', personality_id: 'p', job_id: 'j' }))?.status).toBe('pending');
    expect(parseGenerateExpressionsOutput(JSON.stringify({ status: 'refused', error: 'no credits' }))).toBeNull();
    expect(parseGenerateExpressionsOutput(JSON.stringify({ status: 'failed', personality_id: 'p', job_id: 'j' }))).toBeNull();
    expect(parseGenerateExpressionsOutput('{"status":"ready","candi')).toBeNull();
    expect(parseGenerateExpressionsOutput('')).toBeNull();
  });

  it('marks candidates kept wherever they were kept, and summarises', () => {
    const base = [
      { imageId: 'a', key: 'happy', replacesExisting: false, state: 'undecided' as const },
      { imageId: 'b', key: 'sad', replacesExisting: false, state: 'keep' as const },
      { imageId: 'c', key: 'smug', replacesExisting: false, state: 'gone' as const },
    ];
    const out = applyExpressions(base, [expr('joyful', 'a')]);
    expect(out[0]).toMatchObject({ state: 'kept', keptAs: 'joyful' });
    expect(out[1].state).toBe('keep');
    expect(cardSummary(out)).toBe('1 to decide · 1 kept · 1 discarded');
  });
});

describe('ExpressionCandidatesCardComponent', () => {
  let fixture: ComponentFixture<ExpressionCandidatesCardComponent>;
  let component: ExpressionCandidatesCardComponent;
  let poll$: Subject<Job>;
  let mediaJobs: { pollUntilTerminal: ReturnType<typeof vi.fn> };
  let gallery: { getImageUrl: ReturnType<typeof vi.fn>; deleteImage: ReturnType<typeof vi.fn>; getFileInfo: ReturnType<typeof vi.fn> };
  let personalities: { upsertExpression: ReturnType<typeof vi.fn>; listExpressions: ReturnType<typeof vi.fn> };
  let expressions: PersonalityExpression[];

  async function setup(output: string) {
    await TestBed.configureTestingModule({
      imports: [ExpressionCandidatesCardComponent],
      providers: [
        provideZonelessChangeDetection(),
        provideHttpClient(withXhr()),
        provideHttpClientTesting(),
        { provide: PersonalityMediaJobService, useValue: mediaJobs },
        { provide: ImageGalleryService, useValue: gallery },
        { provide: PersonalityService, useValue: personalities },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(ExpressionCandidatesCardComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput('toolCall', call(output));
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
  }

  beforeEach(() => {
    poll$ = new Subject<Job>();
    expressions = [];
    mediaJobs = { pollUntilTerminal: vi.fn().mockImplementation(() => poll$) };
    gallery = {
      getImageUrl: vi.fn().mockImplementation((id: string) => `/api/image-gallery/${id}?size=thumbnail`),
      deleteImage: vi.fn().mockReturnValue(of(undefined)),
      getFileInfo: vi.fn().mockImplementation((id: string) => (id === img(8) ? throwError(() => ({ status: 404 })) : of({ id }))),
    };
    personalities = {
      upsertExpression: vi.fn().mockImplementation((_p: string, key: string, req: { image_id: string }) => {
        expressions.push(expr(key, req.image_id));
        return of({ expression_key: key });
      }),
      listExpressions: vi.fn().mockImplementation(() => of([...expressions])),
    };
  });

  it('shows a ready run, with what was already kept or deleted', async () => {
    expressions = [expr('content', img(3))];
    await setup(readyOutput());
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.card__title')?.textContent).toContain('Expressions for Vix');
    expect(host.querySelectorAll('[data-testid="expression-candidate"]').length).toBe(9);
    const byKey = new Map(component.candidates().map(c => [c.key, c]));
    expect(byKey.get('content')?.state).toBe('kept');
    expect(byKey.get('thinking')?.state).toBe('gone');
    expect(byKey.get('smug')?.state).toBe('undecided');
    expect(host.textContent).not.toContain('extra'); // no padding cells to mark
    expect(host.querySelector('[data-testid="expression-candidates-save"]')).toBeNull();
  });

  it('keeps choices made while it was still checking the images', async () => {
    const checks = new Map(KEYS.map((_, i) => [img(i), new Subject<unknown>()]));
    gallery.getFileInfo.mockImplementation((id: string) => checks.get(id)!);
    await setup(readyOutput());
    component.choose(img(0), 'keep');
    component.choose(img(1), 'discard');
    checks.forEach((check, id) => {
      if (id === img(1)) check.error({ status: 404 });
      else check.next({ id });
      check.complete();
    });

    const stateOf = (i: number) => component.candidates().find(c => c.imageId === img(i))?.state;
    expect(stateOf(0)).toBe('keep');
    expect(stateOf(1)).toBe('gone');
    expect(stateOf(2)).toBe('undecided');
  });

  it('saves keepers through the expression upsert and deletes discards', async () => {
    await setup(readyOutput());
    component.choose(img(0), 'keep');
    component.choose(img(1), 'keep');
    component.choose(img(5), 'discard');
    fixture.detectChanges();
    expect(component.saveLabel()).toBe('Keep 2, discard 1');

    (fixture.nativeElement as HTMLElement).querySelector<HTMLElement>('[data-testid="expression-candidates-save"] button')?.click();
    component.save(); // guarded: a second call while saving does nothing
    await fixture.whenStable();

    expect(personalities.upsertExpression).toHaveBeenCalledTimes(2);
    expect(personalities.upsertExpression).toHaveBeenCalledWith('p-1', 'smug', { image_id: img(0) });
    expect(personalities.upsertExpression).toHaveBeenCalledWith('p-1', 'in-love', { image_id: img(1) });
    expect(gallery.deleteImage).toHaveBeenCalledWith(img(5));
    const byId = new Map(component.candidates().map(c => [c.imageId, c.state]));
    expect(byId.get(img(0))).toBe('kept');
    expect(byId.get(img(5))).toBe('gone');
    expect(component.pendingCount()).toBe(0);
  });

  it('keeps what went through when part of a save fails, and leaves the rest marked to retry', async () => {
    await setup(readyOutput());
    personalities.upsertExpression.mockImplementation((_p: string, key: string, req: { image_id: string }) => {
      if (key === 'in-love') return throwError(() => ({ status: 500 }));
      expressions.push(expr(key, req.image_id));
      return of({ expression_key: key });
    });
    gallery.deleteImage.mockImplementation((id: string) => (id === img(5) ? throwError(() => ({ status: 500 })) : of(undefined)));
    component.choose(img(0), 'keep');
    component.choose(img(1), 'keep');
    component.choose(img(5), 'discard');
    component.choose(img(6), 'discard');

    component.save();
    await fixture.whenStable();

    const byId = new Map(component.candidates().map(c => [c.imageId, c.state]));
    expect(byId.get(img(0))).toBe('kept');
    expect(byId.get(img(1))).toBe('keep');
    expect(byId.get(img(5))).toBe('discard');
    expect(byId.get(img(6))).toBe('gone');
    expect(component.error()).toBe("2 saved, but 2 couldn't be. They're still marked; save again to retry.");
    expect(component.saving()).toBe(false);
  });

  it("still shows what was saved when the expressions can't be re-read", async () => {
    await setup(readyOutput());
    personalities.listExpressions.mockReturnValue(throwError(() => ({ status: 500 })));
    component.choose(img(0), 'keep');
    component.save();
    await fixture.whenStable();
    expect(component.candidates()[0]).toMatchObject({ state: 'kept', keptAs: 'smug' });
    expect(component.error()).toBeNull();
  });

  it('toggling the same choice again undoes it', async () => {
    await setup(readyOutput());
    component.choose(img(0), 'keep');
    component.choose(img(0), 'keep');
    expect(component.candidates()[0].state).toBe('undecided');
  });

  it('polls a pending run and shows its requested candidates when it completes', async () => {
    await setup(JSON.stringify({ status: 'pending', personality_id: 'p-1', personality_name: 'Vix', job_id: 'job-9' }));
    expect(mediaJobs.pollUntilTerminal).toHaveBeenCalledWith('job-9');
    expect(component.generating()).toBe(true);

    poll$.next({
      id: 'job-9',
      user_id: 'u',
      job_type: 'expression_grid',
      reference: 'p-1',
      status: 'complete',
      created_at: '',
      updated_at: '',
      progress: JSON.stringify({
        mode: 'candidates',
        origin: 'agent',
        requested: 1,
        expressions: KEYS,
        candidates: KEYS.map((k, i) => ({ expression_key: k, image_id: img(i) })),
      }),
    });
    await fixture.whenStable();
    expect(component.generating()).toBe(false);
    // Only the expression the agent asked for is shown; the rest of the grid only padded it.
    expect(component.candidates().map(c => c.key)).toEqual(['smug']);
  });

  it('says when a pending run failed', async () => {
    await setup(JSON.stringify({ status: 'pending', personality_id: 'p-1', job_id: 'job-9' }));
    poll$.next({
      id: 'job-9',
      user_id: 'u',
      job_type: 'expression_grid',
      reference: 'p-1',
      status: 'failed',
      error: 'grid failed',
      created_at: '',
      updated_at: '',
    });
    fixture.detectChanges();
    expect(component.error()).toBe('grid failed');
    expect(component.candidates().length).toBe(0);
  });

  it('renders nothing for a refused call', async () => {
    await setup(JSON.stringify({ status: 'refused', error: 'not enough credits' }));
    expect((fixture.nativeElement as HTMLElement).querySelector('[data-testid="expression-candidates-card"]')).toBeNull();
    expect(personalities.listExpressions).not.toHaveBeenCalled();
  });
});

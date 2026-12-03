import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { CompileError } from './compile';
import { CompileInterrupted, FromCompileWorker, ToCompileWorker, WorkerCompiler } from './compiler';

/** A worker that records what it is sent; `reply` answers as the compile worker would. */
class FakeWorker {
  sent: ToCompileWorker[] = [];
  terminated = false;
  onmessage: ((event: MessageEvent<FromCompileWorker>) => void) | null = null;
  onerror: (() => void) | null = null;
  postMessage(message: ToCompileWorker): void {
    this.sent.push(message);
  }
  terminate(): void {
    this.terminated = true;
  }
  reply(message: FromCompileWorker): void {
    this.onmessage?.({ data: message } as MessageEvent<FromCompileWorker>);
  }
}

describe('WorkerCompiler', () => {
  afterEach(() => vi.useRealTimers());

  const setup = (timeoutMs = 1000) => {
    const workers: FakeWorker[] = [];
    const compiler = new WorkerCompiler(
      'https://app.test/assets/esbuild/',
      () => {
        const w = new FakeWorker();
        workers.push(w);
        return w as unknown as Worker;
      },
      timeoutMs,
    );
    return { compiler, workers };
  };

  it('compiles in its worker, answering the stylesheet’s reads of project files', async () => {
    const { compiler, workers } = setup();
    const read = vi.fn(async (path: string) => (path === '_vars.scss' ? '$c: red;' : null));
    const css = compiler.style("@use 'vars';", 'app.scss', 'scss', read);
    const worker = workers[0]!;
    const job = worker.sent[0] as Extract<ToCompileWorker, { type: 'compile' }>;
    expect(job).toMatchObject({ type: 'compile', op: 'style', path: 'app.scss' });
    worker.reply({ type: 'read', id: job.id, readId: 7, path: '_vars.scss' });
    await vi.waitFor(() => expect(worker.sent.at(-1)).toEqual({ type: 'read-result', readId: 7, text: '$c: red;' }));
    worker.reply({ type: 'done', id: job.id, text: 'h1{color:red}' });
    await expect(css).resolves.toBe('h1{color:red}');

    const js = compiler.script('let a: number', 'a.ts', 'ts', { jsxImportSource: 'react' });
    const script = worker.sent.at(-1) as Extract<ToCompileWorker, { type: 'compile'; op: 'script' }>;
    expect(script.options.wasmBase).toBe('https://app.test/assets/esbuild/');
    worker.reply({ type: 'failed', id: script.id, message: 'a.ts:1:5: Expected ";"', compileError: true });
    await expect(js).rejects.toBeInstanceOf(CompileError);
  });

  const settled = (p: Promise<string>) =>
    p.then(
      () => new Error('compiled'),
      (e: Error) => e,
    );

  it('stops a worker whose file compiles too long: that file fails, the others are only interrupted', async () => {
    vi.useFakeTimers();
    const { compiler, workers } = setup(1000);
    const endless = settled(compiler.style('@while true {}', 'loop.scss', 'scss', async () => null));
    const other = settled(compiler.script('let a = 1', 'App.tsx', 'tsx', { jsxImportSource: 'react' }));
    const [loop] = workers[0]!.sent as Extract<ToCompileWorker, { type: 'compile' }>[];
    // The worker works on one file at a time: App.tsx waits behind loop.scss.
    workers[0]!.reply({ type: 'started', id: loop!.id });
    vi.advanceTimersByTime(1000);
    const error = await endless;
    expect(error).toBeInstanceOf(CompileError);
    expect(error.message).toContain('loop.scss: compiling took longer than 1 s');
    const interrupted = await other;
    expect(interrupted).toBeInstanceOf(CompileInterrupted);
    expect(interrupted).not.toBeInstanceOf(CompileError);
    expect(interrupted.message).toBe('App.tsx: another file stopped the compiler; reload to try again');
    expect(workers[0]!.terminated).toBe(true);

    void compiler.script('', 'b.ts', 'ts', { jsxImportSource: 'react' });
    expect(workers).toHaveLength(2);
  });

  it("doesn't count the wait before the worker starts a file, or while it waits for an import", async () => {
    vi.useFakeTimers();
    const { compiler, workers } = setup(1000);
    let answerRead: (text: string | null) => void = () => undefined;
    const css = compiler.style("@use 'vars';", 'app.scss', 'scss', () => new Promise(resolve => (answerRead = resolve)));
    const job = workers[0]!.sent[0] as Extract<ToCompileWorker, { type: 'compile' }>;
    vi.advanceTimersByTime(5000); // the compiler downloading, files ahead of it
    workers[0]!.reply({ type: 'started', id: job.id });
    vi.advanceTimersByTime(600);
    workers[0]!.reply({ type: 'read', id: job.id, readId: 1, path: '_vars.scss' });
    vi.advanceTimersByTime(5000); // the app finding the import
    answerRead('$c: red;');
    await vi.advanceTimersByTimeAsync(300);
    workers[0]!.reply({ type: 'done', id: job.id, text: 'h1{color:red}' });
    await expect(css).resolves.toBe('h1{color:red}');
    expect(workers[0]!.terminated).toBe(false);
  });

  it('keeps waiting for a file queued behind others while the worker gets through them', async () => {
    vi.useFakeTimers();
    const workers: FakeWorker[] = [];
    const compiler = new WorkerCompiler('w/', () => (workers.push(new FakeWorker()), workers.at(-1) as unknown as Worker), 1000, 3000);
    const files = ['a.ts', 'b.ts', 'c.ts', 'd.ts'].map(path => compiler.script('', path, 'ts', { jsxImportSource: 'react' }));
    const jobs = workers[0]!.sent as Extract<ToCompileWorker, { type: 'compile' }>[];
    // Each file takes most of its time; the last one starts long after the start wait would end.
    for (const job of jobs) {
      vi.advanceTimersByTime(900);
      workers[0]!.reply({ type: 'started', id: job.id });
      vi.advanceTimersByTime(900);
      workers[0]!.reply({ type: 'done', id: job.id, text: job.path });
    }
    await expect(Promise.all(files)).resolves.toEqual(['a.ts', 'b.ts', 'c.ts', 'd.ts']);
    expect(workers[0]!.terminated).toBe(false);
  });

  it('stops a worker that never starts a file, as interrupted', async () => {
    vi.useFakeTimers();
    const workers: FakeWorker[] = [];
    const compiler = new WorkerCompiler('w/', () => (workers.push(new FakeWorker()), workers.at(-1) as unknown as Worker), 1000, 3000);
    const stuck = settled(compiler.script('', 'a.ts', 'ts', { jsxImportSource: 'react' }));
    vi.advanceTimersByTime(3000);
    expect(await stuck).toBeInstanceOf(CompileInterrupted);
  });
});

describe('the esbuild WebAssembly asset', () => {
  it('is served from the folder of the installed version, which esbuild asks for', () => {
    // The test runner runs in web/app; __dirname is wherever it bundled the spec.
    const app = process.cwd();
    const version = JSON.parse(readFileSync(resolve(app, 'node_modules/esbuild-wasm/package.json'), 'utf8')).version as string;
    const outputs = [...readFileSync(resolve(app, 'angular.json'), 'utf8').matchAll(/"output": "assets\/esbuild\/([^"]*)"/g)].map(
      m => m[1],
    );
    expect(outputs.length).toBeGreaterThan(0);
    for (const output of outputs) expect(output).toBe(version);
  });
});

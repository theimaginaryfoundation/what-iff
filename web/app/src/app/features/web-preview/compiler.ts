import { CompileError, compileScript, compileStyle, warmUpEsbuild } from './compile';

/** How long one file may take to compile before its compiler is stopped. */
export const COMPILE_TIMEOUT_MS = 30_000;
/**
 * How long a file may wait for the worker to start it (the compiler's first download, or files
 * ahead of it that make no progress) before the worker is stopped. Waiting is not the file's
 * fault, so what it was compiling is not kept as failed.
 */
export const COMPILE_START_TIMEOUT_MS = 120_000;

/**
 * A file the compiler stopped before it finished, for something other than the file: another
 * file ran too long, the worker crashed, or it never started. Not the file's own error, so not kept.
 */
export class CompileInterrupted extends Error {}

/** What a project's TypeScript, JSX and SCSS are compiled with (ADR 0x050 §4). */
export interface Compiler {
  script(
    source: string,
    path: string,
    loader: 'ts' | 'tsx' | 'jsx',
    options: { jsxImportSource: string; sourceRanges?: { fileId: string; runtime: string } },
  ): Promise<string>;
  /** `read` is a project file's text, or null when there is none (a stylesheet's imports). */
  style(source: string, path: string, syntax: 'scss' | 'indented', read: (path: string) => Promise<string | null>): Promise<string>;
  /** Starts loading esbuild, for a page about to ask for TypeScript or JSX. */
  warmUp(): void;
}

/** Compiles on the calling thread: for tests, and a browser without workers. */
export function inlineCompiler(wasmBase: string): Compiler {
  return {
    script: (source, path, loader, options) => compileScript(source, path, loader, { ...options, wasmBase }),
    style: (source, path, syntax, read) => compileStyle(source, path, syntax, read),
    warmUp: () => void warmUpEsbuild(wasmBase),
  };
}

/** What the app tells the compile worker. */
export type ToCompileWorker =
  | {
      type: 'compile';
      id: number;
      op: 'script';
      source: string;
      path: string;
      loader: 'ts' | 'tsx' | 'jsx';
      options: { wasmBase: string; jsxImportSource: string; sourceRanges?: { fileId: string; runtime: string } };
    }
  | { type: 'compile'; id: number; op: 'style'; source: string; path: string; syntax: 'scss' | 'indented' }
  | { type: 'warm'; wasmBase: string }
  | { type: 'read-result'; readId: number; text: string | null };

/** What the compile worker tells the app. */
export type FromCompileWorker =
  | { type: 'started'; id: number }
  | { type: 'done'; id: number; text: string }
  | { type: 'failed'; id: number; message: string; compileError: boolean }
  | { type: 'read'; id: number; readId: number; path: string };

interface Pending {
  path: string;
  resolve: (text: string) => void;
  reject: (error: Error) => void;
  read?: (path: string) => Promise<string | null>;
  timer: ReturnType<typeof setTimeout> | null;
  /** Compile time left (timeoutMs to begin with); counted only while the worker works on it. */
  left: number;
  /** When its clock last started; 0 while it isn't running. */
  since: number;
  /** Whether the worker has started it (its clock counts from then). */
  started: boolean;
}

/**
 * Compiles in a worker of the app's own (`compile.worker.ts`), off the thread the app runs on: a
 * stylesheet with an endless `@while`, or a huge file, would otherwise freeze the app. A file that
 * compiles for longer than COMPILE_TIMEOUT_MS stops the worker, and the next file starts a new one.
 * Its clock runs only while the worker works on it: from when the worker says it started (the
 * compiler loaded, so its first download doesn't count), and not while it waits for a file it
 * imports. The worker works on one file at a time, so only one clock runs at once and the file that
 * ran too long is the one that fails with a CompileError; the others the worker held fail
 * CompileInterrupted.
 */
export class WorkerCompiler implements Compiler {
  private worker: Worker | null = null;
  private readonly pending = new Map<number, Pending>();
  private nextId = 1;

  constructor(
    private readonly wasmBase: string,
    private readonly createWorker: () => Worker = () => new Worker(new URL('./compile.worker', import.meta.url), { type: 'module' }),
    private readonly timeoutMs = COMPILE_TIMEOUT_MS,
    private readonly startTimeoutMs = COMPILE_START_TIMEOUT_MS,
  ) {}

  script(
    source: string,
    path: string,
    loader: 'ts' | 'tsx' | 'jsx',
    options: { jsxImportSource: string; sourceRanges?: { fileId: string; runtime: string } },
  ): Promise<string> {
    return this.send(path, id => ({
      type: 'compile',
      id,
      op: 'script',
      source,
      path,
      loader,
      options: { ...options, wasmBase: this.wasmBase },
    }));
  }

  style(source: string, path: string, syntax: 'scss' | 'indented', read: (path: string) => Promise<string | null>): Promise<string> {
    return this.send(path, id => ({ type: 'compile', id, op: 'style', source, path, syntax }), read);
  }

  warmUp(): void {
    this.ensureWorker().postMessage({ type: 'warm', wasmBase: this.wasmBase } satisfies ToCompileWorker);
  }

  private send(path: string, message: (id: number) => ToCompileWorker, read?: (path: string) => Promise<string | null>): Promise<string> {
    const id = this.nextId++;
    const worker = this.ensureWorker();
    return new Promise<string>((resolve, reject) => {
      const pending: Pending = { path, resolve, reject, read, timer: null, left: this.timeoutMs, since: 0, started: false };
      this.waitForStart(pending);
      this.pending.set(id, pending);
      worker.postMessage(message(id));
    });
  }

  /**
   * (Re)starts the clock on a file's wait for the worker to start it. The worker compiles one file at
   * a time, so each word from it about another file restarts the wait of those queued behind.
   */
  private waitForStart(pending: Pending): void {
    if (pending.timer) clearTimeout(pending.timer);
    pending.timer = setTimeout(
      () => this.stop(`${pending.path}: the compiler didn't start in time; reload to try again`),
      this.startTimeoutMs,
    );
  }

  /** Starts (or resumes) a file's compile clock. */
  private run(id: number, pending: Pending): void {
    if (pending.timer) clearTimeout(pending.timer);
    pending.started = true;
    pending.since = Date.now();
    pending.timer = setTimeout(
      () => this.stop(`${pending.path}: compiling took longer than ${this.timeoutMs / 1000} s and was stopped (an endless loop?)`, id),
      Math.max(0, pending.left),
    );
  }

  /** Pauses a file's clock while it waits on the app (a file it imports). */
  private pause(pending: Pending): void {
    if (!pending.started || !pending.timer) return;
    clearTimeout(pending.timer);
    pending.timer = null;
    pending.left -= Date.now() - pending.since;
    pending.since = 0;
  }

  private ensureWorker(): Worker {
    if (this.worker) return this.worker;
    const worker = this.createWorker();
    worker.onmessage = (event: MessageEvent<FromCompileWorker>) => this.onMessage(worker, event.data);
    worker.onerror = () => this.stop('The compiler stopped unexpectedly.');
    this.worker = worker;
    return worker;
  }

  private onMessage(worker: Worker, data: FromCompileWorker): void {
    const pending = this.pending.get(data.id);
    if (!pending || worker !== this.worker) return;
    for (const [id, waiting] of this.pending) if (id !== data.id && !waiting.started) this.waitForStart(waiting);
    if (data.type === 'started') {
      this.run(data.id, pending);
      return;
    }
    if (data.type === 'read') {
      this.pause(pending);
      const answer = (text: string | null) => {
        if (pending.started && this.pending.get(data.id) === pending && this.worker === worker) this.run(data.id, pending);
        worker.postMessage({ type: 'read-result', readId: data.readId, text } satisfies ToCompileWorker);
      };
      (pending.read ?? (async () => null))(data.path).then(answer, () => answer(null));
      return;
    }
    this.pending.delete(data.id);
    if (pending.timer) clearTimeout(pending.timer);
    if (data.type === 'done') pending.resolve(data.text);
    else pending.reject(data.compileError ? new CompileError(data.message) : new Error(data.message));
  }

  /**
   * Stops the worker and fails what it was compiling; the next file starts a new one. `culprit`,
   * the file that ran too long, fails with the CompileError; the rest were only in the way.
   */
  private stop(message: string, culprit?: number): void {
    this.worker?.terminate();
    this.worker = null;
    for (const [id, pending] of this.pending) {
      if (pending.timer) clearTimeout(pending.timer);
      if (id === culprit) {
        pending.reject(new CompileError(message));
      } else {
        const why = culprit === undefined ? message : 'another file stopped the compiler; reload to try again';
        pending.reject(new CompileInterrupted(why.startsWith(pending.path) ? why : `${pending.path}: ${why}`));
      }
    }
    this.pending.clear();
  }
}

const shared = new Map<string, Compiler>();

/** The compiler a project uses: one worker for the app, or the calling thread where there are no workers. */
export function compilerFor(wasmBase: string): Compiler {
  let compiler = shared.get(wasmBase);
  if (!compiler) {
    compiler = typeof Worker === 'undefined' ? inlineCompiler(wasmBase) : new WorkerCompiler(wasmBase);
    shared.set(wasmBase, compiler);
  }
  return compiler;
}

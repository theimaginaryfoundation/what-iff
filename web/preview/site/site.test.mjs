// Tests for the preview site's service worker and host page (ADR 0x050 §3), run with
// `make preview-site-test` (node --test, forced to exit: the scripts never close their ports). Each script runs in a vm context with stand-ins for the browser
// globals it uses; Response, Headers, URL and MessageChannel are Node's own.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';

const here = new URL('.', import.meta.url);

/** A MessageChannel whose ports don't keep Node running: the scripts never close theirs. */
class Channel extends MessageChannel {
  constructor() {
    super();
    this.port1.unref();
    this.port2.unref();
  }
}
const SCOPE = 'https://preview.example.test/';
const TOKEN = 'abcdefghijklmnop0123';

/**
 * Loads sw.js. `app(message)` answers what the host page would; `policy` is the site's header
 * (null makes reading it fail). Returns fetch(path, init) giving the worker's Response.
 */
function worker({ app, policy = "default-src 'self'; frame-ancestors https://app.example.test", hostOpen = true } = {}) {
  const listeners = {};
  const hostClient = {
    url: `${SCOPE}index.html?t=${TOKEN}`,
    postMessage(message, [port]) {
      Promise.resolve(app(message)).then(reply => port.postMessage(reply));
    },
  };
  const self = {
    registration: { scope: SCOPE },
    location: new URL(SCOPE),
    addEventListener: (type, fn) => (listeners[type] = fn),
    skipWaiting: () => undefined,
    clients: { claim: async () => undefined, matchAll: async () => (hostOpen ? [hostClient] : []) },
  };
  const context = vm.createContext({
    self,
    URL,
    Response,
    ArrayBuffer,
    MessageChannel: Channel,
    setTimeout: (fn, ms) => {
      const t = setTimeout(fn, ms);
      t.unref();
      return t;
    },
    clearTimeout,
    console,
    fetch: async () => {
      if (policy === null) throw new Error('offline');
      return new Response(null, { status: 200, headers: policy ? { 'Content-Security-Policy': policy } : {} });
    },
  });
  vm.runInContext(readFileSync(new URL('sw.js', here), 'utf8'), context);
  return async (path, { method = 'GET', range } = {}) => {
    let answered = null;
    const request = { url: `${SCOPE}p/${TOKEN}/${path}`, method, destination: 'document', headers: new Headers(range ? { Range: range } : {}) };
    listeners.fetch({ request, respondWith: r => (answered = r) });
    return answered === null ? null : await answered;
  };
}

const file = (text, contentType = 'text/html') => ({ status: 200, contentType, body: new TextEncoder().encode(text).buffer });

test('the worker refuses a path out of the project, a ".." hidden behind %2F included', async () => {
  const asked = [];
  const get = worker({ app: m => (asked.push(m.path), file('x')) });
  // A literal ".." is resolved away before the worker sees the request: it is no longer under the
  // key, so the worker leaves it to the network (the site's own 404), never asking the app.
  assert.equal(await get('../secret.txt'), null);
  assert.equal((await get('a%2F..%2F..%2Fsecret.txt')).status, 400);
  assert.equal((await get('docs/%E2%9C%93.html')).status, 200);
  assert.deepEqual(asked, ['docs/✓.html']);
});

test('the worker serves a folder as its index.html', async () => {
  const asked = [];
  const get = worker({ app: m => (asked.push(m.path), file('x')) });
  await get('');
  await get('docs/');
  assert.deepEqual(asked, ['index.html', 'docs/index.html']);
});

test("the worker carries the site's policy, with 'self' among the frame ancestors", async () => {
  const response = await worker({ app: () => file('<p>hi</p>') })('index.html');
  assert.equal(response.status, 200);
  assert.equal(response.headers.get('Content-Security-Policy'), "default-src 'self'; frame-ancestors 'self' https://app.example.test");
  assert.equal(response.headers.get('Cache-Control'), 'no-store');
});

test('the worker serves no page when it cannot read the policy, and none where the site has none', async () => {
  assert.equal((await worker({ app: () => file('x'), policy: null })('index.html')).status, 503);
  const open = await worker({ app: () => file('x'), policy: '' })('index.html');
  assert.equal(open.status, 200);
  assert.equal(open.headers.get('Content-Security-Policy'), null);
});

test('the worker answers one range of a file, and refuses one past its end', async () => {
  const get = worker({ app: () => file('0123456789', 'video/mp4') });
  const part = await get('clip.mp4', { range: 'bytes=2-5' });
  assert.equal(part.status, 206);
  assert.equal(part.headers.get('Content-Range'), 'bytes 2-5/10');
  assert.equal(await part.text(), '2345');
  const tail = await get('clip.mp4', { range: 'bytes=-3' });
  assert.equal(await tail.text(), '789');
  assert.equal((await get('clip.mp4', { range: 'bytes=20-' })).status, 416);
});

test("the worker says so when the preview has closed or the app doesn't say what's there", async () => {
  assert.equal((await worker({ app: () => file('x'), hostOpen: false })('index.html')).status, 410);
  const missing = await worker({ app: () => ({ status: 404, message: 'x.css is not in this project.' }) })('x.css');
  assert.equal(missing.status, 404);
  assert.equal(await missing.text(), 'x.css is not in this project.');
  assert.equal((await worker({ app: () => file('x') })('index.html', { method: 'POST' })).status, 405);
});

/** Loads host.js with a key and allowed origins; returns what it shows and its listeners. */
function host({ token = TOKEN, allowed = ['https://app.example.test'] } = {}) {
  const status = { textContent: '', hidden: true };
  const frame = { contentWindow: {}, src: '', addEventListener: () => undefined };
  const windowListeners = {};
  const parent = { posted: [], postMessage: (m, o) => parent.posted.push([m, o]) };
  const serviceWorker = {
    onmessage: null,
    register: async () => undefined,
    ready: Promise.resolve(),
  };
  const window = {
    WHATIFF_PREVIEW_HOST_ORIGINS: allowed,
    parent,
    addEventListener: (type, fn) => (windowListeners[type] = fn),
  };
  const context = vm.createContext({
    window,
    self: {},
    location: new URL(`${SCOPE}index.html?t=${token}`),
    URLSearchParams,
    URL,
    navigator: { serviceWorker },
    document: { getElementById: id => (id === 'page' ? frame : status) },
    localStorage: { clear: () => undefined },
    sessionStorage: { clear: () => undefined },
    setTimeout: (fn, ms) => {
      const t = setTimeout(fn, ms);
      t.unref();
      return t;
    },
    clearTimeout,
  });
  vm.runInContext(readFileSync(new URL('host.js', here), 'utf8'), context);
  return { status, frame, parent, serviceWorker, message: event => windowListeners.message?.(event) };
}

test('the host page refuses to start without a well-formed key', () => {
  for (const bad of ['', 'short', 'has spaces in it at all', 'x'.repeat(65), 'semi;colon-0123456789']) {
    assert.equal(host({ token: bad }).status.textContent, 'This preview was opened without its key.', bad);
  }
  assert.equal(host().status.textContent, '');
});

test('the host page takes the app only from its parent, on an allowed origin, and relays the worker through it', async () => {
  const page = host();
  await new Promise(resolve => setTimeout(resolve));
  const app = new Channel();
  const init = { type: 'whatiff-preview-init', entry: 'index.html' };
  page.message({ source: {}, origin: 'https://app.example.test', data: init, ports: [app.port2] });
  page.message({ source: page.parent, origin: 'https://evil.example.test', data: init, ports: [app.port2] });
  assert.equal(page.frame.src, '', 'not started by a stranger');

  page.message({ source: page.parent, origin: 'https://app.example.test', data: init, ports: [app.port2] });
  assert.equal(page.frame.src, `p/${TOKEN}/index.html`);

  // A request from the worker reaches the app, and its answer goes back.
  const asked = new Promise(resolve => (app.port1.onmessage = event => resolve(event.data)));
  const reply = new Channel();
  const answered = new Promise(resolve => (reply.port1.onmessage = event => resolve(event.data)));
  page.serviceWorker.onmessage({ data: { type: 'whatiff-preview-get', token: TOKEN, path: 'a.css', destination: 'style' }, ports: [reply.port2] });
  const get = await asked;
  assert.deepEqual({ type: get.type, path: get.path, destination: get.destination }, { type: 'get', path: 'a.css', destination: 'style' });
  app.port1.postMessage({ type: 'file', id: get.id, status: 404, message: 'gone' });
  assert.deepEqual(await answered, { status: 404, contentType: undefined, body: null, message: 'gone', location: undefined });
  app.port1.close();
  reply.port1.close();
});

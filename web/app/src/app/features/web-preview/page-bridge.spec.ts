import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';

import { PAGE_BRIDGE_SCRIPT, PageBridgeEvent, pageBridgeScript, readBridgeEvent } from './page-bridge';

/**
 * The bridge script run in this test's document, as in a page: it talks to `window.parent`, which
 * is this window here, so what it posts arrives as messages to it, and what the app sends is a
 * message from it.
 */
describe('the page bridge script', () => {
  const posted: PageBridgeEvent[] = [];
  const onMessage = (event: MessageEvent) => {
    const data = event.data as { wiBridge?: unknown } | null;
    const e = data?.wiBridge ? readBridgeEvent(data.wiBridge) : null;
    if (e) posted.push(e);
  };
  const app = (message: unknown) => window.dispatchEvent(new MessageEvent('message', { data: { wiApp: message }, source: window }));
  const frame = () => new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 0)));

  beforeAll(() => {
    window.addEventListener('message', onMessage);
    document.body.innerHTML = `
      <ul id="list">
        <li data-wi-src="f:10-14">One</li>
        <li data-wi-src="f:10-14">Two</li>
        <li data-wi-src="f:10-14">Three</li>
      </ul>
      <h1 id="title" data-wi-src="f:0-15">Hello</h1>
      <button id="menu">Menu</button>`;
    new Function(pageBridgeScript('testkey'))();
  });
  afterAll(async () => {
    // No marks left to follow the document as the environment tears it down.
    app({ type: 'marks', marks: [] });
    await frame();
    window.removeEventListener('message', onMessage);
  });

  it('says it is ready, where (null for a page shown on its own), and with the key it was built with', async () => {
    await vi.waitFor(() => expect(posted.find(e => e.type === 'ready')).toEqual({ type: 'ready', path: null, key: 'testkey' }));
  });

  it('empties its script element, so the page cannot read the key from it', () => {
    const script = document.createElement('script');
    script.textContent = pageBridgeScript('secretkey');
    Object.defineProperty(document, 'currentScript', { configurable: true, get: () => script });
    try {
      new Function(script.textContent)();
    } finally {
      delete (document as unknown as { currentScript?: unknown }).currentScript;
    }
    expect(script.textContent).toBe('');
  });

  it('builds a keyed script that starts as the plain one, and takes only a letters-and-digits key', () => {
    expect(pageBridgeScript('abc123').slice(0, 40)).toBe(PAGE_BRIDGE_SCRIPT.slice(0, 40));
    expect(pageBridgeScript('')).toBe(PAGE_BRIDGE_SCRIPT);
    expect(() => pageBridgeScript("a';alert(1)//")).toThrow();
  });

  it('marks, among elements that share a source range (the rows of one tag), the one the thread is on', async () => {
    app({
      type: 'marks',
      marks: [{ id: 't2', state: 'open', src: 'f:10-14', selector: '#list > li:nth-of-type(2)', fingerprint: { tag: 'li', text: 'Two' } }],
    });
    await frame();
    const items = document.querySelectorAll('li');
    posted.length = 0;
    items[0]!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
    items[1]!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
    await frame();
    expect(posted).toEqual([{ type: 'menu', id: 't2', x: 0, y: 0 }]);
  });

  it('keeps a thread on an element its id names, though the text it was on has changed', async () => {
    app({ type: 'marks', marks: [{ id: 'h', state: 'open', selector: '#title', fingerprint: { tag: 'h1', text: 'Goodbye' } }] });
    await frame();
    posted.length = 0;
    document.getElementById('title')!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
    await frame();
    expect(posted).toEqual([{ type: 'menu', id: 'h', x: 0, y: 0 }]);
  });

  it('picks an element without the page’s own handlers seeing the press, and restores the cursor', async () => {
    document.documentElement.style.cursor = 'help';
    const pagePress = vi.fn();
    const button = document.getElementById('menu')!;
    button.addEventListener('mousedown', pagePress);
    button.addEventListener('pointerdown', pagePress);
    app({ type: 'pick' });
    expect(document.documentElement.style.cursor).toBe('crosshair');
    posted.length = 0;
    button.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true, cancelable: true }));
    button.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
    button.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    expect(pagePress).not.toHaveBeenCalled();
    await frame();
    expect(posted).toEqual([
      {
        type: 'picked',
        selector: '#menu',
        fingerprint: { tag: 'button', text: 'Menu', attrs: { id: 'menu' } },
        src: null,
        created: null,
        label: 'button#menu “Menu”',
      },
    ]);
    expect(document.documentElement.style.cursor).toBe('help');
  });

  it('names an element by a short stable attribute, never by a long one the server would drop', async () => {
    const long = 'A label that runs on '.repeat(20);
    document.body.insertAdjacentHTML('beforeend', `<a aria-label="${long}" class="cta">Go</a><a aria-label="Close">x</a>`);
    for (const [el, want] of [
      [document.querySelector('a.cta')!, 'a.cta'],
      [document.querySelector('a[aria-label="Close"]')!, 'a[aria-label="Close"]'],
    ] as const) {
      app({ type: 'pick' });
      posted.length = 0;
      el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
      await frame();
      expect(posted[0]).toMatchObject({ type: 'picked', selector: want });
    }
  });

  it('records where a script made elements only for what it inserted, not their neighbours', async () => {
    const list = document.getElementById('list')!;
    list.insertAdjacentHTML('beforeend', '<li id="added">Four</li>');
    app({ type: 'pick' });
    posted.length = 0;
    document.getElementById('added')!.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    await frame();
    // A page on its own has no project scripts to name: no call site, but the element is picked.
    expect(posted[0]).toMatchObject({ type: 'picked', selector: '#added', created: null });
  });

  describe('where a library’s factory was called (factory-sites.ts)', () => {
    const site = () =>
      (window as unknown as { __whatiffSite: { props(p: object, e: unknown): void; element(el: Element, p: object): void } }).__whatiffSite;
    /** An error whose stack is a call from our wrapper, made at `file`:line:column. */
    const callFrom = (file: string, line: number, column: number) => ({
      stack: `Error\n    at h (${location.origin}/__whatiff/factory/preact/x.js:3:9)\n    at App (${location.origin}/${file}:${line}:${column})`,
    });
    const pickOn = async (el: Element) => {
      app({ type: 'pick' });
      posted.length = 0;
      el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
      await frame();
      return posted[0] as Extract<PageBridgeEvent, { type: 'picked' }>;
    };
    const mount = (html: string) => {
      const host = document.createElement('section');
      host.innerHTML = html;
      document.body.append(host);
      return host;
    };

    it('gives an element Preact made the place of the h() call it was made from, past our wrapper', async () => {
      const host = mount('<article><p>Body</p></article>');
      const props = {};
      site().props(props, callFrom('app.js', 12, 113));
      site().element(host.querySelector('article')!, props);
      expect((await pickOn(host.querySelector('article')!)).created).toEqual({ path: 'app.js', line: 12, column: 113 });
      // One the library added inside it, of which nothing is known, is where its parent was made.
      expect((await pickOn(host.querySelector('p')!)).created).toEqual({ path: 'app.js', line: 12, column: 113 });
      host.remove();
    });

    it('finds the createElement() call of an element React made through the props React keeps on it', async () => {
      const host = mount('<h1>React</h1>');
      const props = { id: 'r' };
      site().props(props, callFrom('react.js', 3, 37));
      Object.assign(host.querySelector('h1')!, { __reactProps$abc: props });
      expect((await pickOn(host.querySelector('h1')!)).created).toEqual({ path: 'react.js', line: 3, column: 37 });
      host.remove();
    });

    it('keeps more stack frames than a browser’s default, so the project’s call is not cut off', () => {
      expect((Error as { stackTraceLimit?: number }).stackTraceLimit).toBeGreaterThanOrEqual(100);
    });
  });
});

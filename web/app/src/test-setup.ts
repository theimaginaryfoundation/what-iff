// jsdom doesn't implement these browser APIs; Karma ran specs in real Chrome
// where they exist natively. Stub them so specs written against Chrome
// behavior don't need per-spec workarounds.

if (!window.matchMedia) {
  window.matchMedia = (query: string): MediaQueryList => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  });
}

// Installed fresh before every test, not once at module load. The unit-test
// builder runs with `isolate: false`, so every spec file in a worker shares one
// `navigator` object; a spy left installed on a shared `clipboard.writeText`
// carries its call history into later specs and makes `not.toHaveBeenCalled()`
// fail depending on file order.
function installClipboardStub(): void {
  Object.defineProperty(navigator, 'clipboard', {
    value: {
      writeText: () => Promise.resolve(),
      readText: () => Promise.resolve(''),
      write: () => Promise.resolve(),
    },
    writable: true,
    configurable: true,
  });
}

installClipboardStub();

beforeEach(() => {
  installClipboardStub();
});

// Monaco takes jsdom for a WebKit web view, and there it writes a pending ClipboardItem at every click
// and key press on the page. The page outlives the spec that loaded Monaco (see above), so without this
// a click in some unrelated spec fails the whole run. Like a browser, it takes a promise's rejection:
// Monaco cancels the last one at each new click.
if (typeof ClipboardItem === 'undefined') {
  Object.defineProperty(globalThis, 'ClipboardItem', {
    value: class {
      constructor(items: Record<string, unknown>) {
        for (const value of Object.values(items)) Promise.resolve(value).catch(() => {});
      }
    },
    writable: true,
    configurable: true,
  });
}

if (!Element.prototype.scrollTo) {
  Element.prototype.scrollTo = () => {};
}

// Jasmine's spyOn auto-restores after each test; vi.spyOn doesn't unless told
// to. Without this, a spy created in one test (e.g. on navigator.clipboard)
// stays installed and accumulates call history in later tests.
afterEach(() => {
  vi.restoreAllMocks();
});

export {};

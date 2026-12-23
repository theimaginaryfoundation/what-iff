import {
  TEXT_SIZE_ATTRIBUTE,
  TEXT_SIZE_STORAGE_KEY,
  applyTextSizeAttribute,
  isTextSize,
  readStoredTextSize,
  writeStoredTextSize,
} from './text-size.helpers';

function buildDoc(): { doc: Document; root: HTMLElement } {
  const root = document.createElement('html');
  return { doc: { documentElement: root } as unknown as Document, root };
}

function memoryStorage(initial: Record<string, string> = {}): Storage {
  const data = new Map(Object.entries(initial));
  return {
    get length() {
      return data.size;
    },
    clear: () => data.clear(),
    getItem: (key: string) => data.get(key) ?? null,
    key: (i: number) => [...data.keys()][i] ?? null,
    removeItem: (key: string) => {
      data.delete(key);
    },
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
  };
}

describe('text-size.helpers', () => {
  it('recognises only the known sizes', () => {
    expect(isTextSize('default')).toBe(true);
    expect(isTextSize('large')).toBe(true);
    expect(isTextSize('larger')).toBe(true);
    expect(isTextSize('huge')).toBe(false);
    expect(isTextSize(null)).toBe(false);
  });

  it('sets the attribute for non-default sizes and removes it for default', () => {
    const { doc, root } = buildDoc();
    applyTextSizeAttribute(doc, 'larger');
    expect(root.getAttribute(TEXT_SIZE_ATTRIBUTE)).toBe('larger');
    applyTextSizeAttribute(doc, 'default');
    expect(root.hasAttribute(TEXT_SIZE_ATTRIBUTE)).toBe(false);
  });

  it('round-trips through storage and clears the entry for default', () => {
    const storage = memoryStorage();
    writeStoredTextSize(storage, 'large');
    expect(readStoredTextSize(storage)).toBe('large');
    writeStoredTextSize(storage, 'default');
    expect(storage.getItem(TEXT_SIZE_STORAGE_KEY)).toBeNull();
    expect(readStoredTextSize(storage)).toBeNull();
  });

  it('ignores invalid stored values and missing or throwing storage', () => {
    expect(readStoredTextSize(memoryStorage({ [TEXT_SIZE_STORAGE_KEY]: 'huge' }))).toBeNull();
    expect(readStoredTextSize(null)).toBeNull();
    const throwing = {
      getItem: () => {
        throw new Error('denied');
      },
    } as unknown as Storage;
    expect(readStoredTextSize(throwing)).toBeNull();
    expect(() => writeStoredTextSize(null, 'large')).not.toThrow();
  });
});

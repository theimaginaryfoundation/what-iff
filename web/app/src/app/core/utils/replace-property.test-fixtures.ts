import { onTestFinished } from 'vitest';

/**
 * Replaces a property of an object that outlives the test, such as `navigator` or `document`, and
 * puts it back when the test ends, whether it passed or not. Spec files that run in the same worker
 * share these objects, so a replacement left behind breaks whichever spec comes next.
 *
 * Call it inside a test or a `beforeEach`.
 */
export function replaceForTest(target: object, key: string, replacement: Pick<PropertyDescriptor, 'value' | 'get'>): void {
  const original = Object.getOwnPropertyDescriptor(target, key);
  // A plain value stays writable, as a property somebody else set would be.
  Object.defineProperty(target, key, { configurable: true, ...(replacement.get ? {} : { writable: true }), ...replacement });
  onTestFinished(() => {
    if (original) Object.defineProperty(target, key, original);
    else Reflect.deleteProperty(target, key);
  });
}

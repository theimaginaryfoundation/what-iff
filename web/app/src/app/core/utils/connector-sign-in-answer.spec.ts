import { dropSignInAnswer, keepSignInAnswer, keptSignInAnswer, parseSignInAnswer } from './connector-sign-in-answer';

/** What the API's callback puts in the fragment. */
const encode = (value: unknown) =>
  btoa(String.fromCharCode(...new TextEncoder().encode(JSON.stringify(value))))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');

describe('connector sign-in answer', () => {
  afterEach(() => {
    vi.useRealTimers();
    sessionStorage.clear();
  });

  it('reads the fragment without changing a character', () => {
    for (const code of ['c', 'a+b/c=&d#e%20', 'zürich ~~~???']) {
      const answer = { state: 's', code, error_description: 'dé' };
      expect(parseSignInAnswer(encode(answer))).toEqual(answer);
    }
  });

  it.each([null, '', 'not base64!', 'e30', encode({ code: 'c' }), encode({ state: '' }), encode({ state: 1 }), encode(null)])(
    'takes %s for no answer',
    fragment => expect(parseSignInAnswer(fragment)).toBeNull(),
  );

  it('keeps an answer only as long as the server takes it', () => {
    vi.useFakeTimers();
    expect(keptSignInAnswer()).toBeNull();
    keepSignInAnswer({ state: 's' });
    vi.advanceTimersByTime(9 * 60 * 1000);
    expect(keptSignInAnswer()).toEqual({ state: 's' });
    vi.advanceTimersByTime(60 * 1000);
    expect(keptSignInAnswer()).toBeNull();

    keepSignInAnswer({ state: 's' });
    dropSignInAnswer();
    expect(keptSignInAnswer()).toBeNull();
  });
});

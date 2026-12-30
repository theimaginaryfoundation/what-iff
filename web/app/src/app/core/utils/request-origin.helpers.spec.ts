import { environment } from '../../../environments/environment';
import { isApiUrl, isOwnUrl } from './request-origin.helpers';

describe('request origins', () => {
  const configured = environment.apiUrl;
  const page = window.location.origin;

  afterEach(() => (environment.apiUrl = configured));

  it.each([
    ['https://api.example.com/api/chats', true],
    ['https://API.example.com:443/api/chats', true],
    ['http://api.example.com/api/chats', false],
    ['https://api.example.com:8443/api/chats', false],
    ['https://api.example.com.other.test/api/chats', false],
    ['https://api.example.com@other.test/api/chats', false],
    ['//other.test/api/chats', false],
    ['/assets/notes.md', false],
    ['https://', false],
  ])('with the API on its own host, %s is the API: %s', (url, expected) => {
    environment.apiUrl = 'https://api.example.com/api';
    expect(isApiUrl(url)).toBe(expected);
  });

  it('treats relative URLs as the API when the API shares the page origin', () => {
    environment.apiUrl = '/api';
    expect(isApiUrl('/api/chats')).toBe(true);
    expect(isApiUrl('//other.test/api/chats')).toBe(false);
  });

  it.each([
    ['data:image/png;base64,AA', true],
    [`blob:${page}/1`, true],
    ['/assets/a.png', true],
    [`${page}/a.png`, true],
    ['https://api.example.com/api/image-gallery/1', true],
    ['https://other.test/a.png', false],
    ['//other.test/a.png', false],
    ['\\\\other.test\\a.png', false],
  ])('%s is served by the app: %s', (url, expected) => {
    environment.apiUrl = 'https://api.example.com/api';
    expect(isOwnUrl(url)).toBe(expected);
  });
});

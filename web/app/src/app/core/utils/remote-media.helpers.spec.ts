import { TestBed } from '@angular/core/testing';
import { Marked } from 'marked';

import { REMOTE_PICTURE_CLASS, markdownSanitizer } from './remote-media.helpers';

/** Everything in rendered HTML that a browser would request by itself. */
function requested(html: string): string[] {
  const { body } = new DOMParser().parseFromString(html, 'text/html');
  const names = ['src', 'srcset', 'poster', 'background', 'data', 'xlink:href', 'style'];
  return [...body.querySelectorAll('*')]
    .flatMap(el => names.map(name => el.getAttribute(name) ?? ''))
    .filter(value => /other\.test/.test(value));
}

describe('markdownSanitizer', () => {
  const sanitize = (html: string) => TestBed.runInInjectionContext(markdownSanitizer)(html);
  const render = (markdown: string) => sanitize(new Marked().parse(markdown, { async: false }));
  const links = (html: string) =>
    [...new DOMParser().parseFromString(html, 'text/html').querySelectorAll('a')].map(a => [a.textContent, a.getAttribute('href')]);

  it.each([
    ['an image', '![a](https://other.test/1.png)'],
    ['an image with a title', '![a](<https://other.test/1.png> "t")'],
    ['a reference image', '![a][r]\n\n[r]: https://other.test/1.png'],
    ['a shortcut reference image', '![r]\n\n[r]: https://other.test/1.png'],
    ['an image without a scheme', '![a](//other.test/1.png)'],
    ['an img tag', '<img src="https://other.test/1.png">'],
    ['an unquoted img tag', '<img/src=https://other.test/1.png>'],
    ['an img tag with an encoded address', '<img src="&#104;ttps://other.test/1.png">'],
    ['other sizes of an own image', '<img src="/a.png" srcset="https://other.test/1.png 2x">'],
    ['a picture', '<picture><source srcset="https://other.test/1.png"><img src="/a.png"></picture>'],
    ['a video', '<video src="https://other.test/1.mp4" autoplay></video>'],
    ['a poster', '<video src="/a.mp4" poster="https://other.test/1.png"></video>'],
    ['a source and a track', '<audio><source src="https://other.test/1.mp3"><track src="https://other.test/1.vtt"></audio>'],
    ['a background', '<table background="https://other.test/1.png"><tr><td background="https://other.test/2.png">x</td></tr></table>'],
    ['a style', '<p style="background:url(https://other.test/1.png)">x</p>'],
  ])('leaves nothing to load from another site: %s', (_what, markdown) => {
    expect(requested(render(markdown))).toEqual([]);
  });

  it('puts a link that names the host in place of a picture', () => {
    const html = render('![Chart](https://other.test/1.png?a=b)');
    expect(html).toContain(`class="${REMOTE_PICTURE_CLASS}"`);
    expect(html).toContain('rel="noopener noreferrer"');
    expect(links(html)).toEqual([['Show image from other.test: Chart', 'https://other.test/1.png?a=b']]);
  });

  it('keeps the link a picture was in', () => {
    expect(links(render('[![Build](https://other.test/badge.svg)](https://ci.example.com/run)'))).toEqual([
      ['Show image from other.test: Build', 'https://other.test/badge.svg'],
      ['Build', 'https://ci.example.com/run'],
    ]);
  });

  it('puts a link in place of video and audio', () => {
    expect(links(render('<video><source src="https://other.test/1.mp4"></video>'))).toEqual([
      ['Open video from other.test', 'https://other.test/1.mp4'],
    ]);
  });

  it("keeps pictures in the text and the app's own", () => {
    const html = render('![a](data:image/gif;base64,R0lGODlhAQABAAAAACw=) ![b](/assets/b.png)');
    expect(html.match(/<img /g)).toHaveLength(2);
    expect(links(html)).toEqual([]);
  });

  it('still removes scripts and handlers', () => {
    expect(sanitize('<img src="/a.png" onerror="run()"><script>run()</script>')).toBe('<img src="/a.png">');
  });

  it('gives text without media back as the sanitizer wrote it', () => {
    expect(render('**bold** &amp; [link](https://other.test)')).toContain(
      '<strong>bold</strong> &amp; <a href="https://other.test">link</a>',
    );
  });
});

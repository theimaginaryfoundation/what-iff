import {
  EntityLinkState,
  entityLinkTooltip,
  entityPageUrl,
  entityTextSegments,
  linkedEntityNames,
  normalizeEntityName,
  parseEntityLink,
  renderEntityLinks,
} from './entity-links';

describe('parseEntityLink', () => {
  it('tidies the name and keys it the way the server does', () => {
    expect(parseEntityLink('  Project   Orchard ')).toEqual({
      name: 'Project Orchard',
      key: 'project orchard',
      display: 'Project Orchard',
    });
  });

  it('shows the text after the first | instead of the name', () => {
    expect(parseEntityLink('Dana Lee|Dana')).toEqual({ name: 'Dana Lee', key: 'dana lee', display: 'Dana' });
    expect(parseEntityLink('Dana Lee| ')).toEqual({ name: 'Dana Lee', key: 'dana lee', display: 'Dana Lee' });
  });

  it('names nothing without a name', () => {
    expect(parseEntityLink('   ')).toBeNull();
    expect(parseEntityLink('|shown')).toBeNull();
  });
});

describe('entityTextSegments', () => {
  it('splits text around links', () => {
    expect(entityTextSegments('Met [[Dana Lee|Dana]] at [[Project Orchard]].')).toEqual([
      { kind: 'text', text: 'Met ' },
      { kind: 'link', raw: '[[Dana Lee|Dana]]', name: 'Dana Lee', key: 'dana lee', display: 'Dana' },
      { kind: 'text', text: ' at ' },
      { kind: 'link', raw: '[[Project Orchard]]', name: 'Project Orchard', key: 'project orchard', display: 'Project Orchard' },
      { kind: 'text', text: '.' },
    ]);
  });

  it('leaves text without links whole, and unclosed or empty brackets as text', () => {
    expect(entityTextSegments('Plain text.')).toEqual([{ kind: 'text', text: 'Plain text.' }]);
    expect(entityTextSegments('Just [[text')).toEqual([{ kind: 'text', text: 'Just [[text' }]);
    expect(entityTextSegments('Empty [[ ]] link')).toEqual([{ kind: 'text', text: 'Empty [[ ]] link' }]);
    expect(entityTextSegments('')).toEqual([]);
  });

  it('skips links inside inline code and fenced code', () => {
    const text = 'Use `[[Name]]` to link, like [[Rex]].\n\n```\n[[Not A Link]]\n```\n';
    const links = entityTextSegments(text).filter(s => s.kind === 'link');
    expect(links.map(l => (l.kind === 'link' ? l.name : ''))).toEqual(['Rex']);
    expect(
      entityTextSegments(text)
        .map(s => (s.kind === 'text' ? s.text : s.raw))
        .join(''),
    ).toBe(text);
  });

  it('can keep links in code when asked', () => {
    expect(entityTextSegments('`[[Rex]]`', { skipCode: false }).some(s => s.kind === 'link')).toBe(true);
  });
});

describe('helpers', () => {
  it('lists each linked name once, by key', () => {
    expect(linkedEntityNames(entityTextSegments('[[Rex]], [[rex]] and [[Dana Lee|Dana]]'))).toEqual(['Rex', 'Dana Lee']);
  });

  it('normalizes like the server', () => {
    expect(normalizeEntityName('  Alex   RIVERA ')).toBe('alex rivera');
  });

  it('links to Memories > Entities searched for the name', () => {
    expect(entityPageUrl('Dana Lee & Co')).toBe('/memories?status=entities&entity=Dana+Lee+%26+Co');
  });

  it('says what a link leads to', () => {
    expect(entityLinkTooltip('Rex', { status: 'found', title: 'Rex', preview: 'A dog.' })).toBe('Rex: A dog.');
    expect(entityLinkTooltip('Rex', { status: 'missing' })).toBe('No entity named Rex');
  });
});

describe('renderEntityLinks', () => {
  function root(html: string): HTMLElement {
    const el = document.createElement('div');
    el.innerHTML = html;
    document.body.appendChild(el);
    return el;
  }

  function lookupOf(states: Record<string, EntityLinkState>) {
    const calls: string[][] = [];
    const lookup = (names: string[]) => {
      calls.push(names);
      return Promise.resolve(new Map(Object.entries(states)) as ReadonlyMap<string, EntityLinkState>);
    };
    return { calls, lookup: () => lookup };
  }

  it('links found names, marks missing ones, and keeps the shown text', async () => {
    const el = root('<p>Met [[Dana Lee|Dana]] and [[Ghost]] at [[Project Orchard]].</p>');
    const { calls, lookup } = lookupOf({
      'dana lee': { status: 'found', title: 'Dana Lee', preview: 'A friend.' },
      'project orchard': { status: 'found', title: 'Project Orchard', preview: '' },
      ghost: { status: 'missing' },
    });
    const navigate = vi.fn();

    expect(renderEntityLinks(el, lookup, navigate)).toBe(3);
    // The text is final at once, before the lookup answers.
    expect(el.textContent).toBe('Met Dana and Ghost at Project Orchard.');
    expect(el.querySelectorAll('.entity-link--pending').length).toBe(3);
    const danaText = el.querySelector('.entity-link')!.firstChild;

    await Promise.resolve();
    await Promise.resolve();

    expect(calls).toEqual([['Dana Lee', 'Ghost', 'Project Orchard']]);
    const anchors = Array.from(el.querySelectorAll<HTMLAnchorElement>('a.entity-link'));
    expect(anchors.map(a => a.textContent)).toEqual(['Dana', 'Project Orchard']);
    expect(anchors[0].getAttribute('href')).toBe('/memories?status=entities&entity=Dana+Lee');
    expect(anchors[0].title).toBe('Dana Lee: A friend.');
    expect(anchors[0].firstChild).toBe(danaText);
    const missing = el.querySelector<HTMLElement>('span.entity-link--missing')!;
    expect(missing.textContent).toBe('Ghost');
    expect(missing.title).toBe('No entity named Ghost');
    expect(el.textContent).toBe('Met Dana and Ghost at Project Orchard.');

    anchors[0].dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 }));
    expect(navigate).toHaveBeenCalledWith('/memories?status=entities&entity=Dana+Lee');
    // A modified click is left to the browser (a new tab); jsdom cannot open one, so stop it here.
    el.addEventListener('click', event => event.preventDefault());
    anchors[0].dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ctrlKey: true }));
    expect(navigate).toHaveBeenCalledTimes(1);
  });

  it('leaves code, links, math and diagrams alone, and asks nothing when there are no links', () => {
    const el = root(
      '<p><code>[[Rex]]</code></p><pre><code>[[Rex]]</code></pre><p><a href="/x">[[Rex]]</a></p>' +
        '<span class="latex-math">[[Rex]]</span><div class="mermaid-diagram">[[Rex]]</div><p>no links here</p>',
    );
    const before = el.innerHTML;
    const lookup = vi.fn();
    expect(renderEntityLinks(el, lookup, vi.fn())).toBe(0);
    expect(lookup).not.toHaveBeenCalled();
    expect(el.innerHTML).toBe(before);
  });

  it('still links to the search when the lookup fails', async () => {
    const el = root('<p>See [[Rex]].</p>');
    renderEntityLinks(el, () => () => Promise.reject(new Error('offline')), vi.fn());
    await Promise.resolve();
    await Promise.resolve();
    const anchor = el.querySelector<HTMLAnchorElement>('a.entity-link')!;
    expect(anchor.textContent).toBe('Rex');
    expect(anchor.title).toBe('Find Rex in Entities');
  });

  it('does not link the same text twice when run again', () => {
    const el = root('<p>See [[Rex]].</p>');
    const lookup = () => () => new Promise<ReadonlyMap<string, EntityLinkState>>(() => undefined);
    renderEntityLinks(el, lookup, vi.fn());
    expect(renderEntityLinks(el, lookup, vi.fn())).toBe(0);
    expect(el.querySelectorAll('.entity-link').length).toBe(1);
  });
});

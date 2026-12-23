import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';

import { AuthService } from '../../core/services/auth.service';
import { ThemeService } from '../../core/services/theme.service';
import { GuidesPageComponent } from './guides-page.component';
import { GuideInfo, GuidesService } from './guides.service';

const info = (slug: string, title: string): GuideInfo => ({
  slug,
  title,
  heading: `${title} heading`,
  summary: '',
  intro: '',
  section: 's',
  file: slug,
});

describe('GuidesPageComponent', () => {
  const body = vi.fn();
  let harness: RouterTestingHarness;

  const open = async (url: string): Promise<HTMLElement> => {
    await harness.navigateByUrl(url);
    await harness.fixture.whenStable();
    return harness.routeNativeElement!;
  };

  beforeEach(async () => {
    body
      .mockReset()
      .mockImplementation(async (g: GuideInfo) => `<h2 id="part">${g.title} part</h2><a href="/guides/webhooks#part">More</a>`);
    TestBed.configureTestingModule({
      providers: [
        provideRouter([
          { path: 'guides', component: GuidesPageComponent },
          { path: 'guides/:slug', component: GuidesPageComponent },
        ]),
        { provide: AuthService, useValue: { getAccessToken: () => null } },
        { provide: ThemeService, useValue: {} },
        {
          provide: GuidesService,
          useValue: {
            body,
            manifest: async () => ({
              sections: [{ id: 's', title: 'Section' }],
              guides: [info('voice', 'Voice'), info('webhooks', 'Webhooks')],
              redirects: [{ from: 'moods', to: 'voice', anchor: 'part' }],
            }),
          },
        },
      ],
    });
    harness = await RouterTestingHarness.create();
  });

  it('lists the guides', async () => {
    const page = await open('/guides');
    expect([...page.querySelectorAll('.guides__card strong')].map(e => e.textContent)).toEqual(['Voice', 'Webhooks']);
  });

  it('shows a guide with the ids its links depend on', async () => {
    const page = await open('/guides/voice');
    expect(page.querySelector('h1')?.textContent).toBe('Voice heading');
    expect(page.querySelector('#part')?.textContent).toBe('Voice part');
    expect(document.title).toBe('Voice | WhatIff Guides');
  });

  it('follows a link to another guide without leaving the app', async () => {
    const page = await open('/guides/voice');
    page.querySelector<HTMLAnchorElement>('.guide-content a')!.click();
    await harness.fixture.whenStable();
    expect(TestBed.inject(Router).url).toBe('/guides/webhooks#part');
  });

  it('sends a renamed guide to its new place', async () => {
    await open('/guides/moods');
    expect(TestBed.inject(Router).url).toBe('/guides/voice#part');
  });

  it('says so when there is no such guide', async () => {
    expect((await open('/guides/nope')).textContent).toContain("There's no guide here");
  });

  it('offers another try when a guide does not load', async () => {
    body.mockRejectedValueOnce(new Error('offline'));
    const page = await open('/guides/voice');
    expect(page.textContent).toContain("This guide didn't load");
    page.querySelector<HTMLElement>('ui-button button')!.click();
    await harness.fixture.whenStable();
    expect(page.querySelector('#part')).not.toBeNull();
  });

  it('does not offer the app to a tab with no session', async () => {
    expect((await open('/guides')).textContent).not.toContain('Back to WhatIff');
  });
});

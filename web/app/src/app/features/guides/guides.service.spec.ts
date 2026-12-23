import { TestBed } from '@angular/core/testing';

import { GuideInfo, GuideManifest, GuidesService } from './guides.service';

const guide = (file: string): GuideInfo => ({
  slug: 'voice',
  title: 'Voice',
  heading: 'Voice',
  summary: '',
  intro: '',
  section: 's',
  file,
});
const manifest = (file: string): GuideManifest => ({ sections: [{ id: 's', title: 'S' }], guides: [guide(file)], redirects: [] });

describe('GuidesService', () => {
  let files: Record<string, string>;
  let service: GuidesService;
  const fetchMock = vi.fn(async (url: string) => {
    const body = files[url];
    return new Response(body ?? '<!doctype html><app-root></app-root>', { status: 200 });
  });

  beforeEach(() => {
    vi.stubGlobal('fetch', fetchMock);
    fetchMock.mockClear();
    files = { '/assets/guides/manifest.json': JSON.stringify(manifest('voice.new.html')), '/assets/guides/voice.new.html': '<p>New</p>' };
    service = TestBed.inject(GuidesService);
  });
  afterEach(() => vi.unstubAllGlobals());

  it('reads the manifest once', async () => {
    await Promise.all([service.manifest(), service.manifest()]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it('finds a guide whose file a deploy replaced while the tab was open', async () => {
    expect(await service.body(guide('voice.old.html'))).toBe('<p>New</p>');
  });

  it('fails when the file is gone for good, even where the host answers with the app', async () => {
    delete files['/assets/guides/voice.new.html'];
    await expect(service.body(guide('voice.new.html'))).rejects.toThrow('not found');
  });

  it('asks again after a failed manifest', async () => {
    fetchMock.mockRejectedValueOnce(new Error('offline'));
    await expect(service.manifest()).rejects.toThrow('offline');
    expect((await service.manifest()).guides).toHaveLength(1);
  });
});

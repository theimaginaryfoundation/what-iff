import { GUIDE_LINKS, guidePath } from './guides.constants';

describe('guidePath', () => {
  it('points at a guide in the app', () => {
    expect(guidePath('voice')).toBe('/guides/voice');
    expect(GUIDE_LINKS.gettingStarted).toBe('/guides/getting-started');
  });

  it('points at a heading in a guide', () => {
    expect(guidePath('mcp-connectors', 'oauth')).toBe('/guides/mcp-connectors#oauth');
  });
});

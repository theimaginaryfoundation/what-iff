import { defineConfig, devices } from '@playwright/test';
import mockConfig from './playwright.config.mock-llm';
import { chromiumHostResolverUse } from './playwright.config.base';

/**
 * Takes the screenshots in the user guides (`npm run guides:shots`), against the mock backend like
 * the rest of the suite. Not a test run: nothing is compared, the images are the output. See
 * guides/README.md.
 *
 * One size and theme for every guide, at 2x so they stay sharp. `GUIDE_SHOTS_DIR` sends the images
 * somewhere other than this tree's guides/images.
 */
export default defineConfig({
  ...mockConfig,
  testDir: './guide-shots',
  testMatch: /\.shots\.ts$/,
  grepInvert: undefined,
  retries: 0,
  reporter: 'list',
  projects: [
    {
      name: 'guide-shots',
      use: {
        ...devices['Desktop Chrome'],
        ...chromiumHostResolverUse,
        viewport: { width: 1280, height: 800 },
        deviceScaleFactor: 2,
        colorScheme: 'dark',
        reducedMotion: 'reduce',
      },
    },
  ],
});

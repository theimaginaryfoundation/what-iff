import { test, expect } from '../fixtures';
import { ProvidersTab } from '../poms';
import { guideShot } from './guide-shot';

// With a personality, so the screens show an account in use rather than first-run prompts.
test('providers and models', async ({ userWithPersonality, profileSettingsModal }) => {
  const { page } = userWithPersonality;
  const settings = page.getByRole('dialog', { name: 'Profile & Settings' });
  const providers = new ProvidersTab(page);
  await profileSettingsModal.open();
  await expect(profileSettingsModal.backgroundModelSelect('personality')).toBeVisible();
  const role = profileSettingsModal.backgroundModels.locator('[data-testid^="background-role-"]').first();
  await guideShot(role, 'providers-and-models/background-models', { margin: 12 });

  await providers.tab.click();
  await providers.row('openai').getByRole('button', { name: 'Models' }).click();
  await providers.chooser.getByRole('checkbox', { name: /Mock Large/ }).check();
  await providers.chooser.getByRole('checkbox', { name: /Mock Small/ }).check();
  await providers.saveModels();
  await expect(providers.row('openai')).toContainText('2 models');
  await guideShot(settings, 'providers-and-models/providers-tab');

  // The mock backend's models under names a reader will recognize.
  await page.route(/\/provider-connections\/[^/]+\/models$/, async route => {
    // Fetched from Node, where the browser's host remapping (E2E_CHROMIUM_HOST_RESOLVER_RULES) does not apply.
    const { pathname } = new URL(route.request().url());
    const response = await route.fetch({ url: new URL(pathname, process.env['E2E_API_BASE_URL'] ?? route.request().url()).href });
    const body = (await response.text())
      .replaceAll('Mock Large', 'GPT-5.6 Luna')
      .replaceAll('mock-large', 'gpt-5.6-luna')
      .replaceAll('Mock Small', 'GPT-5.4 mini')
      .replaceAll('mock-small', 'gpt-5.4-mini');
    await route.fulfill({ response, body });
  });
  await providers.row('openai').getByRole('button', { name: 'Models' }).click();
  await expect(providers.chooser).toContainText('GPT-5.6 Luna');
  await guideShot(providers.chooser, 'providers-and-models/choose-models');
  await providers.chooser.getByRole('button', { name: 'Cancel' }).click();

  await providers.addButton.click();
  await providers.fill({ provider: 'OpenRouter' });
  await guideShot(providers.form, 'providers-and-models/add-provider');
});

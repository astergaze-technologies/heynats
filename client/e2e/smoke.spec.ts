import { expect, type Page, test } from '@playwright/test';

// Dev system-account user from nats.conf.
const SYS_PASSWORD = 'Lm2KZ22PCKB9GjwUYzxnXAm9IyDM8svZZUSp7tSOYcQ=';

async function connect(page: Page) {
  await page.goto('/');
  await page.getByLabel('Host').fill('localhost');
  await page.getByLabel('Port').fill('4222');
  await page.getByLabel('Username').fill('sys');
  await page.getByLabel('Password').fill(SYS_PASSWORD);
  await page.getByRole('button', { name: 'Connect', exact: true }).click();
  await expect(page).toHaveURL(/\/dashboard$/);
}

test('overview, health, connections and diagnose on the cluster', async ({ page }) => {
  await connect(page);

  await test.step('overview', async () => {
    await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Open findings' })).toBeVisible();
  });

  await test.step('health', async () => {
    await page.goto('/dashboard/health');
    await expect(page.getByText('n3 · ok')).toBeVisible();
  });

  await test.step('connections', async () => {
    await page.goto('/dashboard/connections');
    await expect(page.getByText('HeyNATS Web Client').first()).toBeVisible();
  });

  await test.step('diagnose', async () => {
    await page.goto('/dashboard/diagnose?target=subscriber&subject=nobody.here&run=1');
    await expect(page.getByText('Most likely cause')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Someone listens on nobody.here' })).toBeVisible();
  });
});

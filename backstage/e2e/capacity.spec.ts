// The card of the test application, in a browser. Run by the scenario `backstage` of scripts/e2e.py, which starts the
// application and says in the environment what a2p has.
import { expect, type Page, test } from '@playwright/test';

const { E2E_COMPONENT = '', E2E_NAMESPACE = '', E2E_ATTACHMENT = '', E2E_SERVICE = '', E2E_SECRET = '', E2E_SCREENSHOT = '' } = process.env;

test.use({ baseURL: 'http://localhost:7007', deviceScaleFactor: 2 });

async function open(page: Page, path: string) {
  await page.goto(path);
  await page.getByRole('button', { name: 'Enter' }).click();
  await expect(page.getByRole('heading', { name: 'Capacity', exact: true })).toBeVisible();
  const card = page.getByRole('table').filter({ hasText: E2E_NAMESPACE });
  await expect(card).toBeVisible();
  return card;
}

test('fresh', async ({ page }) => {
  const card = await open(page, `/catalog/default/component/${E2E_COMPONENT}`);
  for (const id of [E2E_NAMESPACE, E2E_ATTACHMENT, E2E_SERVICE]) {
    await expect(card.getByRole('link', { name: id })).toBeVisible();
    await expect(card).toContainText(`${id} ready (observed), observed `);
  }
  await expect(card).not.toContainText(/stale|not found/);
  await page.screenshot({ path: E2E_SCREENSHOT, fullPage: true });

  await card.getByRole('link', { name: E2E_ATTACHMENT }).click();
  await expect(page).toHaveURL(`/catalog/default/resource/${E2E_ATTACHMENT}`);
  await expect(page.getByRole('table').filter({ hasText: E2E_SECRET })).toContainText(E2E_SERVICE);
});

test('stale', async ({ page }) => {
  const card = await open(page, `/catalog/default/component/${E2E_COMPONENT}`);
  for (const id of [E2E_NAMESPACE, E2E_ATTACHMENT, E2E_SERVICE]) {
    await expect(card).toContainText(`${id} ready (observed), stale, observed `);
  }
});

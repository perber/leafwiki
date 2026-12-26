import { APIRequestContext, expect, test } from '@playwright/test';
import {
  adminPassword,
  adminUser,
  createPageViaApi,
  csrfHeader,
  loggedIn,
  setShareLinksEnabled,
} from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import { toAppPath } from '../pages/appPath';

// Settings > Public links lists every link of the wiki for admins (#1252):
// page, status, views, last opened, and a revoke. Counting views is covered by
// the component and view recorder tests: they are stored about once a minute.
test.describe('share link admin list', () => {
  let admin: APIRequestContext;
  let pageId: string;
  const stamp = Date.now();
  const slug = `share-admin-list-${stamp}`;
  const title = `Share Admin List ${stamp}`;

  test.beforeAll(async () => {
    admin = await loggedIn();
    await setShareLinksEnabled(admin, true);
    pageId = await createPageViaApi(admin, { title, slug, content: 'Listed body text.' });
  });

  test.afterAll(async () => {
    await setShareLinksEnabled(admin, false);
    await admin.dispose();
  });

  test('an admin sees a new link and revokes it while switched off', async ({ page }) => {
    const created = await admin.post(`/api/pages/${pageId}/share-links`, {
      headers: await csrfHeader(admin),
      data: {},
    });
    expect(created.status()).toBe(201);
    const { token } = await created.json();

    await new LoginPage(page).loginViaApi(adminUser, adminPassword);
    await page.goto(toAppPath('/settings/share-links'));
    const row = page.getByTestId('all-share-links-row').filter({ hasText: title });
    await expect(row).toHaveCount(1);
    await expect(row).toContainText('Active');
    await expect(row.getByTestId('all-share-links-views')).toHaveText('0');
    await expect(row.getByTestId('all-share-links-last-opened')).toHaveText('Never');
    // The list shows the page, never the share URL or the token.
    await expect(row.getByRole('link', { name: title })).toHaveAttribute(
      'href',
      toAppPath(`/${slug}`),
    );
    expect(await page.getByTestId('all-share-links').innerHTML()).not.toContain(token);

    // Switched off, the list stays and the link can still be revoked.
    await setShareLinksEnabled(admin, false);
    await page.reload();
    await expect(page.getByTestId('share-links-status')).toHaveText(/Public links are off/);
    await row.getByTestId('public-link-revoke-button').click();
    await page.getByTestId('public-link-revoke-confirm').click();
    await expect(page.getByText('Public link revoked')).toBeVisible();
    await expect(row).toHaveCount(0);

    await page.reload();
    await expect(page.getByTestId('all-share-links')).toBeVisible();
    await expect(row).toHaveCount(0);
    const list = await admin.get('/api/share-links');
    const pageIds = ((await list.json()) as Array<{ pageId: string }>).map((l) => l.pageId);
    expect(pageIds).not.toContain(pageId);
  });
});

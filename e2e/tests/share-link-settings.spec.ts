import { APIRequestContext, expect, request, test } from '@playwright/test';
import {
  adminPassword,
  adminUser,
  createPageViaApi,
  csrfHeader,
  loggedIn,
  setShareLinksEnabled,
} from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import ViewPage from '../pages/ViewPage';
import { toAppPath } from '../pages/appPath';

const baseURL = process.env.E2E_BASE_URL || 'http://localhost:8080';

// The admin switch in Settings > Public links (#1252, ADR-0028): switched on,
// editors create links from the Share dialog; switched off, the dialog says
// so and the links stop opening.
test.describe('share link settings', () => {
  let admin: APIRequestContext;
  let editorId: string;
  const stamp = Date.now();
  const slug = `share-settings-${stamp}`;
  const editorName = `shareeditor${stamp}`;
  const editorPassword = 'editor-password-123';

  test.beforeAll(async () => {
    admin = await loggedIn();
    // Off by default on an unpinned instance; make sure, whatever ran before.
    await setShareLinksEnabled(admin, false);
    await createPageViaApi(admin, {
      title: `Share Settings ${stamp}`,
      slug,
      content: 'Settings body text.',
    });
    const created = await admin.post('/api/users', {
      headers: await csrfHeader(admin),
      data: {
        username: editorName,
        email: `${editorName}@example.com`,
        password: editorPassword,
        role: 'editor',
      },
    });
    expect(created.status()).toBe(201);
    editorId = (await created.json()).id;
  });

  test.afterAll(async () => {
    await setShareLinksEnabled(admin, false);
    await admin.delete(`/api/users/${editorId}`, { headers: await csrfHeader(admin) });
    await admin.dispose();
  });

  test('an admin switches public links on and off for editors', async ({ page, browser }) => {
    await new LoginPage(page).loginViaApi(adminUser, adminPassword);
    await page.goto(toAppPath('/settings/share-links'));
    const status = page.getByTestId('share-links-status');
    await expect(status).toHaveText(/Public links are off/);

    await page.getByTestId('share-links-enable').click();
    await page.getByTestId('share-links-confirm').click();
    await expect(page.getByText('Public links are now on')).toBeVisible();
    await expect(status).toHaveText(/Public links are on/);

    const editorContext = await browser.newContext();
    const anonymous = await request.newContext({ baseURL });
    try {
      const editorPage = await editorContext.newPage();
      await new LoginPage(editorPage).loginViaApi(editorName, editorPassword);
      await editorPage.goto(toAppPath(`/${slug}`));
      await expect(editorPage.locator('article').getByText('Settings body text.')).toBeVisible();
      await new ViewPage(editorPage).clickPermalinkButton();
      await editorPage.getByTestId('public-link-create-button').click();
      const shareUrl = await editorPage.getByTestId('public-link-url-input').inputValue();
      const token = /\/s\/([A-Za-z0-9_-]+)$/.exec(shareUrl)![1];
      const before = await anonymous.get(toAppPath(`/api/shared/${token}/page`));
      expect(before.status(), 'the new link opens the page').toBe(200);
      await editorPage.keyboard.press('Escape');

      await page.getByTestId('share-links-disable').click();
      await expect(page.getByText('Public links are now off')).toBeVisible();
      await expect(status).toHaveText(/Public links are off/);

      await new ViewPage(editorPage).clickPermalinkButton();
      await expect(editorPage.getByTestId('public-link-switched-off')).toBeVisible();
      await expect(editorPage.getByTestId('public-link-create-button')).toHaveCount(0);
      // Switched off, the link stays listed and revocable.
      await editorPage.getByTestId('public-link-list-toggle').click();
      const items = editorPage.getByTestId('public-link-list-item');
      await expect(items).toHaveCount(1);
      await expect(items.first().getByTestId('public-link-revoke-button')).toBeVisible();
      const after = await anonymous.get(toAppPath(`/api/shared/${token}/page`));
      expect(after.status(), 'a switched-off link no longer opens').toBe(404);
    } finally {
      await anonymous.dispose();
      await editorContext.close();
    }
  });
});

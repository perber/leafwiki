import { APIRequestContext, expect, test } from '@playwright/test';
import {
  adminPassword,
  adminUser,
  createNodeViaApi,
  createPageViaApi,
  csrfHeader,
  loggedIn,
  setShareLinksEnabled,
} from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import ViewPage from '../pages/ViewPage';
import { toAppPath } from '../pages/appPath';

// The whole way of a public link through the UI (#1252, AC-E1): an admin
// switches public links on, an editor shares a section with its subpages, a
// visitor without an account reads it, and once the admin revokes the link it
// shows the generic unavailable view. The steps in between are covered in
// detail by share-link-settings, share-link-create, share-link-admin-list and
// shared-view; this spec only checks that they fit together.
test.describe('share link happy path', () => {
  let admin: APIRequestContext;
  let editorId: string;
  const stamp = Date.now();
  const slug = `share-happy-${stamp}`;
  const otherSlug = `share-happy-other-${stamp}`;
  const rootTitle = `Customer Section ${stamp}`;
  const childTitle = `Customer Child ${stamp}`;
  const editorName = `sharehappy${stamp}`;
  const editorPassword = 'editor-password-123';

  test.beforeAll(async () => {
    admin = await loggedIn();
    // Off by default on an unpinned instance; make sure, whatever ran before.
    await setShareLinksEnabled(admin, false);
    await createPageViaApi(admin, {
      title: `Internal ${stamp}`,
      slug: otherSlug,
      content: 'Internal body text.',
    });
    const rootId = await createPageViaApi(admin, {
      title: rootTitle,
      slug,
      content: `Section body text. [Internal notes](/${otherSlug}).`,
    });
    await createNodeViaApi(admin, {
      title: childTitle,
      slug: 'child',
      kind: 'page',
      parentId: rootId,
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

  test('an editor shares a section, a visitor reads it, the admin revokes it', async ({
    page,
    browser,
  }) => {
    const editorContext = await browser.newContext();
    // No cookies, no storage: a visitor without an account.
    const visitorContext = await browser.newContext();
    try {
      await test.step('the admin switches public links on', async () => {
        await new LoginPage(page).loginViaApi(adminUser, adminPassword);
        await page.goto(toAppPath('/settings/share-links'));
        await expect(page.getByTestId('share-links-status')).toHaveText(/Public links are off/);
        await page.getByTestId('share-links-enable').click();
        await page.getByTestId('share-links-confirm').click();
        await expect(page.getByTestId('share-links-status')).toHaveText(/Public links are on/);
      });

      const editorPage = await editorContext.newPage();
      const shareUrl = await test.step('the editor creates a subtree link', async () => {
        await new LoginPage(editorPage).loginViaApi(editorName, editorPassword);
        await editorPage.goto(toAppPath(`/${slug}`));
        await expect(editorPage.locator('article').getByText('Section body text.')).toBeVisible();
        await new ViewPage(editorPage).clickPermalinkButton();
        await editorPage.getByTestId('public-link-include-children').click();
        await expect(editorPage.getByTestId('public-link-subtree-warning')).toBeVisible();
        await editorPage.getByTestId('public-link-confirm-subtree').click();
        await editorPage.getByTestId('public-link-create-button').click();
        await expect(editorPage.getByTestId('public-link-shown-once-note')).toBeVisible();
        return editorPage.getByTestId('public-link-url-input').inputValue();
      });
      const token = /\/s\/([A-Za-z0-9_-]+)$/.exec(shareUrl)![1];

      const visitor = await visitorContext.newPage();
      const requested: string[] = [];
      const shown: string[] = [];
      visitor.on('request', (req) => requested.push(new URL(req.url()).pathname));
      visitor.on('framenavigated', (frame) => shown.push(new URL(frame.url()).pathname));

      await test.step('a visitor reads the section and a child', async () => {
        await visitor.goto(shareUrl);
        const article = visitor.locator('article');
        await expect(article.getByText('Section body text.')).toBeVisible();
        // A page outside the link is plain text.
        await expect(article.getByText('Internal notes')).toBeVisible();
        await expect(article.getByRole('link', { name: 'Internal notes' })).toHaveCount(0);

        // AC-I5: no search, no wiki navigation, no page actions, no login,
        // no user menu.
        for (const testId of [
          'search-input',
          'sidebar',
          'sidebar-toggle-button',
          'user-menu-avatar',
          'edit-page-button',
          'page-permalink-button',
          'toolbar-overflow-button',
        ]) {
          await expect(visitor.getByTestId(testId), testId).toHaveCount(0);
        }
        await expect(visitor.getByRole('button', { name: 'Login' })).toHaveCount(0);
        await expect(visitor.locator('[data-testid^="favorite-toggle-"]')).toHaveCount(0);

        const nav = visitor.getByRole('navigation', { name: 'Pages in this link' });
        await nav.getByRole('link', { name: childTitle }).click();
        await expect(nav.getByRole('link', { name: childTitle })).toHaveAttribute(
          'aria-current',
          'page',
        );
        await expect(visitor).toHaveURL(new RegExp(`/s/${token}/[^/]+$`));
      });

      await test.step('the visitor stays inside the link', async () => {
        // The view reads only through the link and never sends the visitor
        // to the login page.
        expect(requested.filter((p) => /\/api\/(tree|search|pages)(\/|$)/.test(p))).toEqual([]);
        expect(requested.some((p) => p.includes(`/api/shared/${token}/`))).toBeTruthy();
        expect(shown.length, 'the page and the child').toBeGreaterThan(1);
        expect(shown.filter((p) => !p.includes(`/s/${token}`))).toEqual([]);
        // Searching needs an account.
        const search = await visitorContext.request.get(toAppPath('/api/search?q=Internal'));
        expect(search.status()).toBe(401);
      });

      await test.step('the admin sees the link and revokes it', async () => {
        await page.reload();
        const row = page.getByTestId('all-share-links-row').filter({ hasText: rootTitle });
        await expect(row).toHaveCount(1);
        await expect(row).toContainText('Active');
        // The admin sees a view count. Views are stored about once a minute,
        // so its value is covered by the component and view recorder tests.
        await expect(row.getByTestId('all-share-links-views')).toHaveText(/^\d+$/);
        await row.getByTestId('public-link-revoke-button').click();
        await page.getByTestId('public-link-revoke-confirm').click();
        await expect(row).toHaveCount(0);
      });

      await test.step('the revoked link shows the unavailable view', async () => {
        await visitor.reload();
        await expect(visitor.getByTestId('shared-link-unavailable')).toBeVisible();
        await expect(visitor.getByText('Section body text.')).toHaveCount(0);
        await visitor.goto(shareUrl);
        await expect(visitor.getByTestId('shared-link-unavailable')).toBeVisible();
        await expect(visitor).toHaveURL(new RegExp(`/s/${token}$`));
      });
    } finally {
      await visitorContext.close();
      await editorContext.close();
    }
  });
});

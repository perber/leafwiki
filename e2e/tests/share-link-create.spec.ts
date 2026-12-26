import { APIRequestContext, expect, request, test } from '@playwright/test';
import { createNodeViaApi, createPageViaApi, csrfHeader, loggedIn } from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import ViewPage from '../pages/ViewPage';
import { e2eBasePath, toAppPath } from '../pages/appPath';

const user = process.env.E2E_ADMIN_USER || 'admin';
const password = process.env.E2E_ADMIN_PASSWORD || 'admin';
const baseURL = process.env.E2E_BASE_URL || 'http://localhost:8080';

async function setShareLinksEnabled(admin: APIRequestContext, enabled: boolean) {
  const resp = await admin.put('/api/admin/settings/share-links', {
    headers: await csrfHeader(admin),
    data: { enabled },
  });
  expect(resp.ok(), `share links enabled=${enabled}`).toBeTruthy();
}

// Creating a public share link from the Share dialog (#1252). The /s viewer
// is a separate step, so the created link is checked through the shared
// read API with the token taken from the dialog.
test.describe('share link create', () => {
  let admin: APIRequestContext;
  let rootId: string;
  let childId: string;
  const stamp = Date.now();
  const slug = `share-create-${stamp}`;

  test.beforeAll(async () => {
    admin = await loggedIn();
    await setShareLinksEnabled(admin, true);
    rootId = await createPageViaApi(admin, {
      title: `Share Create ${stamp}`,
      slug,
      content: 'Root body text.',
    });
    childId = await createNodeViaApi(admin, {
      title: `Share Create Child ${stamp}`,
      slug: 'child',
      kind: 'page',
      parentId: rootId,
    });
  });

  test.afterAll(async () => {
    await setShareLinksEnabled(admin, false);
    await admin.dispose();
  });

  test('creates a subtree link that opens the page and its child without a session', async ({
    page,
  }) => {
    // A short laptop screen: the dialog is taller than this, so its body
    // has to scroll while Close stays in view.
    await page.setViewportSize({ width: 1280, height: 600 });
    await new LoginPage(page).loginViaApi(user, password);
    await page.goto(toAppPath(`/${slug}`));
    await expect(page.locator('article').getByText('Root body text.')).toBeVisible();

    await new ViewPage(page).clickPermalinkButton();
    const create = page.getByTestId('public-link-create-button');
    await expect(create).toBeEnabled();

    await page.getByTestId('public-link-include-children').click();
    await expect(page.getByTestId('public-link-subtree-warning')).toBeVisible();
    await expect(create).toBeDisabled();
    await page.getByTestId('public-link-confirm-subtree').click();

    // A custom day, a year ahead: the browser sends its local end of day.
    await page.getByTestId('public-link-expiry-select').click();
    await page.getByRole('option', { name: 'Custom date…' }).click();
    const nextYear = new Date();
    nextYear.setFullYear(nextYear.getFullYear() + 1);
    const pad = (n: number) => String(n).padStart(2, '0');
    const day = `${nextYear.getFullYear()}-${pad(nextYear.getMonth() + 1)}-${pad(nextYear.getDate())}`;
    await page.getByTestId('public-link-expiry-date').fill(day);
    // The body really scrolls here; otherwise Close in view proves nothing.
    const body = page.getByTestId('permalink-dialog-body');
    expect(await body.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    await expect(page.getByTestId('permalink-dialog-button-cancel')).toBeInViewport({ ratio: 1 });

    const created = page.waitForResponse(
      (r) => r.request().method() === 'POST' && /\/share-links$/.test(new URL(r.url()).pathname),
    );
    await create.click();
    const createdBody = await (await created).json();
    // The browser runs in the same timezone as this test.
    const expires = new Date(createdBody.link.expiresAt);
    expect(
      [
        expires.getFullYear(),
        expires.getMonth(),
        expires.getDate(),
        expires.getHours(),
        expires.getMinutes(),
      ],
      'expires at the end of the picked day',
    ).toEqual([nextYear.getFullYear(), nextYear.getMonth(), nextYear.getDate(), 23, 59]);

    const urlInput = page.getByTestId('public-link-url-input');
    await expect(urlInput).toBeVisible();
    await expect(page.getByTestId('public-link-shown-once-note')).toBeVisible();
    await expect(page.getByTestId('permalink-dialog-button-cancel')).toBeInViewport({ ratio: 1 });
    const shareUrl = await urlInput.inputValue();
    const origin = new URL(baseURL).origin;
    const match = new RegExp(`^${origin}${e2eBasePath}/s/([A-Za-z0-9_-]+)$`).exec(shareUrl);
    expect(match, `share URL ${shareUrl}`).not.toBeNull();
    const token = match![1];

    const anonymous = await request.newContext({ baseURL });
    try {
      const root = await anonymous.get(toAppPath(`/api/shared/${token}/page`));
      expect(root.status()).toBe(200);
      expect((await root.json()).content).toContain('Root body text.');
      const child = await anonymous.get(toAppPath(`/api/shared/${token}/pages/${childId}`));
      expect(child.status(), 'subtree link opens the child').toBe(200);
    } finally {
      await anonymous.dispose();
    }

    // Closing the dialog forgets the link; reopening starts a new one.
    await page.keyboard.press('Escape');
    await expect(urlInput).toHaveCount(0);
    await new ViewPage(page).clickPermalinkButton();
    await expect(page.getByTestId('public-link-create-button')).toBeVisible();
    await expect(page.getByTestId('public-link-url-input')).toHaveCount(0);
  });
});

// AC-L3: a link revoked from the page's list stops opening at once.
test.describe('share link revoke', () => {
  let admin: APIRequestContext;
  const stamp = Date.now();
  const slug = `share-revoke-${stamp}`;

  test.beforeAll(async () => {
    admin = await loggedIn();
    await setShareLinksEnabled(admin, true);
    await createPageViaApi(admin, {
      title: `Share Revoke ${stamp}`,
      slug,
      content: 'Revoke body text.',
    });
  });

  test.afterAll(async () => {
    await setShareLinksEnabled(admin, false);
    await admin.dispose();
  });

  test('revokes a link from the list, after which it no longer opens', async ({ page }) => {
    await new LoginPage(page).loginViaApi(user, password);
    await page.goto(toAppPath(`/${slug}`));
    await expect(page.locator('article').getByText('Revoke body text.')).toBeVisible();

    await new ViewPage(page).clickPermalinkButton();
    await expect(page.getByTestId('public-link-list-empty')).toBeVisible();
    await page.getByTestId('public-link-create-button').click();
    const shareUrl = await page.getByTestId('public-link-url-input').inputValue();
    const token = /\/s\/([A-Za-z0-9_-]+)$/.exec(shareUrl)![1];

    // The list stays collapsed behind its count after a create.
    const toggle = page.getByTestId('public-link-list-toggle');
    await expect(toggle).toHaveText('1 public link to this page');
    const items = page.getByTestId('public-link-list-item');
    await expect(items).toHaveCount(0);
    await toggle.click();
    await expect(items).toHaveCount(1);
    await expect(items.first()).toContainText('Active');
    await expect(page.getByTestId('public-link-list')).not.toContainText(token);

    const anonymous = await request.newContext({ baseURL });
    try {
      const before = await anonymous.get(toAppPath(`/api/shared/${token}/page`));
      expect(before.status(), 'the new link opens the page').toBe(200);

      await items.first().getByTestId('public-link-revoke-button').click();
      // Escape closes only the confirmation, not the share dialog.
      await page.keyboard.press('Escape');
      await expect(page.getByTestId('public-link-revoke-confirm')).toHaveCount(0);
      await expect(items).toHaveCount(1);

      await items.first().getByTestId('public-link-revoke-button').click();
      await page.getByTestId('public-link-revoke-confirm').click();
      await expect(page.getByText('Public link revoked')).toBeVisible();
      await expect(items).toHaveCount(0);
      await expect(page.getByTestId('public-link-list-empty')).toBeVisible();

      const after = await anonymous.get(toAppPath(`/api/shared/${token}/page`));
      expect(after.status(), 'the revoked link no longer opens').toBe(404);
    } finally {
      await anonymous.dispose();
    }
  });
});

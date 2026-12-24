import { APIRequestContext, expect, test } from '@playwright/test';
import { createNodeViaApi, createPageViaApi, csrfHeader, loggedIn } from '../helpers/apiContext';
import { toAppPath } from '../pages/appPath';

// A 1x1 PNG, so the shared view has a real image to load through the link.
const PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
  'base64',
);

async function setShareLinksEnabled(admin: APIRequestContext, enabled: boolean) {
  const resp = await admin.put('/api/admin/settings/share-links', {
    headers: await csrfHeader(admin),
    data: { enabled },
  });
  expect(resp.ok(), `share links enabled=${enabled}`).toBeTruthy();
}

async function createShareLink(admin: APIRequestContext, pageId: string, includeChildren: boolean) {
  const resp = await admin.post(`/api/pages/${pageId}/share-links`, {
    headers: await csrfHeader(admin),
    data: includeChildren ? { includeChildren: true, confirmSubtree: true } : {},
  });
  expect(resp.status(), 'create share link').toBe(201);
  return (await resp.json()).token as string;
}

async function setContent(admin: APIRequestContext, id: string, content: string) {
  const headers = await csrfHeader(admin);
  const current = await admin.get(`/api/pages/${id}`);
  expect(current.ok(), `read page ${id}`).toBeTruthy();
  const page = await current.json();
  const resp = await admin.put(`/api/pages/${id}`, {
    headers,
    data: {
      version: page.version,
      title: page.title,
      slug: page.slug,
      content,
      tags: [],
      properties: {},
    },
  });
  expect(resp.ok(), `update page ${id}`).toBeTruthy();
}

// The public viewer of share links (#1252): an anonymous visitor reads the
// shared page, reaches pages inside the link and sees every other page link
// as plain text, without ever being sent to the login page.
test.describe('shared view', () => {
  let admin: APIRequestContext;
  let rootId: string;
  let childId: string;
  let grandchildId: string;
  let otherId: string;
  const stamp = Date.now();
  const slug = `shared-root-${stamp}`;
  const otherSlug = `shared-other-${stamp}`;

  test.beforeAll(async () => {
    admin = await loggedIn();
    await setShareLinksEnabled(admin, true);
    otherId = await createPageViaApi(admin, {
      title: `Other ${stamp}`,
      slug: otherSlug,
      content: 'Other page.',
    });
    rootId = await createPageViaApi(admin, { title: `Shared Root ${stamp}`, slug, content: '' });
    childId = await createNodeViaApi(admin, {
      title: `Shared Child ${stamp}`,
      slug: 'child',
      kind: 'page',
      parentId: rootId,
    });
    await setContent(admin, childId, 'Child body text.');
    grandchildId = await createNodeViaApi(admin, {
      title: `Shared Grandchild ${stamp}`,
      slug: 'grandchild',
      kind: 'page',
      parentId: childId,
    });
    await setContent(admin, grandchildId, 'Grandchild body text.');

    const upload = await admin.post(`/api/pages/${rootId}/assets`, {
      headers: await csrfHeader(admin),
      multipart: { file: { name: 'pixel.png', mimeType: 'image/png', buffer: PNG } },
    });
    expect(upload.status(), 'upload image').toBe(201);
    const { file } = await upload.json();

    await setContent(
      admin,
      rootId,
      [
        'Root body text.',
        '',
        `[To the child](/${slug}/child) and [elsewhere](/${otherSlug}).`,
        '',
        `![pixel](${file})`,
      ].join('\n'),
    );
  });

  test.afterAll(async () => {
    await setShareLinksEnabled(admin, false);
    await admin.dispose();
  });

  test('a single-page link shows the page, other page links as plain text', async ({ page }) => {
    const token = await createShareLink(admin, rootId, false);
    const sharedRequests: string[] = [];
    page.on('request', (req) => {
      const path = new URL(req.url()).pathname;
      if (path.includes('/api/shared/')) sharedRequests.push(path);
    });

    await page.goto(toAppPath(`/s/${token}`));

    await expect(page.getByText('Root body text.')).toBeVisible();
    await expect(page.getByRole('heading', { name: `Shared Root ${stamp}` })).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/s/${token}$`));
    await expect(page).toHaveTitle(new RegExp(`^Shared Root ${stamp}`));
    // The child is outside a single-page link: as plain as an unrelated page.
    const article = page.locator('article');
    await expect(article.getByText('To the child')).toBeVisible();
    await expect(article.getByRole('link', { name: 'To the child' })).toHaveCount(0);
    await expect(article.getByRole('link', { name: 'elsewhere' })).toHaveCount(0);

    const image = article.getByRole('img', { name: 'pixel' });
    await expect(image).toHaveAttribute(
      'src',
      new RegExp(`/api/shared/${token}/assets/${rootId}/pixel\\.png`),
    );
    await expect.poll(() => image.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);
    expect(sharedRequests.some((p) => p.endsWith(`/api/shared/${token}/page`))).toBeTruthy();
  });

  test('a subtree link opens a child page inside the link', async ({ page }) => {
    const token = await createShareLink(admin, rootId, true);

    await page.goto(toAppPath(`/s/${token}`));
    await page.locator('article').getByRole('link', { name: 'To the child' }).click();

    await expect(page.getByText('Child body text.')).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/s/${token}/${childId}$`));
    await expect(page.locator('article').getByRole('link', { name: 'elsewhere' })).toHaveCount(0);

    await page.reload();
    await expect(page.getByText('Child body text.')).toBeVisible();
  });

  // A visitor who is also logged in to the wiki: the shared reads must not
  // carry the session or the CSRF token.
  test('a logged-in visitor reads through the link without the session', async ({ browser }) => {
    const token = await createShareLink(admin, rootId, false);
    const context = await browser.newContext({ storageState: await admin.storageState() });
    const page = await context.newPage();
    const requests: { path: string; type: string; headers: Record<string, string> }[] = [];
    page.on('request', async (req) => {
      requests.push({
        path: new URL(req.url()).pathname,
        type: req.resourceType(),
        headers: await req.allHeaders(),
      });
    });

    await page.goto(toAppPath(`/s/${token}`));
    const image = page.locator('article').getByRole('img', { name: 'pixel' });
    await expect.poll(() => image.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(1);

    const sharedReads = requests.filter(
      (r) => r.path.includes('/api/shared/') && (r.type === 'fetch' || r.type === 'xhr'),
    );
    expect(sharedReads.length).toBeGreaterThan(0);
    for (const r of sharedReads) {
      expect(r.headers.cookie, `cookie on ${r.path}`).toBeUndefined();
      expect(r.headers['x-csrf-token'], `csrf on ${r.path}`).toBeUndefined();
    }
    // Guards the check above: the same page does send the session elsewhere.
    expect(requests.some((r) => r.path.startsWith('/api/') && r.headers.cookie)).toBeTruthy();
    await context.close();
  });

  test('a subtree link reaches a grandchild through its navigation', async ({ page }) => {
    const token = await createShareLink(admin, rootId, true);

    await page.goto(toAppPath(`/s/${token}`));
    const nav = page.getByRole('navigation', { name: 'Pages in this link' });
    await expect(nav.getByRole('link', { name: `Shared Root ${stamp}` })).toHaveAttribute(
      'aria-current',
      'page',
    );
    // The link shares the root and what is below it, nothing beside it.
    await expect(nav.getByText(`Other ${stamp}`)).toHaveCount(0);
    await expect(nav.getByRole('link', { name: `Shared Grandchild ${stamp}` })).toHaveCount(0);

    await nav.getByRole('button', { name: `Expand Shared Child ${stamp}` }).click();
    await nav.getByRole('link', { name: `Shared Grandchild ${stamp}` }).click();

    await expect(page.getByText('Grandchild body text.')).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/s/${token}/${grandchildId}$`));
    await expect(nav.getByRole('link', { name: `Shared Grandchild ${stamp}` })).toHaveAttribute(
      'aria-current',
      'page',
    );
    await expect(nav).not.toContainText(token);

    // After a reload the way to the current page is expanded again.
    await page.reload();
    await expect(nav.getByRole('link', { name: `Shared Grandchild ${stamp}` })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  test('a sibling outside a subtree link is unavailable', async ({ page }) => {
    const token = await createShareLink(admin, rootId, true);

    await page.goto(toAppPath(`/s/${token}/${otherId}`));

    await expect(page.getByTestId('shared-link-unavailable')).toBeVisible();
    await expect(page.getByText('Other page.')).toHaveCount(0);
    await expect(page.getByRole('navigation')).toHaveCount(0);
  });

  test('a single-page link has no navigation', async ({ page }) => {
    const token = await createShareLink(admin, rootId, false);
    const treeRead = page.waitForResponse((r) => r.url().endsWith(`/api/shared/${token}/tree`));

    await page.goto(toAppPath(`/s/${token}`));

    await expect(page.getByText('Root body text.')).toBeVisible();
    expect((await treeRead).ok()).toBeTruthy();
    await expect(page.getByRole('navigation')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Show pages' })).toHaveCount(0);
  });

  // The tree read is the one shared read a single-page link does not make
  // visible; it must not carry the session or the token either.
  test('a logged-in visitor reads the tree of a link without the session or a Referer', async ({
    browser,
  }) => {
    const token = await createShareLink(admin, rootId, true);
    const context = await browser.newContext({ storageState: await admin.storageState() });
    const page = await context.newPage();
    const treeRead = page.waitForRequest((r) => r.url().endsWith(`/api/shared/${token}/tree`));

    await page.goto(toAppPath(`/s/${token}`));
    await expect(page.getByRole('navigation', { name: 'Pages in this link' })).toBeVisible();

    const headers = await (await treeRead).allHeaders();
    expect(headers.cookie).toBeUndefined();
    expect(headers['x-csrf-token']).toBeUndefined();
    expect(headers.referer).toBeUndefined();
    await context.close();
  });

  test('at phone width the navigation sits in a drawer', async ({ page }) => {
    const token = await createShareLink(admin, rootId, true);
    await page.setViewportSize({ width: 375, height: 700 });
    const noSideScroll = () =>
      page.evaluate(
        () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
      );

    await page.goto(toAppPath(`/s/${token}`));
    await expect(page.getByText('Root body text.')).toBeVisible();
    const nav = page.getByRole('navigation', { name: 'Pages in this link' });
    const open = page.getByRole('button', { name: 'Show pages' });
    await expect(nav).toHaveCount(0);
    await expect(open).toHaveAttribute('aria-expanded', 'false');
    expect(await noSideScroll()).toBeTruthy();

    await open.click();
    await expect(nav).toBeVisible();
    expect(await noSideScroll()).toBeTruthy();
    await nav.getByRole('link', { name: `Shared Child ${stamp}` }).click();

    await expect(page.getByText('Child body text.')).toBeVisible();
    await expect(nav).toHaveCount(0);
    await expect(open).toHaveAttribute('aria-expanded', 'false');
    expect(await noSideScroll()).toBeTruthy();
  });

  test('an unknown link shows the unavailable state, not the login page', async ({ page }) => {
    await page.goto(toAppPath(`/s/not-a-real-token-${stamp}`));

    await expect(page.getByTestId('shared-link-unavailable')).toBeVisible();
    await expect(page).toHaveURL(/\/s\/not-a-real-token-/);
  });
});

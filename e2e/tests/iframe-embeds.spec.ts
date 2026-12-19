import { Page, expect, test } from '@playwright/test';
import { createPageViaApi, loggedIn } from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import ViewPage from '../pages/ViewPage';
import { toAppPath } from '../pages/appPath';

const user = process.env.E2E_ADMIN_USER || 'admin';
const password = process.env.E2E_ADMIN_PASSWORD || 'admin';

// run.sh starts the server with --iframe-allowed-hosts=embed.e2e.test,localhost.
// localhost is listed on purpose: the wiki's own host is never framed, even
// when an admin allows it. The "Own host" case below only proves that rule
// when the run serves the wiki on localhost (the run.sh default); against
// another E2E_BASE_URL host it is just a host that is not allowed.
const allowedSrc = 'https://embed.e2e.test/video/1';

let slug: string;

test.beforeAll(async () => {
  const api = await loggedIn();
  slug = `iframe-embeds-${Date.now()}`;
  await createPageViaApi(api, {
    title: 'Iframe Embeds',
    slug,
    content: [
      '# Iframe Embeds',
      '',
      `<iframe src="${allowedSrc}" title="E2E video" sandbox="allow-top-navigation allow-forms" allow="camera" name="cookie"></iframe>`,
      '',
      '<iframe src="https://blocked.e2e.test/x" title="Blocked host"></iframe>',
      '',
      '<iframe src="https://localhost/x" title="Own host"></iframe>',
      '',
      '<iframe src="javascript:alert(1)" title="Script URL"></iframe>',
    ].join('\n'),
  });
  await api.dispose();
});

async function openIframePage(page: Page) {
  // The allowed host does not exist; answer it here so the frame loads.
  await page.route('https://embed.e2e.test/**', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<p>embedded</p>' }),
  );
  const loginPage = new LoginPage(page);
  await loginPage.loginViaApi(user, password);
  await new ViewPage(page).expectUserLoggedIn();
  await page.goto(toAppPath(`/${slug}`));
  await expect(page.locator('article>h1')).toHaveText('Iframe Embeds');
}

test('an iframe from an allowed host is framed with the attributes the wiki sets', async ({
  page,
}) => {
  await openIframePage(page);

  const frame = page.locator('article iframe');
  await expect(frame).toHaveCount(1);
  await expect(frame).toHaveAttribute('src', allowedSrc);
  await expect(frame).toHaveAttribute('title', 'E2E video');
  await expect(frame).toHaveAttribute(
    'sandbox',
    'allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-presentation',
  );
  await expect(frame).toHaveAttribute('allow', 'fullscreen; picture-in-picture; encrypted-media');
  await expect(frame).toHaveAttribute('referrerpolicy', 'strict-origin');
  await expect(frame).not.toHaveAttribute('name', /.*/);
  await expect(page.frameLocator('article iframe').locator('p')).toHaveText('embedded');
});

test('iframes from other hosts, the wiki itself and script URLs show a card instead', async ({
  page,
}) => {
  await openIframePage(page);

  const cards = page.locator('article .markdown-iframe-embed:not(:has(iframe))');
  await expect(cards).toHaveCount(3);
  await expect(cards.nth(0)).toContainText('Blocked host');
  await expect(cards.nth(0).locator('a')).toHaveAttribute('href', 'https://blocked.e2e.test/x');
  await expect(cards.nth(1)).toContainText('Own host');
  await expect(cards.nth(2)).toContainText('Script URL');
  await expect(cards.nth(2).locator('a')).toHaveCount(0);
});

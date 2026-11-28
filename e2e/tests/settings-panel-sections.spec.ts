import { Page, expect, test } from '@playwright/test';
import {
  createPageViaApi,
  loggedIn,
  setAlwaysShowToc,
  setPanelSections,
  uploadAttachmentViaApi,
} from '../helpers/apiContext';
import LoginPage from '../pages/LoginPage';
import ViewPage from '../pages/ViewPage';
import { toAppPath } from '../pages/appPath';

// Settings > Display > Page panel hides the Highlights and Attachments groups
// of the page side panel and its dropdown (#1877).

const user = process.env.E2E_ADMIN_USER || 'admin';
const password = process.env.E2E_ADMIN_PASSWORD || 'admin';
const fileName = 'notes.txt';

// Instance-wide settings: always reset them so other specs see the defaults.
test.afterEach(async () => {
  await setPanelSections({ showPanelHighlights: true, showPanelAttachments: true });
  await setAlwaysShowToc(false);
});

// A page with a highlight and an attachment; withHeading adds a heading so
// the panel (with "always show TOC") keeps something to show when both
// groups are hidden.
async function createPanelPage(prefix: string, { withHeading = true } = {}) {
  const api = await loggedIn();
  const slug = `${prefix}-${Date.now()}`;
  const id = await createPageViaApi(api, {
    title: 'Panel Settings Page',
    slug,
    content: [...(withHeading ? ['# Panel Settings Page'] : []), 'Some ==marked text== here.'].join(
      '\n\n',
    ),
  });
  await uploadAttachmentViaApi(api, id, fileName);
  await api.dispose();
  return slug;
}

const panelHighlights = (page: Page) =>
  page.getByTestId('toc-side-panel').locator('[data-testid^="toc-highlight-"]');
const panelDownloads = (page: Page) =>
  page.getByTestId('toc-side-panel').locator('[data-testid^="toc-download-"]');

async function login(page: Page) {
  await new LoginPage(page).loginViaApi(user, password);
  await new ViewPage(page).expectUserLoggedIn();
}

test('an admin hides the highlights; panel and dropdown drop them until shown again', async ({
  page,
}) => {
  const slug = await createPanelPage('panel-settings-highlights');
  await setAlwaysShowToc(true);
  await page.setViewportSize({ width: 1280, height: 900 });
  await login(page);

  await page.goto(toAppPath(`/${slug}`));
  await expect(panelHighlights(page)).toHaveText(['marked text']);

  await page.goto(toAppPath('/settings/display'));
  const checkbox = page.getByTestId('display-panel-section-highlights-checkbox');
  await expect(checkbox).toBeChecked();
  await checkbox.click();
  await expect(checkbox).not.toBeChecked();
  await expect(page.getByText('Page panel setting saved')).toBeVisible();

  await page.goto(toAppPath(`/${slug}`));
  await expect(page.locator('article mark', { hasText: 'marked text' })).toBeVisible();
  await expect(panelDownloads(page)).toHaveText([fileName]);
  await expect(panelHighlights(page)).toHaveCount(0);
  await expect(page.getByTestId('toc-side-panel').getByText('Highlights')).toHaveCount(0);

  // Below the panel breakpoint the same list sits in the subheader dropdown.
  await page.setViewportSize({ width: 1024, height: 800 });
  await page.getByRole('button', { name: 'On this page' }).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByTestId(`toc-dropdown-download-${fileName}`)).toBeVisible();
  await expect(menu.locator('[data-testid^="toc-dropdown-highlight-"]')).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(toAppPath('/settings/display'));
  await page.getByTestId('display-panel-section-highlights-checkbox').click();
  await expect(page.getByTestId('display-panel-section-highlights-checkbox')).toBeChecked();
  await expect(page.getByText('Page panel setting saved')).toBeVisible();

  await page.goto(toAppPath(`/${slug}`));
  await expect(panelHighlights(page)).toHaveText(['marked text']);
});

test('hidden attachments leave the panel and the dropdown, and come back when shown', async ({
  page,
}) => {
  const slug = await createPanelPage('panel-settings-attachments');
  await setAlwaysShowToc(true);
  await setPanelSections({ showPanelAttachments: false });
  await login(page);

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(toAppPath(`/${slug}`));
  await expect(panelHighlights(page)).toHaveText(['marked text']);
  await expect(panelDownloads(page)).toHaveCount(0);
  await expect(page.getByTestId('toc-side-panel').getByText('Attached Media')).toHaveCount(0);

  await page.setViewportSize({ width: 1024, height: 800 });
  await page.getByRole('button', { name: 'On this page' }).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByTestId('toc-dropdown-highlight-0')).toBeVisible();
  await expect(menu.locator('[data-testid^="toc-dropdown-download-"]')).toHaveCount(0);
  await page.keyboard.press('Escape');

  await setPanelSections({ showPanelAttachments: true });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.reload();
  await expect(panelDownloads(page)).toHaveText([fileName]);
});

test('hiding every group a page has removes the panel and the dropdown', async ({ page }) => {
  const slug = await createPanelPage('panel-settings-none', { withHeading: false });
  await setPanelSections({ showPanelHighlights: false, showPanelAttachments: false });
  await login(page);

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(toAppPath(`/${slug}`));
  await expect(page.locator('article mark', { hasText: 'marked text' })).toBeVisible();
  await expect(page.getByTestId('toc-side-panel')).toHaveCount(0);

  await page.setViewportSize({ width: 1024, height: 800 });
  await expect(
    page.getByRole('button', { name: /^(On this page|Highlights|Attached Media)$/ }),
  ).toHaveCount(0);
});

test('with both groups hidden the panel and dropdown keep only the headings', async ({ page }) => {
  const api = await loggedIn();
  const slug = `panel-settings-headings-${Date.now()}`;
  const id = await createPageViaApi(api, {
    title: 'Panel Headings Page',
    slug,
    content: '# Panel Headings Page\n\n## Kept Section\n\nSome ==marked text== here.\n',
  });
  await uploadAttachmentViaApi(api, id, fileName);
  await api.dispose();
  await setAlwaysShowToc(true);
  await setPanelSections({ showPanelHighlights: false, showPanelAttachments: false });
  await login(page);

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(toAppPath(`/${slug}`));
  const panel = page.getByTestId('toc-side-panel');
  await expect(panel.getByTestId('toc-entry-kept-section')).toBeVisible();
  await expect(panel.getByText('On this page')).toBeVisible();
  await expect(panelHighlights(page)).toHaveCount(0);
  await expect(panelDownloads(page)).toHaveCount(0);

  await page.setViewportSize({ width: 1024, height: 800 });
  await page.getByRole('button', { name: 'On this page' }).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByTestId('toc-dropdown-entry-kept-section')).toBeVisible();
  await expect(menu.locator('[data-testid^="toc-dropdown-highlight-"]')).toHaveCount(0);
  await expect(menu.locator('[data-testid^="toc-dropdown-download-"]')).toHaveCount(0);
  await page.keyboard.press('Escape');
});

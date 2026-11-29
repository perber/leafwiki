import test, { expect } from '@playwright/test';
import { browserFetch, createPage, expectOk } from '../helpers/api';
import EditPage from '../pages/EditPage';
import EditPageMetadataDialog from '../pages/EditPageMetadataDialog';
import LoginPage from '../pages/LoginPage';
import TreeView from '../pages/TreeView';
import ViewPage from '../pages/ViewPage';
import { toAppPath } from '../pages/appPath';

const user = process.env.E2E_ADMIN_USER || 'admin';
const password = process.env.E2E_ADMIN_PASSWORD || 'admin';

// German texts from locales/de: errors.json ("slug is reserved at the top
// level") and editor.json (pageEditor.saveErrorFallback). Checking German proves
// the backend message is translated, not echoed in English.
const reservedReasonDe =
  'Dieser Name kann für eine Seite auf oberster Ebene nicht verwendet werden';
const saveFallbackDe = 'Fehler beim Speichern der Seite';

async function loginInGerman(page: import('@playwright/test').Page) {
  await new LoginPage(page).loginViaApi(user, password);
  await new ViewPage(page).expectUserLoggedIn();
  expectOk(
    await browserFetch(page, '/api/user-settings', { method: 'PUT', body: { language: 'de' } }),
    'set language',
  );
  await page.reload();
}

async function openEditorFor(page: import('@playwright/test').Page, slug: string) {
  await page.goto(toAppPath(`/${slug}`));
  await page.locator('article').waitFor({ state: 'visible' });
  await new ViewPage(page).clickEditPageButton();
}

// language is a per-user server setting shared by every spec on this admin
// account; restore it like settings-language.spec.ts does.
test.afterEach(async ({ page }) => {
  await browserFetch(page, '/api/user-settings', {
    method: 'PUT',
    body: { language: 'en' },
  }).catch(() => {});
});

test.describe('Reserved top-level slugs', () => {
  test('creating a top-level page with a route name shows the translated reason under the slug', async ({
    page,
  }) => {
    await loginInGerman(page);

    await new TreeView(page).clickRootAddButton();
    await page.locator('input[data-testid="add-page-title-input"]').fill(`Verlauf ${Date.now()}`);
    await page.locator('input[data-testid="add-page-slug-input"]').fill('history');
    await page.locator('button[data-testid="add-page-dialog-button-no-redirect"]').click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText(reservedReasonDe)).toBeVisible();
    await expect(page.locator('input[data-testid="add-page-slug-input"]')).toHaveValue('history');
  });

  test('saving a top-level page renamed to a route name shows the translated reason in a toast', async ({
    page,
  }) => {
    const slug = `reserved-rename-${Date.now()}`;
    await loginInGerman(page);
    await createPage(page, { title: slug, slug, content: 'body' });

    await openEditorFor(page, slug);
    const editPage = new EditPage(page);
    await editPage.openMetadataDialog();
    const metadataDialog = new EditPageMetadataDialog(page);
    await metadataDialog.fillSlug('settings');
    await metadataDialog.submit();

    await page.locator('button[data-testid="save-page-button"]').click();
    await expect(page.getByText(reservedReasonDe)).toBeVisible();
    await expect(page.getByText(saveFallbackDe)).toHaveCount(0);

    // The page kept its slug on the server.
    expectOk(
      await browserFetch(page, `/api/pages/by-path?path=${encodeURIComponent(slug)}`),
      'page still at old path',
    );
  });

  test('a validation error without a translation keeps the translated save fallback', async ({
    page,
  }) => {
    const slug = `reserved-fallback-${Date.now()}`;
    await loginInGerman(page);
    await createPage(page, { title: slug, slug, content: 'body' });

    await openEditorFor(page, slug);
    // No UI path produces an untranslated field message on save today, so the
    // response is stubbed; it is the shape the backend sends for its plain
    // English validation messages.
    await page.route('**/api/pages/*', async (route) => {
      if (route.request().method() !== 'PUT') return route.fallback();
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({
          error: 'validation_error',
          fields: [{ field: 'title', message: 'Title is not acceptable here' }],
        }),
      });
    });

    await new EditPage(page).writeContent(' more');
    await page.locator('button[data-testid="save-page-button"]').click();
    await expect(page.getByText(saveFallbackDe)).toBeVisible();
    await expect(page.getByText('Title is not acceptable here')).toHaveCount(0);
  });
});

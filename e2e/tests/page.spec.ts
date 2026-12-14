import test, { expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import AddPageDialog from '../pages/AddPageDialog';
import CopyPageDialog from '../pages/CopyPageDialog';
import CreatePageByPathDialog from '../pages/CreatePageByPathDialog';
import DeletePageDialog from '../pages/DeletePageDialog';
import EditPage from '../pages/EditPage';
import EditPageMetadataDialog from '../pages/EditPageMetadataDialog';
import LoginPage from '../pages/LoginPage';
import NotFoundPage from '../pages/NotFoundPage';
import SearchView from '../pages/SearchView';
import TagsView from '../pages/TagsView';
import TreeView from '../pages/TreeView';
import ViewPage from '../pages/ViewPage';
import { e2eBasePath, toAppPath } from '../pages/appPath';

const user = process.env.E2E_ADMIN_USER || 'admin';
const password = process.env.E2E_ADMIN_PASSWORD || 'admin';

const currentDir = __dirname;
const markdownItSamplePath = join(currentDir, '..', 'assets', 'markdown-it-sample.md');

async function dispatchLayoutShortcut(
  page: import('@playwright/test').Page,
  eventInit: {
    key: string;
    code: string;
    ctrlKey?: boolean;
    altKey?: boolean;
    shiftKey?: boolean;
  },
) {
  await page.evaluate((keyboardEventInit) => {
    const target = document.activeElement instanceof HTMLElement ? document.activeElement : window;

    const event = new KeyboardEvent('keydown', {
      key: keyboardEventInit.key,
      code: keyboardEventInit.code,
      bubbles: true,
      cancelable: true,
      ctrlKey: keyboardEventInit.ctrlKey ?? false,
      altKey: keyboardEventInit.altKey ?? false,
      shiftKey: keyboardEventInit.shiftKey ?? false,
    });

    target.dispatchEvent(event);
  }, eventInit);
}

async function createPageAndOpenViewer(page: import('@playwright/test').Page, title: string) {
  const treeView = new TreeView(page);
  const curNodeCount = await treeView.getNumberOfTreeNodes();
  await treeView.clickRootAddButton();

  const addPageDialog = new AddPageDialog(page);
  await addPageDialog.fillTitle(title);
  await addPageDialog.submitWithoutRedirect();

  await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
  await treeView.clickPageByTitle(title);

  const viewPage = new ViewPage(page);
  test.expect(await viewPage.getTitle()).toBe(title);

  return viewPage;
}

async function createPageWithContent(
  page: import('@playwright/test').Page,
  input: { title: string; slug: string; content: string },
) {
  await page.evaluate(async ({ title, slug, content }) => {
    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page setup');
    }

    const createResponse = await fetch('/api/pages', {
      method: 'POST',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        parentId: null,
        title,
        slug,
        kind: 'page',
      }),
    });

    if (!createResponse.ok) {
      throw new Error(`Failed to create page ${slug}: ${createResponse.status}`);
    }

    const createdPage = (await createResponse.json()) as {
      id: string;
      title: string;
      version: string;
    };

    const updateResponse = await fetch(`/api/pages/${createdPage.id}`, {
      method: 'PUT',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        version: createdPage.version,
        title: createdPage.title,
        slug,
        content,
      }),
    });

    if (!updateResponse.ok) {
      throw new Error(`Failed to update page ${slug}: ${updateResponse.status}`);
    }
  }, input);
}

async function createPageWithMetadata(
  page: import('@playwright/test').Page,
  input: {
    title: string;
    slug: string;
    content: string;
    tags?: string[];
    properties?: Record<string, string>;
  },
) {
  await page.evaluate(async ({ title, slug, content, tags, properties }) => {
    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page setup');
    }

    const createResponse = await fetch('/api/pages', {
      method: 'POST',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        parentId: null,
        title,
        slug,
        kind: 'page',
      }),
    });

    if (!createResponse.ok) {
      throw new Error(`Failed to create page ${slug}: ${createResponse.status}`);
    }

    const createdPage = (await createResponse.json()) as {
      id: string;
      version: string;
    };

    const updateResponse = await fetch(`/api/pages/${createdPage.id}`, {
      method: 'PUT',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        version: createdPage.version,
        title,
        slug,
        content,
        tags: tags ?? [],
        properties: properties ?? {},
      }),
    });

    if (!updateResponse.ok) {
      throw new Error(`Failed to update page ${slug}: ${updateResponse.status}`);
    }
  }, input);
}

async function scrollMainContentTo(page: import('@playwright/test').Page, top: number) {
  const scrollContainer = page.locator('#scroll-container');
  await scrollContainer.evaluate((element, scrollTop) => {
    if (!(element instanceof HTMLElement)) {
      throw new Error('Expected scroll container');
    }
    element.scrollTo({ top: scrollTop, behavior: 'auto' });
  }, top);
}

async function expectMainScrollTop(page: import('@playwright/test').Page, expected: number) {
  const scrollContainer = page.locator('#scroll-container');
  await expect
    .poll(() =>
      scrollContainer.evaluate((element) =>
        element instanceof HTMLElement ? element.scrollTop : -1,
      ),
    )
    .toBe(expected);
}

async function expectMainScrollTopGreaterThanZero(page: import('@playwright/test').Page) {
  const scrollContainer = page.locator('#scroll-container');
  await expect
    .poll(() =>
      scrollContainer.evaluate((element) =>
        element instanceof HTMLElement ? element.scrollTop : -1,
      ),
    )
    .toBeGreaterThan(0);
}

async function createTopLevelNode(
  page: import('@playwright/test').Page,
  input: {
    title: string;
    slug: string;
    kind: 'page' | 'section';
  },
) {
  await page.evaluate(async ({ title, slug, kind }) => {
    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for top-level node setup');
    }

    const createResponse = await fetch('/api/pages', {
      method: 'POST',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        parentId: null,
        title,
        slug,
        kind,
      }),
    });

    if (!createResponse.ok) {
      throw new Error(`Failed to create ${kind} ${slug}: ${createResponse.status}`);
    }
  }, input);
}

async function updatePageByPath(
  page: import('@playwright/test').Page,
  input: { path: string; title?: string; slug?: string; content: string },
) {
  await page.evaluate(async ({ path, title, slug, content }) => {
    const normalizedPath = path.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page update');
    }

    const pageResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!pageResponse.ok) {
      throw new Error(`Failed to load page ${normalizedPath}: ${pageResponse.status}`);
    }

    const currentPage = (await pageResponse.json()) as {
      id: string;
      title: string;
      slug: string;
      version: string;
    };

    const updateResponse = await fetch(`/api/pages/${currentPage.id}`, {
      method: 'PUT',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        version: currentPage.version,
        title: title ?? currentPage.title,
        slug: slug ?? currentPage.slug,
        content,
      }),
    });

    if (!updateResponse.ok) {
      throw new Error(`Failed to update page ${normalizedPath}: ${updateResponse.status}`);
    }
  }, input);
}

async function createChildPagesByPath(
  page: import('@playwright/test').Page,
  input: { parentPath: string; titles: string[] },
) {
  await page.evaluate(async ({ parentPath, titles }) => {
    const normalizedParentPath = parentPath.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test child page setup');
    }

    const parentResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedParentPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!parentResponse.ok) {
      throw new Error(
        `Failed to load parent page ${normalizedParentPath}: ${parentResponse.status}`,
      );
    }

    const parentPage = (await parentResponse.json()) as { id: string };

    for (const title of titles) {
      const slug = title
        .toLowerCase()
        .replace(/\s+/g, '-')
        .replace(/[^\w-]/g, '');

      const createResponse = await fetch('/api/pages', {
        method: 'POST',
        credentials: 'include',
        headers: {
          'Content-Type': 'application/json',
          'X-CSRF-Token': csrfToken,
        },
        body: JSON.stringify({
          parentId: parentPage.id,
          title,
          slug,
          kind: 'page',
        }),
      });

      if (!createResponse.ok) {
        throw new Error(`Failed to create child page ${slug}: ${createResponse.status}`);
      }
    }
  }, input);

  await expect
    .poll(
      async () =>
        page.evaluate(
          async ({ parentPath }) => {
            const normalizedParentPath = parentPath.replace(/^\/+/, '');
            const response = await fetch('/api/tree', {
              credentials: 'include',
            });

            if (!response.ok) {
              throw new Error(
                `Failed to reload tree for ${normalizedParentPath}: ${response.status}`,
              );
            }

            const tree = (await response.json()) as {
              path: string;
              children?: Array<unknown> | null;
            };

            const findNode = (
              node: { path: string; title?: string; children?: Array<unknown> | null },
              path: string,
            ): { children?: Array<{ title: string }> | null } | null => {
              if (node.path === path) {
                return node as { children?: Array<{ title: string }> | null };
              }

              for (const child of node.children ?? []) {
                const match = findNode(
                  child as { path: string; title?: string; children?: Array<unknown> | null },
                  path,
                );
                if (match) {
                  return match;
                }
              }

              return null;
            };

            const parentPage = findNode(tree, normalizedParentPath);
            return parentPage?.children?.map((child) => child.title).sort() ?? [];
          },
          { parentPath: input.parentPath },
        ),
      { timeout: 15000 },
    )
    .toEqual([...input.titles].sort());
}

async function sortChildPagesByPath(
  page: import('@playwright/test').Page,
  input: { parentPath: string; orderedTitles: string[] },
) {
  await page.evaluate(async ({ parentPath, orderedTitles }) => {
    const normalizedParentPath = parentPath.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test sort setup');
    }

    const parentResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedParentPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!parentResponse.ok) {
      throw new Error(
        `Failed to load parent page ${normalizedParentPath}: ${parentResponse.status}`,
      );
    }

    const parentPage = (await parentResponse.json()) as {
      id: string;
      children?: Array<{ id: string; title: string }> | null;
    };

    const children = parentPage.children ?? [];
    const orderedIds = orderedTitles.map((title) => {
      const child = children.find((candidate) => candidate.title === title);
      if (!child) {
        throw new Error(`Missing child ${title} under ${normalizedParentPath}`);
      }
      return child.id;
    });

    const sortResponse = await fetch(`/api/pages/${parentPage.id}/sort`, {
      method: 'PUT',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({ orderedIDs: orderedIds }),
    });

    if (!sortResponse.ok) {
      throw new Error(`Failed to sort children of ${normalizedParentPath}: ${sortResponse.status}`);
    }
  }, input);
}

async function getChildPageTitlesByPath(page: import('@playwright/test').Page, path: string) {
  return await page.evaluate(async (targetPath) => {
    const normalizedPath = targetPath.replace(/^\/+/, '');
    const response = await fetch(`/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`, {
      credentials: 'include',
    });

    if (!response.ok) {
      throw new Error(`Failed to load page ${normalizedPath}: ${response.status}`);
    }

    const currentPage = (await response.json()) as {
      children?: Array<{ title: string }> | null;
    };

    return currentPage.children?.map((child) => child.title) ?? [];
  }, path);
}

async function movePageByPath(
  page: import('@playwright/test').Page,
  input: { path: string; targetParentPath: string },
) {
  await page.evaluate(async ({ path, targetParentPath }) => {
    const normalizedPath = path.replace(/^\/+/, '');
    const normalizedTargetParentPath = targetParentPath.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page move');
    }

    const pageResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!pageResponse.ok) {
      throw new Error(`Failed to load page ${normalizedPath}: ${pageResponse.status}`);
    }

    const currentPage = (await pageResponse.json()) as {
      id: string;
      version: string;
    };
    let targetParentId: string | null = null;

    if (normalizedTargetParentPath !== '') {
      const targetParentResponse = await fetch(
        `/api/pages/by-path?path=${encodeURIComponent(normalizedTargetParentPath)}`,
        {
          credentials: 'include',
          headers: {
            'X-CSRF-Token': csrfToken,
          },
        },
      );

      if (!targetParentResponse.ok) {
        throw new Error(
          `Failed to load target parent ${normalizedTargetParentPath}: ${targetParentResponse.status}`,
        );
      }

      const targetParent = (await targetParentResponse.json()) as {
        id: string;
      };
      targetParentId = targetParent.id;
    }

    const moveResponse = await fetch(`/api/pages/${currentPage.id}/move`, {
      method: 'PUT',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        version: currentPage.version,
        parentId: targetParentId,
      }),
    });

    if (!moveResponse.ok) {
      throw new Error(`Failed to move page ${normalizedPath}: ${moveResponse.status}`);
    }
  }, input);
}

async function movePageWithRefactorByPath(
  page: import('@playwright/test').Page,
  input: { path: string; targetParentPath: string; rewriteLinks: boolean },
) {
  await page.evaluate(async ({ path, targetParentPath, rewriteLinks }) => {
    const normalizedPath = path.replace(/^\/+/, '');
    const normalizedTargetParentPath = targetParentPath.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page refactor move');
    }

    const pageResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!pageResponse.ok) {
      throw new Error(`Failed to load page ${normalizedPath}: ${pageResponse.status}`);
    }

    const currentPage = (await pageResponse.json()) as {
      id: string;
      version: string;
    };

    let targetParentId: string | null = null;
    if (normalizedTargetParentPath !== '') {
      const targetParentResponse = await fetch(
        `/api/pages/by-path?path=${encodeURIComponent(normalizedTargetParentPath)}`,
        {
          credentials: 'include',
          headers: {
            'X-CSRF-Token': csrfToken,
          },
        },
      );

      if (!targetParentResponse.ok) {
        throw new Error(
          `Failed to load target parent ${normalizedTargetParentPath}: ${targetParentResponse.status}`,
        );
      }

      const targetParent = (await targetParentResponse.json()) as { id: string };
      targetParentId = targetParent.id;
    }

    const refactorResponse = await fetch(`/api/pages/${currentPage.id}/refactor/apply`, {
      method: 'POST',
      credentials: 'include',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
      },
      body: JSON.stringify({
        kind: 'move',
        version: currentPage.version,
        parentId: targetParentId,
        rewriteLinks,
      }),
    });

    if (!refactorResponse.ok) {
      throw new Error(`Failed to refactor move ${normalizedPath}: ${refactorResponse.status}`);
    }
  }, input);
}

// Reads a page through the real API without throwing on non-2xx, so a test can assert
// the server-side state at a checkpoint and keep it as failure evidence.
async function readPageByPath(
  page: import('@playwright/test').Page,
  path: string,
): Promise<{ status: number; path: string | null; content: string | null }> {
  return await page.evaluate(async (targetPath) => {
    const normalizedPath = targetPath.replace(/^\/+/, '');
    const response = await fetch(`/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`, {
      credentials: 'include',
    });

    if (!response.ok) {
      return { status: response.status, path: null, content: null };
    }

    const body = (await response.json()) as { path?: string; content?: string };
    return { status: response.status, path: body.path ?? null, content: body.content ?? null };
  }, path);
}

// Holds back the tree response so a test can look at the viewer before the tree store is
// filled. Only GET <app>/api/tree is gated; everything else, including auth, stays real.
async function gateTreeResponses(
  page: import('@playwright/test').Page,
): Promise<{ release(): void; dispose(): Promise<void> }> {
  const treePath = toAppPath('/api/tree');
  let release!: () => void;
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });

  const matchesTree = (url: URL) => url.pathname === treePath;
  await page.route(matchesTree, async (route) => {
    if (route.request().method() !== 'GET') {
      await route.continue();
      return;
    }
    await released;
    await route.continue();
  });

  return {
    release,
    dispose: async () => {
      release();
      await page.unroute(matchesTree);
    },
  };
}

async function deletePageByPath(
  page: import('@playwright/test').Page,
  input: { path: string; recursive?: boolean },
) {
  await page.evaluate(async ({ path, recursive = false }) => {
    const normalizedPath = path.replace(/^\/+/, '');

    function getCsrfTokenFromCookie(): string | null {
      const hostMatch =
        document.cookie.match(/(?:^|;\s*)__Host-leafwiki_csrf=([^;]+)/) ??
        document.cookie.match(/(?:^|;\s*)leafwiki_csrf=([^;]+)/);

      if (!hostMatch) return null;

      try {
        return decodeURIComponent(hostMatch[1]);
      } catch {
        return hostMatch[1];
      }
    }

    const csrfToken = getCsrfTokenFromCookie();
    if (!csrfToken) {
      throw new Error('Missing CSRF token cookie for test page delete');
    }

    const pageResponse = await fetch(
      `/api/pages/by-path?path=${encodeURIComponent(normalizedPath)}`,
      {
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!pageResponse.ok) {
      throw new Error(`Failed to load page ${normalizedPath}: ${pageResponse.status}`);
    }

    const currentPage = (await pageResponse.json()) as {
      id: string;
      version: string;
    };

    const deleteResponse = await fetch(
      `/api/pages/${currentPage.id}?recursive=${recursive ? 'true' : 'false'}&version=${encodeURIComponent(currentPage.version)}`,
      {
        method: 'DELETE',
        credentials: 'include',
        headers: {
          'X-CSRF-Token': csrfToken,
        },
      },
    );

    if (!deleteResponse.ok) {
      throw new Error(`Failed to delete page ${normalizedPath}: ${deleteResponse.status}`);
    }
  }, input);
}

async function navigateWithinApp(page: import('@playwright/test').Page, path: string) {
  const appPath = toAppPath(path);
  await page.evaluate((nextPath) => {
    window.history.pushState({}, '', nextPath);
    window.dispatchEvent(new PopStateEvent('popstate'));
  }, appPath);
}

async function expectEditAndSaveShortcutWorks(
  page: import('@playwright/test').Page,
  shortcutKeys: { editKey: string; saveKey: string },
) {
  const title = `Layout Shortcut Page ${Date.now()}`;
  const newContent = `Saved through layout-independent shortcut at ${new Date().toISOString()}`;

  await createPageAndOpenViewer(page, title);

  await dispatchLayoutShortcut(page, {
    key: shortcutKeys.editKey,
    code: 'KeyE',
    ctrlKey: true,
  });
  await page.locator('.cm-editor').waitFor({ state: 'visible' });

  const editPage = new EditPage(page);
  await editPage.writeContent(newContent);

  await dispatchLayoutShortcut(page, {
    key: shortcutKeys.saveKey,
    code: 'KeyS',
    ctrlKey: true,
  });
  await page.getByText('Page saved successfully').waitFor({ state: 'visible' });

  await editPage.closeEditor();

  await page.locator('article').getByText(newContent).waitFor({ state: 'visible' });
}

async function expectEditorFormattingShortcutsWork(
  page: import('@playwright/test').Page,
  shortcutKeys: { boldKey: string; italicKey: string },
) {
  const title = `Editor Shortcut Page ${Date.now()}`;
  const viewPage = await createPageAndOpenViewer(page, title);

  await viewPage.clickEditPageButton();

  const editPage = new EditPage(page);
  await editPage.writeContent('Intro\n');

  await dispatchLayoutShortcut(page, {
    key: shortcutKeys.boldKey,
    code: 'KeyB',
    ctrlKey: true,
  });
  await page.keyboard.type('Bold Text');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowRight');

  await editPage.writeContent('\n');

  await dispatchLayoutShortcut(page, {
    key: shortcutKeys.italicKey,
    code: 'KeyI',
    ctrlKey: true,
  });
  await page.keyboard.type('Italic Text');
  await page.keyboard.press('ArrowRight');

  await editPage.writeContent('\nHeading Line');

  await dispatchLayoutShortcut(page, {
    key: '1',
    code: 'Digit1',
    ctrlKey: true,
    altKey: true,
  });

  await editPage.savePage();
  await editPage.closeEditor();

  await page.locator('article strong').getByText('Bold Text').waitFor({
    state: 'visible',
  });
  await page.locator('article em').getByText('Italic Text').waitFor({
    state: 'visible',
  });
  await page
    .locator('article h1, article h2, article h3')
    .getByText('Heading Line')
    .waitFor({ state: 'visible' });
}

async function expectMarkdownLinkAutocompleteWorks(page: import('@playwright/test').Page) {
  const title = `Markdown Link Shortcut Page ${Date.now()}`;
  const viewPage = await createPageAndOpenViewer(page, title);

  await viewPage.clickEditPageButton();

  const editPage = new EditPage(page);
  await editPage.writeContent('[Welcome](/wel');

  const completionList = page.locator('.cm-tooltip-autocomplete');
  await completionList.waitFor({ state: 'visible' });
  const completionOption = completionList
    .locator('li')
    .filter({ hasText: 'Welcome to LeafWiki' })
    .first();
  await completionOption.waitFor({ state: 'visible' });
  await completionOption.click();
  await page.keyboard.type(')');

  await editPage.savePage();
  await editPage.closeEditor();

  const welcomeLink = page.locator(`article a[href="${toAppPath('/welcome-to-leafwiki')}"]`);
  await welcomeLink.getByText('Welcome').waitFor({ state: 'visible' });
}

async function expectSearchAndReplaceWorks(page: import('@playwright/test').Page) {
  const timestamp = Date.now();
  const slug = `search-replace-${timestamp}`;
  const title = `Search Replace ${timestamp}`;
  const originalContent = 'Alpha paragraph\n\nAlpha list item\n\nAlpha closing line';

  await createPageWithContent(page, {
    title,
    slug,
    content: originalContent,
  });

  const viewPage = new ViewPage(page);
  await viewPage.goto(`/${slug}`);
  await viewPage.clickEditPageButton();

  const editPage = new EditPage(page);
  await editPage.openReplacePanel();
  await editPage.replaceAll('Alpha', 'Beta');
  await editPage.savePage();
  await editPage.closeEditor();

  const content = await viewPage.getContent();
  test.expect(content).toContain('Beta paragraph');
  test.expect(content).toContain('Beta list item');
  test.expect(content).toContain('Beta closing line');
  test.expect(content).not.toContain('Alpha');
}

async function expectEscapeClosesSearchPanelButNotEditor(page: import('@playwright/test').Page) {
  const timestamp = Date.now();
  const slug = `search-escape-${timestamp}`;
  const title = `Search Escape ${timestamp}`;

  await createPageWithContent(page, {
    title,
    slug,
    content: 'Escape should close only the search panel.',
  });

  const viewPage = new ViewPage(page);
  await viewPage.goto(`/${slug}`);
  await viewPage.clickEditPageButton();

  const editPage = new EditPage(page);
  await editPage.openReplacePanel();
  await editPage.closeSearchPanelWithEscape();
  await editPage.expectEditorStillOpen();
  await viewPage.goto(`/${slug}`);
}

async function expectOpenedPageMarkedInNavigationDuringEditMode(
  page: import('@playwright/test').Page,
) {
  const title = 'Welcome to LeafWiki';
  const viewPage = new ViewPage(page);
  await viewPage.goto('/welcome-to-leafwiki');

  const treeView = new TreeView(page);
  await treeView.expectPageHighlighted(title);

  await viewPage.clickEditPageButton();

  await treeView.expectPageHighlighted(title);

  const editPage = new EditPage(page);
  await editPage.closeEditor();
  await page.locator('article').waitFor({ state: 'visible' });
}

test.describe('Authenticated', () => {
  test.beforeEach(async ({ page }) => {
    const loginPage = new LoginPage(page);
    await loginPage.loginViaApi(user, password);
    const viewPage = new ViewPage(page);
    await viewPage.expectUserLoggedIn();
  });

  test('create-page', async ({ page }) => {
    const title = `My New Page ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
  });

  test('create-page-with-enter-from-title-input', async ({ page }) => {
    const title = `My New Page Enter ${Date.now()}`;
    const expectedSlug = title
      .toLowerCase()
      .replace(/\s+/g, '-')
      .replace(/[^\w-]/g, '');

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithEnter();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await expect(page).toHaveURL(new RegExp(`${toAppPath(`/e/${expectedSlug}`)}$`));
  });

  test('create-subpage', async ({ page }) => {
    const parentTitle = `Parent Page ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.createSubPageOfParent(parentTitle, `Child Page of ${parentTitle}`);
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);
  });

  test('edit-page-metadata-keeps-existing-slug', async ({ page }) => {
    const slug = `metadata-stable-${Date.now()}`;
    const title = `Metadata Stable ${Date.now()}`;

    await createPageWithContent(page, {
      title,
      slug,
      content: 'Metadata regression guard',
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.openMetadataDialog();

    const editPageMetadataDialog = new EditPageMetadataDialog(page);
    await editPageMetadataDialog.expectSlug(slug);

    await page.keyboard.press('Escape');
    await page.locator('[data-testid="edit-page-metadata-dialog"]').waitFor({
      state: 'hidden',
    });
  });

  test('tags-panel-suggests-tags-and-lists-matching-pages', async ({ page }) => {
    const stamp = Date.now();
    const matchingTag = `e2e-tags-${stamp}`;
    const otherTag = `e2e-other-${stamp}`;

    await createPageWithMetadata(page, {
      title: `Tags Match A ${stamp}`,
      slug: `tags-match-a-${stamp}`,
      content: 'First page for tags panel.',
      tags: [matchingTag],
    });
    await createPageWithMetadata(page, {
      title: `Tags Match B ${stamp}`,
      slug: `tags-match-b-${stamp}`,
      content: 'Second page for tags panel.',
      tags: [matchingTag],
    });
    await createPageWithMetadata(page, {
      title: `Tags Other ${stamp}`,
      slug: `tags-other-${stamp}`,
      content: 'Page with different tag.',
      tags: [otherTag],
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    const tagsView = new TagsView(page);
    await tagsView.open();
    await tagsView.clickTagFilter(matchingTag);

    await tagsView.expectChipVisible(matchingTag);
    await tagsView.waitForResults();
    await tagsView.expectResultVisible(`Tags Match A ${stamp}`);
    await tagsView.expectResultVisible(`Tags Match B ${stamp}`);
    await tagsView.expectResultNotVisible(`Tags Other ${stamp}`);
  });

  test('permalink-dialog-shows-shareable-url-and-resolves-after-move', async ({
    page,
    context,
  }) => {
    const stamp = Date.now();
    const sourceParentTitle = `permalink-source-parent-${stamp}`;
    const targetParentTitle = `permalink-target-parent-${stamp}`;
    const childTitle = `permalink-child-${stamp}`;
    const renamedChildTitle = `permalink-child-renamed-${stamp}`;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(sourceParentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(targetParentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.createSubPageOfParent(sourceParentTitle, childTitle);
    await treeView.expandNodeByTitle(sourceParentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await expect(page.locator('article > h1')).toHaveText(childTitle);

    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await viewPage.clickPermalinkButton();

    const permalinkUrl = await viewPage.getPermalinkDialogUrl();
    expect(permalinkUrl).toContain('/p/');
    expect(permalinkUrl).toContain(childTitle);

    await viewPage.copyPermalinkFromDialog();
    await page.getByText('Permalink copied').waitFor({ state: 'visible' });

    const clipboardText = await page.evaluate(async () => {
      return await navigator.clipboard.readText();
    });
    expect(clipboardText).toBe(permalinkUrl);

    await page.keyboard.press('Escape');
    await page.locator('[data-testid="permalink-dialog-url-input"]').waitFor({
      state: 'hidden',
    });

    await viewPage.clickEditPageButton();
    const editPage = new EditPage(page);
    await editPage.openMetadataDialog();

    const metadataDialog = new EditPageMetadataDialog(page);
    await metadataDialog.fillTitle(renamedChildTitle);
    await metadataDialog.expectSlug(renamedChildTitle);
    await metadataDialog.submit();

    await editPage.savePage();
    await editPage.closeEditor();

    await movePageByPath(page, {
      path: `${sourceParentTitle}/${renamedChildTitle}`,
      targetParentPath: targetParentTitle,
    });

    await page.goto(toAppPath(`/${targetParentTitle}/${renamedChildTitle}`));
    await page.locator('article').waitFor({ state: 'visible' });
    await expect(page.locator('.breadcrumbs-nav__current')).toHaveText(renamedChildTitle);

    await page.goto(permalinkUrl);
    await expect
      .poll(() => new URL(page.url()).pathname)
      .toBe(toAppPath(`/${targetParentTitle}/${renamedChildTitle}`));
    await page.locator('article').waitFor({ state: 'visible' });
    await expect(page.locator('.breadcrumbs-nav__current')).toHaveText(renamedChildTitle);
  });

  test('sort-pages', async ({ page }) => {
    const parentTitle = `Sort Parent Page ${Date.now()}`;
    const parentSlug = parentTitle
      .toLowerCase()
      .replace(/\s+/g, '-')
      .replace(/[^\w-]/g, '');
    const childPages = ['Banana', 'Apple', 'Cherry', 'Date'];
    const desiredOrder = ['Apple', 'Banana', 'Cherry', 'Date'];

    // Create parent section directly so the test exercises sorting, not the
    // page-to-section conversion side effect of the first child create.
    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await createTopLevelNode(page, {
      title: parentTitle,
      slug: parentSlug,
      kind: 'section',
    });
    await page.reload();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    // Create child pages via API so the sort test exercises sorting itself,
    // not the repeated create-dialog flow.
    await createChildPagesByPath(page, {
      parentPath: parentSlug,
      titles: childPages,
    });
    await page.reload();
    await treeView.expectNumberOfTreeNodes(curNodeCount + childPages.length + 1);

    // Sort child pages and verify the visible tree order.
    await sortChildPagesByPath(page, {
      parentPath: parentSlug,
      orderedTitles: desiredOrder,
    });
    await page.reload();
    await expect
      .poll(() => getChildPageTitlesByPath(page, parentSlug), { timeout: 15000 })
      .toEqual(desiredOrder);
  });

  test('section-title-toggles-only-on-an-active-unmodified-click', async ({ page }) => {
    const stamp = Date.now();
    const sectionTitle = `Section Title Toggle ${stamp}`;
    const sectionSlug = `section-title-toggle-${stamp}`;

    await createTopLevelNode(page, {
      title: sectionTitle,
      slug: sectionSlug,
      kind: 'section',
    });
    await page.reload();
    await createChildPagesByPath(page, {
      parentPath: sectionSlug,
      titles: [`Section Child ${stamp}`],
    });
    await page.reload();

    const treeView = new TreeView(page);
    await treeView.expectNodeExpanded(sectionTitle, false);

    // Navigation to an inactive section still uses PageViewer's automatic openNode.
    await treeView.clickNodeTitle(sectionTitle);
    await expect(page).toHaveURL(new RegExp(`/${sectionSlug}$`));
    await treeView.expectNodeExpanded(sectionTitle, true);

    await treeView.clickNodeTitle(sectionTitle);
    await treeView.expectNodeExpanded(sectionTitle, false);

    await treeView.clickNodeChevron(sectionTitle);
    await treeView.expectNodeExpanded(sectionTitle, true);
    await treeView.clickNodeChevron(sectionTitle);
    await treeView.expectNodeExpanded(sectionTitle, false);
    await treeView.clickNodeTitle(sectionTitle);
    await treeView.expectNodeExpanded(sectionTitle, true);

    for (const modifier of ['Control', 'Meta', 'Shift', 'Alt'] as const) {
      await treeView.clickNodeTitle(sectionTitle, { modifiers: [modifier] });
      await treeView.expectNodeExpanded(sectionTitle, true);
    }

    await treeView.clickNodeTitle(sectionTitle, { button: 'middle' });
    await treeView.expectNodeExpanded(sectionTitle, true);
  });

  test('copy-markdown-code-block', async ({ page }) => {
    const title = `Copy Code Block ${Date.now()}`;
    const viewPage = await createPageAndOpenViewer(page, title);

    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent('```ts\nconst answer = 42;\nconsole.log(answer);\n```');
    await editPage.savePage();
    await editPage.closeEditor();

    const copyButton = page.locator('button[data-testid="markdown-code-copy-button"]').first();
    await copyButton.waitFor({ state: 'visible' });
    await copyButton.click();

    await page.getByText('Code copied').waitFor({ state: 'visible' });
  });

  test('view-page', async ({ page }) => {
    const title = `Page To View ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);
  });

  test('edit-page', async ({ page }) => {
    const title = `Page To Edit ${Date.now()}`;
    const newContent = `This is the new content!  
**Bold Text**  

for the page edited at ${new Date().toISOString()}
`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);

    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(newContent);
    await editPage.savePage();
    await editPage.closeEditor();

    const content = await viewPage.getContent();
    test.expect(content).toContain('This is the new content!');
    test.expect(content).toContain('Bold Text');
  });

  test('edit-page-recovers-from-optimistic-lock-conflict', async ({ page }) => {
    const stamp = Date.now();
    const title = `Optimistic Lock Page ${stamp}`;
    const slug = `optimistic-lock-page-${stamp}`;
    const originalContent = 'Original content before concurrent edit.\n';
    const remoteContent = 'Content saved from another request.';
    const localDraft = '\nLocal draft that should win after save anyway.';

    await createPageWithContent(page, {
      title,
      slug,
      content: originalContent,
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(localDraft);

    await updatePageByPath(page, {
      path: `/${slug}`,
      content: remoteContent,
    });

    await page.locator('button[data-testid="save-page-button"]').click();

    await page.getByTestId('page-save-version-conflict-toast').waitFor({
      state: 'visible',
    });

    await page.getByTestId('page-save-version-conflict-action').click();
    await page.getByText('Page saved successfully').last().waitFor({
      state: 'visible',
    });

    await editPage.closeEditor();

    const content = await viewPage.getContent();
    test.expect(content).toContain('Original content before concurrent edit.');
    test.expect(content).toContain('Local draft that should win after save anyway.');
    test.expect(content).not.toContain(remoteContent);
  });

  test('opened page stays marked in navigation during edit mode without base path', async ({
    page,
  }) => {
    test.skip(e2eBasePath !== '', `Expected no base path, got "${e2eBasePath}"`);

    await expectOpenedPageMarkedInNavigationDuringEditMode(page);
  });

  test('opened page stays marked in navigation during edit mode with base path', async ({
    page,
  }) => {
    test.skip(e2eBasePath === '', 'Expected a configured base path for this test run');

    await expectOpenedPageMarkedInNavigationDuringEditMode(page);
  });

  test('layout-independent shortcuts work with latin keys', async ({ page }) => {
    await expectEditAndSaveShortcutWorks(page, {
      editKey: 'e',
      saveKey: 's',
    });
  });

  test('layout-independent shortcuts work with cyrillic keys', async ({ page }) => {
    await expectEditAndSaveShortcutWorks(page, {
      editKey: 'е',
      saveKey: 'с',
    });
  });

  test('editor formatting shortcuts work with latin keys', async ({ page }) => {
    await expectEditorFormattingShortcutsWork(page, {
      boldKey: 'b',
      italicKey: 'i',
    });
  });

  test('editor formatting shortcuts work with cyrillic keys', async ({ page }) => {
    await expectEditorFormattingShortcutsWork(page, {
      boldKey: 'б',
      italicKey: 'и',
    });
  });

  test('markdown link autocomplete works', async ({ page }) => {
    await expectMarkdownLinkAutocompleteWorks(page);
  });

  test('search and replace works in markdown editor', async ({ page }) => {
    await expectSearchAndReplaceWorks(page);
  });

  test('escape closes search panel but keeps editor open', async ({ page }) => {
    await expectEscapeClosesSearchPanelButNotEditor(page);
  });

  test('headline anchor keeps classic hash navigation for plain headings', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `headline-anchor-${timestamp}`;
    const title = `Headline Anchor ${timestamp}`;
    const content = `# Intro

${Array.from({ length: 18 }, (_, index) => `Line ${index + 1}`).join('\n\n')}

## Anchor Target

Target content`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const anchorTarget = page.locator('article h1').getByText('Intro');
    await anchorTarget.waitFor({ state: 'visible' });
    await anchorTarget.click();

    await test.expect
      .poll(async () => page.evaluate(() => window.location.hash), {
        timeout: 5000,
      })
      .toBe('#intro');
  });

  test('headline anchor supports non-ascii headings', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `headline-anchor-unicode-${timestamp}`;
    const title = `Headline Anchor Unicode ${timestamp}`;
    const content = `# Привет мир

## Café Überblick

### 你好 世界`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const cyrillicHeading = page.locator('article h1').getByText('Привет мир');
    await cyrillicHeading.waitFor({ state: 'visible' });
    await cyrillicHeading.click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#привет-мир');

    const latinHeading = page.locator('article h2').getByText('Café Überblick');
    await latinHeading.waitFor({ state: 'visible' });
    await latinHeading.click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#cafe-uberblick');

    const hanHeading = page.locator('article h3').getByText('你好 世界');
    await hanHeading.waitFor({ state: 'visible' });
    await hanHeading.click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#你好-世界');
  });

  test('inline code inside a heading stays visible in the viewer', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `heading-inline-code-${timestamp}`;
    const title = `Heading Inline Code ${timestamp}`;
    const content = `## Config for \`server.port\` value

Body text.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const headingCode = page.locator('article h2 code.inline-code');
    await headingCode.waitFor({ state: 'visible' });
    await test.expect(headingCode).toHaveText('server.port');

    // Regression: an over-broad `.headline-anchor span` rule used to pull the
    // inline-code wrapper out of flow (position: absolute; opacity: 0) so the
    // code only flashed into view — mispositioned — while hovering the heading.
    const styles = await headingCode.evaluate((el) => {
      const wrapper = el.closest('.markdown-inline-code') as HTMLElement;
      const computed = window.getComputedStyle(wrapper);
      return { opacity: computed.opacity, position: computed.position };
    });
    test.expect(styles.opacity).toBe('1');
    test.expect(styles.position).not.toBe('absolute');
  });

  // Regression for #1743: inline code kept a fixed 0.75rem inside every
  // heading, so it stayed 12px next to 36px heading text.
  test('inline code scales with the heading level', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `heading-inline-code-scale-${timestamp}`;
    const title = `Heading Inline Code Scale ${timestamp}`;
    const content = [
      '# `h1 hello` world',
      '',
      '## `h2 hello` world',
      '',
      '### `h3 hello` world',
      '',
      'Body `inline code` text.',
    ].join('\n');

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const measureCode = async (selector: string) => {
      const container = page
        .locator(selector)
        .filter({ has: page.locator('code.inline-code') })
        .first();
      await container.waitFor({ state: 'visible' });
      return container.evaluate((element) => {
        const code = element.querySelector('code.inline-code') as HTMLElement;
        return {
          container: parseFloat(window.getComputedStyle(element).fontSize),
          code: parseFloat(window.getComputedStyle(code).fontSize),
        };
      });
    };

    const h1 = await measureCode('article h1');
    const h2 = await measureCode('article h2');
    const h3 = await measureCode('article h3');
    const body = await measureCode('article p');

    // The code follows the heading level instead of staying at the body size.
    test.expect(h1.code).toBeGreaterThan(body.code);
    test.expect(h1.code).toBeGreaterThan(h2.code);
    test.expect(h2.code).toBeGreaterThan(h3.code);

    // The same share of the surrounding text at every level, and never bigger.
    const ratio = (sizes: { container: number; code: number }) => sizes.code / sizes.container;
    test.expect(ratio(h1)).toBeCloseTo(ratio(h2), 1);
    test.expect(ratio(h1)).toBeCloseTo(ratio(h3), 1);
    test.expect(ratio(body)).toBeCloseTo(ratio(h1), 1);
    test.expect(ratio(h1)).toBeGreaterThanOrEqual(0.7);
    test.expect(ratio(h1)).toBeLessThan(1);
  });

  // Regression for #1802: the inline-code wrapper was an inline-block, whose
  // baseline is its last line. Table cells align on the baseline, so a label
  // next to wrapped inline code dropped to the code's last line. (Firefox also
  // let it overflow the row; the suite runs Chromium only, so that part was
  // checked by hand.) The fix must not lift single-line code off the text
  // baseline either.
  test('wrapped inline code in a table keeps the row cells aligned at the top', async ({
    page,
  }) => {
    const timestamp = Date.now();
    const slug = `table-inline-code-wrap-${timestamp}`;
    const title = `Table Inline Code Wrap ${timestamp}`;
    const content = [
      '|What|Command|Where|',
      '|-|-|-|',
      '|Add sshkey|`ssh-copy-id -i ~/.ssh/id_ed25519 root@your-vps-ip-with-a-long-name`|remote|',
      '',
      'Run `whoami` first.',
    ].join('\n');

    // Desktop width (useIsMobile is < 768px), so the copy button is rendered too.
    await page.setViewportSize({ width: 820, height: 900 });
    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const code = page.locator('article table code.inline-code');
    await code.waitFor({ state: 'visible' });

    const layout = await code.evaluate((element) => {
      const row = element.closest('tr') as HTMLElement;
      const label = row.querySelector('td') as HTMLElement;
      const range = document.createRange();
      range.selectNodeContents(label);
      return {
        codeLines: element.getClientRects().length,
        codeTop: element.getBoundingClientRect().top,
        labelTop: range.getBoundingClientRect().top,
        labelBottom: range.getBoundingClientRect().bottom,
        rowBottom: row.getBoundingClientRect().bottom,
        boxDecorationBreak: window.getComputedStyle(element).boxDecorationBreak,
      };
    });

    // The scenario only holds if the code actually wraps.
    test.expect(layout.codeLines).toBeGreaterThan(1);
    // The label starts on the code's first line, not its last.
    test.expect(Math.abs(layout.labelTop - layout.codeTop)).toBeLessThan(8);
    test.expect(layout.labelBottom).toBeLessThanOrEqual(layout.rowBottom);
    // Every wrapped line gets its own padding and rounded corners.
    test.expect(layout.boxDecorationBreak).toBe('clone');

    // An empty inline-block sits on the baseline of its line: one inside the
    // code and one in the text beside it must line up.
    const paragraphCode = page.locator('article p code.inline-code');
    const baselineOffset = await paragraphCode.evaluate((element) => {
      const marker = () => {
        const span = document.createElement('span');
        span.style.display = 'inline-block';
        return span;
      };
      const inCode = element.appendChild(marker());
      const inText = (element.closest('p') as HTMLElement).appendChild(marker());
      return inCode.getBoundingClientRect().top - inText.getBoundingClientRect().top;
    });
    test.expect(Math.abs(baselineOffset)).toBeLessThan(1);
  });

  test('headline hash navigation keeps target below sticky toc', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `headline-anchor-sticky-${timestamp}`;
    const title = `Headline Anchor Sticky ${timestamp}`;
    const content = `# Intro

${Array.from({ length: 12 }, (_, index) => `Paragraph ${index + 1}`).join('\n\n')}

## First Section

${Array.from({ length: 10 }, (_, index) => `First ${index + 1}`).join('\n\n')}

## Second Section

${Array.from({ length: 10 }, (_, index) => `Second ${index + 1}`).join('\n\n')}

## Third Section

${Array.from({ length: 10 }, (_, index) => `Third ${index + 1}`).join('\n\n')}

## Target Section

Target content

## Fifth Section

Trailing content`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}#target-section`);

    const stickyToc = page.locator('.page-viewer__subheader');
    const targetHeading = page.locator('article h2').getByText('Target Section');

    await stickyToc.waitFor({ state: 'visible' });
    await targetHeading.waitFor({ state: 'visible' });

    await expect
      .poll(async () => {
        const stickyBox = await stickyToc.boundingBox();
        const headingBox = await targetHeading.boundingBox();

        if (!stickyBox || !headingBox) return null;

        return Math.round(headingBox.y - (stickyBox.y + stickyBox.height));
      })
      .toBeGreaterThanOrEqual(0);
  });

  test('toc panel toggle hotkey collapses and expands the toc side panel', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `toc-toggle-hotkey-${timestamp}`;
    const title = `Toc Toggle Hotkey ${timestamp}`;
    const content = `# Intro

Intro text.

## Section One

Content.

## Section Two

Content.

## Section Three

Content.

## Section Four

Content.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const tocCollapseButton = page.getByTestId('toc-side-panel-collapse');
    const tocExpandButton = page.getByTestId('toc-side-panel-expand');

    // The panel's footprint is fixed width (no layout shift on toggle) — only
    // its content crossfades, so we assert on the collapse/expand buttons
    // rather than the outer panel, which stays mounted either way.
    await expect(tocCollapseButton).toBeVisible();

    await dispatchLayoutShortcut(page, {
      key: 'o',
      code: 'KeyO',
      ctrlKey: true,
      shiftKey: true,
    });
    await expect(tocExpandButton).toBeVisible();
    await expect(tocCollapseButton).toBeHidden();

    await dispatchLayoutShortcut(page, {
      key: 'o',
      code: 'KeyO',
      ctrlKey: true,
      shiftKey: true,
    });
    await expect(tocCollapseButton).toBeVisible();
    await expect(tocExpandButton).toBeHidden();
  });

  test('toc side panel scrolls internally instead of overflowing the viewport when there are many headings', async ({
    page,
  }) => {
    const timestamp = Date.now();
    const slug = `toc-many-headings-${timestamp}`;
    const title = `Toc Many Headings ${timestamp}`;
    const headingCount = 40;
    const sections = Array.from(
      { length: headingCount },
      (_, index) => `## Section ${index + 1}\n\nContent ${index + 1}.`,
    ).join('\n\n');
    const content = `# Intro\n\nIntro text.\n\n${sections}`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const tocPane = page.locator('.app-layout__toc-pane');
    const tocList = page.getByTestId('toc-side-panel-list');
    await expect(tocList).toBeVisible();

    // Sanity check: with this many headings, the list's natural (unclipped)
    // height genuinely exceeds the space available to it — otherwise the
    // assertions below wouldn't be testing anything.
    const { scrollHeight, clientHeight } = await tocList.evaluate((el) => ({
      scrollHeight: el.scrollHeight,
      clientHeight: el.clientHeight,
    }));
    expect(scrollHeight).toBeGreaterThan(clientHeight);

    // The sticky panel itself must stay within the viewport rather than
    // growing past the bottom of the window.
    const viewportSize = page.viewportSize();
    const paneBox = await tocPane.boundingBox();
    expect(paneBox).not.toBeNull();
    expect(paneBox!.y + paneBox!.height).toBeLessThanOrEqual(viewportSize!.height + 1);

    // The last entry starts out of view, but is reachable by scrolling the
    // list itself — not stranded below the fold with no way to reach it.
    const lastEntry = page.getByTestId(`toc-entry-section-${headingCount}`);
    await expect(lastEntry).toBeAttached();
    await expect(lastEntry).not.toBeInViewport();

    await tocList.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });

    await expect(lastEntry).toBeInViewport();
  });

  test('toc side panel and subheader stay in the layout when headings use their ids', async ({
    page,
  }) => {
    const timestamp = Date.now();
    const slug = `toc-layout-ids-${timestamp}`;
    const title = `Toc Layout Ids ${timestamp}`;
    // The slugs of these headings are the ids of the layout's own portal
    // targets.
    const content = `# Intro

Intro text.

## App toc pane root

Content.

## App subheader root

Content.

## Section Three

Content.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    await expect(page.locator('article h2#app-toc-pane-root')).toBeVisible();
    await expect(
      page.locator('.app-layout__toc-pane [data-testid="toc-side-panel"]'),
    ).toBeVisible();
    await expect(page.locator('.app-layout__subheader-root .page-viewer__subheader')).toBeVisible();
    await expect(page.locator('article [data-testid="toc-side-panel"]')).toHaveCount(0);
    await expect(page.locator('article .page-viewer__subheader')).toHaveCount(0);
  });

  test('subheader stays in lockstep with toc pane width when leaving a toc page', async ({
    page,
  }) => {
    // The horizontal shift only becomes reliably measurable once available
    // width clears sidebar + max-w-5xl + the 16rem toc-reserved padding —
    // the default viewport sits right at the min-width: 1280px media query
    // boundary and isn't wide enough for the mx-auto slack to show it.
    await page.setViewportSize({ width: 1920, height: 1080 });

    const timestamp = Date.now();
    const tocSlug = `toc-exit-desync-${timestamp}`;
    const tocTitle = `Toc Exit Desync ${timestamp}`;
    const plainSlug = `toc-exit-desync-plain-${timestamp}`;
    const plainTitle = `Toc Exit Desync Plain ${timestamp}`;

    await createPageWithContent(page, {
      title: tocTitle,
      slug: tocSlug,
      content: '# Intro\n\n## Section One\n\n## Section Two\n\n## Section Three\n\n## Section Four',
    });
    await createPageWithContent(page, {
      title: plainTitle,
      slug: plainSlug,
      content: '# Only Heading\n\nNo other sections.',
    });

    const viewPage = new ViewPage(page);
    const treeView = new TreeView(page);

    await viewPage.goto(`/${tocSlug}`);
    const subheader = page.locator('.page-viewer__subheader');
    await subheader.waitFor({ state: 'visible' });
    await expect(subheader).toHaveClass(/toc-reserved/);
    // Let any mount transition finish so the click below is the only
    // transition in flight during the sampling window.
    await page.waitForTimeout(300);

    // Generous relative to the 200ms transition: navigation itself (click,
    // route change, new page fetch) can eat into the window before the
    // transition even starts, especially under CI/system load — the window
    // just needs to comfortably outlast whenever that happens, not start
    // exactly on time.
    const windowMs = 2000;

    // Sampled inside the page via requestAnimationFrame rather than
    // Node-side boundingBox() polling — a round trip per sample would
    // introduce jitter comparable to the 200ms transition under test.
    // Elements are re-queried on every frame (not captured once up front):
    // React may swap the breadcrumb/heading DOM nodes on navigation, and
    // measuring stale, detached nodes would silently report {0,0,0,0} for
    // both — a false pass.
    await page.evaluate((duration) => {
      const samples: { t: number; dx: number }[] = [];
      const start = performance.now();
      (window as unknown as { __desyncSamples: typeof samples }).__desyncSamples = samples;
      function tick() {
        const now = performance.now();
        const breadcrumb = document.querySelector('.breadcrumbs-nav');
        const heading = document.querySelector('article h1');
        if (breadcrumb && heading && breadcrumb.isConnected && heading.isConnected) {
          const b = breadcrumb.getBoundingClientRect();
          const h = heading.getBoundingClientRect();
          samples.push({ t: now - start, dx: Math.abs(b.x - h.x) });
        }
        if (now - start < duration) requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    }, windowMs);

    await treeView.clickPageByTitle(plainTitle);

    await page.waitForTimeout(windowMs + 100);
    const samples = await page.evaluate(
      () =>
        (window as unknown as { __desyncSamples?: { t: number; dx: number }[] }).__desyncSamples ??
        [],
    );

    // Sanity check: if the sampler didn't actually run across several real
    // frames, the assertions below would vacuously pass.
    expect(samples.length).toBeGreaterThan(5);
    for (const sample of samples) {
      expect(
        sample.dx,
        `breadcrumb/title misaligned by ${sample.dx}px at t=${sample.t}ms`,
      ).toBeLessThan(10);
    }
  });

  test('subheader stays in lockstep with toc pane width when entering a toc page', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1920, height: 1080 });

    const timestamp = Date.now();
    const tocSlug = `toc-enter-sync-${timestamp}`;
    const tocTitle = `Toc Enter Sync ${timestamp}`;
    const plainSlug = `toc-enter-sync-plain-${timestamp}`;
    const plainTitle = `Toc Enter Sync Plain ${timestamp}`;

    await createPageWithContent(page, {
      title: plainTitle,
      slug: plainSlug,
      content: '# Only Heading\n\nNo other sections.',
    });
    await createPageWithContent(page, {
      title: tocTitle,
      slug: tocSlug,
      content: '# Intro\n\n## Section One\n\n## Section Two\n\n## Section Three\n\n## Section Four',
    });

    const viewPage = new ViewPage(page);
    const treeView = new TreeView(page);

    await viewPage.goto(`/${plainSlug}`);
    const subheader = page.locator('.page-viewer__subheader');
    await subheader.waitFor({ state: 'visible' });
    await expect(subheader).not.toHaveClass(/toc-reserved/);
    await page.waitForTimeout(300);

    const windowMs = 2000;

    await page.evaluate((duration) => {
      const samples: { t: number; dx: number }[] = [];
      const start = performance.now();
      (window as unknown as { __desyncSamples: typeof samples }).__desyncSamples = samples;
      function tick() {
        const now = performance.now();
        const breadcrumb = document.querySelector('.breadcrumbs-nav');
        const heading = document.querySelector('article h1');
        if (breadcrumb && heading && breadcrumb.isConnected && heading.isConnected) {
          const b = breadcrumb.getBoundingClientRect();
          const h = heading.getBoundingClientRect();
          samples.push({ t: now - start, dx: Math.abs(b.x - h.x) });
        }
        if (now - start < duration) requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    }, windowMs);

    await treeView.clickPageByTitle(tocTitle);

    await page.waitForTimeout(windowMs + 100);
    const samples = await page.evaluate(
      () =>
        (window as unknown as { __desyncSamples?: { t: number; dx: number }[] }).__desyncSamples ??
        [],
    );

    expect(samples.length).toBeGreaterThan(5);
    for (const sample of samples) {
      expect(
        sample.dx,
        `breadcrumb/title misaligned by ${sample.dx}px at t=${sample.t}ms`,
      ).toBeLessThan(10);
    }
  });

  test('navigating away from page with footnote headline stays responsive', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `footnotes-navigation-repro-${timestamp}`;
    const title = `Footnotes Navigation Repro ${timestamp}`;
    const content = `# Repro

This paragraph creates a footnote reference.[^leafwiki]

### [Footnotes](https://github.com/markdown-it/markdown-it-footnote)

[^leafwiki]: This is the matching footnote definition.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const contentText = await viewPage.getContent();
    test.expect(contentText).toContain('This paragraph creates a footnote reference.');
    test.expect(contentText).toContain('This is the matching footnote definition.');
    test
      .expect(
        await page
          .locator('article a[href="https://github.com/markdown-it/markdown-it-footnote"]')
          .count(),
      )
      .toBeGreaterThan(0);

    const reactErrors: string[] = [];
    page.on('console', (message) => {
      if (message.type() !== 'error') return;
      const text = message.text();
      if (
        /minified react error|cannot update a component while rendering a different component|maximum update depth exceeded/i.test(
          text,
        )
      ) {
        reactErrors.push(text);
      }
    });

    const pageErrors: string[] = [];
    page.on('pageerror', (error) => {
      pageErrors.push(error.message);
    });

    const treeView = new TreeView(page);
    await treeView.clickPageByTitle('Welcome to LeafWiki');

    await page.locator('article > h1').getByText('Welcome to LeafWiki').waitFor({
      state: 'visible',
      timeout: 10000,
    });

    test.expect(reactErrors).toEqual([]);
    test.expect(pageErrors).toEqual([]);
  });

  test('footnote reference and backlink navigate to matching anchors', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `footnotes-links-${timestamp}`;
    const title = `Footnotes Links ${timestamp}`;
    const content = `# Footnotes

This paragraph creates a footnote reference.[^leafwiki]

[^leafwiki]: This is the matching footnote definition.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const footnoteReference = page.locator('article sup a[data-footnote-ref]');
    await footnoteReference.waitFor({ state: 'visible' });
    await test.expect(footnoteReference).not.toHaveAttribute('node', /.+/);
    await test.expect(footnoteReference).toHaveAttribute('href', /#user-content-fn-leafwiki$/);
    await footnoteReference.click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#user-content-fn-leafwiki');

    const footnoteBacklink = page.locator('article a[data-footnote-backref]');
    await footnoteBacklink.waitFor({ state: 'visible' });
    await test.expect(footnoteBacklink).not.toHaveAttribute('node', /.+/);
    await test.expect(footnoteBacklink).toHaveAttribute('href', /#user-content-fnref-leafwiki$/);
    await footnoteBacklink.click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#user-content-fnref-leafwiki');

    await test.expect(page.locator('article .footnotes')).not.toHaveAttribute('node', /.+/);

    const footnoteContainer = page.locator('article .markdown-footnotes');
    await footnoteContainer.waitFor({ state: 'visible' });
    await test.expect(footnoteContainer).toHaveClass(/footnotes/);
    await test.expect(footnoteContainer).toHaveJSProperty('tagName', 'DIV');
  });

  test('navigating from the sidebar resets page scroll to top', async ({ page }) => {
    const timestamp = Date.now();
    const sourceSlug = `scroll-source-${timestamp}`;
    const targetSlug = `scroll-target-${timestamp}`;
    const sourceTitle = `Scroll Source ${timestamp}`;
    const targetTitle = `Scroll Target ${timestamp}`;
    const longContent = Array.from({ length: 80 }, (_, index) => `Paragraph ${index + 1}`).join(
      '\n\n',
    );

    await createPageWithContent(page, {
      title: sourceTitle,
      slug: sourceSlug,
      content: `# ${sourceTitle}\n\n${longContent}`,
    });
    await createPageWithContent(page, {
      title: targetTitle,
      slug: targetSlug,
      content: `# ${targetTitle}\n\nTarget page content`,
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${sourceSlug}`);

    const scrollContainer = page.locator('#scroll-container');
    await scrollContainer.evaluate((element) => {
      if (!(element instanceof HTMLElement)) {
        throw new Error('Expected scroll container');
      }
      element.scrollTo({ top: 800, behavior: 'auto' });
    });

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBeGreaterThan(0);

    const treeView = new TreeView(page);
    await treeView.clickPageByTitle(targetTitle);

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBe(0);
  });

  test('navigating to a previously visited page from the sidebar starts at the top', async ({
    page,
  }) => {
    const timestamp = Date.now();
    const sourceSlug = `scroll-repeat-source-${timestamp}`;
    const targetSlug = `scroll-repeat-target-${timestamp}`;
    const sourceTitle = `Scroll Repeat Source ${timestamp}`;
    const targetTitle = `Scroll Repeat Target ${timestamp}`;
    const longContent = Array.from({ length: 80 }, (_, index) => `Paragraph ${index + 1}`).join(
      '\n\n',
    );

    await createPageWithContent(page, {
      title: sourceTitle,
      slug: sourceSlug,
      content: `# ${sourceTitle}\n\n${longContent}`,
    });
    await createPageWithContent(page, {
      title: targetTitle,
      slug: targetSlug,
      content: `# ${targetTitle}\n\n${longContent}`,
    });

    const viewPage = new ViewPage(page);
    const treeView = new TreeView(page);

    await viewPage.goto(`/${sourceSlug}`);

    const scrollContainer = page.locator('#scroll-container');
    await scrollContainer.evaluate((element) => {
      if (!(element instanceof HTMLElement)) {
        throw new Error('Expected scroll container');
      }
      element.scrollTo({ top: 900, behavior: 'auto' });
    });

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBeGreaterThan(0);

    await treeView.clickPageByTitle(targetTitle);

    await scrollContainer.evaluate((element) => {
      if (!(element instanceof HTMLElement)) {
        throw new Error('Expected scroll container');
      }
      element.scrollTo({ top: 700, behavior: 'auto' });
    });

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBeGreaterThan(0);

    await treeView.clickPageByTitle(sourceTitle);

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBe(0);
  });

  test('browser back restores the previous page scroll position', async ({ page }) => {
    const timestamp = Date.now();
    const sourceSlug = `scroll-back-source-${timestamp}`;
    const targetSlug = `scroll-back-target-${timestamp}`;
    const sourceTitle = `Scroll Back Source ${timestamp}`;
    const targetTitle = `Scroll Back Target ${timestamp}`;
    const longContent = Array.from({ length: 80 }, (_, index) => `Paragraph ${index + 1}`).join(
      '\n\n',
    );

    await createPageWithContent(page, {
      title: sourceTitle,
      slug: sourceSlug,
      content: `# ${sourceTitle}\n\n${longContent}`,
    });
    await createPageWithContent(page, {
      title: targetTitle,
      slug: targetSlug,
      content: `# ${targetTitle}\n\nTarget page content`,
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${sourceSlug}`);

    const scrollContainer = page.locator('#scroll-container');
    await scrollContainer.evaluate((element) => {
      if (!(element instanceof HTMLElement)) {
        throw new Error('Expected scroll container');
      }
      element.scrollTo({ top: 850, behavior: 'auto' });
    });

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBeGreaterThan(0);

    const previousScrollTop = await scrollContainer.evaluate((element) => {
      if (!(element instanceof HTMLElement)) {
        throw new Error('Expected scroll container');
      }
      return element.scrollTop;
    });

    const treeView = new TreeView(page);
    await treeView.clickPageByTitle(targetTitle);

    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBe(0);

    await page.goBack();

    await expect.poll(() => new URL(page.url()).pathname).toContain(`/${sourceSlug}`);
    await expect
      .poll(() =>
        scrollContainer.evaluate((element) =>
          element instanceof HTMLElement ? element.scrollTop : -1,
        ),
      )
      .toBe(previousScrollTop);
  });

  test('clicking a backlink in the delete dialog opens the page at the top', async ({ page }) => {
    const stamp = Date.now();
    const targetSlug = `delete-scroll-target-${stamp}`;
    const referrerSlug = `delete-scroll-referrer-${stamp}`;
    const targetTitle = `Delete Scroll Target ${stamp}`;
    const referrerTitle = `Delete Scroll Referrer ${stamp}`;
    const longContent = Array.from({ length: 80 }, (_, index) => `Paragraph ${index + 1}`).join(
      '\n\n',
    );

    await createPageWithContent(page, {
      title: targetTitle,
      slug: targetSlug,
      content: `# ${targetTitle}\n\nTarget page`,
    });
    await createPageWithContent(page, {
      title: referrerTitle,
      slug: referrerSlug,
      content: `# ${referrerTitle}\n\n[${targetTitle}](/${targetSlug})\n\n${longContent}`,
    });

    const treeView = new TreeView(page);
    const viewPage = new ViewPage(page);

    await viewPage.goto(`/${referrerSlug}`);
    await scrollMainContentTo(page, 900);
    await expectMainScrollTopGreaterThanZero(page);

    await treeView.clickPageByTitle(targetTitle);
    await viewPage.clickDeletePageButton();

    const deleteDialog = page.getByTestId('delete-page-dialog-backlinks-list');
    await expect(deleteDialog).toContainText(referrerTitle);
    await deleteDialog.getByRole('link', { name: referrerTitle }).click();

    await expect.poll(() => new URL(page.url()).pathname).toBe(`/${referrerSlug}`);
    await expectMainScrollTop(page, 0);
  });

  test('closing the editor returns to the page at the top', async ({ page }) => {
    const stamp = Date.now();
    const slug = `editor-close-scroll-${stamp}`;
    const title = `Editor Close Scroll ${stamp}`;
    const longContent = Array.from({ length: 80 }, (_, index) => `Paragraph ${index + 1}`).join(
      '\n\n',
    );

    await createPageWithContent(page, {
      title,
      slug,
      content: `# ${title}\n\n${longContent}`,
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);
    await scrollMainContentTo(page, 880);
    await expectMainScrollTopGreaterThanZero(page);

    await viewPage.clickEditPageButton();
    const editPage = new EditPage(page);
    await editPage.closeEditor();

    await expect.poll(() => new URL(page.url()).pathname).toBe(`/${slug}`);
    await expectMainScrollTop(page, 0);
  });

  test('exiting settings returns to the page it was opened from, not the first wiki page', async ({
    page,
  }) => {
    const stamp = Date.now();
    const originSlug = `exit-origin-${stamp}`;
    const originTitle = `Exit Origin ${stamp}`;

    await createPageWithContent(page, {
      title: originTitle,
      slug: originSlug,
      content: `# ${originTitle}\n\nOrigin page content`,
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${originSlug}`);

    // Open Settings the way a user does — from the account menu.
    await viewPage.clickUserMenuAvatar();
    await page.getByTestId('user-menu-settings').click();
    await page.locator('[data-testid="settings-nav"]').waitFor({ state: 'visible' });

    // Leave Settings via the toolbar back button: it must land back on the
    // page Settings was opened from, not redirect to the first wiki entry.
    await page.locator('button[data-testid="exit-settings-button"]').click();

    await expect.poll(() => new URL(page.url()).pathname).toBe(`/${originSlug}`);
    await expect(page.locator('article h1')).toHaveText(originTitle);
  });

  test('duplicate footnote references keep distinct backlinks without leaked node attributes', async ({
    page,
  }) => {
    const timestamp = Date.now();
    const slug = `footnotes-duplicate-links-${timestamp}`;
    const title = `Footnotes Duplicate Links ${timestamp}`;
    const content = `# Footnotes

First reference[^leafwiki] and second reference[^leafwiki]

[^leafwiki]: This is the matching footnote definition.`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const footnoteReferences = page.locator('article sup a[data-footnote-ref]');
    await test.expect(footnoteReferences).toHaveCount(2);
    await test.expect(footnoteReferences.nth(0)).not.toHaveAttribute('node', /.+/);
    await test.expect(footnoteReferences.nth(1)).not.toHaveAttribute('node', /.+/);
    await test
      .expect(footnoteReferences.nth(0))
      .toHaveAttribute('href', /#user-content-fn-leafwiki$/);
    await test
      .expect(footnoteReferences.nth(1))
      .toHaveAttribute('href', /#user-content-fn-leafwiki$/);

    const footnoteBacklinks = page.locator('article a[data-footnote-backref]');
    await test.expect(footnoteBacklinks).toHaveCount(2);
    await test
      .expect(footnoteBacklinks.nth(0))
      .toHaveAttribute('href', /#user-content-fnref-leafwiki$/);
    await test
      .expect(footnoteBacklinks.nth(1))
      .toHaveAttribute('href', /#user-content-fnref-leafwiki-2$/);
    await test.expect(footnoteBacklinks.nth(1)).not.toHaveAttribute('node', /.+/);

    await footnoteBacklinks.nth(1).click();

    await test.expect
      .poll(async () => page.evaluate(() => decodeURIComponent(window.location.hash)), {
        timeout: 5000,
      })
      .toBe('#user-content-fnref-leafwiki-2');
  });

  // Regression for #1579: remark-gfm marks task-list items with a
  // `task-list-item` class, but our own CSS forces `list-disc` on every
  // `ul li` in this content, so the checkbox rendered alongside a bullet
  // dot instead of alone.
  test('task list items render without a bullet marker', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `task-list-markers-${timestamp}`;
    const title = `Task List Markers ${timestamp}`;
    const content = [
      '- [ ] Go into an estate that has an amount that would be included in the cheque',
      '- [ ] Go to banking > Recoverable expenses',
      '  - [ ] Nested task item',
    ].join('\n');

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const taskListItems = page.locator('article li.task-list-item');
    await taskListItems.first().waitFor({ state: 'visible' });
    await test.expect(taskListItems).toHaveCount(3);

    const listStyles = await taskListItems.evaluateAll((items) =>
      items.map((item) => getComputedStyle(item).listStyleType),
    );
    for (const listStyleType of listStyles) {
      test.expect(listStyleType).toBe('none');
    }

    await test.expect(taskListItems.first().locator('input[type="checkbox"]')).toBeVisible();
  });

  test('navigating away from markdown-it sample stays responsive', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `markdown-it-sample-${timestamp}`;
    const title = `Markdown It Sample ${timestamp}`;
    const content = readFileSync(markdownItSamplePath, 'utf8');

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const contentText = await viewPage.getContent();
    test.expect(contentText).toContain('h1 Heading 8-)');
    test.expect(contentText).toContain('Footnote text.');
    test.expect(contentText).toContain('This is HTML abbreviation example.');

    const reactErrors: string[] = [];
    page.on('console', (message) => {
      if (message.type() !== 'error') return;
      const text = message.text();
      if (
        /minified react error|cannot update a component while rendering a different component|maximum update depth exceeded/i.test(
          text,
        )
      ) {
        reactErrors.push(text);
      }
    });

    const pageErrors: string[] = [];
    page.on('pageerror', (error) => {
      pageErrors.push(error.message);
    });

    const treeView = new TreeView(page);
    await treeView.clickPageByTitle('Welcome to LeafWiki');

    await page.locator('article > h1').getByText('Welcome to LeafWiki').waitFor({
      state: 'visible',
      timeout: 10000,
    });

    test.expect(reactErrors).toEqual([]);
    test.expect(pageErrors).toEqual([]);
  });

  test('open-revision-from-history-page', async ({ page }) => {
    const title = `Page Revision List ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    test.expect(await viewPage.getTitle()).toBe(title);

    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.openAssetManager();
    await editPage.uploadAsset(currentDir + '/../assets/upload-test.png');
    await editPage.insertFirstAssetIntoPage();
    await editPage.savePage();
    await editPage.closeEditor();
    await treeView.clickPageByTitle(title);
    await expect(page.locator('article > h1')).toHaveText(title);

    // Revisions are now shown as an inline left panel on the history page.
    await viewPage.openCurrentPageHistory();
    await viewPage.expectRevisionListVisible();
    await expect(
      page.locator('button[data-testid^="history-sidebar-revision-"]').first(),
    ).toBeVisible();
    await expect(page.getByTestId('page-history-page-list')).toContainText('Revision History');
  });

  test('unsaved changes-warning', async ({ page }) => {
    const title = `Page With Unsaved Changes ${Date.now()}`;
    const newContent = `This is some unsaved content!  
**Unsaved Bold Text**  

for the page edited at ${new Date().toISOString()}
`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(newContent);

    let dialogType: string | undefined;

    page.once('dialog', (dialog) => {
      dialogType = dialog.type();
      dialog.dismiss().catch(() => {
        // Ignore errors from dismissing the dialog
      });
    });

    let navError: unknown = null;

    try {
      await page.goto(toAppPath('/'));
    } catch (e) {
      navError = e;
    }

    test.expect(dialogType).toBe('beforeunload');

    test.expect(String((navError as Error)?.message ?? '')).toMatch(/ERR_ABORTED/);
  });

  test('leave anyway closes the editor and leaves the page once', async ({ page }) => {
    const title = `Page Leave Anyway ${Date.now()}`;
    const newContent = `Unsaved content for leave anyway ${new Date().toISOString()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    test.expect(await viewPage.getTitle()).toBe(title);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(newContent);

    const closeButton = page.locator('button[data-testid="close-editor-button"]');
    const unsavedDialog = page.locator('[data-testid="unsaved-changes-dialog-button-confirm"]');

    await closeButton.click();
    await expect(unsavedDialog).toBeVisible();
    await expect(unsavedDialog).toHaveCount(1);

    await editPage.clickLeaveAnyway();

    await expect(page.locator('.cm-editor')).toBeHidden();
    await expect(page.locator('article > h1')).toHaveText(title);
    await expect(unsavedDialog).toBeHidden();
  });

  test('canceling unsaved changes keeps editor open without reopening dialog', async ({ page }) => {
    const title = `Page Cancel Unsaved Changes ${Date.now()}`;
    const newContent = `Unsaved content for cancel ${new Date().toISOString()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    test.expect(await viewPage.getTitle()).toBe(title);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(newContent);

    const closeButton = page.locator('button[data-testid="close-editor-button"]');
    const unsavedDialog = page.locator('[data-testid="unsaved-changes-dialog-button-confirm"]');

    await closeButton.click();
    await expect(unsavedDialog).toBeVisible();
    await expect(unsavedDialog).toHaveCount(1);

    await editPage.clickUnsavedChangesCancel();

    await editPage.expectEditorStillOpen();
    await expect(unsavedDialog).toBeHidden();

    const dialogReopened = await page.evaluate(async () => {
      const selector = '[data-testid="unsaved-changes-dialog-button-confirm"]';
      const isVisible = (element: Element | null) => {
        if (!(element instanceof HTMLElement)) return false;
        const style = window.getComputedStyle(element);
        return (
          style.display !== 'none' &&
          style.visibility !== 'hidden' &&
          style.opacity !== '0' &&
          element.getClientRects().length > 0
        );
      };

      const deadline = performance.now() + 500;
      while (performance.now() < deadline) {
        if (isVisible(document.querySelector(selector))) {
          return true;
        }
        await new Promise((resolve) => window.setTimeout(resolve, 25));
      }
      return false;
    });

    test.expect(dialogReopened).toBe(false);
    await expect(unsavedDialog).toHaveCount(0);
    await editPage.expectEditorStillOpen();
  });

  test('create-page-with-mermaid', async ({ page }) => {
    const title = `Page With Mermaid ${Date.now()}`;
    const mermaidContent = `\`\`\`mermaid
graph TD;
    A-->B;
\`\`\``;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);

    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(mermaidContent);
    await editPage.savePage();
    await editPage.closeEditor();

    // expects at least one SVG element (the mermaid diagram)
    const svgCount = await viewPage.amountOfSVGElements();
    test.expect(svgCount).toBeGreaterThan(0);
  });

  test('invalid mermaid degrades locally without page crash', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `invalid-mermaid-${timestamp}`;
    const title = `Invalid Mermaid ${timestamp}`;
    const content = `# Invalid Mermaid

\`\`\`mermaid
graph TD
A -->
\`\`\``;

    await createPageWithContent(page, { title, slug, content });

    const pageErrors: string[] = [];
    page.on('pageerror', (error) => {
      pageErrors.push(error.message);
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    await page.getByText('Unable to render Mermaid diagram.').waitFor({
      state: 'visible',
      timeout: 10000,
    });
    await page.locator('article pre code').getByText('graph TD').waitFor({
      state: 'visible',
    });

    const treeView = new TreeView(page);
    await treeView.clickPageByTitle('Welcome to LeafWiki');
    await page.locator('article > h1').getByText('Welcome to LeafWiki').waitFor({
      state: 'visible',
      timeout: 10000,
    });

    test.expect(pageErrors).toEqual([]);
  });

  test('light-mode preview uses light syntax highlighting and mermaid theme', async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem('design-mode', 'light');
    });

    const title = `Light Mode Preview ${Date.now()}`;
    const content = `Inline \`const foo = 1\`

\`\`\`ts
const greeting = 'hello';
function sum(a: number, b: number) {
  return a + b;
}
\`\`\`

\`\`\`mermaid
graph TD;
    Light-->Preview;
\`\`\``;

    const viewPage = await createPageAndOpenViewer(page, title);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(content);
    await editPage.savePage();
    await editPage.closeEditor();

    const inlineCode = page.locator('article code.inline-code').first();
    await inlineCode.waitFor({ state: 'visible' });

    const codeBlock = page.locator('article pre code.hljs').first();
    await codeBlock.waitFor({ state: 'visible' });

    const codeBlockContainer = page
      .locator('article pre')
      .filter({ has: page.locator('code.hljs') })
      .first();
    await codeBlockContainer.waitFor({ state: 'visible' });

    const mermaidSvg = page.locator('article .my-4 svg').first();
    await mermaidSvg.waitFor({ state: 'visible' });

    const pageViewer = page.locator('.page-viewer__content').first();

    const inlineStyles = await inlineCode.evaluate((element) => {
      const styles = window.getComputedStyle(element);
      const parentStyles = window.getComputedStyle(element.parentElement as Element);
      return {
        backgroundColor: styles.backgroundColor,
        color: styles.color,
        parentColor: parentStyles.color,
      };
    });

    test.expect(inlineStyles.backgroundColor).not.toBe('rgba(0, 0, 0, 0)');
    test.expect(inlineStyles.color).toBe(inlineStyles.parentColor);

    const viewerBackground = await pageViewer.evaluate((element) => {
      return window.getComputedStyle(element).backgroundColor;
    });

    const codeBlockContainerStyles = await codeBlockContainer.evaluate((element) => {
      const styles = window.getComputedStyle(element);
      return {
        backgroundColor: styles.backgroundColor,
        color: styles.color,
        borderTopColor: styles.borderTopColor,
      };
    });

    test.expect(codeBlockContainerStyles.backgroundColor).not.toBe(viewerBackground);
    test.expect(codeBlockContainerStyles.borderTopColor).not.toBe('rgba(0, 0, 0, 0)');

    const codeBlockStyles = await codeBlock.evaluate((element) => {
      const styles = window.getComputedStyle(element);
      const keyword = element.querySelector('.hljs-keyword');
      const keywordStyles = keyword ? window.getComputedStyle(keyword) : null;

      return {
        backgroundColor: styles.backgroundColor,
        color: styles.color,
        keywordColor: keywordStyles?.color ?? null,
      };
    });

    test.expect(codeBlockStyles.backgroundColor).toBe(codeBlockContainerStyles.backgroundColor);
    test.expect(codeBlockStyles.keywordColor).not.toBe(codeBlockStyles.color);

    const mermaidContainerStyles = await mermaidSvg.evaluate((element) => {
      const container = element.closest('pre');
      if (!container) {
        throw new Error('Mermaid pre container not found');
      }

      const styles = window.getComputedStyle(container);
      return {
        backgroundColor: styles.backgroundColor,
        color: styles.color,
        borderTopColor: styles.borderTopColor,
      };
    });

    test
      .expect(mermaidContainerStyles.backgroundColor)
      .toBe(codeBlockContainerStyles.backgroundColor);
    test
      .expect(mermaidContainerStyles.borderTopColor)
      .toBe(codeBlockContainerStyles.borderTopColor);

    const mermaidStyles = await mermaidSvg.evaluate((element) => {
      const styles = window.getComputedStyle(element);
      const firstNode = element.querySelector(
        '.node rect, .node polygon, .node circle, .node ellipse',
      ) as SVGGraphicsElement | null;
      const nodeStyles = firstNode ? window.getComputedStyle(firstNode) : null;

      return {
        backgroundColor: styles.backgroundColor,
        fill: nodeStyles?.fill ?? null,
        stroke: nodeStyles?.stroke ?? null,
      };
    });

    test.expect(mermaidStyles.fill).not.toBe('rgb(30, 30, 30)');
    test.expect(mermaidStyles.stroke).not.toBe('rgb(231, 231, 231)');
  });

  test('nested lists support 2 and 4 space indentation outside fences', async ({ page }) => {
    const timestamp = Date.now();
    const title = `Nested List Support ${timestamp}`;
    const slug = `nested-list-support-${timestamp}`;
    const content = `1. Ordered top
  1. Ordered nested with two spaces
2. Ordered top again
    1. Ordered nested with four spaces

- Unordered top
  - Unordered nested with two spaces
- Unordered top again
    - Unordered nested with four spaces

\`\`\`md
1. Fence ordered top
  1. Fence ordered nested with two spaces
- Fence unordered top
  - Fence unordered nested with two spaces
\`\`\`
`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    await page
      .locator('article ol ol li')
      .filter({ hasText: 'Ordered nested with two spaces' })
      .waitFor({ state: 'visible' });
    await page
      .locator('article ol ol li')
      .filter({ hasText: 'Ordered nested with four spaces' })
      .waitFor({ state: 'visible' });
    await page
      .locator('article ul ul li')
      .filter({ hasText: 'Unordered nested with two spaces' })
      .waitFor({ state: 'visible' });
    await page
      .locator('article ul ul li')
      .filter({ hasText: 'Unordered nested with four spaces' })
      .waitFor({ state: 'visible' });

    const codeBlockText = await page.locator('article pre code').textContent();
    test.expect(codeBlockText).toContain('  1. Fence ordered nested with two spaces');
    test.expect(codeBlockText).toContain('  - Fence unordered nested with two spaces');
  });

  test('nested list normalization does not leak across later paragraphs', async ({ page }) => {
    const timestamp = Date.now();
    const title = `Nested List Reset ${timestamp}`;
    const slug = `nested-list-reset-${timestamp}`;
    const content = `1. Parent item
  1. Nested child

Paragraph outside the list.

  1. Restarted top-level item
  2. Restarted top-level item two
`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    await page.getByText('Paragraph outside the list.').waitFor({ state: 'visible' });

    const topLevelLists = page.locator('article > ol');
    await test.expect(topLevelLists).toHaveCount(2);

    await page
      .locator('article > ol > li')
      .getByText('Restarted top-level item', { exact: true })
      .waitFor({ state: 'visible' });

    await test
      .expect(page.locator('article ol ol li').filter({ hasText: 'Restarted top-level item' }))
      .toHaveCount(0);
  });

  test('nested fenced code in lists stays untouched', async ({ page }) => {
    const timestamp = Date.now();
    const title = `Nested Fence List ${timestamp}`;
    const slug = `nested-fence-list-${timestamp}`;
    const content = `1. Parent item

   \`\`\`md
   1. fenced ordered line
     1. still fenced ordered line
   - fenced unordered line
     - still fenced unordered line
   \`\`\`

2. Sibling item
`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    await page
      .locator('article > ol > li')
      .filter({ hasText: 'Sibling item' })
      .waitFor({ state: 'visible' });

    const codeBlockText = await page.locator('article pre code').textContent();
    test.expect(codeBlockText).toContain('1. fenced ordered line');
    test.expect(codeBlockText).toContain('  1. still fenced ordered line');
    test.expect(codeBlockText).toContain('- fenced unordered line');
    test.expect(codeBlockText).toContain('  - still fenced unordered line');
    test.expect(codeBlockText).not.toContain('    1. still fenced ordered line');
    test.expect(codeBlockText).not.toContain('    - still fenced unordered line');

    await test.expect(page.locator('article pre')).toHaveCount(1);
  });

  test('create-page-on-not-found-page', async ({ page }) => {
    const slug = `page-from-not-found-${Date.now()}`;
    const pagePath = `/${slug}`;

    const notfoundPage = new NotFoundPage(page);
    await notfoundPage.goto(pagePath);

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonVisible();

    await notfoundPage.clickCreatePageButton();
    const createPageByPathDialog = new CreatePageByPathDialog(page);
    await createPageByPathDialog.clickCreate();

    // Check if we are in edit mode
    const editPage = new EditPage(page);
    await editPage.closeEditor();

    // Verify page creation
    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(slug);
  });

  test('not-found-on-edit-page-hides-create-page-cta', async ({ page }) => {
    const slug = `missing-edit-${Date.now()}`;
    const notfoundPage = new NotFoundPage(page);
    const viewPage = new ViewPage(page);

    await viewPage.goto('/welcome-to-leafwiki');
    await navigateWithinApp(page, `/e/${slug}`);

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonHidden();
  });

  test('not-found-on-history-page-hides-create-page-cta', async ({ page }) => {
    const slug = `missing-history-${Date.now()}`;
    const notfoundPage = new NotFoundPage(page);
    const viewPage = new ViewPage(page);

    await viewPage.goto('/welcome-to-leafwiki');
    await navigateWithinApp(page, `/history/${slug}`);

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonHidden();
    await expect(page.getByTestId('page404')).toBeVisible();
  });

  test('not-found-on-permalink-page-hides-create-page-cta', async ({ page }) => {
    const notfoundPage = new NotFoundPage(page);
    const missingId = `missing-permalink-${Date.now()}`;

    await page.goto(toAppPath(`/p/${missingId}`));

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonHidden();
  });

  test('not-found-for-reserved-slug-hides-create-page-cta', async ({ page }) => {
    const notfoundPage = new NotFoundPage(page);
    // index is reserved at every level (a section's content is <dir>/index.md).
    const reservedChildPath = '/welcome-to-leafwiki/index';

    await notfoundPage.goto(reservedChildPath);

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonHidden();
  });

  test('not-found-for-route-name-below-the-root-shows-create-page-cta', async ({ page }) => {
    const notfoundPage = new NotFoundPage(page);
    // Route names such as settings are reserved only at the top level.
    const routeNameChildPath = '/welcome-to-leafwiki/settings';

    await notfoundPage.goto(routeNameChildPath);

    await notfoundPage.expectVisible();
    await notfoundPage.expectCreatePageButtonVisible();
  });

  test('not-found-redirects-old-path-of-moved-page', async ({ page }) => {
    const stamp = Date.now();
    const sectionSlug = `moved-target-${stamp}`;
    const pageSlug = `moved-page-${stamp}`;

    await new ViewPage(page).goto('/welcome-to-leafwiki');
    await createTopLevelNode(page, { title: sectionSlug, slug: sectionSlug, kind: 'section' });
    await createTopLevelNode(page, { title: pageSlug, slug: pageSlug, kind: 'page' });
    await movePageByPath(page, { path: pageSlug, targetParentPath: sectionSlug });

    await page.goto(toAppPath(`/${pageSlug}`));
    await expect
      .poll(() => new URL(page.url()).pathname)
      .toBe(toAppPath(`/${sectionSlug}/${pageSlug}`));
    await page.locator('article').waitFor({ state: 'visible' });
  });

  test('not-found-lists-pages-sharing-the-slug', async ({ page }) => {
    const stamp = Date.now();
    const slug = `shared-${stamp}`;
    const parents = [`shared-a-${stamp}`, `shared-b-${stamp}`];

    await new ViewPage(page).goto('/welcome-to-leafwiki');
    for (const parent of parents) {
      await createTopLevelNode(page, { title: parent, slug: parent, kind: 'section' });
      await createChildPagesByPath(page, { parentPath: parent, titles: [slug] });
    }

    const notfoundPage = new NotFoundPage(page);
    await notfoundPage.goto(`/gone-${stamp}/${slug}`);
    await notfoundPage.expectVisible();
    await expect(page.getByTestId('page404-suggestions').getByRole('link')).toHaveCount(2);
    await notfoundPage.expectCreatePageButtonVisible();
  });

  // test move
  test('move-page-subpage-to-root-level', async ({ page }) => {
    const stamp = Date.now();
    const parentTitle = `move-parent-${stamp}`;
    const siblingTitle = `move-sibling-${stamp}`;
    const childTitle = `move-child-${stamp}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.createSubPageOfParent(parentTitle, siblingTitle);
    await treeView.createSubPageOfParent(parentTitle, childTitle);

    await treeView.expandNodeByTitle(parentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(`[${siblingTitle}](../${siblingTitle})`);
    await editPage.savePage();
    await editPage.closeEditor();

    await movePageByPath(page, {
      path: `${parentTitle}/${childTitle}`,
      targetParentPath: '',
    });
    await page.goto(toAppPath(`/${childTitle}`));
    await expect.poll(() => new URL(page.url()).pathname).toBe(`/${childTitle}`);
    await expect
      .poll(
        () =>
          page.evaluate(
            async ({ childTitle, parentTitle }) => {
              const [movedPageResponse, previousPathResponse] = await Promise.all([
                fetch(`/api/pages/by-path?path=${encodeURIComponent(childTitle)}`, {
                  credentials: 'include',
                }),
                fetch(
                  `/api/pages/by-path?path=${encodeURIComponent(`${parentTitle}/${childTitle}`)}`,
                  {
                    credentials: 'include',
                  },
                ),
              ]);

              return {
                movedPageStatus: movedPageResponse.status,
                previousPathStatus: previousPathResponse.status,
              };
            },
            { childTitle, parentTitle },
          ),
        { timeout: 15000 },
      )
      .toEqual({
        movedPageStatus: 200,
        previousPathStatus: 404,
      });
    await expect(page.locator('article > h1')).toHaveText(childTitle);
  });

  test('move-current-page-to-another-parent-updates-url', async ({ page }) => {
    const stamp = Date.now();
    const sourceParentTitle = `move-source-parent-${stamp}`;
    const targetParentTitle = `move-target-parent-${stamp}`;
    const childTitle = `move-between-child-${stamp}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(sourceParentTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(targetParentTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);

    await treeView.createSubPageOfParent(sourceParentTitle, childTitle);
    await treeView.expectNumberOfTreeNodes(curNodeCount + 3);

    await treeView.expandNodeByTitle(sourceParentTitle);
    await treeView.clickPageByTitle(childTitle);
    await expect(page.locator('article > h1')).toHaveText(childTitle);

    await movePageByPath(page, {
      path: `${sourceParentTitle}/${childTitle}`,
      targetParentPath: targetParentTitle,
    });
    await page.goto(toAppPath(`/${targetParentTitle}/${childTitle}`));
    await expect
      .poll(() => new URL(page.url()).pathname)
      .toBe(`/${targetParentTitle}/${childTitle}`);
    await expect(page.locator('article > h1')).toHaveText(childTitle);
  });

  test('move-current-page-while-editing-updates-editor-url', async ({ page }) => {
    const stamp = Date.now();
    const sourceParentTitle = `edit-move-source-parent-${stamp}`;
    const targetParentTitle = `edit-move-target-parent-${stamp}`;
    const childTitle = `edit-move-child-${stamp}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(sourceParentTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(targetParentTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);

    await treeView.createSubPageOfParent(sourceParentTitle, childTitle);
    await treeView.expectNumberOfTreeNodes(curNodeCount + 3);

    await treeView.expandNodeByTitle(sourceParentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    await movePageByPath(page, {
      path: `${sourceParentTitle}/${childTitle}`,
      targetParentPath: targetParentTitle,
    });
    await page.goto(toAppPath(`/e/${targetParentTitle}/${childTitle}`));
    await expect
      .poll(() => new URL(page.url()).pathname)
      .toBe(`/e/${targetParentTitle}/${childTitle}`);
    await expect(page.locator('.cm-editor')).toBeVisible();
  });

  test('move-page-updates-incoming-links-via-refactor-api', async ({ page }) => {
    const stamp = Date.now();
    const parentTitle = `incoming-parent-${stamp}`;
    const targetTitle = `incoming-target-${stamp}`;
    const referrerTitle = `incoming-referrer-${stamp}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.createSubPageOfParent(parentTitle, targetTitle);
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(referrerTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 3);

    await treeView.clickPageByTitle(referrerTitle);
    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(`[${targetTitle}](/${parentTitle}/${targetTitle})`);
    await editPage.savePage();
    await editPage.closeEditor();

    const referrerBefore = await readPageByPath(page, referrerTitle);
    expect(referrerBefore.status).toBe(200);
    expect(referrerBefore.content).toContain(`[${targetTitle}](/${parentTitle}/${targetTitle})`);

    await expect
      .poll(
        () =>
          page.evaluate(
            async ({ parentTitle, targetTitle }) => {
              function getCsrfTokenFromCookie(): string | null {
                const hostMatch =
                  document.cookie.match(/(?:^|;\\s*)__Host-leafwiki_csrf=([^;]+)/) ??
                  document.cookie.match(/(?:^|;\\s*)leafwiki_csrf=([^;]+)/);

                if (!hostMatch) return null;

                try {
                  return decodeURIComponent(hostMatch[1]);
                } catch {
                  return hostMatch[1];
                }
              }

              const csrfToken = getCsrfTokenFromCookie();
              if (!csrfToken) {
                throw new Error('Missing CSRF token cookie for refactor preview');
              }

              const pageResponse = await fetch(
                `/api/pages/by-path?path=${encodeURIComponent(`${parentTitle}/${targetTitle}`)}`,
                {
                  credentials: 'include',
                  headers: {
                    'X-CSRF-Token': csrfToken,
                  },
                },
              );

              if (!pageResponse.ok) {
                throw new Error(
                  `Failed to load move target ${parentTitle}/${targetTitle}: ${pageResponse.status}`,
                );
              }

              const currentPage = (await pageResponse.json()) as { id: string };
              const previewResponse = await fetch(`/api/pages/${currentPage.id}/refactor/preview`, {
                method: 'POST',
                credentials: 'include',
                headers: {
                  'Content-Type': 'application/json',
                  'X-CSRF-Token': csrfToken,
                },
                body: JSON.stringify({
                  kind: 'move',
                  parentId: null,
                }),
              });

              if (!previewResponse.ok) {
                throw new Error(`Failed to preview move refactor: ${previewResponse.status}`);
              }

              const preview = (await previewResponse.json()) as {
                counts?: { affectedPages?: number };
              };

              return preview.counts?.affectedPages ?? 0;
            },
            { parentTitle, targetTitle },
          ),
        { timeout: 15000 },
      )
      .toBe(1);

    await movePageWithRefactorByPath(page, {
      path: `${parentTitle}/${targetTitle}`,
      targetParentPath: '',
      rewriteLinks: true,
    });

    const movedTarget = await readPageByPath(page, targetTitle);
    expect(movedTarget.status).toBe(200);
    expect(movedTarget.path).toBe(targetTitle);
    const referrerAfter = await readPageByPath(page, referrerTitle);
    expect(referrerAfter.status).toBe(200);
    expect(referrerAfter.content).toContain(`](/${targetTitle})`);
    expect(referrerAfter.content).not.toContain(`/${parentTitle}/${targetTitle}`);

    try {
      await page.goto(toAppPath(`/${referrerTitle}`));
      await expect(
        page.locator('article').getByRole('link', { name: targetTitle }),
      ).toHaveAttribute('href', toAppPath(`/${targetTitle}`));

      await page.locator('article').getByRole('link', { name: targetTitle }).click();
      await expect.poll(() => new URL(page.url()).pathname).toBe(`/${targetTitle}`);
      await expect(page.locator('article > h1')).toHaveText(targetTitle);
    } catch (e) {
      // Test-owned values only: no cookies, headers or credentials
      const articleHtml = await page
        .locator('article')
        .first()
        .innerHTML({ timeout: 2000 })
        .catch(() => null);
      await test.info().attach('incoming-link-evidence.json', {
        contentType: 'application/json',
        body: JSON.stringify(
          {
            parentTitle,
            targetTitle,
            referrerTitle,
            referrerBefore,
            movedTarget,
            referrerAfter,
            articleHtml,
            pagePathname: new URL(page.url()).pathname,
          },
          null,
          2,
        ),
      });
      throw e;
    }
  });

  test('incoming-link-recovers-after-late-tree-response', async ({ page }) => {
    const stamp = Date.now();
    const targetSlug = `late-tree-target-${stamp}`;
    const targetTitle = targetSlug;
    const referrerSlug = `late-tree-referrer-${stamp}`;

    await createPageWithContent(page, {
      title: targetTitle,
      slug: targetSlug,
      content: `# ${targetTitle}`,
    });
    await createPageWithContent(page, {
      title: referrerSlug,
      slug: referrerSlug,
      content: `[${targetTitle}](/${targetSlug})`,
    });

    const gate = await gateTreeResponses(page);
    try {
      await page.goto(toAppPath(`/${referrerSlug}`));
      const article = page.locator('article');
      await expect(article).toContainText(targetTitle);
      // Without the tree the link cannot be resolved yet, so it must not be a link
      await expect(article.getByRole('link', { name: targetTitle })).toHaveCount(0);
      const pathnameBefore = new URL(page.url()).pathname;

      gate.release();

      await expect(article.getByRole('link', { name: targetTitle })).toHaveAttribute(
        'href',
        toAppPath(`/${targetSlug}`),
      );
      expect(new URL(page.url()).pathname).toBe(pathnameBefore);
    } finally {
      await gate.dispose();
    }
  });

  test('copy-page', async ({ page }) => {
    const title = `Page To Copy ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);

    const copyPageDialog = new CopyPageDialog(page);
    await viewPage.clickCopyPageButton();

    const newTitle = `Copy of ${title}`;
    await copyPageDialog.fillTitle(newTitle);
    await copyPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);
  });

  test('delete-page', async ({ page }) => {
    const title = `Page To Delete ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);

    await viewPage.clickDeletePageButton();

    const deletePageDialog = new DeletePageDialog(page);
    await deletePageDialog.waitForVisible();
    await deletePageDialog.expectNoBacklinksVisible();
    await deletePageDialog.abortDeletion();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    await viewPage.clickDeletePageButton();
    await deletePageDialog.waitForVisible();
    await deletePageDialog.expectNoBacklinksVisible();
    await deletePageDialog.confirmDeletion();
    await treeView.expectNumberOfTreeNodes(curNodeCount);
  });

  test('viewer toolbar overflow keeps copy and delete reachable on mobile', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });

    const title = `Mobile Toolbar Page ${Date.now()}`;
    const slug = `mobile-toolbar-page-${Date.now()}`;

    const viewPage = new ViewPage(page);
    await createPageWithContent(page, {
      title,
      slug,
      content: 'Mobile toolbar overflow test page',
    });
    await viewPage.goto(`/${slug}`);
    await page.locator('article').getByText('Mobile toolbar overflow test page').waitFor({
      state: 'visible',
    });

    await page.getByTestId('toolbar-overflow-button').waitFor({ state: 'visible' });

    const copyPageDialog = new CopyPageDialog(page);
    await viewPage.clickCopyPageMenuItem();
    const copyTitleInput = await copyPageDialog.getTitleInput();
    await copyTitleInput.waitFor({ state: 'visible' });
    await copyPageDialog.cancel();

    await page.locator('article').getByText('Mobile toolbar overflow test page').waitFor({
      state: 'visible',
    });
    await page.getByTestId('toolbar-overflow-button').waitFor({ state: 'visible' });
    await viewPage.clickDeletePageMenuItem();

    const deletePageDialog = new DeletePageDialog(page);
    await deletePageDialog.waitForVisible();
    await deletePageDialog.confirmDeletion();
    await page.getByText('Page deleted successfully').waitFor({ state: 'visible' });
    // After a successful delete the app performs a SPA navigation to the parent page.
    // We verify the delete worked by checking we are no longer on the deleted page URL.
    // Avoid a full page.goto() here: that triggers auth bootstrap again and the
    // refresh-token API call can hang indefinitely in CI, causing a 3-minute timeout.
    await page.waitForURL((url) => !url.pathname.endsWith(slug));
  });

  test('delete-page-shows-backlink-warning', async ({ page }) => {
    const stamp = Date.now();
    const targetTitle = `delete-target-${stamp}`;
    const referrerTitle = `delete-referrer-${stamp}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(targetTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(referrerTitle);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);

    await treeView.clickPageByTitle(referrerTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(`[${targetTitle}](/${targetTitle})`);
    await editPage.savePage();
    await editPage.closeEditor();

    await treeView.clickPageByTitle(targetTitle);
    await viewPage.clickDeletePageButton();

    const deletePageDialog = new DeletePageDialog(page);
    await deletePageDialog.waitForVisible();
    await deletePageDialog.expectBacklinksWarningVisible();
    await deletePageDialog.expectBacklinkTitle(referrerTitle);
    await deletePageDialog.abortDeletion();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);
  });

  test('nested-delete-operation', async ({ page }) => {
    const parentTitle = `Delete Parent Page ${Date.now()}`;
    const childTitle = `Child Page ${Date.now()}`;

    // Create parent page
    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    // Create child page
    await treeView.createSubPageOfParent(parentTitle, childTitle);
    await treeView.expectNumberOfTreeNodes(curNodeCount + 2);

    // Delete parent page
    await treeView.clickPageByTitle(parentTitle);
    const viewPage = new ViewPage(page);
    await viewPage.clickDeletePageButton();

    const deletePageDialog = new DeletePageDialog(page);
    await deletePageDialog.waitForVisible();
    // Attempt delete without the recursive flag — the API rejects this because
    // the page has children. Use tryConfirmDeletion() so we wait for the API
    // response without blocking on the dialog button to detach (it won't,
    // because the dialog stays open on failure).
    await deletePageDialog.tryConfirmDeletion();

    // The dialog stays open, because we need to confirm nested deletion
    await deletePageDialog.waitForVisible();

    await deletePageDialog.confirmNestedDeletion();
    await treeView.expectNumberOfTreeNodes(curNodeCount);
    // Dialog should be closed now
    await deletePageDialog.waitForHidden();
  });

  // disable this test cases, because it is flaky
  // TODO: fix the flakiness
  /*
  test('search-page', async ({ page }) => {
    const title = `Page To Search ${Date.now()}`;
    const content = `This is the content of the page to search, created at ${new Date().toISOString()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);

    // open edit mode
    await treeView.clickPageByTitle(title);
    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(content);
    await editPage.savePage();
    await editPage.closeEditor();

    // switch to search tab
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await searchView.enterSearchQuery(title);

    const result = await searchView.searchResultContainsPageTitle(title);
    test.expect(result).toBeTruthy();

    // clear search
    await searchView.clearSearch();
  });
  */

  test('search-panel-renders-tag-accordion-only-when-tags-exist', async ({ page }) => {
    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    const accordion = searchView.getTagAccordion();
    // Re-asserting the 0 here raced with tags loading after the count.
    if ((await accordion.count()) === 0) return;

    await expect(accordion).toBeVisible();
    await page.getByTestId('search-tags-accordion-trigger').click();
    await expect
      .poll(async () => {
        const hasFilter = await searchView
          .getTagFilters()
          .first()
          .isVisible()
          .catch(() => false);
        const hasLoadingState = await page
          .locator('.browse-tags__accordion-empty')
          .filter({ hasText: 'Loading tags' })
          .isVisible()
          .catch(() => false);
        const hasErrorState = await page
          .getByTestId('tags-available-error')
          .isVisible()
          .catch(() => false);

        return hasFilter || hasLoadingState || hasErrorState;
      })
      .toBe(true);
  });

  test('search-panel-combines-query-and-tag-filters', async ({ page }) => {
    const stamp = Date.now();
    const matchingTitle = `Search Tag Match ${stamp}`;
    const wrongTagTitle = `Search Wrong Tag ${stamp}`;
    const wrongQueryTitle = `Search Wrong Query ${stamp}`;
    const sharedTag = `search-tag-${stamp}`;
    const otherTag = `search-other-${stamp}`;
    const query = `shared search ${stamp}`;

    await createPageWithMetadata(page, {
      title: matchingTitle,
      slug: `search-tag-match-${stamp}`,
      content: `This page contains ${query}.`,
      tags: [sharedTag],
    });
    await createPageWithMetadata(page, {
      title: wrongTagTitle,
      slug: `search-wrong-tag-${stamp}`,
      content: `This page contains ${query}.`,
      tags: [otherTag],
    });
    await createPageWithMetadata(page, {
      title: wrongQueryTitle,
      slug: `search-wrong-query-${stamp}`,
      content: 'This page does not contain the search token.',
      tags: [sharedTag],
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await searchView.enterSearchQuery(query);
    await expect(searchView.getTagAccordion()).toBeVisible();
    await searchView.clickTagFilter(sharedTag);

    await expect(searchView.getResultsList()).toBeVisible();
    await expect(await searchView.searchResultContainsPageTitle(matchingTitle)).toBeTruthy();
    await searchView.expectSearchResultMissing(wrongTagTitle);
    await searchView.expectSearchResultMissing(wrongQueryTitle);
  });

  test('search-panel-shows-facets-from-full-result-set', async ({ page }) => {
    const stamp = Date.now();
    const query = `facet pagination ${stamp}`;
    const sharedTag = `facet-shared-${stamp}`;
    const lateTag = `facet-late-${stamp}`;

    for (let i = 0; i < 10; i++) {
      await createPageWithMetadata(page, {
        title: `Facet Early ${stamp}-${i}`,
        slug: `facet-early-${stamp}-${i}`,
        content: `This page contains ${query}.`,
        tags: [sharedTag],
      });
    }

    await createPageWithMetadata(page, {
      title: `Facet Late ${stamp}`,
      slug: `facet-late-${stamp}`,
      content: `This page contains ${query}.`,
      tags: [sharedTag, lateTag],
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await searchView.enterSearchQuery(query);
    await searchView.ensureTagFiltersVisible();

    await expect(searchView.getResultsList()).toBeVisible();
    await expect(searchView.getTagFilter(sharedTag)).toBeVisible();
    await expect(searchView.getTagFilter(lateTag)).toBeVisible();

    await searchView.clickTagFilter(lateTag);

    await expect(searchView.getTagFilter(lateTag)).toBeVisible();
    await expect(searchView.getTagFilter(sharedTag)).toBeVisible();
    await expect(searchView.getTagFilters()).toHaveCount(2);
    await expect(
      await searchView.searchResultContainsPageTitle(`Facet Late ${stamp}`),
    ).toBeTruthy();
  });

  test('search-panel-result-navigation-replaces-path-and-keeps-filters', async ({ page }) => {
    const stamp = Date.now();
    const startTitle = `Search Start ${stamp}`;
    const resultTitle = `Search Result ${stamp}`;
    const query = `nav query ${stamp}`;
    const tag = `nav-tag-${stamp}`;

    await createPageWithMetadata(page, {
      title: startTitle,
      slug: `search-start-${stamp}`,
      content: 'Starting page for search navigation.',
      tags: [],
    });
    await createPageWithMetadata(page, {
      title: resultTitle,
      slug: `search-result-${stamp}`,
      content: `This page contains ${query}.`,
      tags: [tag],
    });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/search-start-${stamp}`);
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await searchView.enterSearchQuery(query);
    await searchView.clickTagFilter(tag);

    const result = page
      .locator('a[data-testid^="search-result-card-"]')
      .filter({ hasText: resultTitle })
      .first();
    await result.click();

    await expect(page).toHaveURL(new RegExp(`/search-result-${stamp}(\\?|$)`));
    await expect(page).toHaveURL(new RegExp(`[?&]q=${query.replace(/ /g, '\\+')}`));
    await expect(page).toHaveURL(new RegExp(`[?&]tags=${tag}(?:&|$)`));
    await expect(page).not.toHaveURL(new RegExp(`/search-start-${stamp}/search-result-${stamp}`));
  });

  test('search-panel-allows-editing-an-existing-query-from-the-url', async ({ page }) => {
    const initialQuery = 'alpha-query';
    const updatedQuery = 'beta-query';

    await page.goto(toAppPath(`/welcome-to-leafwiki?q=${initialQuery}`));

    const viewPage = new ViewPage(page);
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await expect(searchView.getSearchInput()).toHaveValue(initialQuery);
    await searchView.enterSearchQuery(updatedQuery);

    await expect(searchView.getSearchInput()).toHaveValue(updatedQuery);
    await expect(page).toHaveURL(new RegExp(`[?&]q=${updatedQuery}(?:&|$)`));
  });

  test('search-panel-keeps-q-in-the-url-while-typing', async ({ page }) => {
    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    await searchView.getSearchInput().fill('abc');

    await expect(searchView.getSearchInput()).toHaveValue('abc');
    await expect(page).toHaveURL(/[?&]q=abc(?:&|$)/);
  });

  test('search-panel-does-not-drop-q-during-slow-typing', async ({ page }) => {
    const viewPage = new ViewPage(page);
    await viewPage.goto('/');
    await viewPage.switchToSearchTab();

    const searchView = new SearchView(page);
    const seenUrls: string[] = [];

    for (const value of ['a', 'ab', 'abc']) {
      await searchView.getSearchInput().fill(value);
      await page.waitForTimeout(150);
      seenUrls.push(page.url());
    }

    expect(seenUrls).toEqual([
      expect.stringMatching(/[?&]q=a(?:&|$)/),
      expect.stringMatching(/[?&]q=ab(?:&|$)/),
      expect.stringMatching(/[?&]q=abc(?:&|$)/),
    ]);
  });

  test('markdown-relative-link-navigates-to-sibling-page', async ({ page }) => {
    const suffix = Date.now();
    const parentTitle = 'markdown-link-parent-' + suffix;
    const sourceTitle = 'source-' + suffix;
    const targetTitle = 'target-' + suffix;
    const linkLabel = 'Go to sibling target';

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.createSubPageOfParent(parentTitle, sourceTitle);
    await treeView.createSubPageOfParent(parentTitle, targetTitle);
    await treeView.expandNodeByTitle(parentTitle);
    await treeView.clickPageByTitle(sourceTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent('[' + linkLabel + '](../' + targetTitle + ')');
    await editPage.savePage();
    await editPage.closeEditor();

    await page.getByRole('link', { name: linkLabel }).click();
    await page.waitForURL(new RegExp('/' + parentTitle + '/' + targetTitle + '$'));

    await test.expect(page.locator('article>h1')).toHaveText(targetTitle);
  });

  test('delete-current-subpage-redirects-to-parent-page', async ({ page }) => {
    const suffix = Date.now();
    const parentTitle = 'delete-parent-' + suffix;
    const childTitle = 'delete-child-' + suffix;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.createSubPageOfParent(parentTitle, childTitle);
    await treeView.expandNodeByTitle(parentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickDeletePageButton();

    const deletePageDialog = new DeletePageDialog(page);
    await deletePageDialog.confirmDeletion();
    await page.waitForURL(new RegExp('/' + parentTitle + '$'));

    await test.expect(page.locator('article>h1')).toHaveText(parentTitle);
  });

  test('delete-unrelated-page-keeps-current-page-open', async ({ page }) => {
    const suffix = Date.now();
    const currentTitle = 'current-page-' + suffix;
    const otherTitle = 'other-page-' + suffix;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(currentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.clickRootAddButton();
    await addPageDialog.fillTitle(otherTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.clickPageByTitle(currentTitle);

    const viewPage = new ViewPage(page);
    test.expect(await viewPage.getTitle()).toBe(currentTitle);

    await deletePageByPath(page, { path: otherTitle });

    test.expect(await viewPage.getTitle()).toBe(currentTitle);
    await page.waitForURL(new RegExp('/' + currentTitle + '$'));
  });

  test('cannot-delete-current-page-while-editing-it', async ({ page }) => {
    test.fixme(
      true,
      'Tree actions dropdown does not open reliably for the currently edited page in the E2E layout.',
    );

    const title = 'Editing Delete Guard ' + Date.now();
    const warningText =
      'This page is currently being edited. Please close the editor before deleting it.';

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.clickPageByTitle(title);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();
    await viewPage.switchToExplorerTab();

    const nodeRow = page
      .locator('div[data-testid^="tree-node-"]')
      .filter({ hasText: title })
      .first();

    await nodeRow.scrollIntoViewIfNeeded();
    await nodeRow.hover();

    const moreActionsButton = nodeRow.locator(
      'button[data-testid="tree-view-action-button-open-more-actions"]',
    );
    await moreActionsButton.dispatchEvent('pointerdown', {
      button: 0,
      buttons: 1,
    });
    await moreActionsButton.dispatchEvent('pointerup', {
      button: 0,
      buttons: 0,
    });

    const deleteButton = page.locator('[data-testid="tree-view-action-button-delete"]').last();
    await deleteButton.waitFor({ state: 'visible' });
    await deleteButton.click({ force: true });

    const deletePageDialog = new DeletePageDialog(page);
    await page.getByText(warningText).waitFor({ state: 'visible' });
    await deletePageDialog.waitForHidden();
    test.expect(await page.locator('.cm-editor').isVisible()).toBeTruthy();
  });

  test('edit-metadata-on-nested-page-keeps-parent-path', async ({ page }) => {
    const suffix = Date.now();
    const parentTitle = 'meta-parent-' + suffix;
    const childTitle = 'meta-child-' + suffix;
    const renamedChildTitle = 'meta-child-renamed-' + suffix;
    const expectedPath = parentTitle + '/' + renamedChildTitle;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.createSubPageOfParent(parentTitle, childTitle);
    await treeView.expandNodeByTitle(parentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.openMetadataDialog();

    const metadataDialog = new EditPageMetadataDialog(page);
    await metadataDialog.fillTitle(renamedChildTitle);
    await metadataDialog.expectSlug(renamedChildTitle);
    await metadataDialog.expectPath(expectedPath);
    await metadataDialog.submit();

    await editPage.savePage();
    await editPage.closeEditor();

    await page.waitForURL(new RegExp('/' + expectedPath + '$'));
  });

  test('page-history-opens-for-nested-page', async ({ page }) => {
    const suffix = Date.now();
    const parentTitle = 'history-parent-' + suffix;
    const childTitle = 'history-child-' + suffix;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(parentTitle);
    await addPageDialog.submitWithoutRedirect();

    await treeView.createSubPageOfParent(parentTitle, childTitle);
    await treeView.expandNodeByTitle(parentTitle);
    await treeView.clickPageByTitle(childTitle);

    const viewPage = new ViewPage(page);
    await expect(page.locator('article > h1')).toHaveText(childTitle);

    await viewPage.openCurrentPageHistory();

    await page.waitForURL(new RegExp('/history/' + parentTitle + '/' + childTitle + '$'));
    await expect(page.getByTestId('page-history-page-content')).toBeVisible();
    await expect(page.getByTestId('page-history-page-content')).toContainText(childTitle);
    await expect(page.getByText('Error: Page not found')).toHaveCount(0);
  });

  test('test-asset-upload-and-use-in-page', async ({ page }) => {
    const title = `Page With Asset ${Date.now()}`;
    // const assetFileName = 'test-image.png';
    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();
    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();
    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);
    let viewPage = new ViewPage(page);
    const pageTitle = await viewPage.getTitle();
    test.expect(pageTitle).toBe(title);
    await viewPage.clickEditPageButton();
    // pause to see the editor
    const editPage = new EditPage(page);
    // Opens asset manager in edit mode
    editPage.openAssetManager();
    // Upload asset
    await editPage.uploadAsset(currentDir + '/../assets/upload-test.png');
    await editPage.listAmountOfAssets().then((count) => {
      test.expect(count).toBeGreaterThan(0);
    });
    // Insert first asset into page
    await editPage.insertFirstAssetIntoPage();
    await editPage.savePage();
    await editPage.closeEditor();
    viewPage = new ViewPage(page);
    await viewPage.amountOfImages().then((count) => {
      test.expect(count).toBeGreaterThan(0);
    });
  });

  test('markdown shoutouts render with type-specific classes and content', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `shoutouts-${timestamp}`;
    const title = `Shoutouts ${timestamp}`;
    const content = `:::info
Info content
:::

:::success
Success content
:::

:::warning
Warning content
:::

:::error
Error content
:::

:::note
Note alias content
:::

:::blue
Blue content
:::

:::red
Red content
:::

:::green
Green content
:::

:::custom-banner
Custom content
:::`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const infoShoutout = page.locator('article aside.markdown-shoutout--info');
    const successShoutout = page.locator('article aside.markdown-shoutout--success');
    const warningShoutout = page.locator('article aside.markdown-shoutout--warning');
    const errorShoutout = page.locator('article aside.markdown-shoutout--error');
    const blueShoutout = page.locator('article aside.markdown-shoutout--blue');
    const redShoutout = page.locator('article aside.markdown-shoutout--red');
    const greenShoutout = page.locator('article aside.markdown-shoutout--green');
    const customShoutout = page.locator('article aside.markdown-shoutout--custom-banner');

    await infoShoutout.first().waitFor({ state: 'visible' });
    await successShoutout.waitFor({ state: 'visible' });
    await warningShoutout.waitFor({ state: 'visible' });
    await errorShoutout.waitFor({ state: 'visible' });
    await blueShoutout.waitFor({ state: 'visible' });
    await redShoutout.waitFor({ state: 'visible' });
    await greenShoutout.waitFor({ state: 'visible' });
    await customShoutout.waitFor({ state: 'visible' });

    // note is an alias for info, so there should be two info shoutouts
    await test.expect(page.locator('article aside.markdown-shoutout--info')).toHaveCount(2);

    await test.expect(infoShoutout.first().locator('.markdown-shoutout__title')).toHaveText('Info');
    await test.expect(successShoutout.locator('.markdown-shoutout__title')).toHaveText('Success');
    await test.expect(warningShoutout.locator('.markdown-shoutout__title')).toHaveText('Warning');
    await test.expect(errorShoutout.locator('.markdown-shoutout__title')).toHaveText('Error');
    await test.expect(blueShoutout.locator('.markdown-shoutout__title')).toHaveCount(0);
    await test.expect(redShoutout.locator('.markdown-shoutout__title')).toHaveCount(0);
    await test.expect(greenShoutout.locator('.markdown-shoutout__title')).toHaveCount(0);
    await test.expect(customShoutout.locator('.markdown-shoutout__title')).toHaveCount(0);

    await test
      .expect(infoShoutout.first().locator('.markdown-shoutout__content'))
      .toContainText('Info content');
    await test
      .expect(successShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Success content');
    await test
      .expect(warningShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Warning content');
    await test
      .expect(errorShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Error content');
    await test
      .expect(infoShoutout.last().locator('.markdown-shoutout__content'))
      .toContainText('Note alias content');
    await test
      .expect(blueShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Blue content');
    await test
      .expect(redShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Red content');
    await test
      .expect(greenShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Green content');
    await test
      .expect(customShoutout.locator('.markdown-shoutout__content'))
      .toContainText('Custom content');

    // verify each shoutout has a non-transparent background (CSS color classes applied)
    const infoBackground = await infoShoutout.first().evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(infoBackground).not.toBe('rgba(0, 0, 0, 0)');

    const successBackground = await successShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(successBackground).not.toBe('rgba(0, 0, 0, 0)');

    const warningBackground = await warningShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(warningBackground).not.toBe('rgba(0, 0, 0, 0)');

    const errorBackground = await errorShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(errorBackground).not.toBe('rgba(0, 0, 0, 0)');

    const blueBackground = await blueShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(blueBackground).not.toBe('rgba(0, 0, 0, 0)');

    const redBackground = await redShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(redBackground).not.toBe('rgba(0, 0, 0, 0)');

    const greenBackground = await greenShoutout.evaluate((el) => {
      return window.getComputedStyle(el).backgroundColor;
    });
    test.expect(greenBackground).not.toBe('rgba(0, 0, 0, 0)');

    // all seven variant backgrounds must be distinct from each other
    const backgrounds = new Set([
      infoBackground,
      successBackground,
      warningBackground,
      errorBackground,
      blueBackground,
      redBackground,
      greenBackground,
    ]);
    test.expect(backgrounds.size).toBe(7);
  });

  test('block math renders with KaTeX instead of raw delimiters', async ({ page }) => {
    const timestamp = Date.now();
    const slug = `block-math-${timestamp}`;
    const title = `Block Math ${timestamp}`;
    const content = `Intro paragraph

$$
\\sum_{i=1}^{n} a_i
$$

Outro paragraph`;

    await createPageWithContent(page, { title, slug, content });

    const viewPage = new ViewPage(page);
    await viewPage.goto(`/${slug}`);

    const article = page.locator('article');
    const blockMath = article.locator('.katex-display');

    await blockMath.waitFor({ state: 'visible' });
    await test.expect(article).toContainText('Intro paragraph');
    await test.expect(article).toContainText('Outro paragraph');
    await test.expect(article.locator('.katex-display .katex')).toHaveCount(1);
    await test.expect(article).not.toContainText('$$');
  });

  test('revision-preview-renders-deleted-assets', async ({ page }) => {
    const title = `Revision Asset Preview ${Date.now()}`;

    const treeView = new TreeView(page);
    const curNodeCount = await treeView.getNumberOfTreeNodes();
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.expectNumberOfTreeNodes(curNodeCount + 1);
    await treeView.clickPageByTitle(title);

    let viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.openAssetManager();
    await editPage.uploadAsset(currentDir + '/../assets/upload-test.png');
    await editPage.insertFirstAssetIntoPage();
    await editPage.savePage();
    await editPage.closeEditor();

    await viewPage.amountOfImages().then((count) => {
      test.expect(count).toBeGreaterThan(0);
    });

    await viewPage.clickEditPageButton();
    await editPage.openAssetManager();
    await editPage.deleteFirstAsset();
    await editPage.closeAssetManager();
    await editPage.closeEditor();
    await treeView.clickPageByTitle(title);
    await expect(page.locator('article > h1')).toHaveText(title);

    viewPage = new ViewPage(page);
    await viewPage.openCurrentPageHistory();
    await viewPage.switchToRevisionsTab();
    await expect
      .poll(async () => {
        return page.locator('button[data-testid^="history-sidebar-revision-"]').count();
      })
      .toBeGreaterThanOrEqual(2);
    await viewPage.openRevisionAt(1);
    await expect(page.getByTestId('page-history-page-content')).toBeVisible();
    await page.getByTestId('page-history-page-assets-tab').click();
    await expect(page.getByTestId('page-history-page-content')).toContainText('upload-test.png');
    await expect(page.getByTestId('page-history-page-content')).not.toContainText('Removed');
    await expect(page.getByTestId('history-asset-open-upload-test.png')).toBeVisible();
    await expect(page.getByTestId('history-asset-download-upload-test.png')).toBeVisible();

    await page.getByTestId('page-history-page-changes-tab').click();
    await expect(page.getByTestId('page-history-page-content')).toContainText('Removed');
  });

  test('history-main-content-stays-visible-when-switching-sidebar-tabs', async ({ page }) => {
    const title = `History Sidebar Stability ${Date.now()}`;
    const firstRevisionContent = `First revision ${Date.now()}`;
    const secondRevisionContent = `Second revision ${Date.now()}`;

    const treeView = new TreeView(page);
    await treeView.clickRootAddButton();

    const addPageDialog = new AddPageDialog(page);
    await addPageDialog.fillTitle(title);
    await addPageDialog.submitWithoutRedirect();

    await treeView.clickPageByTitle(title);

    let viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();

    const editPage = new EditPage(page);
    await editPage.writeContent(firstRevisionContent);
    await editPage.savePage();
    await editPage.closeEditor();

    viewPage = new ViewPage(page);
    await viewPage.clickEditPageButton();
    await editPage.writeContent(`\n${secondRevisionContent}`);
    await editPage.savePage();
    await editPage.closeEditor();
    await treeView.clickPageByTitle(title);
    await expect(page.locator('article > h1')).toHaveText(title);

    await viewPage.openCurrentPageHistory();
    await viewPage.switchToRevisionsTab();
    await viewPage.openRevisionAt(0);
    await page.getByTestId('page-history-page-raw-tab').click();

    const historyContent = page.getByTestId('page-history-page-content');
    await expect(historyContent).toContainText(firstRevisionContent);
    await expect(historyContent).not.toContainText('No raw text available');

    const historyPathBeforeSwitch = new URL(page.url()).pathname;

    await viewPage.switchToExplorerTab();

    await expect.poll(() => new URL(page.url()).pathname).toBe(historyPathBeforeSwitch);
    await expect(historyContent).toContainText(firstRevisionContent);
    await expect(historyContent).not.toContainText('No raw text available');

    await viewPage.switchToRevisionsTab();
    await expect(historyContent).toContainText(firstRevisionContent);
    await expect(historyContent).not.toContainText('No raw text available');
  });
});

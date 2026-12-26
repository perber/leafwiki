import { APIRequestContext, expect, request } from '@playwright/test';

const baseURL = process.env.E2E_BASE_URL || 'http://localhost:8080';
export const adminUser = process.env.E2E_ADMIN_USER || 'admin';
export const adminPassword = process.env.E2E_ADMIN_PASSWORD || 'admin';

export async function csrfHeader(ctx: APIRequestContext) {
  const { cookies } = await ctx.storageState();
  const csrf = cookies.find((c) => c.name.endsWith('leafwiki_csrf'));
  return { 'X-CSRF-Token': csrf ? decodeURIComponent(csrf.value) : '' };
}

// loggedIn returns a standalone API context with its own session cookies.
export async function loggedIn(identifier = adminUser, password = adminPassword) {
  const ctx = await request.newContext({ baseURL });
  const resp = await ctx.post('/api/auth/login', { data: { identifier, password } });
  expect(resp.status(), `login as ${identifier}`).toBe(200);
  return ctx;
}

// createPageViaApi creates a root-level page and returns its id.
export async function createPageViaApi(
  ctx: APIRequestContext,
  input: { title: string; slug: string; content: string },
) {
  const headers = await csrfHeader(ctx);
  const created = await ctx.post('/api/pages', {
    headers,
    data: { parentId: null, title: input.title, slug: input.slug, kind: 'page' },
  });
  expect(created.status(), `create page ${input.slug}`).toBe(201);
  const { id, version } = await created.json();
  const updated = await ctx.put(`/api/pages/${id}`, {
    headers,
    data: {
      version,
      title: input.title,
      slug: input.slug,
      content: input.content,
      tags: [],
      properties: {},
    },
  });
  expect(updated.ok(), `update page ${input.slug}`).toBeTruthy();
  return id as string;
}

// uploadAttachmentViaApi attaches a small text file to a page.
export async function uploadAttachmentViaApi(
  ctx: APIRequestContext,
  pageId: string,
  fileName: string,
) {
  const resp = await ctx.post(`/api/pages/${pageId}/assets`, {
    headers: await csrfHeader(ctx),
    multipart: {
      file: { name: fileName, mimeType: 'text/plain', buffer: Buffer.from('hello') },
    },
  });
  expect(resp.status(), `upload attachment ${fileName}`).toBe(201);
}

// setAlwaysShowToc sets the instance-wide "always show TOC" setting as admin.
export async function setAlwaysShowToc(alwaysShow: boolean) {
  const api = await loggedIn();
  const resp = await api.put('/api/admin/settings/toc-display', {
    headers: await csrfHeader(api),
    data: { alwaysShow },
  });
  expect(resp.status(), `set alwaysShowToc=${alwaysShow}`).toBe(200);
  await api.dispose();
}

// setContentWidth sets the instance-wide page content width as admin.
export async function setContentWidth(contentWidth: string) {
  const api = await loggedIn();
  const resp = await api.put('/api/admin/settings/content-width', {
    headers: await csrfHeader(api),
    data: { contentWidth },
  });
  expect(resp.status(), `set contentWidth=${contentWidth}`).toBe(200);
  await api.dispose();
}

// setShowSubpageCount sets the instance-wide "show subpage count" display
// setting as admin.
export async function setShowSubpageCount(showSubpageCount: boolean) {
  const api = await loggedIn();
  const resp = await api.put('/api/admin/settings/display', {
    headers: await csrfHeader(api),
    data: { showSubpageCount },
  });
  expect(resp.status(), `set showSubpageCount=${showSubpageCount}`).toBe(200);
  await api.dispose();
}

// setPanelSections shows or hides page side panel sections instance-wide as
// admin; a field left out keeps its value.
export async function setPanelSections(sections: {
  showPanelHighlights?: boolean;
  showPanelAttachments?: boolean;
}) {
  const api = await loggedIn();
  const resp = await api.put('/api/admin/settings/display', {
    headers: await csrfHeader(api),
    data: sections,
  });
  expect(resp.status(), `set panel sections ${JSON.stringify(sections)}`).toBe(200);
  await api.dispose();
}

// setPublicAccess turns instance-wide anonymous read access on or off as admin.
export async function setPublicAccess(enabled: boolean) {
  const api = await loggedIn();
  const resp = await api.put('/api/admin/settings/public-access', {
    headers: await csrfHeader(api),
    data: { enabled },
  });
  expect(resp.status(), `set publicAccess=${enabled}`).toBe(200);
  await api.dispose();
}

// setShareLinksEnabled switches share links on or off as admin (runtime
// switch, ADR-0028; the e2e server doesn't pin them).
export async function setShareLinksEnabled(admin: APIRequestContext, enabled: boolean) {
  const resp = await admin.put('/api/admin/settings/share-links', {
    headers: await csrfHeader(admin),
    data: { enabled },
  });
  expect(resp.ok(), `share links enabled=${enabled}`).toBeTruthy();
}

// createNodeViaApi creates an empty page or section under parentId (null for
// the root) and returns its id.
export async function createNodeViaApi(
  ctx: APIRequestContext,
  input: { title: string; slug: string; kind: 'page' | 'section'; parentId: string | null },
) {
  const created = await ctx.post('/api/pages', {
    headers: await csrfHeader(ctx),
    data: input,
  });
  expect(created.status(), `create ${input.kind} ${input.slug}`).toBe(201);
  return (await created.json()).id as string;
}

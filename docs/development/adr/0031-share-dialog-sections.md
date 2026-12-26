# ADR-0031: The share dialog renders registered sections

## Status

Proposed (2026-12-24)

## Context

The page toolbar's "Share {{item}}" button opens `features/page/PermalinkDialog.tsx`
(dialog type `page-permalink`). The dialog had one fixed content: the page's permanent
internal link, with copy and open buttons and two notes (what a permalink is for, and that it
still needs a sign-in).

Issue [#1252](https://github.com/perber/leafwiki/issues/1252) adds public share links. Their
UI (create a link, list and revoke the page's links) belongs in the same dialog, next to the
permalink, so a user finds every way to share a page in one place. It lives in its own
feature (`features/sharelinks`) with its own store and API client, and is shown only while
share links are available and the user may create them. Written into the dialog, that would
be an `if share links` branch and an import of another feature, which
[rule 1](../rules.md) rules out; further ways to share (an export link, an embed snippet)
would each add another branch.

[ADR-0021](./0021-page-side-panel-sections.md) composes the page side panel's sections in the
page viewer, without a registry, and names this case as the condition to revisit: sections
contributed by features the composing code shouldn't know about.

## Decision

- `lib/registries/shareDialogSectionRegistry.ts` defines the seam:
  `ShareDialogSection = { id, order, isEnabled?(ctx), render(ctx) }` and
  `ShareDialogSectionRegistry` (`register`, which throws on a duplicate id, `getAllSections`,
  and `getSections(ctx)`: the enabled sections by ascending `order`, ties in registration
  order). It has the shape of the dialog and panel-item registries next to it.
- The context is plain data, `ShareDialogSectionContext = { page: { id, slug, title }, role }`.
  `role` is the signed-in user's role, `undefined` without a signed-in user. The dialog reads
  the session store once and builds the context; sections don't read the page feature's state
  or the session store for it. A section that needs its own data (share link settings, the
  page's links) loads it from its feature-local store. The dialog copies the three page
  fields one by one, so a caller passing a whole `Page` doesn't widen what sections see.
- With auth disabled nobody is signed in, so `role` is `undefined`: a section gated on a role
  is hidden then, and a section that should show without auth decides that in its own
  `isEnabled`. Unlike `settingsSectionRegistry`, the registry has no `authDisabled` bypass.
- `lib/registries/index.tsx` creates the instance (`shareDialogSectionRegistry`) and
  registers the built-in sections, as it does for dialogs and sidebar panels. The permalink is
  the first: `features/page/PermalinkSection.tsx`, id `permalink`, order 100, always enabled.
- Sections from other features are lazy-loaded: `render` returns a `lazy()` component inside
  `Suspense`, which keeps them out of the main bundle, as the `LazyExoticComponent` entries of
  `settingsSectionRegistry` do. The built-in permalink section is imported eagerly on purpose
  (about 1–2 kB, and `copy-to-clipboard` already sits in a shared chunk), so the timing of
  its `autoFocus` doesn't change.
- `PermalinkDialog` keeps its title, description, close button and dialog type, and renders
  `getSections(ctx)` in order, each section's root as a direct child of the dialog body. It
  knows no section by name.

A new way to share a page is a section component in its feature plus one `register` call; the
dialog does not change.

## Alternatives considered

- **Compose the sections in the dialog**, like the page side panel (ADR-0021): the dialog
  would import every section from every feature and decide when each is shown, which is the
  branch this seam is meant to avoid.
- **A second dialog for share links**, opened by its own toolbar button: two entry points
  for the same task, and the toolbar's `useToolbarActions` would need a branch on share link
  availability instead.
- **Sections as data (render primitives)**, as in ADR-0021: the side panel renders the same
  section in two places and needs that control. A share dialog section has its own form,
  state and requests, and is rendered once, so it renders its own React nodes.
- **Pass the stores instead of a context**: a section could then depend on anything in the
  app, and tests would have to set up stores to render one.
- **Rename the dialog to `ShareDialog` now**: clearer, but it renames the dialog type, the
  lazy import and the tests in a change that is meant to have no visible effect. Left for
  when the dialog's own strings change.

## Consequences

- The public-link section (#1252) registers itself with an `order` above 100 and an
  `isEnabled` on the context; the dialog and the permalink section stay unchanged.
- A section that needs more about the page (its path, whether it is a section) widens
  `ShareDialogSectionContext.page`, and the toolbar has to pass it; that changes the seam.
- Sections are registered at module load. A section whose availability is known only later
  (from a request) stays registered and renders nothing or a notice until it knows.
- The dialog's title, description and close button stay in the dialog. If a section needs to
  change them, the seam has to grow.
- Revisit if sections need to talk to each other or to the dialog footer (e.g. one confirm
  button for several sections).

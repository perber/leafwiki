# Public links (share links)

> ⚗️ **Experimental.** Public links are new and may change before they are declared stable.
> They are off until an admin switches them on. Related issue:
> [#1252](https://github.com/perber/leafwiki/issues/1252).

A public link lets people **without an account** read one page, or one page and everything below
it, while the rest of the wiki stays private. Whoever has the link can read what it covers;
nobody needs to log in. A link is read-only: visitors can't edit, search, comment or see any
page outside the link.

Typical uses: a customer section shared with that customer, a how-to shared with a supplier,
release notes shared with a partner.

## Switching public links on

An admin switches them on under **Settings → Public links**: click **Switch on public links**
and confirm. While they are off, no link opens and no new link can be created. Existing links are
kept: they stay listed, can still be revoked, and **open again when public links are switched
back on**. Revoke the links you no longer want before switching on again.

An operator can take the decision out of the admin's hands with `--enable-share-links`
(`LEAFWIKI_ENABLE_SHARE_LINKS`):

| Setting | Effect |
|---|---|
| unset (default) | An admin switches public links on and off in Settings. Off on a new instance. |
| `--enable-share-links=true` | Pinned on. Settings shows "Set by environment configuration" and has no switch. |
| `--enable-share-links=false` | Pinned off completely: no link opens, nothing can be created, and Settings explains why. |

Snapshots (Settings → Full Backup) contain the links, their statistics and the switch. Restoring
a snapshot brings back the links as they were when it was taken, **including links revoked
since then**: after a restore, check Settings → Public links and revoke them again. The restore
also brings back whether public links were on, unless `--enable-share-links` pins them.

## Creating a link

Editors and admins create links in the **Share** dialog of a page (the share button in the page
toolbar). The **Public link** section offers:

- **Single page or subtree.** By default the link opens only this page. **Include subpages**
  makes it open every page below as well. That comes with a warning: **pages that are added or
  moved below this page later become visible through the link too**, without anyone creating a
  new link. You have to confirm that before the link can be created.
- **Expiry.** In 1 day, in 7 days, in 30 days (the default), never, or on a custom date (the
  link then works until the end of that day in your timezone). After that the link stops
  opening.
- **Create public link.** The dialog shows the full URL, `https://<your-wiki>/s/<token>` (with
  `LEAFWIKI_BASE_PATH`, `https://<your-wiki>/<base>/s/<token>`), with a copy button. **The URL
  is shown only once.** LeafWiki keeps only a fingerprint of the token, so it can't display the
  link again. Copy it before you close the dialog; if you lose it, revoke the link and create a
  new one.

Below that, a toggle with the number of links opens the page's existing public links (collapsed
by default): their status (active, expired), scope, expiry and who created them, each with a
**Revoke** button. The list never shows the URL. Any editor or admin can revoke any link.

Viewers, anonymous readers in public read mode, and API keys can't create links.

## What visitors see

The link opens a reduced page at `/s/<token>`: the site name and logo, the page title and
content, and the page's images and attachments. A subtree link adds a navigation of the pages
it covers (a drawer on phones). Links to pages inside the link work; links to any other page
are shown as plain text, so a visitor can't even tell whether that page exists. There is no
search, no wiki navigation, no edit, share or favorite button, no login and no user menu. Tags,
properties, backlinks, authors and the page's place in the wiki are not shown.

The visitor's browser still receives the page's full Markdown (without frontmatter), so
anything hidden in it, such as HTML comments or the paths that links to other pages point to,
can be read in the browser's developer tools, even though those pages are neither shown nor
confirmed to exist. Don't keep in a shared page what its readers must not see.

A link keeps working when its page is renamed or moved. Pages moved out of a subtree link stop
being visible through it.

An unknown, expired or revoked link, a link whose page was deleted, and a page outside the link
all show the same message, "This link isn't available". Visitors can't tell these cases apart.
After too many invalid links from one network, LeafWiki asks to try again in a few minutes.

A logged-in user who opens a public link sees exactly what an anonymous visitor sees.

## All links (admins)

**Settings → Public links** also lists every public link of the wiki, newest first: the page
(linked, or "Deleted page" when the page was deleted), status, whether it opens the page only or
its subpages too, when it was created, when it expires, **views** and **last opened**. Views
count the pages read through a link (not images or files) and are updated about once a minute. A
link can't be opened or copied here, only revoked. The link statistics hold no IP addresses or
other visitor data, and revoking a link removes them too. The request log, which is on by
default, records the client IP address and time of every request, through a link like any other,
but never the token; turn it off with `--disable-request-log` (`LEAFWIKI_DISABLE_REQUEST_LOG`).

## Revoking

Revoke a link from the page's Share dialog or from Settings → Public links. It stops working with
the very next request, with no grace period. Revoking can't be undone; create a new link if
needed. Switching public links off stops all links at once but does not revoke them.

## With `--disable-auth`

Without authentication every visitor acts as an editor. The Share dialog hides the Public link
section, but **while public links are on, anyone who can reach the server can create and revoke
links through the API**. Those links keep working after authentication is turned on. While
authentication is off:

- Settings → Public links is shown, but switching fails with an error (the server answers 403);
- the list of all links can't be loaded (403), so these links can't be reviewed there.

Pin `--enable-share-links=false` while running without authentication. After turning
authentication on, review Settings → Public links and revoke the links created by the public
editor.

## Behind a reverse proxy that requires a login

If a proxy in front of LeafWiki asks every visitor to log in, public links only work when the
proxy lets the viewer's paths through without a login, and it must not write the link URLs into
its logs. See [Share links behind a proxy that requires a login](./install/nginx.md#7-share-links-behind-a-proxy-that-requires-a-login).

## Security notes

- **Anyone who has the link can read what it covers.** Forwarded mails, chat messages and
  screenshots pass the access on. Prefer single-page links and an expiry.
- **The token stays in the browser history** of everyone who opened the link, and in any proxy
  log that records full URLs. LeafWiki itself never logs the token and tells browsers and search
  engines not to pass it on, cache or index it.
- **A subtree link grows with the wiki.** Check what is below the page before you share it, and
  again before you move a page there.
- **Revoke when in doubt.** Creating a new link takes a few seconds.

## Upgrading: a top-level page named `s`

`/s/…` now belongs to public links, so a new top-level page can't be named `s`. An existing
top-level page `s` still loads and LeafWiki logs a warning at start, but its view URL `/s`,
the URLs of its subpages `/s/<child>`, and its permalink all lead to the public link viewer,
which shows "This link isn't available". Rename or move the page from its menu in the
navigation, or open it in the editor at `/e/s` and change its slug there.

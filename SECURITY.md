# Security Policy

## Supported Versions

Only the latest released version of LeafWiki is supported with security updates.

| Version | Supported |
| --- | --- |
| Latest release | :white_check_mark: |
| Older releases | :x: |

## Threat model

LeafWiki is built for teams whose editors are trusted. It is not an open wiki where anyone may
edit. Editors and admins are trusted with page content and its layout: raw HTML, class names
and inline styles in a page may change how that page looks, and can even place content over
the app's own interface. That is not treated as a vulnerability.

We do treat these as vulnerabilities:

- running script in another user's browser (XSS), from any role
- gaining a role or permission the account doesn't have
- reading or changing pages, files or settings outside the user's role
- anything an anonymous visitor or a viewer can do beyond reading
- server-side issues such as path traversal, unsafe file serving or resource exhaustion

## Reporting a Vulnerability

Please do not report security vulnerabilities through public GitHub issues or discussions.

Instead, send a private report to `security@leafwiki.com` with:

- a short description of the issue
- affected version and deployment details
- reproduction steps or a proof of concept
- impact assessment, if known

There's no reward for submitting a report. With the reporter's consent, we may acknowledge security reporters in release notes. We appreciate your contribution to making LeafWiki more secure.

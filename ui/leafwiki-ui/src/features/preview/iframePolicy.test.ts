import { iframeDimension, resolveIframe } from './iframePolicy'

const allowed = [
  'www.youtube-nocookie.com',
  'player.vimeo.com',
  'xn--bcher-kva.example',
  'wiki.example.com',
]
const pageOrigin = 'https://wiki.example.com'

describe('resolveIframe', () => {
  it.each([
    {
      name: 'an allowed host',
      src: 'https://www.youtube-nocookie.com/embed/abc?start=10',
      want: 'https://www.youtube-nocookie.com/embed/abc?start=10',
    },
    {
      name: 'an allowed host in upper case',
      src: 'https://WWW.YouTube-NoCookie.com/embed/abc',
      want: 'https://www.youtube-nocookie.com/embed/abc',
    },
    {
      name: 'an allowed host with a trailing dot',
      src: 'https://player.vimeo.com./video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'the default port written out',
      src: 'https://player.vimeo.com:443/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'surrounding whitespace',
      src: '  https://player.vimeo.com/video/1  ',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'backslashes the URL parser reads as slashes',
      src: 'https:\\\\player.vimeo.com\\video\\1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'a non-ASCII host whose punycode form is allowed',
      src: 'https://bücher.example/x',
      want: 'https://xn--bcher-kva.example/x',
    },
    {
      name: 'an upper-case scheme',
      src: 'HTTPS://player.vimeo.com/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'a tab and a newline inside the scheme, which the parser removes',
      src: 'ht\tt\nps://player.vimeo.com/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'the default port with a leading zero',
      src: 'https://player.vimeo.com:0443/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'an empty userinfo',
      src: 'https://:@player.vimeo.com/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'a percent-encoded dot in the host',
      src: 'https://player%2Evimeo.com/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'full-width dots and enclosed letters (IDNA-mapped to the allowed host)',
      src: 'https://\u24dflayer\u3002vimeo\u3002com/video/1',
      want: 'https://player.vimeo.com/video/1',
    },
    {
      name: 'quotes and markup in the path, re-serialized percent-encoded',
      src: 'https://player.vimeo.com/x"onload="a#<script>',
      want: 'https://player.vimeo.com/x%22onload=%22a#%3Cscript%3E',
    },
    {
      name: 'a very long path',
      src: `https://player.vimeo.com/${'a'.repeat(100_000)}`,
      want: `https://player.vimeo.com/${'a'.repeat(100_000)}`,
    },
  ])('embeds $name', ({ src, want }) => {
    expect(resolveIframe(src, allowed, pageOrigin)).toEqual({
      kind: 'embed',
      src: want,
    })
  })

  it.each([
    {
      name: 'a host not on the list',
      src: 'https://evil.example/x',
      host: 'evil.example',
      href: 'https://evil.example/x',
    },
    {
      name: 'an allowed host as a prefix of another domain',
      src: 'https://www.youtube-nocookie.com.evil.example/x',
      host: 'www.youtube-nocookie.com.evil.example',
      href: 'https://www.youtube-nocookie.com.evil.example/x',
    },
    {
      name: 'an allowed host as a suffix of another label',
      src: 'https://evilplayer.vimeo.com/x',
      host: 'evilplayer.vimeo.com',
      href: 'https://evilplayer.vimeo.com/x',
    },
    {
      name: 'a parent domain of an allowed host',
      src: 'https://vimeo.com/1',
      host: 'vimeo.com',
      href: 'https://vimeo.com/1',
    },
    {
      name: 'an allowed host only in the fragment',
      src: 'https://evil.example#@www.youtube-nocookie.com',
      host: 'evil.example',
      href: 'https://evil.example/#@www.youtube-nocookie.com',
    },
    {
      name: 'backslashes leading to another host',
      src: 'https:\\\\evil.example',
      host: 'evil.example',
      href: 'https://evil.example/',
    },
    {
      name: 'a non-ASCII host whose punycode form is not allowed',
      src: 'https://bücher.example.org/x',
      host: 'xn--bcher-kva.example.org',
      href: 'https://xn--bcher-kva.example.org/x',
    },
    {
      name: 'a backslash before an @ that only the path holds',
      src: 'https://evil.example\\@player.vimeo.com/',
      host: 'evil.example',
      href: 'https://evil.example/@player.vimeo.com/',
    },
    {
      name: 'two trailing dots',
      src: 'https://player.vimeo.com../video/1',
      host: 'player.vimeo.com.',
      href: 'https://player.vimeo.com./video/1',
    },
    {
      name: 'an IPv4 literal',
      src: 'https://127.0.0.1/x',
      host: '127.0.0.1',
      href: 'https://127.0.0.1/x',
    },
    {
      name: 'a hex IPv4 literal',
      src: 'https://0x7f.1/x',
      host: '127.0.0.1',
      href: 'https://127.0.0.1/x',
    },
    {
      name: 'an IPv6 literal',
      src: 'https://[::1]/x',
      host: '[::1]',
      href: 'https://[::1]/x',
    },
    {
      name: 'the wiki itself with a trailing dot',
      src: 'https://wiki.example.com./some-page',
      host: 'wiki.example.com',
      href: 'https://wiki.example.com/some-page',
    },
    {
      name: 'the wiki itself in upper case',
      src: 'https://WIKI.example.com/some-page',
      host: 'wiki.example.com',
      href: 'https://wiki.example.com/some-page',
    },
    {
      name: 'the wiki itself, even when listed',
      src: 'https://wiki.example.com/some-page',
      host: 'wiki.example.com',
      href: 'https://wiki.example.com/some-page',
    },
  ])('blocks $name as a host', ({ src, host, href }) => {
    expect(resolveIframe(src, allowed, pageOrigin)).toEqual({
      kind: 'blocked',
      reason: 'host',
      host,
      href,
    })
  })

  it('blocks the wiki host served on another port and scheme', () => {
    expect(
      resolveIframe(
        'https://wiki.example.com/x',
        allowed,
        'http://wiki.example.com:8080',
      ),
    ).toMatchObject({ kind: 'blocked', reason: 'host' })
  })

  // A wiki opened as https://wiki.example.com./ has a trailing dot in its
  // own hostname; it is still the same host as the listed one.
  it.each([
    { name: 'a trailing dot', origin: 'https://wiki.example.com.' },
    {
      name: 'a trailing dot and a port',
      origin: 'https://WIKI.example.com.:8443',
    },
  ])('blocks the wiki host when its own origin has $name', ({ origin }) => {
    expect(
      resolveIframe('https://wiki.example.com/x', allowed, origin),
    ).toMatchObject({ kind: 'blocked', reason: 'host' })
  })

  it('blocks every host when the allowlist is empty', () => {
    expect(
      resolveIframe(
        'https://www.youtube-nocookie.com/embed/abc',
        [],
        pageOrigin,
      ),
    ).toMatchObject({ kind: 'blocked', reason: 'host' })
  })

  it.each([
    {
      name: 'an http URL',
      src: 'http://www.youtube-nocookie.com/embed/abc',
      href: 'http://www.youtube-nocookie.com/embed/abc',
    },
    {
      name: 'a port other than 443',
      src: 'https://player.vimeo.com:8443/video/1',
      href: 'https://player.vimeo.com:8443/video/1',
    },
  ])('blocks $name as invalid and keeps a link', ({ src, href }) => {
    expect(resolveIframe(src, allowed, pageOrigin)).toEqual({
      kind: 'blocked',
      reason: 'invalid',
      href,
    })
  })

  it.each([
    { name: 'a javascript: URL', src: 'javascript:alert(1)' },
    { name: 'a data: URL', src: 'data:text/html,<script>alert(1)</script>' },
    { name: 'a blob: URL', src: 'blob:https://player.vimeo.com/0b5c' },
    { name: 'about:blank', src: 'about:blank' },
    { name: 'a relative path', src: 'embed/abc' },
    { name: 'an API path', src: '/api/pages' },
    { name: 'an asset path', src: 'assets/manual.pdf' },
    { name: 'a protocol-relative URL', src: '//evil.example/x' },
    { name: 'a backslash protocol-relative URL', src: '\\\\evil.example\\x' },
    { name: 'an empty src', src: '' },
    {
      name: 'userinfo that looks like an allowed host',
      src: 'https://www.youtube-nocookie.com@evil.example/x',
    },
    {
      name: 'a password in the URL',
      src: 'https://user:secret@player.vimeo.com/video/1',
    },
    {
      name: 'an allowed host and port as userinfo',
      src: 'https://player.vimeo.com:443@evil.example/x',
    },
    { name: 'whitespace only', src: '   ' },
    {
      name: 'a javascript: URL that contains an allowed URL',
      src: 'javascript:https://player.vimeo.com/',
    },
  ])('blocks $name as invalid without a link', ({ src }) => {
    expect(resolveIframe(src, allowed, pageOrigin)).toEqual({
      kind: 'blocked',
      reason: 'invalid',
    })
  })
})

describe('iframeDimension', () => {
  it.each([
    { name: 'a bare number as pixels', value: '560', want: '560px' },
    { name: 'a number value as pixels', value: 315, want: '315px' },
    { name: 'pixels', value: '560px', want: '560px' },
    { name: 'a percentage', value: '100%', want: '100%' },
    { name: 'no value', value: undefined, want: undefined },
    { name: 'an empty value', value: '', want: undefined },
    { name: 'five digits', value: '12345', want: undefined },
    { name: 'another unit', value: '50vh', want: undefined },
    { name: 'a negative number', value: '-1', want: undefined },
    { name: 'a fraction', value: '1.5', want: undefined },
    { name: 'surrounding space', value: ' 560', want: undefined },
    {
      name: 'a CSS injection',
      value: '100%;position:fixed',
      want: undefined,
    },
    { name: 'a CSS function', value: 'calc(100%)', want: undefined },
  ])('reads $name', ({ value, want }) => {
    expect(iframeDimension(value)).toBe(want)
  })
})

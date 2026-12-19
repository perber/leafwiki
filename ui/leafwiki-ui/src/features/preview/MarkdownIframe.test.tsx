import { render, screen } from '@testing-library/react'
import { useConfigStore } from '@/stores/config'
import { MarkdownIframe } from './MarkdownIframe'

const allowedSrc = 'https://www.youtube-nocookie.com/embed/abc'

const FORCED_SANDBOX =
  'allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-presentation'

describe('MarkdownIframe', () => {
  beforeEach(() => {
    useConfigStore.setState({
      iframeAllowedHosts: ['www.youtube-nocookie.com'],
    })
  })

  afterEach(() => {
    useConfigStore.setState({ iframeAllowedHosts: [] })
  })

  it('frames an allowed host with the attributes the renderer owns', () => {
    render(<MarkdownIframe src={allowedSrc} />)

    const frame = document.querySelector('iframe')
    expect(frame).not.toBeNull()
    expect(frame?.getAttribute('src')).toBe(allowedSrc)
    expect(frame?.getAttribute('sandbox')).toBe(FORCED_SANDBOX)
    expect(frame?.getAttribute('allow')).toBe(
      'fullscreen; picture-in-picture; encrypted-media',
    )
    expect(frame?.hasAttribute('allowfullscreen')).toBe(true)
    expect(frame?.getAttribute('referrerpolicy')).toBe('strict-origin')
    expect(frame?.getAttribute('loading')).toBe('lazy')
    expect(frame?.hasAttribute('name')).toBe(false)
    expect(frame?.getAttribute('title')).toBe('Embedded content')
  })

  // Guards the component itself, not only the sanitizer in front of it: even
  // if a schema change let more attributes through, none of them reach the
  // frame or the card.
  it.each([
    { name: 'an allowed host', src: allowedSrc },
    { name: 'a host that is not allowed', src: 'https://evil.example/x' },
  ])('never passes extra props through for $name', ({ src }) => {
    const onLoad = vi.fn()
    const extra = {
      src,
      srcDoc: '<script>window.__xss = 1</script>',
      sandbox: 'allow-top-navigation',
      allow: 'camera; microphone',
      name: 'cookie',
      id: 'root',
      className: 'fixed inset-0 z-50',
      style: { position: 'fixed' },
      onLoad,
      referrerPolicy: 'unsafe-url',
      allowFullScreen: false,
      credentialless: 'true',
    } as unknown as Parameters<typeof MarkdownIframe>[0]
    const { container } = render(<MarkdownIframe {...extra} />)

    const elements = Array.from(container.querySelectorAll('*'))
    for (const element of elements) {
      for (const attribute of [
        'srcdoc',
        'name',
        'id',
        'credentialless',
        'onload',
      ]) {
        expect(element.hasAttribute(attribute), attribute).toBe(false)
      }
      expect(element.className).not.toContain('fixed')
      expect((element as HTMLElement).style.position).toBe('')
    }
    const frame = container.querySelector('iframe')
    if (frame) {
      expect(frame.getAttribute('sandbox')).toBe(FORCED_SANDBOX)
      expect(frame.getAttribute('referrerpolicy')).toBe('strict-origin')
    }
    expect(container.innerHTML).not.toContain('window.__xss')
  })

  it('renders markup in the author title as text', () => {
    const title = '<img src=x onerror="window.__xss = 1">'
    const { container } = render(
      <MarkdownIframe src="https://evil.example/x" title={title} />,
    )

    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByRole('link')).toHaveTextContent(title)
  })

  it('uses the author title for the frame', () => {
    render(<MarkdownIframe src={allowedSrc} title="Intro video" />)

    expect(document.querySelector('iframe')?.getAttribute('title')).toBe(
      'Intro video',
    )
  })

  it('offers the framed page in a new tab', () => {
    render(<MarkdownIframe src={allowedSrc} />)

    const link = screen.getByRole('link')
    expect(link.getAttribute('href')).toBe(allowedSrc)
    expect(link.getAttribute('target')).toBe('_blank')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
    expect(link).toHaveTextContent('Open in new tab')
  })

  it.each([
    {
      name: 'a percentage width and a unitless height',
      width: '50%',
      height: '315',
      wantWidth: '50%',
      wantHeight: '315px',
      wantRatio: false,
    },
    {
      name: 'a pixel height',
      width: undefined,
      height: '400px',
      wantWidth: '',
      wantHeight: '400px',
      wantRatio: false,
    },
    // A percentage height has nothing to resolve against inside the page
    // flow and would collapse to the browser's 150px; the ratio applies.
    {
      name: 'a percentage height',
      width: '100%',
      height: '100%',
      wantWidth: '100%',
      wantHeight: '',
      wantRatio: true,
    },
    {
      name: 'no size',
      width: undefined,
      height: undefined,
      wantWidth: '',
      wantHeight: '',
      wantRatio: true,
    },
    {
      name: 'values with CSS in them',
      width: '100%;position:fixed',
      height: '1px;top:0',
      wantWidth: '',
      wantHeight: '',
      wantRatio: true,
    },
  ])(
    'sizes the embed from $name',
    ({ width, height, wantWidth, wantHeight, wantRatio }) => {
      const { container } = render(
        <MarkdownIframe src={allowedSrc} width={width} height={height} />,
      )

      const wrapper = container.querySelector<HTMLElement>(
        '.markdown-iframe-embed',
      )
      const frame = container.querySelector('iframe')
      expect(wrapper?.style.width).toBe(wantWidth)
      expect(frame?.style.height).toBe(wantHeight)
      expect(
        frame?.classList.contains('markdown-iframe-embed__frame--ratio'),
      ).toBe(wantRatio)
      expect(wrapper?.style.position).toBe('')
      expect(frame?.style.top).toBe('')
    },
  )

  it('keeps the data-line of the source for the editor scroll sync', () => {
    const { container } = render(
      <MarkdownIframe src={allowedSrc} data-line="7" />,
    )

    expect(
      container
        .querySelector('.markdown-iframe-embed')
        ?.getAttribute('data-line'),
    ).toBe('7')
  })

  it('shows a card with the host and a link for a host that is not allowed', () => {
    const { container } = render(
      <MarkdownIframe src="https://evil.example/x" title="Promo" />,
    )

    expect(container.querySelector('iframe')).toBeNull()
    const link = screen.getByRole('link')
    expect(link.getAttribute('href')).toBe('https://evil.example/x')
    expect(link.getAttribute('target')).toBe('_blank')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
    expect(link).toHaveTextContent('Promo')
    expect(link).toHaveTextContent(
      'evil.example is not on the list of sites this wiki embeds',
    )
  })

  it('shows a card for every host while the allowlist is empty', () => {
    useConfigStore.setState({ iframeAllowedHosts: [] })
    const { container } = render(<MarkdownIframe src={allowedSrc} />)

    expect(container.querySelector('iframe')).toBeNull()
    expect(screen.getByRole('link')).toHaveTextContent(
      'www.youtube-nocookie.com is not on the list of sites this wiki embeds',
    )
  })

  it.each([
    { name: 'a javascript: URL', src: 'javascript:alert(1)' },
    { name: 'a data: URL', src: 'data:text/html,<b>x</b>' },
    { name: 'a relative path', src: '/api/pages' },
    { name: 'no src', src: undefined },
  ])('shows a card without a link for $name', ({ src }) => {
    const { container } = render(<MarkdownIframe src={src} />)

    expect(container.querySelector('iframe')).toBeNull()
    expect(screen.queryByRole('link')).toBeNull()
    expect(container).toHaveTextContent('This embed cannot be shown')
  })

  it('links an http URL but does not frame it', () => {
    const { container } = render(
      <MarkdownIframe src="http://www.youtube-nocookie.com/embed/abc" />,
    )

    expect(container.querySelector('iframe')).toBeNull()
    expect(screen.getByRole('link').getAttribute('href')).toBe(
      'http://www.youtube-nocookie.com/embed/abc',
    )
  })
})

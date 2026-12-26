import '@/lib/i18n'
import MarkdownPreview from '@/features/preview/MarkdownPreview'
import { render } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createSharedLinkResolver } from './sharedLinkResolver'
import { useSharedViewStore } from './sharedViewStore'

vi.mock('@/lib/config', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/config')>()),
  BASE_PATH: '/wiki',
  API_BASE_URL: '/wiki',
}))

const TOKEN = 'tok_1-A'
const origin = window.location.origin

function renderImage(src: string) {
  const content = `![Pic](${src})`
  useSharedViewStore.setState({
    status: 'ready',
    page: {
      id: 'root',
      title: 'Shared',
      kind: 'page',
      content,
      updatedAt: '2026-12-01T10:00:00Z',
      links: [],
    },
  })
  return render(
    <MemoryRouter basename="/wiki" initialEntries={[`/wiki/s/${TOKEN}`]}>
      <MarkdownPreview
        content={content}
        linkResolver={createSharedLinkResolver(TOKEN)}
      />
    </MemoryRouter>,
  )
}

// Behind a base path the wiki writes asset srcs with or without it; both
// must load through /wiki/api/shared, never /api/shared at the root.
describe('createSharedLinkResolver under a base path', () => {
  beforeEach(() => {
    useSharedViewStore.getState().clear()
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
      dispatchEvent: vi.fn(),
    }))
  })

  it.each([
    { name: 'an absolute asset path', src: '/assets/p-1/pic.png' },
    { name: 'a relative asset path', src: 'assets/p-1/pic.png' },
    {
      name: 'a base-path-prefixed asset path',
      src: '/wiki/assets/p-1/pic.png',
    },
  ])('loads $name through the share link', ({ src }) => {
    const { getByAltText } = renderImage(src)

    const url = new URL(getByAltText('Pic').getAttribute('src')!, origin)
    expect(url.pathname).toBe(`/wiki/api/shared/${TOKEN}/assets/p-1/pic.png`)
  })
})

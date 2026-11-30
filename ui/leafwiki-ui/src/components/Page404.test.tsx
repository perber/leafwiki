import type { PageNode } from '@/lib/api/pages'
import { buildFlatPageSearchItems } from '@/lib/pageSearch'
import { useTreeStore } from '@/stores/tree'
import { render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Page404 from './Page404'

vi.mock('@/lib/api/pages', async () => {
  const actual =
    await vi.importActual<typeof import('@/lib/api/pages')>('@/lib/api/pages')
  return {
    ...actual,
    lookupPath: vi.fn().mockResolvedValue({ canCreate: false, exists: false }),
  }
})

const page = (
  id: string,
  title: string,
  path: string,
  children: PageNode[] | null = null,
): PageNode => ({
  id,
  title,
  slug: path.split('/').pop() ?? '',
  path,
  version: 'v1',
  kind: children ? 'section' : 'page',
  children,
})

beforeEach(() => {
  const tree = page('root', 'Root', '', [
    page('a', 'A', 'a', [page('a-intro', 'Intro', 'a/intro')]),
    page('b', 'B', 'b', [page('b-intro', 'Intro', 'b/intro')]),
    page('setup', 'Server Setup', 'server-setup'),
  ])
  const byId: Record<string, PageNode> = {}
  const walk = (n: PageNode) => {
    byId[n.id] = n
    n.children?.forEach(walk)
  }
  walk(tree)
  useTreeStore.setState({
    tree,
    byId,
    flatPages: buildFlatPageSearchItems(tree),
  })
})

function suggestions(targetPath?: string) {
  render(
    <MemoryRouter>
      <Page404 allowCreate targetPath={targetPath} />
    </MemoryRouter>,
  )
  const list = screen.queryByTestId('page404-suggestions')
  return list
    ? within(list)
        .getAllByRole('link')
        .map((a) => a.getAttribute('href'))
    : []
}

describe('Page404 suggestions', () => {
  it('lists every page with the same slug', () => {
    expect(suggestions('/old/intro')).toEqual(['/a/intro', '/b/intro'])
  })

  it('falls back to close matches by title', () => {
    expect(suggestions('/setup')).toEqual(['/server-setup'])
  })

  it('shows nothing without matches or target path', () => {
    expect(suggestions('/zzz')).toEqual([])
    expect(suggestions()).toEqual([])
  })
})

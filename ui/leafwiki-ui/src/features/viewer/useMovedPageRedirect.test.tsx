import type { PageNode } from '@/lib/api/pages'
import { useTreeStore } from '@/stores/tree'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { MemoryRouter, useLocation } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useMovedPageRedirect } from './useMovedPageRedirect'

const toastMock = vi.hoisted(() => ({ info: vi.fn() }))
vi.mock('sonner', () => ({ toast: toastMock }))

const page = (id: string, slug: string, path: string): PageNode => ({
  id,
  title: id,
  slug,
  path,
  version: 'v1',
  kind: 'page',
  children: null,
})

function setTree(...nodes: PageNode[]) {
  useTreeStore.setState({
    byId: Object.fromEntries(nodes.map((n) => [n.id, n])),
  })
}

function run(url: string, notFound = true) {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[url]}>{children}</MemoryRouter>
  )
  return renderHook(
    () => {
      useMovedPageRedirect(notFound)
      const { pathname, hash } = useLocation()
      return pathname + hash
    },
    { wrapper },
  )
}

beforeEach(() => {
  toastMock.info.mockClear()
})

describe('useMovedPageRedirect', () => {
  it('redirects to the single page with the same slug and says so', () => {
    setTree(page('lw', 'leafwiki', 'software/leafwiki'))
    const { result } = run('/leafwiki#setup')
    expect(result.current).toBe('/software/leafwiki#setup')
    expect(toastMock.info).toHaveBeenCalledTimes(1)
  })

  it('stays when several or no pages share the slug', () => {
    setTree(page('a', 'intro', 'a/intro'), page('b', 'intro', 'b/intro'))
    expect(run('/intro').result.current).toBe('/intro')
    expect(run('/nope').result.current).toBe('/nope')
    expect(toastMock.info).not.toHaveBeenCalled()
  })

  it('stays when found or when the tree still has the old path', () => {
    setTree(page('lw', 'leafwiki', 'leafwiki'))
    const stale = run('/leafwiki')
    expect(stale.result.current).toBe('/leafwiki')
    stale.unmount()
    setTree(page('lw', 'leafwiki', 'software/leafwiki'))
    expect(run('/leafwiki', false).result.current).toBe('/leafwiki')
    expect(toastMock.info).not.toHaveBeenCalled()
  })
})

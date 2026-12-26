import type { PageNode } from '@/lib/api/pages'
import { DIALOG_IMAGE_PREVIEW } from '@/lib/registries'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import { wikiLinkResolver } from './wikiLinkResolver'

function page(id: string, path: string, title: string): PageNode {
  return {
    id,
    title,
    slug: path,
    path,
    version: 'v1',
    kind: 'page',
    children: null,
    parentId: null,
  }
}

function setTree(...pages: PageNode[]) {
  useTreeStore.setState({
    byId: Object.fromEntries(pages.map((p) => [p.id, p])),
    byPath: Object.fromEntries(pages.map((p) => [p.path, p])),
  })
}

describe('wikiLinkResolver', () => {
  beforeEach(() => {
    useDialogsStore.setState({ dialogType: null, dialogProps: null })
    setTree()
  })

  describe('useWikilinkTitleLookup', () => {
    const intro = page('p1', 'intro', 'Intro')
    const guideA = page('p2', 'a/guide', 'Guide')
    const guideB = page('p3', 'b/guide', 'Guide')

    it.each([
      { name: 'one page by exact title', title: 'Intro', want: [intro] },
      { name: 'ignoring the case', title: 'iNTRO', want: [intro] },
      {
        name: 'every page sharing a title',
        title: 'guide',
        want: [guideA, guideB],
      },
      { name: 'nothing for an unknown title', title: 'Missing', want: [] },
    ])('finds $name in the tree', ({ title, want }) => {
      setTree(intro, guideA, guideB)

      const { result } = renderHook(() =>
        wikiLinkResolver.useWikilinkTitleLookup(),
      )

      expect(result.current(title)).toEqual(want)
    })

    it('keeps its identity across renders while the tree is unchanged', () => {
      setTree(intro)
      const { result, rerender } = renderHook(() =>
        wikiLinkResolver.useWikilinkTitleLookup(),
      )
      const first = result.current

      rerender()

      expect(result.current).toBe(first)
    })

    it('follows tree changes', () => {
      setTree(intro)
      const { result } = renderHook(() =>
        wikiLinkResolver.useWikilinkTitleLookup(),
      )
      expect(result.current('Renamed')).toEqual([])

      const renamed = { ...intro, title: 'Renamed' }
      act(() => setTree(renamed))

      expect(result.current('Renamed')).toEqual([renamed])
    })
  })

  it('leaves asset URLs to the preview defaults', () => {
    expect(wikiLinkResolver.resolveAssetUrl).toBeUndefined()
  })

  it('opens an image in the image preview dialog', () => {
    wikiLinkResolver.openImage({ src: '/assets/p/pic.png?v=1', alt: 'Pic' })

    const state = useDialogsStore.getState()
    expect(state.dialogType).toBe(DIALOG_IMAGE_PREVIEW)
    expect(state.dialogProps).toEqual({
      src: '/assets/p/pic.png?v=1',
      alt: 'Pic',
    })
  })
})

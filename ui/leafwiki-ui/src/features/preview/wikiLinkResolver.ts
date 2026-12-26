import { buildWikiTitleIndex } from '@/lib/preprocessWikilinks'
import { DIALOG_IMAGE_PREVIEW } from '@/lib/registries'
import { useDialogsStore } from '@/stores/dialogs'
import { useTreeStore } from '@/stores/tree'
import { useCallback, useMemo } from 'react'
import type { PreviewLinkResolver } from './previewLinkResolver'
import { WikiPageLink } from './WikiPageLink'

// The resolver every preview uses unless it is given another one: wikilinks
// and page links resolve against the whole tree, assets keep their src and
// images open in the image preview dialog (ADR-0030).
export const wikiLinkResolver: PreviewLinkResolver = {
  useWikilinkTitleLookup: useWikiTitleLookup,
  PageLink: WikiPageLink,
  openImage: ({ src, alt }) =>
    useDialogsStore.getState().openDialog(DIALOG_IMAGE_PREVIEW, { src, alt }),
}

function useWikiTitleLookup() {
  const treeById = useTreeStore((s) => s.byId)
  const wikiTitleIndex = useMemo(
    () => buildWikiTitleIndex(treeById),
    [treeById],
  )
  return useCallback(
    (title: string) => wikiTitleIndex.get(title.toLowerCase()) ?? [],
    [wikiTitleIndex],
  )
}

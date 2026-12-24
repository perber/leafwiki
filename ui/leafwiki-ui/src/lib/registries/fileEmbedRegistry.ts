// fileEmbedRegistry
// The extension point for files that `![alt](file.ext)` renders in the page
// instead of as an image (ADR-0029). A new format is one component plus one
// entry in `fileEmbeds` — no edits needed to the preview, the editor upload or
// the asset manager.
//
// Import this file directly, not through `lib/registries/index.tsx`, which
// pulls in the page tree and the dialogs.

import { MarkdownPdfEmbed } from '@/features/preview/MarkdownPdfEmbed'
import type { ComponentType } from 'react'

export interface FileEmbedProps {
  // The source as written in the page. The component must resolve it through
  // `resolveAssetUrl`: page history maps it to the asset of that revision.
  src?: string
  alt?: string
  width?: number | string
  resolveAssetUrl?: (src: string) => string
}

export interface FileEmbed {
  id: string
  // Lowercase, without a dot; unique across all entries.
  extensions: string[]
  // Matched exactly. No generic types such as application/xml: they would
  // claim files of other formats.
  mimeTypes: string[]
  // Titles of the asset manager's insert buttons, 'assets' namespace.
  insertLabelKey: string
  insertLinkLabelKey: string
  Component: ComponentType<FileEmbedProps>
}

export const fileEmbeds: FileEmbed[] = [
  {
    id: 'pdf',
    extensions: ['pdf'],
    mimeTypes: ['application/pdf'],
    insertLabelKey: 'item.insertPdf',
    insertLinkLabelKey: 'item.insertPdfLink',
    Component: MarkdownPdfEmbed,
  },
]

function findByExtension(name: string): FileEmbed | undefined {
  const extension = name.split('.').pop()?.toLowerCase() ?? ''
  return fileEmbeds.find((embed) => embed.extensions.includes(extension))
}

// findFileEmbedBySrc looks up the embed for a source in a page; a `?query` and
// a `#fragment` are not part of the file name.
export function findFileEmbedBySrc(src?: string): FileEmbed | undefined {
  return src ? findByExtension(src.split(/[?#]/)[0]) : undefined
}

// findFileEmbedForFile looks up the embed for a file by its name, then by its
// MIME type. Pass an empty MIME type when it isn't known.
export function findFileEmbedForFile(
  name: string,
  mimeType: string,
): FileEmbed | undefined {
  return (
    findByExtension(name) ??
    fileEmbeds.find((embed) => embed.mimeTypes.includes(mimeType))
  )
}

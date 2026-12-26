// shareDialogSectionRegistry
// The "Share {{item}}" dialog (features/page/PermalinkDialog.tsx) renders the
// sections registered here, in order; it doesn't know which ones exist
// (ADR-0031). A new way to share a page is one section, registered in
// lib/registries/index.tsx, with no change to the dialog.

import type { Page } from '@/lib/api/pages'
import type { JSX } from 'react'

// What a section gets from the dialog: plain data, no stores, so a section
// from another feature doesn't reach into the page feature.
export interface ShareDialogSectionContext {
  page: Pick<Page, 'id' | 'slug' | 'title'>
  // Role of the signed-in user; undefined when nobody is signed in (e.g.
  // with auth disabled).
  role: string | undefined
}

export interface ShareDialogSection {
  // Unique across all sections; the dialog uses it as React key.
  id: string
  // Ascending; sections with the same order keep their registration order.
  order: number
  // Undefined means always shown.
  isEnabled?: (ctx: ShareDialogSectionContext) => boolean
  render: (ctx: ShareDialogSectionContext) => JSX.Element
}

export class ShareDialogSectionRegistry {
  private sections: Map<string, ShareDialogSection> = new Map()

  register(section: ShareDialogSection) {
    if (this.sections.has(section.id)) {
      throw new Error(
        `Share dialog section with id ${section.id} is already registered.`,
      )
    }
    this.sections.set(section.id, section)
  }

  getAllSections(): ShareDialogSection[] {
    return Array.from(this.sections.values())
  }

  // The sections the dialog shows for ctx, in display order.
  getSections(ctx: ShareDialogSectionContext): ShareDialogSection[] {
    return this.getAllSections()
      .filter((section) => section.isEnabled?.(ctx) ?? true)
      .sort((a, b) => a.order - b.order)
  }
}

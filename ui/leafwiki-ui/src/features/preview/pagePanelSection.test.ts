import { describe, expect, it } from 'vitest'
import {
  panelTitleKey,
  visiblePanelSections,
  withoutHiddenSections,
  type PagePanelSection,
} from './pagePanelSection'

function section(
  id: string,
  titleKey: string,
  itemCount: number,
): PagePanelSection {
  return {
    id,
    titleKey,
    items: Array.from({ length: itemCount }, (_, i) => ({
      kind: 'anchor' as const,
      key: `${id}-${i}`,
      label: `${id} ${i}`,
      testId: `${id}-${i}`,
    })),
  }
}

// Headings, highlights, attachments — the order PageViewer composes them in.
function pageSections(
  headings: number,
  highlights: number,
  attachments: number,
) {
  return [
    section('headings', 'toc.onThisPage', headings),
    section('highlights', 'toc.highlights', highlights),
    section('attachments', 'toc.downloads', attachments),
  ]
}

describe('panelTitleKey', () => {
  it.each([
    { name: 'headings only', counts: [3, 0, 0], want: 'toc.onThisPage' },
    {
      name: 'headings and attachments',
      counts: [3, 0, 2],
      want: 'toc.onThisPage',
    },
    { name: 'all three', counts: [3, 1, 2], want: 'toc.onThisPage' },
    { name: 'highlights only', counts: [0, 1, 0], want: 'toc.highlights' },
    // The middle section titles the panel once it is the first non-empty one.
    {
      name: 'highlights and attachments',
      counts: [0, 1, 2],
      want: 'toc.highlights',
    },
    { name: 'attachments only', counts: [0, 0, 2], want: 'toc.downloads' },
    { name: 'none', counts: [0, 0, 0], want: 'toc.onThisPage' },
  ])(
    'titles the panel after the first non-empty section: $name',
    ({ counts: [headings, highlights, attachments], want }) => {
      expect(
        panelTitleKey(pageSections(headings, highlights, attachments)),
      ).toBe(want)
    },
  )

  it('falls back to "on this page" without any sections', () => {
    expect(panelTitleKey([])).toBe('toc.onThisPage')
  })
})

describe('visiblePanelSections', () => {
  it('drops empty sections and keeps the order of the rest', () => {
    const sections = [
      section('a', 'a', 1),
      section('b', 'b', 0),
      section('c', 'c', 2),
    ]
    expect(visiblePanelSections(sections).map((s) => s.id)).toEqual(['a', 'c'])
  })
})

describe('withoutHiddenSections', () => {
  it.each([
    {
      name: 'nothing hidden',
      hidden: [],
      want: ['headings', 'highlights', 'attachments'],
    },
    {
      name: 'highlights hidden',
      hidden: ['highlights'],
      want: ['headings', 'attachments'],
    },
    {
      name: 'attachments hidden',
      hidden: ['attachments'],
      want: ['headings', 'highlights'],
    },
    {
      name: 'both hidden',
      hidden: ['highlights', 'attachments'],
      want: ['headings'],
    },
    {
      name: 'an unknown id',
      hidden: ['backlinks'],
      want: ['headings', 'highlights', 'attachments'],
    },
  ])(
    'drops the hidden sections and keeps the order: $name',
    ({ hidden, want }) => {
      expect(
        withoutHiddenSections(pageSections(1, 1, 1), hidden).map((s) => s.id),
      ).toEqual(want)
    },
  )

  // PageViewer shows the side panel and the dropdown only while a section
  // has items; hiding every non-empty one collapses the pane.
  it('leaves nothing to show when every non-empty section is hidden', () => {
    const sections = withoutHiddenSections(pageSections(0, 2, 3), [
      'highlights',
      'attachments',
    ])
    expect(visiblePanelSections(sections)).toEqual([])
    expect(panelTitleKey(sections)).toBe('toc.onThisPage')
  })

  it('titles the panel after the first section that is still shown', () => {
    expect(
      panelTitleKey(
        withoutHiddenSections(pageSections(0, 2, 3), ['highlights']),
      ),
    ).toBe('toc.downloads')
  })
})

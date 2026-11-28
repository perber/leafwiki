import { describe, expect, it } from 'vitest'
import en from '../locales/en/display.json'
import { DEFAULT_PAGE_DISPLAY } from './pageDisplay'
import {
  HIDEABLE_PANEL_SECTIONS,
  hiddenPanelSectionIds,
  PANEL_SECTION_ATTACHMENTS,
  PANEL_SECTION_HIGHLIGHTS,
} from './panelSections'

describe('HIDEABLE_PANEL_SECTIONS', () => {
  it('lists highlights and attachments in panel order', () => {
    expect(HIDEABLE_PANEL_SECTIONS.map((s) => s.id)).toEqual([
      PANEL_SECTION_HIGHLIGHTS,
      PANEL_SECTION_ATTACHMENTS,
    ])
  })

  it.each(HIDEABLE_PANEL_SECTIONS)(
    '$id is shown by default and has an English label',
    ({ settingKey, labelKey }) => {
      expect(DEFAULT_PAGE_DISPLAY[settingKey]).toBe(true)
      expect(en).toHaveProperty([labelKey])
    },
  )
})

describe('hiddenPanelSectionIds', () => {
  it.each([
    { name: 'nothing hidden by default', overrides: {}, want: [] },
    {
      name: 'highlights hidden',
      overrides: { showPanelHighlights: false },
      want: ['highlights'],
    },
    {
      name: 'attachments hidden',
      overrides: { showPanelAttachments: false },
      want: ['attachments'],
    },
    {
      name: 'both hidden',
      overrides: { showPanelHighlights: false, showPanelAttachments: false },
      want: ['highlights', 'attachments'],
    },
  ])('$name', ({ overrides, want }) => {
    expect(
      hiddenPanelSectionIds({ ...DEFAULT_PAGE_DISPLAY, ...overrides }),
    ).toEqual(want)
  })
})

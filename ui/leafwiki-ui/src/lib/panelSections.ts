import type { PageDisplay } from './pageDisplay'

// Ids of the page side panel sections an admin can hide (ADR-0021). The
// producers in features/ use them as their section id. What is persisted is
// each entry's settingKey, so a settingKey must not change once shipped.
export const PANEL_SECTION_HIGHLIGHTS = 'highlights'
export const PANEL_SECTION_ATTACHMENTS = 'attachments'

export type HideablePanelSection = {
  // PagePanelSection.id of the section.
  id: string
  // The display setting that shows (true) or hides (false) it.
  settingKey: Extract<keyof PageDisplay, `showPanel${string}`>
  // Checkbox label, i18n key in the `display` namespace.
  labelKey: string
}

// The sections Settings > Display offers to hide, in panel order. Making
// another section hideable is one entry here plus its setting.
export const HIDEABLE_PANEL_SECTIONS: readonly HideablePanelSection[] = [
  {
    id: PANEL_SECTION_HIGHLIGHTS,
    settingKey: 'showPanelHighlights',
    labelKey: 'pagePanelHighlightsCheckboxLabel',
  },
  {
    id: PANEL_SECTION_ATTACHMENTS,
    settingKey: 'showPanelAttachments',
    labelKey: 'pagePanelAttachmentsCheckboxLabel',
  },
]

// The ids of the sections the display settings hide.
export function hiddenPanelSectionIds(display: PageDisplay): string[] {
  return HIDEABLE_PANEL_SECTIONS.filter(
    (section) => !display[section.settingKey],
  ).map((section) => section.id)
}

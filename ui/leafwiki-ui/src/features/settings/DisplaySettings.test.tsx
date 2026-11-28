import { ApiLocalizedError } from '@/lib/api/errors'
import i18next from '@/lib/i18n'
import { DEFAULT_PAGE_DISPLAY, type PageDisplay } from '@/lib/pageDisplay'
import { useConfigStore } from '@/stores/config'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DisplaySettings from './DisplaySettings'

vi.mock('sonner', () => ({
  toast: { error: vi.fn(), success: vi.fn() },
}))

import { toast } from 'sonner'

const updatePageDisplay = vi.fn()

function setConfig(overrides: Partial<PageDisplay>) {
  useConfigStore.setState({
    pageDisplay: { ...DEFAULT_PAGE_DISPLAY, ...overrides },
    updatePageDisplay,
  })
}

// Server-side template for a failed write through PUT /display, which the
// Display page uses for every setting (pagedisplay.Service.Update in
// internal/pagedisplay/service.go).
const PERSIST_FAILED_TEMPLATE = 'failed to update page display setting'

const errorLocales = import.meta.glob<{ default: Record<string, string> }>(
  '../../locales/*/errors.json',
  { eager: true },
)
const errorsByLang = Object.entries(errorLocales).map(([path, mod]) => ({
  lang: /locales\/([^/]+)\/errors\.json$/.exec(path)![1],
  translation: mod.default[PERSIST_FAILED_TEMPLATE],
}))

// Every checkbox on the page saves one boolean field on its own.
const checkboxSettings = [
  {
    name: 'table of contents',
    label: 'Always show the table of contents',
    testId: 'display-toc-checkbox',
    settingKey: 'alwaysShowToc' as const,
    savedToast: 'Table of contents setting saved',
  },
  {
    name: 'subpage count',
    label: 'Show the number of subpages',
    testId: 'display-subpage-count-checkbox',
    settingKey: 'showSubpageCount' as const,
    savedToast: 'Subpage count setting saved',
  },
  {
    name: 'highlights panel section',
    label: 'Highlights',
    testId: 'display-panel-section-highlights-checkbox',
    settingKey: 'showPanelHighlights' as const,
    savedToast: 'Page panel setting saved',
  },
  {
    name: 'attachments panel section',
    label: 'Attached Media',
    testId: 'display-panel-section-attachments-checkbox',
    settingKey: 'showPanelAttachments' as const,
    savedToast: 'Page panel setting saved',
  },
]
const checkboxSettingStates = checkboxSettings.flatMap((setting) =>
  [false, true].map((value) => ({ ...setting, value })),
)

beforeEach(() => {
  vi.clearAllMocks()
  updatePageDisplay.mockResolvedValue(undefined)
  // jsdom has no real layout/pointer-capture engine, which Radix's Select
  // relies on when opening its popover — stub the bits it touches.
  window.HTMLElement.prototype.scrollIntoView = vi.fn()
  window.HTMLElement.prototype.hasPointerCapture = vi
    .fn()
    .mockReturnValue(false)
  window.HTMLElement.prototype.releasePointerCapture = vi.fn()
})

describe('DisplaySettings', () => {
  it.each(checkboxSettingStates)(
    'the $name checkbox reflects the stored value $value',
    ({ label, testId, settingKey, value }) => {
      setConfig({ [settingKey]: value })
      render(<DisplaySettings />)

      const checkbox = screen.getByRole('checkbox', { name: label })
      expect(checkbox).toHaveAttribute('data-testid', testId)
      expect(checkbox).toHaveAttribute('aria-checked', String(value))
    },
  )

  it.each(checkboxSettingStates)(
    'toggling the $name checkbox from $value saves only its field',
    async ({ testId, settingKey, value, savedToast }) => {
      const user = userEvent.setup({ pointerEventsCheck: 0 })
      setConfig({ [settingKey]: value })
      render(<DisplaySettings />)

      await user.click(screen.getByTestId(testId))
      expect(updatePageDisplay).toHaveBeenCalledWith({ [settingKey]: !value })
      expect(toast.success).toHaveBeenCalledWith(savedToast)
    },
  )

  it.each(checkboxSettings)(
    'shows the error toast when saving the $name checkbox fails',
    async ({ testId }) => {
      const user = userEvent.setup({ pointerEventsCheck: 0 })
      updatePageDisplay.mockRejectedValueOnce(new Error('boom'))
      setConfig({})
      render(<DisplaySettings />)

      await user.click(screen.getByTestId(testId))
      expect(toast.error).toHaveBeenCalledWith('boom')
      expect(toast.success).not.toHaveBeenCalled()
    },
  )

  it('lists the panel sections under their own heading', () => {
    render(<DisplaySettings />)

    expect(
      screen.getByRole('heading', { name: 'Page panel' }),
    ).toBeInTheDocument()
  })

  it('labels the page width picker and shows the current width', () => {
    setConfig({ contentWidth: 'wide' })
    render(<DisplaySettings />)

    expect(
      screen.getByRole('combobox', { name: 'Width of the page content' }),
    ).toHaveTextContent('Wide')
  })

  it('gives the width field a label distinct from its section title', () => {
    render(<DisplaySettings />)

    expect(screen.getAllByText('Page width')).toHaveLength(1)
    expect(
      screen.getByRole('heading', { name: 'Page width' }),
    ).toBeInTheDocument()
  })

  it('picking a width applies immediately and shows a success toast', async () => {
    const user = userEvent.setup({ delay: null, pointerEventsCheck: 0 })
    setConfig({ contentWidth: 'default' })
    render(<DisplaySettings />)

    await user.click(screen.getByTestId('display-content-width-select'))
    await user.click(await screen.findByRole('option', { name: 'Wide' }))

    expect(updatePageDisplay).toHaveBeenCalledWith({ contentWidth: 'wide' })
    expect(toast.success).toHaveBeenCalledWith('Page width saved')
  })

  it('shows an error toast and keeps the old width when saving the width fails', async () => {
    const user = userEvent.setup({ delay: null, pointerEventsCheck: 0 })
    updatePageDisplay.mockRejectedValueOnce(new Error('boom'))
    setConfig({ contentWidth: 'default' })
    render(<DisplaySettings />)

    await user.click(screen.getByTestId('display-content-width-select'))
    await user.click(await screen.findByRole('option', { name: 'Wide' }))

    expect(toast.error).toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
    expect(
      screen.getByTestId('display-content-width-select'),
    ).toHaveTextContent('Default')
  })
  it('picking the width that is already set sends no request', async () => {
    const user = userEvent.setup({ delay: null, pointerEventsCheck: 0 })
    setConfig({ contentWidth: 'wide' })
    render(<DisplaySettings />)

    await user.click(screen.getByTestId('display-content-width-select'))
    await user.click(await screen.findByRole('option', { name: 'Wide' }))

    expect(updatePageDisplay).not.toHaveBeenCalled()
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('translates the server rejection of an unknown width', async () => {
    const user = userEvent.setup({ delay: null, pointerEventsCheck: 0 })
    updatePageDisplay.mockRejectedValueOnce(
      new ApiLocalizedError({
        code: 'page_display_invalid_content_width',
        message: 'Invalid page content width',
        template: 'invalid page content width',
        args: ['wide'],
      }),
    )
    setConfig({ contentWidth: 'default' })
    render(<DisplaySettings />)

    await user.click(screen.getByTestId('display-content-width-select'))
    await user.click(await screen.findByRole('option', { name: 'Wide' }))

    expect(toast.error).toHaveBeenCalledWith(
      expect.stringContaining('Invalid page width'),
    )
  })

  it.each(errorsByLang)(
    'toasts the translated persist failure in $lang',
    async ({ lang, translation }) => {
      expect(
        translation,
        `locales/${lang}/errors.json lacks the display settings persist failure`,
      ).toBeTruthy()
      await i18next.changeLanguage(lang)
      try {
        const user = userEvent.setup({ pointerEventsCheck: 0 })
        updatePageDisplay.mockRejectedValueOnce(
          new ApiLocalizedError({
            code: 'page_display_update_failed',
            message: 'raw server message',
            template: PERSIST_FAILED_TEMPLATE,
          }),
        )
        setConfig({ alwaysShowToc: false })
        render(<DisplaySettings />)

        await user.click(screen.getByTestId('display-toc-checkbox'))
        expect(toast.error).toHaveBeenCalledWith(translation)
      } finally {
        await i18next.changeLanguage('en')
      }
    },
  )
})

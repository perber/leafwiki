import i18next from '@/lib/i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { handleFieldErrors } from './handleFieldErrors'

vi.mock('sonner', () => ({ toast: { error: vi.fn() } }))

function validationError(field: string, message: string) {
  return { error: 'validation_error', fields: [{ field, message }] }
}

describe('handleFieldErrors', () => {
  afterEach(async () => {
    await i18next.changeLanguage('en')
  })

  it.each([
    {
      name: 'translates a message that is an errors key',
      lang: 'en',
      message: 'slug is reserved at the top level',
      want: "This name can't be used for a top-level page",
    },
    {
      name: 'translates it in the active language',
      lang: 'de',
      message: 'slug is reserved at the top level',
      want: 'Dieser Name kann für eine Seite auf oberster Ebene nicht verwendet werden',
    },
    {
      name: 'keeps any other message verbatim',
      lang: 'en',
      message: "slug 'index' is reserved",
      want: "slug 'index' is reserved",
    },
    {
      name: 'keeps a message with separators verbatim',
      lang: 'en',
      message: "Invalid slug 'a.b': must not: contain dots",
      want: "Invalid slug 'a.b': must not: contain dots",
    },
    {
      name: 'keeps a message with i18next nesting verbatim',
      lang: 'en',
      message: "Invalid slug '$t(common:language.selfName)'",
      want: "Invalid slug '$t(common:language.selfName)'",
    },
  ])('$name', async ({ lang, message, want }) => {
    await i18next.changeLanguage(lang)
    const setFieldErrors = vi.fn()

    handleFieldErrors(
      validationError('slug', message),
      setFieldErrors,
      'fallback',
    )

    expect(setFieldErrors).toHaveBeenCalledWith({ slug: want })
  })
})

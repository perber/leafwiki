import i18next from '@/lib/i18n'
import { afterEach, describe, expect, it } from 'vitest'
import { mapApiError, translateApiMessage } from './errors'

describe('translateApiMessage', () => {
  afterEach(async () => {
    await i18next.changeLanguage('en')
  })

  it.each([
    {
      name: 'translates an errors key',
      lang: 'en',
      message: 'slug is reserved at the top level',
      want: "This name can't be used for a top-level page",
    },
    {
      name: 'translates an errors key in the active language',
      lang: 'fr',
      message: 'slug is reserved at the top level',
      want: 'Ce nom ne peut pas être utilisé pour une page de premier niveau',
    },
    {
      name: 'keeps an unknown message verbatim',
      lang: 'en',
      message: "slug 'index' is reserved",
      want: "slug 'index' is reserved",
    },
    {
      name: 'does not resolve i18next nesting in an unknown message',
      lang: 'en',
      message: 'Title $t(common:language.selfName)',
      want: 'Title $t(common:language.selfName)',
    },
  ])('$name', async ({ lang, message, want }) => {
    await i18next.changeLanguage(lang)
    expect(translateApiMessage(message)).toBe(want)
  })
})

describe('mapApiError', () => {
  // Most field messages are plain English from the backend; only those that
  // are errors keys are shown, so other languages keep the caller's
  // translated fallback.
  it.each([
    {
      name: 'shows the translated field messages',
      fields: [{ field: 'slug', message: 'slug is reserved at the top level' }],
      want: "This name can't be used for a top-level page",
    },
    {
      name: 'shows only the translated ones of mixed field messages',
      fields: [
        { field: 'title', message: 'Title must not be empty' },
        { field: 'slug', message: 'slug is reserved at the top level' },
      ],
      want: "This name can't be used for a top-level page",
    },
    {
      name: 'falls back when no field message is translated',
      fields: [
        { field: 'title', message: 'Title must not be empty' },
        { field: 'slug', message: "Invalid slug 'x': must not be empty" },
      ],
      want: 'Error saving page',
    },
    {
      name: 'falls back without field messages',
      fields: [],
      want: 'Error saving page',
    },
  ])('validation error: $name', ({ fields, want }) => {
    expect(
      mapApiError({ error: 'validation_error', fields }, 'Error saving page'),
    ).toEqual({ message: want })
  })
})

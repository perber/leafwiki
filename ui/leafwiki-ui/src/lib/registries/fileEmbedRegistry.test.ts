import {
  AUDIO_EXTENSIONS,
  IMAGE_EXTENSIONS,
  VIDEO_EXTENSIONS,
} from '@/lib/config'
import i18next from '@/lib/i18n'
import { describe, expect, it } from 'vitest'
import {
  fileEmbeds,
  findFileEmbedBySrc,
  findFileEmbedForFile,
} from './fileEmbedRegistry'

describe('findFileEmbedBySrc', () => {
  it.each([
    [undefined, undefined],
    ['', undefined],
    ['/assets/manual.pdf', 'pdf'],
    ['/assets/MANUAL.PDF', 'pdf'],
    ['/assets/manual.pdf?download=1', 'pdf'],
    ['/assets/manual.pdf#page=3', 'pdf'],
    ['/assets/manual.pdf.png', undefined],
    ['/assets/pdf', undefined],
    ['/assets/manual.png?x=.pdf', undefined],
    ['/assets/übersicht äöü.pdf', 'pdf'],
  ])('%j -> %j', (src, expected) => {
    expect(findFileEmbedBySrc(src)?.id).toBe(expected)
  })
})

describe('findFileEmbedForFile', () => {
  it.each([
    ['the extension', 'manual.pdf', '', 'pdf'],
    ['an uppercase extension', 'MANUAL.PDF', '', 'pdf'],
    ['the MIME type alone', 'manual.bin', 'application/pdf', 'pdf'],
    ['the extension over an unknown MIME type', 'a.pdf', 'text/plain', 'pdf'],
    ['neither', 'z.zip', 'application/zip', undefined],
    ['no extension and no MIME type', 'README', '', undefined],
    // A file name is not a URL: # and ? belong to the name.
    ['the real extension behind a #', 'a.pdf#1.zip', '', undefined],
    ['the real extension behind a ?', 'a.zip?.pdf', '', 'pdf'],
  ])('matches by %s', (_name, filename, mimeType, expected) => {
    expect(findFileEmbedForFile(filename, mimeType)?.id).toBe(expected)
  })
})

describe('fileEmbeds', () => {
  it.each([
    ['ids', fileEmbeds.map((e) => e.id)],
    ['extensions', fileEmbeds.flatMap((e) => e.extensions)],
    ['MIME types', fileEmbeds.flatMap((e) => e.mimeTypes)],
  ])('has unique %s', (_name, values) => {
    expect(values).toEqual([...new Set(values)])
  })

  it.each(fileEmbeds)(
    '$id lists lowercase extensions without a dot',
    ({ extensions }) => {
      expect(extensions).not.toHaveLength(0)
      for (const extension of extensions) {
        expect(extension).toMatch(/^[a-z0-9]+$/)
      }
    },
  )

  it.each(fileEmbeds)(
    '$id claims no image, audio or video extension',
    ({ extensions }) => {
      for (const media of [
        ...IMAGE_EXTENSIONS,
        ...AUDIO_EXTENSIONS,
        ...VIDEO_EXTENSIONS,
      ]) {
        expect(extensions).not.toContain(media)
      }
    },
  )

  it.each(fileEmbeds)('$id claims no generic MIME type', ({ mimeTypes }) => {
    for (const generic of [
      '',
      'application/octet-stream',
      'application/xml',
      'text/xml',
      'application/json',
      'application/zip',
      'text/plain',
    ]) {
      expect(mimeTypes).not.toContain(generic)
    }
  })

  it.each(fileEmbeds)(
    '$id has its insert labels in the assets namespace',
    ({ insertLabelKey, insertLinkLabelKey }) => {
      for (const key of [insertLabelKey, insertLinkLabelKey]) {
        expect(i18next.exists(key, { ns: 'assets' })).toBe(true)
      }
    },
  )
})

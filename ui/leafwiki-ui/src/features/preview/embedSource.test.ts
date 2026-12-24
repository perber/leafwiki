import { describe, expect, it } from 'vitest'
import { fileNameOf, isSameOrigin } from './embedSource'

describe('isSameOrigin', () => {
  it.each([
    ['/assets/manual.pdf', true],
    ['assets/manual.pdf', true],
    [`${location.origin}/assets/manual.pdf?v=1#page=2`, true],
    ['https://example.com/manual.pdf', false],
    ['//example.com/manual.pdf', false],
    ['/\\example.com/manual.pdf', false],
    ['data:application/pdf;base64,AAAA', false],
    ['http://[', false],
  ])('%j -> %j', (src, expected) => {
    expect(isSameOrigin(src)).toBe(expected)
  })
})

describe('fileNameOf', () => {
  it.each([
    ['/assets/manual.pdf', 'manual.pdf'],
    ['/assets/Benutzer%20Handbuch.pdf#page=2', 'Benutzer Handbuch.pdf'],
    ['/assets/manual.pdf?path=/other/name.pdf', 'manual.pdf'],
    ['manual.pdf', 'manual.pdf'],
    // Not valid percent-encoding: shown as it is.
    ['/assets/100%.pdf', '100%.pdf'],
    ['/assets/', ''],
  ])('%j -> %j', (src, expected) => {
    expect(fileNameOf(src)).toBe(expected)
  })
})

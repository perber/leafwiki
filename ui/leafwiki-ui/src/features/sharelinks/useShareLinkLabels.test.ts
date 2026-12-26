import { formatDateOnly, formatDateTime } from '@/lib/formatDate'
import { useUserSettingsStore } from '@/stores/userSettings'
import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it } from 'vitest'
import {
  useShareLinkLabels,
  type ShareLinkLabelSource,
} from './useShareLinkLabels'

const CREATED = '2026-12-01T10:00:00Z'
const EXPIRES = '2999-01-01T10:00:00Z'
const PAST = '2021-01-01T00:00:00Z'
// Fixed formats, so the expected dates don't depend on the test machine.
const PREFS = { dateFormat: 'iso', timeFormat: '24h' } as const

function source(
  overrides: Partial<ShareLinkLabelSource> = {},
): ShareLinkLabelSource {
  return {
    includeChildren: false,
    creatorKind: 'user',
    createdBy: { id: 'u1', username: 'alice' },
    createdAt: CREATED,
    expiresAt: EXPIRES,
    status: 'active',
    ...overrides,
  }
}

describe('useShareLinkLabels', () => {
  beforeEach(() => {
    useUserSettingsStore.setState(PREFS)
  })

  const labels = () => renderHook(() => useShareLinkLabels()).result.current

  it.each([
    { name: 'a single page', link: source(), want: 'This page only' },
    {
      name: 'a subtree',
      link: source({ includeChildren: true }),
      want: 'This page and its subpages',
    },
  ])('names the scope of $name', ({ link, want }) => {
    expect(labels().scope(link)).toBe(want)
  })

  it.each([
    {
      name: 'an active link',
      link: source(),
      want: `Expires ${formatDateTime(EXPIRES, 'en', PREFS)}`,
    },
    {
      name: 'an expired link',
      link: source({ status: 'expired' }),
      want: `Expired ${formatDateTime(EXPIRES, 'en', PREFS)}`,
    },
    {
      // Dangling wins over expired on the server; the date still tells.
      name: 'a dangling link past its expiry',
      link: source({ status: 'dangling', expiresAt: PAST }),
      want: `Expired ${formatDateTime(PAST, 'en', PREFS)}`,
    },
    {
      name: 'a dangling link before its expiry',
      link: source({ status: 'dangling' }),
      want: `Expires ${formatDateTime(EXPIRES, 'en', PREFS)}`,
    },
    {
      // The status of an active link comes from the server, not the clock.
      name: 'an active link the server still counts active past its expiry',
      link: source({ expiresAt: PAST }),
      want: `Expires ${formatDateTime(PAST, 'en', PREFS)}`,
    },
    {
      name: 'a link without expiry',
      link: source({ expiresAt: undefined }),
      want: 'Never expires',
    },
  ])('names the expiry of $name', ({ link, want }) => {
    expect(labels().expiry(link)).toBe(want)
  })

  const created = formatDateOnly(CREATED, 'en', PREFS)
  it.each([
    { name: 'a user', link: source(), want: `Created ${created} by alice` },
    {
      name: 'the public editor',
      link: source({ creatorKind: 'publicEditor', createdBy: undefined }),
      want: `Created ${created} by the public editor`,
    },
    {
      name: 'a deleted user',
      link: source({ creatorKind: 'deletedUser', createdBy: undefined }),
      want: `Created ${created} by a deleted user`,
    },
    {
      name: 'an unknown creator',
      link: source({ creatorKind: 'unknown', createdBy: undefined }),
      want: `Created ${created}`,
    },
    {
      name: 'a user without a label',
      link: source({ creatorKind: 'user', createdBy: undefined }),
      want: `Created ${created}`,
    },
  ])('names the creator for $name', ({ link, want }) => {
    expect(labels().created(link)).toBe(want)
  })
})

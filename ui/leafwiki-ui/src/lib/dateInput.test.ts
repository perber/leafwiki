import { describe, expect, it } from 'vitest'
import { endOfLocalDayRFC3339 } from './dateInput'

describe('endOfLocalDayRFC3339', () => {
  it('returns undefined for an empty date input', () => {
    expect(endOfLocalDayRFC3339('')).toBeUndefined()
  })

  it('ends at the last second of the picked day in local time', () => {
    const got = endOfLocalDayRFC3339('2026-07-07')

    // Read back in the local timezone, whichever the test runs in: the
    // picked calendar day, not the day before or after.
    const local = new Date(got!)
    expect([
      local.getFullYear(),
      local.getMonth() + 1,
      local.getDate(),
      local.getHours(),
      local.getMinutes(),
      local.getSeconds(),
    ]).toEqual([2026, 7, 7, 23, 59, 59])
  })

  it('returns an RFC 3339 UTC instant', () => {
    expect(endOfLocalDayRFC3339('2026-07-07')).toMatch(
      /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.000Z$/,
    )
  })
})

// Helpers for the value of an <input type="date">.

// dateOnly is a plain "YYYY-MM-DD" from the date input — the user's LOCAL
// calendar date, with no timezone attached (that's what a date picker
// means: "the day I clicked," not a UTC date). Expiries are sent as RFC3339
// and the backend rejects a non-future one, so this normalizes to the end of
// that day — but end of day in the user's OWN timezone, not UTC. Anchoring to
// UTC directly (`${dateOnly}T23:59:59Z`) is wrong two ways: for timezones
// west of UTC it can still land in the past for "today", and for timezones
// east of UTC the resulting instant lands in the small hours of the *next*
// local day, so an expiry picked for "Jan 1" shows as "Jan 2" once rendered
// back in the user's own timezone. Parsing the string WITHOUT a "Z" suffix
// makes the browser treat it as local time (a plain ECMA-262
// date-time-without-offset string is always local, unlike a date-only string
// which is UTC — the exact opposite of what's needed here), so this
// constructs local end-of-day and only then converts to the UTC instant the
// wire format needs.
export function endOfLocalDayRFC3339(dateOnly: string): string | undefined {
  if (!dateOnly) return undefined
  return new Date(`${dateOnly}T23:59:59`).toISOString()
}

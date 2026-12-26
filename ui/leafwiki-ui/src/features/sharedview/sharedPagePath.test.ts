import { describe, expect, it } from 'vitest'
import { sharedPagePath } from './sharedPagePath'

describe('sharedPagePath', () => {
  it.each([
    {
      name: 'the shared page',
      token: 'tok',
      pageId: undefined,
      want: '/s/tok',
    },
    // An empty route param is no page id: /s/<token>/ would be a page with
    // an empty id, not the shared page.
    { name: 'an empty page id', token: 'tok', pageId: '', want: '/s/tok' },
    {
      name: 'a page inside the link',
      token: 'tok',
      pageId: 'p-1',
      want: '/s/tok/p-1',
    },
    {
      name: 'a token that needs encoding',
      token: 'a/b?c#d%e',
      pageId: undefined,
      want: '/s/a%2Fb%3Fc%23d%25e',
    },
    {
      name: 'a page id that needs encoding',
      token: 'tok',
      pageId: 'x/y?z#w%v',
      want: '/s/tok/x%2Fy%3Fz%23w%25v',
    },
  ])('builds the URL of $name', ({ token, pageId, want }) => {
    expect(sharedPagePath(token, pageId)).toBe(want)
  })
})

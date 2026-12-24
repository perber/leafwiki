import '@/lib/i18n'
import type { SharedTreeNode } from '@/lib/api/shared'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import SharedTreeNav from './SharedTreeNav'

const TOKEN = 'tok_1-A'

function node(
  id: string,
  title: string,
  children: SharedTreeNode[] = [],
): SharedTreeNode {
  return {
    id,
    title,
    kind: children.length > 0 ? 'section' : 'page',
    children,
  }
}

// root
// ├── guide
// │   └── install
// │       └── deep
// └── faq
//     └── faq-sub
const tree = node('root', 'Root', [
  node('guide', 'Guide', [node('install', 'Install', [node('deep', 'Deep')])]),
  node('faq', 'FAQ', [node('faq-sub', 'FAQ Sub')]),
])

function renderNav(currentId: string, token = TOKEN, root = tree) {
  return render(
    <MemoryRouter>
      <SharedTreeNav token={token} tree={root} currentId={currentId} />
    </MemoryRouter>,
  )
}

function nav() {
  return screen.getByRole('navigation', { name: 'Pages in this link' })
}

describe('SharedTreeNav', () => {
  it.each([
    { name: 'the shared page to the link', title: 'Root', href: `/s/${TOKEN}` },
    { name: 'a child', title: 'Guide', href: `/s/${TOKEN}/guide` },
    { name: 'a grandchild', title: 'Install', href: `/s/${TOKEN}/install` },
  ])('links $name', ({ title, href }) => {
    renderNav('install')

    expect(within(nav()).getByRole('link', { name: title })).toHaveAttribute(
      'href',
      href,
    )
  })

  it('encodes the token and page id of a link', () => {
    renderNav('a/b', 'a b/ä', node('root', 'Root', [node('a/b', 'Slash')]))

    expect(screen.getByRole('link', { name: 'Slash' })).toHaveAttribute(
      'href',
      `/s/${encodeURIComponent('a b/ä')}/${encodeURIComponent('a/b')}`,
    )
  })

  it('marks only the current page', () => {
    renderNav('install')

    const current = within(nav())
      .getAllByRole('link')
      .filter((a) => a.getAttribute('aria-current') === 'page')
    expect(current.map((a) => a.textContent)).toEqual(['Install'])
  })

  it.each([
    {
      name: 'the shared page',
      currentId: 'root',
      shown: ['Root', 'Guide', 'FAQ'],
      hidden: ['Install', 'Deep', 'FAQ Sub'],
    },
    {
      name: 'a grandchild',
      currentId: 'install',
      shown: ['Root', 'Guide', 'Install', 'Deep', 'FAQ'],
      hidden: ['FAQ Sub'],
    },
    {
      name: 'a leaf',
      currentId: 'deep',
      shown: ['Root', 'Guide', 'Install', 'Deep', 'FAQ'],
      hidden: ['FAQ Sub'],
    },
  ])(
    'expands the way to $name and its subpages only',
    ({ currentId, shown, hidden }) => {
      renderNav(currentId)

      for (const title of shown) {
        expect(screen.getByRole('link', { name: title })).toBeInTheDocument()
      }
      for (const title of hidden) {
        expect(screen.queryByRole('link', { name: title })).toBeNull()
      }
    },
  )

  it('expands and collapses a page with subpages', async () => {
    renderNav('root')
    const expand = screen.getByRole('button', { name: 'Expand FAQ' })
    expect(expand).toHaveAttribute('aria-expanded', 'false')

    await userEvent.click(expand)

    expect(screen.getByRole('link', { name: 'FAQ Sub' })).toBeInTheDocument()
    const collapse = screen.getByRole('button', { name: 'Collapse FAQ' })
    expect(collapse).toHaveAttribute('aria-expanded', 'true')

    await userEvent.click(collapse)

    expect(screen.queryByRole('link', { name: 'FAQ Sub' })).toBeNull()
  })

  it('offers no toggle for a page without subpages', () => {
    renderNav('install')

    expect(screen.queryByRole('button', { name: /Deep/ })).toBeNull()
  })

  it('expands the way to a page the reader opens later', () => {
    const { rerender } = renderNav('root')
    expect(screen.queryByRole('link', { name: 'FAQ Sub' })).toBeNull()

    rerender(
      <MemoryRouter>
        <SharedTreeNav token={TOKEN} tree={tree} currentId="faq-sub" />
      </MemoryRouter>,
    )

    expect(screen.getByRole('link', { name: 'FAQ Sub' })).toHaveAttribute(
      'aria-current',
      'page',
    )
  })

  it.each([
    {
      name: 'a branch expanded by hand',
      from: 'root',
      toggle: 'Expand FAQ',
      to: 'guide',
      shown: ['FAQ Sub'],
      hidden: [],
    },
    {
      name: 'a branch collapsed by hand',
      from: 'install',
      toggle: 'Collapse Guide',
      to: 'faq',
      shown: [],
      hidden: ['Install'],
    },
  ])(
    'keeps $name when the reader opens another page',
    async ({ from, toggle, to, shown, hidden }) => {
      const { rerender } = renderNav(from)
      await userEvent.click(screen.getByRole('button', { name: toggle }))

      rerender(
        <MemoryRouter>
          <SharedTreeNav token={TOKEN} tree={tree} currentId={to} />
        </MemoryRouter>,
      )

      for (const title of shown) {
        expect(screen.getByRole('link', { name: title })).toBeInTheDocument()
      }
      for (const title of hidden) {
        expect(screen.queryByRole('link', { name: title })).toBeNull()
      }
    },
  )

  it('names a page without a title', () => {
    renderNav('root', TOKEN, node('root', 'Root', [node('blank', '')]))

    expect(screen.getByRole('link', { name: 'Untitled Page' })).toHaveAttribute(
      'href',
      `/s/${TOKEN}/blank`,
    )
  })

  it('shows titles only, never the token or page ids', () => {
    renderNav('install')

    const text = nav().textContent ?? ''
    expect(text).not.toContain(TOKEN)
    for (const id of ['root', 'guide', 'install', 'faq']) {
      expect(text).not.toContain(id)
    }
  })
})

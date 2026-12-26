import '@/lib/i18n'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { CreateShareLinkForm } from './CreateShareLinkForm'

// The base path is read once when lib/routePath loads, so it is set for the
// whole file; the form builds the link through the real helper.
vi.mock('@/lib/config', () => ({ BASE_PATH: '/wiki' }))

const TOKEN = 'tok_SECRET-abc123'
vi.mock('@/lib/api/shareLinks', () => ({
  createShareLink: () => Promise.resolve({ link: { id: 'l1' }, token: TOKEN }),
}))

describe('CreateShareLinkForm under a base path', () => {
  it('builds the link below the base path', async () => {
    const user = userEvent.setup()
    render(
      <CreateShareLinkForm
        pageId="page-1"
        onSwitchedOff={() => {}}
        onCreated={() => {}}
      />,
    )

    await user.click(screen.getByTestId('public-link-create-button'))

    expect(
      (screen.getByTestId('public-link-url-input') as HTMLInputElement).value,
    ).toBe(`${window.location.origin}/wiki/s/${TOKEN}`)
  })
})

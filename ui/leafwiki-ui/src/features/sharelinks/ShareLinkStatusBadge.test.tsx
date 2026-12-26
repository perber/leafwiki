import '@/lib/i18n'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ShareLinkStatusBadge } from './ShareLinkStatusBadge'

describe('ShareLinkStatusBadge', () => {
  it.each([
    { status: 'active', want: 'Active' },
    { status: 'expired', want: 'Expired' },
    { status: 'dangling', want: 'Page deleted' },
    // A status a newer server sends: never the raw key.
    { status: 'suspended', want: 'Unknown' },
  ])('labels the $status status', ({ status, want }) => {
    render(<ShareLinkStatusBadge status={status} />)

    expect(screen.getByText(want)).toBeInTheDocument()
  })
})

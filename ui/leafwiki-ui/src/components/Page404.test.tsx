import '@/lib/i18n'
import { useBrandingStore } from '@/stores/branding'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import Page404 from './Page404'

describe('Page404', () => {
  afterEach(() => {
    useBrandingStore.setState({ notFoundContact: '' })
  })

  it('shows only the default text when no contact is configured', () => {
    render(<Page404 />)
    expect(screen.getByText('Page Not Found')).toBeInTheDocument()
    expect(screen.queryByText(/contact/i)).not.toBeInTheDocument()
  })

  it('adds the configured contact as a translated line', () => {
    useBrandingStore.setState({ notFoundContact: 'wiki-admin@example.com' })
    render(<Page404 />)
    expect(
      screen.getByText(
        'If you believe you should have access, contact wiki-admin@example.com.',
      ),
    ).toBeInTheDocument()
  })

  it('renders markup in the contact as plain text', () => {
    useBrandingStore.setState({
      notFoundContact: '<img src=x onerror=alert(1)>',
    })
    const { container } = render(<Page404 />)
    expect(container.querySelector('img')).toBeNull()
    expect(
      screen.getByText(
        'If you believe you should have access, contact <img src=x onerror=alert(1)>.',
      ),
    ).toBeInTheDocument()
  })
})

import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { EmbedFileCard } from './EmbedFileCard'

describe('EmbedFileCard', () => {
  it.each([
    {
      name: 'the alt text as title and the file name next to the action',
      alt: 'Manual',
      fileName: 'manual.pdf',
      title: 'Manual',
      meta: 'manual.pdf · Open in new tab',
    },
    {
      name: 'the file name as title when there is no alt text',
      alt: undefined,
      fileName: 'manual.pdf',
      title: 'manual.pdf',
      meta: 'Open in new tab',
    },
    {
      name: 'only the action next to the title when there is no file name',
      alt: 'Manual',
      fileName: '',
      title: 'Manual',
      meta: 'Open in new tab',
    },
  ])('shows $name', ({ alt, fileName, title, meta }) => {
    const { container } = render(
      <EmbedFileCard href="/assets/manual.pdf" alt={alt} fileName={fileName} />,
    )

    expect(
      container.querySelector('.markdown-file-card__title')?.textContent,
    ).toBe(title)
    expect(
      container.querySelector('.markdown-file-card__meta')?.textContent,
    ).toBe(meta)
  })

  it('opens the file in a new tab without handing over the opener', () => {
    render(<EmbedFileCard href="/assets/manual.pdf" fileName="manual.pdf" />)

    const link = screen.getByRole('link')
    expect(link).toHaveAttribute('href', '/assets/manual.pdf')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('adds the extra class prefix to every part of the card', () => {
    const { container } = render(
      <EmbedFileCard href="/a.pdf" fileName="a.pdf" classPrefix="my-card" />,
    )

    for (const part of [
      '',
      '__icon',
      '__body',
      '__title',
      '__meta',
      '__arrow',
    ]) {
      expect(
        container.querySelectorAll(`.markdown-file-card${part}.my-card${part}`),
      ).toHaveLength(1)
    }
  })
})

import '@/lib/i18n'
import * as Tooltip from '@radix-ui/react-tooltip'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { AssetItem } from './AssetItem'

function renderItem(filename: string, editingFilename: string | null = null) {
  const onInsert = vi.fn()
  render(
    <Tooltip.Provider>
      <ul>
        <AssetItem
          pageId="p1"
          filename={filename}
          editingFilename={editingFilename}
          setEditingFilename={vi.fn()}
          onReload={vi.fn()}
          onInsert={onInsert}
        />
      </ul>
    </Tooltip.Provider>,
  )
  return { onInsert }
}

describe('AssetItem insert actions', () => {
  it.each([
    {
      name: 'an image',
      filename: '/assets/p1/a.png',
      title: 'Insert image',
      markdown: '![a.png](/assets/p1/a.png)\n',
    },
    {
      name: 'a PDF',
      filename: '/assets/p1/manual.pdf',
      title: 'Insert PDF',
      markdown: '![manual.pdf](/assets/p1/manual.pdf)\n',
    },
    {
      name: 'a PDF with an uppercase extension',
      filename: '/assets/p1/MANUAL.PDF',
      title: 'Insert PDF',
      markdown: '![MANUAL.PDF](/assets/p1/MANUAL.PDF)\n',
    },
    {
      name: 'any other file',
      filename: '/assets/p1/z.zip',
      title: 'Insert link',
      markdown: '[z.zip](/assets/p1/z.zip)\n',
    },
  ])(
    'inserts the default markup for $name by button and double-click',
    ({ filename, title, markdown }) => {
      const { onInsert } = renderItem(filename)

      const button = screen.getByTestId('asset-insert-default-button')
      expect(button).toHaveAttribute('title', title)
      fireEvent.click(button)
      expect(onInsert.mock.calls).toEqual([[markdown]])

      fireEvent.doubleClick(screen.getByTestId('asset-item'))
      expect(onInsert.mock.calls).toEqual([[markdown], [markdown]])
    },
  )

  it.each([
    {
      name: 'an image',
      filename: '/assets/p1/a.png',
      title: 'Insert image link',
      markdown: '[a.png](/assets/p1/a.png)\n',
    },
    {
      name: 'a PDF',
      filename: '/assets/p1/manual.pdf',
      title: 'Insert PDF link',
      markdown: '[manual.pdf](/assets/p1/manual.pdf)\n',
    },
  ])(
    'offers a plain link for $name as well',
    ({ filename, title, markdown }) => {
      const { onInsert } = renderItem(filename)

      const button = screen.getByTestId('asset-insert-link-button')
      expect(button).toHaveAttribute('title', title)
      fireEvent.click(button)
      expect(onInsert.mock.calls).toEqual([[markdown]])
    },
  )

  it('offers no separate link action for a file that is linked by default', () => {
    renderItem('/assets/p1/z.zip')

    expect(screen.queryByTestId('asset-insert-link-button')).toBeNull()
  })

  it('does not insert on double-click while the asset is being renamed', () => {
    const { onInsert } = renderItem(
      '/assets/p1/manual.pdf',
      '/assets/p1/manual.pdf',
    )

    fireEvent.doubleClick(screen.getByTestId('asset-item'))

    expect(onInsert).not.toHaveBeenCalled()
  })
})

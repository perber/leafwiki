import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { useDialogsStore } from '@/stores/dialogs'
import { useHotKeysStore } from '@/stores/hotkeys'
import { act, render } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import BaseDialog, { BaseDialogConfirmButton } from './BaseDialog'

const DIALOG_TYPE = 'base-dialog-test'

type Callbacks = {
  onClose?: () => boolean
  onConfirm?: (type: string) => Promise<boolean>
  buttons?: BaseDialogConfirmButton[]
}

// Every call builds new callbacks and a new buttons array, like the dialogs
// that pass them inline.
function dialog({ onClose, onConfirm, buttons }: Callbacks = {}) {
  return (
    <BaseDialog
      dialogTitle="Title"
      dialogDescription="Description"
      dialogType={DIALOG_TYPE}
      onClose={onClose ?? (() => true)}
      onConfirm={onConfirm ?? (async () => false)}
      cancelButton={{ label: 'Cancel' }}
      buttons={buttons ?? [{ label: 'OK', actionType: 'confirm' }]}
    />
  )
}

function topHotkey(combo: 'Enter' | 'Escape') {
  return useHotKeysStore.getState().registeredHotkeys[combo]?.at(-1)
}

// HotKeyHandler dispatches the top entry of a combo's stack; the tests call
// it the same way.
async function press(combo: 'Enter' | 'Escape') {
  await act(async () => {
    await topHotkey(combo)!.action()
  })
}

describe('BaseDialog hotkeys', () => {
  beforeEach(() => {
    useHotKeysStore.setState({ registeredHotkeys: {} })
    useDialogsStore.setState({ dialogType: DIALOG_TYPE, dialogProps: null })
  })

  it('keeps a hotkey registered later on top when the dialog re-renders with new callbacks', async () => {
    const { rerender } = render(dialog())

    // A nested confirmation inside the dialog registers its own Escape.
    const nestedClose = vi.fn()
    const nested = createHotkeyDefinition('dialog.close', nestedClose)
    act(() => useHotKeysStore.getState().registerHotkey(nested))

    const parentClose = vi.fn(() => true)
    rerender(dialog({ onClose: parentClose }))

    expect(useHotKeysStore.getState().registeredHotkeys['Escape']).toHaveLength(
      2,
    )
    await press('Escape')
    expect(nestedClose).toHaveBeenCalledTimes(1)
    expect(parentClose).not.toHaveBeenCalled()
    expect(useDialogsStore.getState().dialogType).toBe(DIALOG_TYPE)
  })

  it('does not re-register its hotkeys when re-rendered with new callbacks', () => {
    const { rerender } = render(dialog())
    const enter = topHotkey('Enter')
    const escape = topHotkey('Escape')

    rerender(dialog())

    expect(topHotkey('Enter')).toBe(enter)
    expect(topHotkey('Escape')).toBe(escape)
  })

  it.each([
    {
      name: 'Enter calls the latest onConfirm',
      combo: 'Enter' as const,
      props: (spy: (...args: unknown[]) => void): Callbacks => ({
        onConfirm: async (type) => {
          spy(type)
          return true
        },
      }),
      expectedArgs: ['confirm'],
    },
    {
      name: 'Escape calls the latest onClose',
      combo: 'Escape' as const,
      props: (spy: (...args: unknown[]) => void): Callbacks => ({
        onClose: () => {
          spy()
          return true
        },
      }),
      expectedArgs: [],
    },
  ])('$name after a re-render', async ({ combo, props, expectedArgs }) => {
    const stale = vi.fn()
    const latest = vi.fn()
    const { rerender } = render(dialog(props(stale)))

    rerender(dialog(props(latest)))
    await press(combo)

    expect(stale).not.toHaveBeenCalled()
    expect(latest).toHaveBeenCalledWith(...expectedArgs)
    expect(useDialogsStore.getState().dialogType).toBeNull()
  })

  it('ignores Enter once a re-render disables the confirm button', async () => {
    const onConfirm = vi.fn(async () => true)
    const { rerender } = render(dialog({ onConfirm }))

    rerender(
      dialog({
        onConfirm,
        buttons: [{ label: 'OK', actionType: 'confirm', disabled: true }],
      }),
    )
    await press('Enter')

    expect(onConfirm).not.toHaveBeenCalled()
    expect(useDialogsStore.getState().dialogType).toBe(DIALOG_TYPE)
  })
})

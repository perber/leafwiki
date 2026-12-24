import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { useDialogsStore } from '@/stores/dialogs'
import { useHotKeysStore } from '@/stores/hotkeys'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ReactNode, StrictMode, useEffect, useState } from 'react'
import { MemoryRouter } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import BaseDialog, { BaseDialogConfirmButton } from './BaseDialog'
import { HotKeyHandler } from './HotKeyHandler'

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

describe('BaseDialog hotkey lifecycle', () => {
  beforeEach(() => {
    useHotKeysStore.setState({ registeredHotkeys: {} })
    useDialogsStore.setState({ dialogType: DIALOG_TYPE, dialogProps: null })
  })

  function stack(combo: 'Enter' | 'Escape') {
    return useHotKeysStore.getState().registeredHotkeys[combo] ?? []
  }

  it('registers exactly one pair of hotkeys under StrictMode', () => {
    render(<StrictMode>{dialog()}</StrictMode>)

    expect(stack('Enter')).toHaveLength(1)
    expect(stack('Escape')).toHaveLength(1)
  })

  it('unregisters both hotkeys on close and registers one fresh pair on reopen', async () => {
    const first = vi.fn(() => true)
    const { rerender } = render(dialog({ onClose: first }))

    act(() => useDialogsStore.getState().closeDialog())
    expect(stack('Enter')).toHaveLength(0)
    expect(stack('Escape')).toHaveLength(0)

    act(() => useDialogsStore.getState().openDialog(DIALOG_TYPE))
    const second = vi.fn(() => true)
    rerender(dialog({ onClose: second }))

    expect(stack('Enter')).toHaveLength(1)
    expect(stack('Escape')).toHaveLength(1)
    await press('Escape')
    expect(first).not.toHaveBeenCalled()
    expect(second).toHaveBeenCalledTimes(1)
  })

  it('unregisters both hotkeys when unmounted while open', () => {
    const { unmount } = render(dialog())

    unmount()

    expect(stack('Enter')).toHaveLength(0)
    expect(stack('Escape')).toHaveLength(0)
  })
})

// Real key presses through HotKeyHandler, with a form that re-renders the
// dialog (and its inline callbacks) on every keystroke.
describe('BaseDialog hotkeys through HotKeyHandler', () => {
  beforeEach(() => {
    useHotKeysStore.setState({ registeredHotkeys: {} })
    useDialogsStore.setState({ dialogType: DIALOG_TYPE, dialogProps: null })
  })

  // A nested confirmation that owns Escape while it is shown, like a
  // "discard changes?" prompt inside a dialog.
  function NestedEscape({ onEscape }: { onEscape: () => void }) {
    const registerHotkey = useHotKeysStore((s) => s.registerHotkey)
    const unregisterHotkey = useHotKeysStore((s) => s.unregisterHotkey)
    useEffect(() => {
      const hotkey = createHotkeyDefinition('dialog.close', onEscape)
      registerHotkey(hotkey)
      return () => unregisterHotkey(hotkey)
      // Registered once, like a confirmation that mounts on top.
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [])
    return null
  }

  function FormDialog({
    onSubmit,
    onClose,
    nested,
  }: {
    onSubmit: (value: string) => void
    onClose: () => void
    nested?: () => void
  }) {
    const [value, setValue] = useState('')
    return (
      <BaseDialog
        dialogTitle="Title"
        dialogDescription="Description"
        dialogType={DIALOG_TYPE}
        onClose={() => {
          onClose()
          return true
        }}
        onConfirm={async () => {
          onSubmit(value)
          return true
        }}
        cancelButton={{ label: 'Cancel' }}
        buttons={[{ label: 'OK', actionType: 'confirm', disabled: !value }]}
      >
        <div data-allow-hotkeys="Enter">
          <input
            aria-label="name"
            autoFocus
            value={value}
            onChange={(e) => setValue(e.target.value)}
          />
        </div>
        {nested && <NestedEscape onEscape={nested} />}
      </BaseDialog>
    )
  }

  function renderWithHandler(ui: ReactNode) {
    return render(
      <MemoryRouter initialEntries={['/docs/page']}>
        <HotKeyHandler />
        {ui}
      </MemoryRouter>,
    )
  }

  it('submits the value typed right before Enter', async () => {
    const user = userEvent.setup()
    const onSubmit = vi.fn()
    renderWithHandler(<FormDialog onSubmit={onSubmit} onClose={vi.fn()} />)

    await user.type(screen.getByLabelText('name'), 'Ünïcode / ..\\ päge{Enter}')

    expect(onSubmit).toHaveBeenCalledTimes(1)
    expect(onSubmit).toHaveBeenCalledWith('Ünïcode / ..\\ päge')
    expect(useDialogsStore.getState().dialogType).toBeNull()
  })

  it('ignores Enter while the typed value is still empty', async () => {
    const user = userEvent.setup()
    const onSubmit = vi.fn()
    renderWithHandler(<FormDialog onSubmit={onSubmit} onClose={vi.fn()} />)

    screen.getByLabelText('name').focus()
    await user.keyboard('{Enter}')

    expect(onSubmit).not.toHaveBeenCalled()
    expect(useDialogsStore.getState().dialogType).toBe(DIALOG_TYPE)
  })

  it('keeps a nested Escape on top while typing re-renders the dialog', async () => {
    const user = userEvent.setup()
    const onClose = vi.fn()
    const nested = vi.fn()
    renderWithHandler(
      <FormDialog onSubmit={vi.fn()} onClose={onClose} nested={nested} />,
    )

    await user.type(screen.getByLabelText('name'), 'abc')
    await user.keyboard('{Escape}')

    expect(nested).toHaveBeenCalledTimes(1)
    expect(onClose).not.toHaveBeenCalled()
    expect(useDialogsStore.getState().dialogType).toBe(DIALOG_TYPE)
  })
})

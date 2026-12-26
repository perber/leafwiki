import { describe, expect, it } from 'vitest'
import {
  ShareDialogSectionRegistry,
  type ShareDialogSection,
  type ShareDialogSectionContext,
} from './shareDialogSectionRegistry'

const ctx: ShareDialogSectionContext = {
  page: { id: 'abc123', slug: 'my-page', title: 'My Page' },
  role: 'editor',
}

function section(
  id: string,
  order: number,
  isEnabled?: ShareDialogSection['isEnabled'],
): ShareDialogSection {
  return { id, order, isEnabled, render: () => <div>{id}</div> }
}

function registryWith(...sections: ShareDialogSection[]) {
  const registry = new ShareDialogSectionRegistry()
  sections.forEach((s) => registry.register(s))
  return registry
}

describe('ShareDialogSectionRegistry', () => {
  it.each([
    {
      name: 'registered in order',
      sections: [section('a', 1), section('b', 2)],
      want: ['a', 'b'],
    },
    {
      name: 'registered out of order',
      sections: [section('b', 2), section('a', 1)],
      want: ['a', 'b'],
    },
    {
      name: 'the same order keeps the registration order',
      sections: [section('b', 1), section('a', 1)],
      want: ['b', 'a'],
    },
    {
      name: 'a disabled section is skipped',
      sections: [section('a', 1), section('b', 2, () => false)],
      want: ['a'],
    },
    {
      name: 'an enabled section is kept',
      sections: [section('a', 1, () => true)],
      want: ['a'],
    },
    {
      name: 'a negative order goes before zero',
      sections: [section('zero', 0), section('negative', -1)],
      want: ['negative', 'zero'],
    },
    {
      name: 'every section disabled',
      sections: [section('a', 1, () => false), section('b', 2, () => false)],
      want: [],
    },
    {
      name: 'nothing registered',
      sections: [],
      want: [],
    },
  ])('lists the enabled sections by order: $name', ({ sections, want }) => {
    expect(
      registryWith(...sections)
        .getSections(ctx)
        .map((s) => s.id),
    ).toEqual(want)
  })

  it('hands the dialog context to isEnabled', () => {
    const registry = registryWith(
      section('editors-only', 1, (c) => c.role === 'editor'),
      section('admins-only', 2, (c) => c.role === 'admin'),
    )

    expect(registry.getSections(ctx).map((s) => s.id)).toEqual(['editors-only'])
  })

  it('keeps the registration order of getAllSections after sorting', () => {
    const registry = registryWith(section('b', 2), section('a', 1))

    registry.getSections(ctx)

    expect(registry.getAllSections().map((s) => s.id)).toEqual(['b', 'a'])
  })

  it('rejects a second section with the same id', () => {
    const registry = registryWith(section('permalink', 1))

    expect(() => registry.register(section('permalink', 2))).toThrow(
      'Share dialog section with id permalink is already registered.',
    )
  })
})

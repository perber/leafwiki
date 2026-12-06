import { defaultSchema } from 'rehype-sanitize'
import { previewSanitizeSchema } from './previewSanitizeSchema'

// Every object and array reachable from value, with the path that leads there.
function containers(
  value: unknown,
  path = 'schema',
): { path: string; value: object }[] {
  if (value === null || typeof value !== 'object' || value instanceof RegExp) {
    return []
  }
  return [
    { path, value },
    ...Object.entries(value).flatMap(([key, child]) =>
      containers(child, `${path}.${key}`),
    ),
  ]
}

describe('previewSanitizeSchema', () => {
  it('is frozen all the way down', () => {
    const unfrozen = containers(previewSanitizeSchema)
      .filter(({ value }) => !Object.isFrozen(value))
      .map(({ path }) => path)

    expect(unfrozen).toEqual([])
  })

  it.each([
    {
      name: 'adding a tag',
      mutate: () => previewSanitizeSchema.tagNames?.push('script'),
    },
    {
      name: 'adding an attribute to every element',
      mutate: () => previewSanitizeSchema.attributes?.['*']?.push('onclick'),
    },
    {
      name: 'adding a URL protocol',
      mutate: () => previewSanitizeSchema.protocols?.href?.push('javascript'),
    },
    {
      name: 'replacing a top-level field',
      mutate: () => {
        previewSanitizeSchema.clobberPrefix = 'x-'
      },
    },
  ])('throws on $name', ({ mutate }) => {
    expect(mutate).toThrow(TypeError)
  })

  it('leaves the default schema of rehype-sanitize mutable', () => {
    expect(Object.isFrozen(defaultSchema)).toBe(false)
    expect(Object.isFrozen(defaultSchema.tagNames)).toBe(false)
    expect(Object.isFrozen(defaultSchema.attributes?.a)).toBe(false)
  })
})

import { lazy } from 'react'

// Share dialog sections from other features, loaded lazily so their forms,
// stores and API clients stay out of the main bundle (ADR-0031).

export const PublicLinkSection = lazy(() =>
  import('@/features/sharelinks/PublicLinkSection').then((m) => ({
    default: m.PublicLinkSection,
  })),
)

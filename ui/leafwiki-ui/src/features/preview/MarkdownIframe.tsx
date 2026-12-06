import { useConfigStore } from '@/stores/config'
import { AppWindow, ExternalLink } from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { iframeDimension, resolveIframe } from './iframePolicy'

type MarkdownIframeProps = {
  src?: string
  title?: string
  width?: string | number
  height?: string | number
  'data-line'?: string
}

// The frame's capabilities belong to the renderer, never to the author: the
// element is built from scratch and the author's props are never spread, so
// sandbox, allow, srcdoc, name, event handlers, style or class written in the
// page cannot reach it (ADR-0028). allow-same-origin keeps the framed site's
// own origin (players need their cookies and storage); with a cross-origin
// src only, that does not give it access to the wiki.
const SANDBOX =
  'allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-presentation'
const ALLOW = 'fullscreen; picture-in-picture; encrypted-media'

export function MarkdownIframe({
  src,
  title,
  width,
  height,
  'data-line': dataLine,
}: MarkdownIframeProps) {
  const { t } = useTranslation('viewer')
  const allowedHosts = useConfigStore((state) => state.iframeAllowedHosts)
  const resolution = useMemo(
    () => resolveIframe(src ?? '', allowedHosts, window.location.origin),
    [src, allowedHosts],
  )
  const cssWidth = iframeDimension(width)
  // A percentage height has no containing height to resolve against in the
  // page flow and would collapse to 150px; the 16/9 ratio applies instead.
  const authorHeight = iframeDimension(height)
  const cssHeight = authorHeight?.endsWith('%') ? undefined : authorHeight
  const frameTitle = title || t('iframeEmbed.defaultTitle')

  if (resolution.kind === 'blocked') {
    const reason =
      resolution.reason === 'host'
        ? t('iframeEmbed.blockedHost', { host: resolution.host })
        : t('iframeEmbed.blockedInvalid')
    const body: ReactNode = (
      <>
        <AppWindow size={20} className="markdown-pdf-card__icon" />
        <span className="markdown-pdf-card__body">
          <span className="markdown-pdf-card__title">{frameTitle}</span>
          <span className="markdown-pdf-card__meta">{reason}</span>
        </span>
      </>
    )
    // The card reuses the PDF card's look.
    return (
      <span className="markdown-iframe-embed" data-line={dataLine}>
        {resolution.href ? (
          <a
            href={resolution.href}
            target="_blank"
            rel="noopener noreferrer"
            className="markdown-pdf-card"
          >
            {body}
            <ExternalLink
              size={14}
              className="markdown-pdf-card__arrow ml-auto"
            />
          </a>
        ) : (
          <span className="markdown-pdf-card">{body}</span>
        )}
      </span>
    )
  }

  return (
    <span
      className="markdown-iframe-embed"
      data-line={dataLine}
      style={cssWidth ? { width: cssWidth } : undefined}
    >
      <iframe
        src={resolution.src}
        title={frameTitle}
        className={
          cssHeight
            ? 'markdown-iframe-embed__frame'
            : 'markdown-iframe-embed__frame markdown-iframe-embed__frame--ratio'
        }
        style={cssHeight ? { height: cssHeight } : undefined}
        sandbox={SANDBOX}
        allow={ALLOW}
        allowFullScreen
        referrerPolicy="strict-origin"
        loading="lazy"
      />
      <a
        href={resolution.src}
        target="_blank"
        rel="noopener noreferrer"
        className="markdown-iframe-embed__open-link"
      >
        <ExternalLink size={14} />
        {t('iframeEmbed.openInNewTab')}
      </a>
    </span>
  )
}

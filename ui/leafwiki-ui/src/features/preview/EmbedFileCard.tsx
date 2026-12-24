import i18next from '@/lib/i18n'
import { ExternalLink, FileText } from 'lucide-react'

type EmbedFileCardProps = {
  href: string
  fileName: string
  alt?: string
  // Added next to the markdown-file-card classes, for a format whose own class
  // names custom stylesheets may already target.
  classPrefix?: string
}

// EmbedFileCard offers an embedded file as a link that opens it in a new tab.
export function EmbedFileCard({
  href,
  fileName,
  alt,
  classPrefix,
}: EmbedFileCardProps) {
  const classFor = (part = '') =>
    classPrefix
      ? `markdown-file-card${part} ${classPrefix}${part}`
      : `markdown-file-card${part}`

  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className={classFor()}
    >
      <FileText size={20} className={classFor('__icon')} />
      <span className={classFor('__body')}>
        <span className={classFor('__title')}>{alt || fileName}</span>
        <span className={classFor('__meta')}>
          {alt && fileName ? `${fileName} · ` : ''}
          {i18next.t('imagePreview.openInNewTab', { ns: 'viewer' })}
        </span>
      </span>
      <ExternalLink size={14} className={`${classFor('__arrow')} ml-auto`} />
    </a>
  )
}

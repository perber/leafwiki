import { Button } from '@/components/ui/button'
import { deleteAsset, renameAsset } from '@/lib/api/assets'
import { mapApiError } from '@/lib/api/errors'
import {
  AUDIO_EXTENSIONS,
  IMAGE_EXTENSIONS,
  VIDEO_EXTENSIONS,
} from '@/lib/config'
import { findFileEmbedForFile } from '@/lib/registries/fileEmbedRegistry'
import { withBasePath } from '@/lib/routePath'
import { createHotkeyDefinition } from '@/lib/shortcuts/shortcutCatalog'
import { HotKeyDefinition, useHotKeysStore } from '@/stores/hotkeys'
import { Check, FileText, Link2, Pencil, Play, Trash2, X } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { AssetPreviewTooltip } from './AssetPreviewTooltip'

const imageExtensions = IMAGE_EXTENSIONS
const audioExtensions = AUDIO_EXTENSIONS
const videoExtensions = VIDEO_EXTENSIONS

type Props = {
  pageId: string
  filename: string
  editingFilename: string | null
  setEditingFilename: (filename: string | null) => void
  onAssetVersionChange?: () => void
  onReload: () => void
  onInsert: (md: string) => void
  onFilenameChange?: (before: string, after: string) => void
}

export function AssetItem({
  pageId,
  filename,
  editingFilename,
  setEditingFilename,
  onReload,
  onInsert,
  onFilenameChange,
  onAssetVersionChange,
}: Props) {
  const { t } = useTranslation('assets')
  const markdownAssetUrl = filename
  const assetPath = filename.startsWith('/assets/')
    ? filename
    : filename.startsWith('assets/')
      ? `/${filename}`
      : `/assets/${filename}`
  const assetUrl = withBasePath(assetPath)
  const ext = filename.split('.').pop()?.toLowerCase()
  const isImage = imageExtensions.includes(ext ?? '')
  const isAudio = audioExtensions.includes(ext ?? '')
  const isVideo = videoExtensions.includes(ext ?? '')
  // The asset list has no MIME types.
  const fileEmbed = findFileEmbedForFile(filename, '')
  const isPlayableMedia = isAudio || isVideo
  const isEmbeddable = isImage || !!fileEmbed
  const insertLabelKey = isImage
    ? 'item.insertImage'
    : (fileEmbed?.insertLabelKey ?? 'item.insertLink')
  // Only for files whose default markup isn't a link already.
  const insertLinkLabelKey = isImage
    ? 'item.insertImageLink'
    : fileEmbed?.insertLinkLabelKey
  const baseName = filename.split('/').pop() ?? filename
  const isEditing = editingFilename === filename
  const registerHotkey = useHotKeysStore((s) => s.registerHotkey)
  const unregisterHotkey = useHotKeysStore((s) => s.unregisterHotkey)

  const [newName, setNewName] = useState(baseName.replace(/\.[^/.]+$/, ''))

  const handleRename = useCallback(async () => {
    try {
      const newFilename = `${newName}.${ext}`
      if (newFilename === baseName) {
        setEditingFilename(null)
        return
      }

      await renameAsset(pageId, baseName, newFilename)
      toast.success(t('item.renameSuccess'))
      onFilenameChange?.(baseName, newFilename)
      onAssetVersionChange?.()
      onReload()
    } catch (err: unknown) {
      toast.error(mapApiError(err, t('item.renameErrorFallback')).message)
    }
  }, [
    pageId,
    baseName,
    newName,
    ext,
    onReload,
    onFilenameChange,
    onAssetVersionChange,
    setEditingFilename,
    t,
  ])

  const handleDelete = async () => {
    try {
      await deleteAsset(pageId, baseName)
      toast.success(t('item.deleteSuccess'))
      onReload()
      onAssetVersionChange?.()
    } catch (err) {
      toast.error(mapApiError(err, t('item.deleteErrorFallback')).message)
      console.error('Delete failed', err)
    }
  }

  const handleInsertMarkdown = () => {
    if (isEditing) return
    onInsert(buildInsertMarkdown('default'))
  }

  const handleInsertLink = () => {
    if (isEditing) return
    onInsert(buildInsertMarkdown('link'))
  }

  const handleInsertPlayer = () => {
    if (isEditing || !isPlayableMedia) return
    onInsert(buildInsertMarkdown('player'))
  }

  const buildInsertMarkdown = (mode: 'default' | 'link' | 'player') => {
    if (mode === 'player' && isPlayableMedia) {
      if (isAudio) {
        return `<audio controls src="${markdownAssetUrl}"></audio>\n`
      }
      return `<video controls preload="metadata" src="${markdownAssetUrl}"></video>\n`
    }

    if (mode === 'link') {
      return `[${baseName}](${markdownAssetUrl})\n`
    }

    return isEmbeddable
      ? `![${baseName}](${markdownAssetUrl})\n`
      : `[${baseName}](${markdownAssetUrl})\n`
  }

  // hotkeys for rename
  useEffect(() => {
    if (!isEditing) return

    const enterHotkey: HotKeyDefinition = createHotkeyDefinition(
      'asset.rename.confirm',
      handleRename,
    )

    const escapeHotkey: HotKeyDefinition = createHotkeyDefinition(
      'asset.rename.cancel',
      () => {
        setEditingFilename(null)
        setNewName(baseName.replace(/\.[^/.]+$/, ''))
      },
    )
    registerHotkey(enterHotkey)
    registerHotkey(escapeHotkey)

    return () => {
      unregisterHotkey(enterHotkey)
      unregisterHotkey(escapeHotkey)
    }
  }, [
    isEditing,
    baseName,
    registerHotkey,
    unregisterHotkey,
    handleRename,
    setEditingFilename,
  ])

  return (
    <li
      className="group asset-item"
      onDoubleClick={handleInsertMarkdown}
      data-testid="asset-item"
    >
      <div className="flex min-w-0 flex-1 items-center gap-1">
        {isImage ? (
          <AssetPreviewTooltip url={assetUrl} name={baseName}>
            <img
              src={assetUrl}
              alt={baseName}
              className="asset-item__preview-image"
            />
          </AssetPreviewTooltip>
        ) : (
          <AssetPreviewTooltip url={assetUrl} name={baseName}>
            <div className="asset-item__preview-file">
              <FileText size={18} />
            </div>
          </AssetPreviewTooltip>
        )}

        {isEditing ? (
          <input
            autoFocus
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
            className="asset-item__filename--editing-input"
          />
        ) : (
          <span className="asset-item__filename">{baseName}</span>
        )}
      </div>

      <div className="asset-item__actions">
        {isEditing ? (
          <>
            <Button
              variant="outline"
              size="icon"
              className="asset-item__action-button asset-item__action-button--save"
              onClick={handleRename}
              title={t('item.save')}
            >
              <Check size={16} />
            </Button>
            <Button
              variant="outline"
              size="icon"
              className="asset-item__action-button asset-item__action-button--cancel"
              onClick={() => {
                setEditingFilename(null)
                setNewName(baseName.replace(/\.[^/.]+$/, ''))
              }}
              title={t('item.cancel')}
            >
              <X size={16} />
            </Button>
          </>
        ) : (
          <>
            {insertLinkLabelKey && (
              <Button
                variant="outline"
                size="icon"
                className="asset-item__action-button"
                onClick={(e) => {
                  e.stopPropagation()
                  handleInsertLink()
                }}
                title={t(insertLinkLabelKey)}
                data-testid="asset-insert-link-button"
              >
                <Link2 size={16} />
              </Button>
            )}
            {isPlayableMedia && (
              <Button
                variant="outline"
                size="icon"
                className="asset-item__action-button"
                onClick={(e) => {
                  e.stopPropagation()
                  handleInsertPlayer()
                }}
                title={
                  isAudio
                    ? t('item.insertAudioPlayer')
                    : t('item.insertVideoPlayer')
                }
                data-testid="asset-insert-player-button"
              >
                <Play size={16} />
              </Button>
            )}
            <Button
              variant="outline"
              size="icon"
              className="asset-item__action-button"
              onClick={(e) => {
                e.stopPropagation()
                handleInsertMarkdown()
              }}
              title={t(insertLabelKey)}
              data-testid="asset-insert-default-button"
            >
              <FileText size={16} />
            </Button>
            <Button
              variant="outline"
              size="icon"
              className="asset-item__action-button"
              onClick={(e) => {
                e.stopPropagation()
                setNewName(baseName.replace(/\.[^/.]+$/, ''))
                setEditingFilename(filename)
              }}
              title={t('item.rename')}
            >
              <Pencil size={16} />
            </Button>
            <Button
              variant="outline"
              size="icon"
              className="asset-item__action-button asset-item__action-button--delete"
              onClick={(e) => {
                e.stopPropagation()
                handleDelete()
              }}
              title={t('item.delete')}
            >
              <Trash2 size={16} />
            </Button>
          </>
        )}
      </div>
    </li>
  )
}

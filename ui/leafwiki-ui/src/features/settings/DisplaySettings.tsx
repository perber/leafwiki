import { Checkbox } from '@/components/ui/checkbox'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CONTENT_WIDTHS, isContentWidth } from '@/lib/contentWidth'
import {
  HIDEABLE_PANEL_SECTIONS,
  type HideablePanelSection,
} from '@/lib/panelSections'
import { useConfigStore } from '@/stores/config'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useSetTitle } from '../viewer/setTitle'
import { useDisplaySettingSave } from './useDisplaySettingSave'

export default function DisplaySettings() {
  const { t } = useTranslation('display')
  useSetTitle({ title: t('pageTitle') })

  const alwaysShowToc = useConfigStore((s) => s.pageDisplay.alwaysShowToc)
  const contentWidth = useConfigStore((s) => s.pageDisplay.contentWidth)
  const showSubpageCount = useConfigStore((s) => s.pageDisplay.showSubpageCount)
  const toc = useDisplaySettingSave({
    saved: t('savedToast'),
    failed: t('updateError'),
  })
  const width = useDisplaySettingSave({
    saved: t('contentWidthSavedToast'),
    failed: t('contentWidthUpdateError'),
  })
  const subpageCount = useDisplaySettingSave({
    saved: t('subpageCountSavedToast'),
    failed: t('subpageCountUpdateError'),
  })

  const applyWidth = (value: string) => {
    if (!isContentWidth(value) || value === contentWidth) return
    void width.save({ contentWidth: value })
  }

  return (
    <div className="settings" data-testid="display-settings">
      <h1 className="settings__title">{t('pageTitle')}</h1>
      <div className="settings__section">
        <h2 className="settings__section-title">{t('sectionTitle')}</h2>
        <p className="settings__section-description">
          {t('sectionDescription')}
        </p>

        <div className="settings__field">
          <label className="settings__checkbox-label">
            <Checkbox
              data-testid="display-toc-checkbox"
              checked={alwaysShowToc}
              disabled={toc.saving}
              onCheckedChange={(checked) => {
                if (!!checked !== alwaysShowToc)
                  void toc.save({ alwaysShowToc: !!checked })
              }}
            />
            {toc.saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
            {t('checkboxLabel')}
          </label>
          <p className="settings__section-description">
            {t('checkboxDescription')}
          </p>
        </div>
      </div>

      <div className="settings__section">
        <h2 className="settings__section-title">
          {t('contentWidthSectionTitle')}
        </h2>
        <p className="settings__section-description">
          {t('contentWidthSectionDescription')}
        </p>

        <div className="settings__field">
          <label
            id="display-content-width-label"
            className="settings__field-label"
          >
            {t('contentWidthLabel')}
            {width.saving && (
              <Loader2 className="ml-2 inline h-4 w-4 animate-spin" />
            )}
          </label>
          <Select
            value={contentWidth}
            disabled={width.saving}
            onValueChange={applyWidth}
          >
            <SelectTrigger
              data-testid="display-content-width-select"
              aria-labelledby="display-content-width-label"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {CONTENT_WIDTHS.map((width) => (
                <SelectItem key={width} value={width}>
                  {t(`contentWidthOptions.${width}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <p className="settings__section-description">
            {t('contentWidthDescription')}
          </p>
        </div>
      </div>

      <div className="settings__section">
        <h2 className="settings__section-title">
          {t('subpageCountSectionTitle')}
        </h2>
        <p className="settings__section-description">
          {t('subpageCountSectionDescription')}
        </p>

        <div className="settings__field">
          <label className="settings__checkbox-label">
            <Checkbox
              data-testid="display-subpage-count-checkbox"
              checked={showSubpageCount}
              disabled={subpageCount.saving}
              onCheckedChange={(checked) => {
                if (!!checked !== showSubpageCount)
                  void subpageCount.save({ showSubpageCount: !!checked })
              }}
            />
            {subpageCount.saving && (
              <Loader2 className="mr-2 h-4 w-4 animate-spin" />
            )}
            {t('subpageCountCheckboxLabel')}
          </label>
          <p className="settings__section-description">
            {t('subpageCountCheckboxDescription')}
          </p>
        </div>
      </div>

      <div className="settings__section">
        <h2 className="settings__section-title">
          {t('pagePanelSectionTitle')}
        </h2>
        <p className="settings__section-description">
          {t('pagePanelSectionDescription')}
        </p>

        {HIDEABLE_PANEL_SECTIONS.map((section) => (
          <PanelSectionToggle key={section.id} section={section} />
        ))}
      </div>
    </div>
  )
}

// One checkbox per hideable panel section, ticked while the section is shown.
// Each saves on its own, like the other settings on this page.
function PanelSectionToggle({ section }: { section: HideablePanelSection }) {
  const { t } = useTranslation('display')
  const shown = useConfigStore((s) => s.pageDisplay[section.settingKey])
  const panel = useDisplaySettingSave({
    saved: t('pagePanelSavedToast'),
    failed: t('pagePanelUpdateError'),
  })

  return (
    <div className="settings__field">
      <label className="settings__checkbox-label">
        <Checkbox
          data-testid={`display-panel-section-${section.id}-checkbox`}
          checked={shown}
          disabled={panel.saving}
          onCheckedChange={(checked) => {
            if (!!checked !== shown)
              void panel.save({ [section.settingKey]: !!checked })
          }}
        />
        {panel.saving && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
        {t(section.labelKey)}
      </label>
    </div>
  )
}

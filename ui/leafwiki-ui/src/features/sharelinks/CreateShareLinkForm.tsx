import { FormInput } from '@/components/FormInput'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { asApiLocalizedError, mapApiError } from '@/lib/api/errors'
import {
  createShareLink,
  type CreateShareLinkInput,
} from '@/lib/api/shareLinks'
import { copyWithToast } from '@/lib/copyWithToast'
import { endOfLocalDayRFC3339 } from '@/lib/dateInput'
import { toAbsoluteUrl } from '@/lib/routePath'
import { AlertTriangle, Copy } from 'lucide-react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

type CreateShareLinkFormProps = {
  pageId: string
  // Creating answered share_link_disabled.
  onSwitchedOff: () => void
  // A link was created; the token stays here.
  onCreated: () => void
}

// Presets first, a date picker only on request: a public link should end,
// so the default is finite; "never" is a deliberate choice. The expiry is
// sent as an absolute time computed when Create is clicked (#1252, plan Q5);
// a custom day ends at the end of that day in the user's timezone.
const EXPIRY_DAYS = [1, 7, 30] as const
const EXPIRY_NEVER = 'never'
const EXPIRY_CUSTOM = 'custom'
const DEFAULT_EXPIRY = '30'
const DAY_MS = 24 * 60 * 60 * 1000

export function CreateShareLinkForm({
  pageId,
  onSwitchedOff,
  onCreated,
}: CreateShareLinkFormProps) {
  const { t } = useTranslation('shareLinks')
  const ids = useId()
  const [includeChildren, setIncludeChildren] = useState(false)
  const [confirmSubtree, setConfirmSubtree] = useState(false)
  const [expiry, setExpiry] = useState(DEFAULT_EXPIRY)
  const [customDate, setCustomDate] = useState('')
  const [customDateInvalid, setCustomDateInvalid] = useState(false)
  const customDateRef = useRef<HTMLInputElement>(null)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // The link with its token lives only here: shown once, gone when the
  // dialog unmounts the section. Never put it in a store, toast or log.
  const [url, setUrl] = useState<string | null>(null)

  const handleCreate = async () => {
    const input = buildInput(includeChildren, expiry, customDate)
    if (!input) {
      setCustomDateInvalid(true)
      customDateRef.current?.focus()
      return
    }
    setSubmitting(true)
    setError(null)
    try {
      const { token } = await createShareLink(pageId, input)
      setUrl(toAbsoluteUrl(`/s/${token}`))
      onCreated()
    } catch (err) {
      if (asApiLocalizedError(err)?.code === 'share_link_disabled') {
        onSwitchedOff()
        return
      }
      setError(mapApiError(err, t('createForm.errorFallback')).message)
    } finally {
      setSubmitting(false)
    }
  }

  const handleCopy = () => {
    if (!url) return
    copyWithToast(url, t('result.copiedToast'), t('result.copyErrorToast'))
  }

  if (url) {
    return (
      <div className="space-y-3">
        <FormInput
          label={t('result.linkLabel')}
          value={url}
          onChange={() => {}}
          readOnly={true}
          testid="public-link-url-input"
          autoFocus={true}
        />
        <div className="flex items-center justify-end">
          <Button
            type="button"
            variant="outline"
            onClick={handleCopy}
            data-testid="public-link-copy-button"
          >
            <Copy />
            {t('result.copyButton')}
          </Button>
        </div>
        <p
          className="text-muted-foreground text-sm"
          data-testid="public-link-shown-once-note"
        >
          {t('result.shownOnceNote')}
        </p>
      </div>
    )
  }

  return (
    <div className="space-y-3">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-center gap-2">
          <Checkbox
            id={`${ids}-children`}
            data-testid="public-link-include-children"
            checked={includeChildren}
            onCheckedChange={(val) => {
              setIncludeChildren(!!val)
              setConfirmSubtree(false)
            }}
          />
          <Label htmlFor={`${ids}-children`}>
            {t('createForm.includeChildrenLabel')}
          </Label>
        </div>
        <div className="flex items-center gap-2">
          <Label id={`${ids}-expiry`} className="shrink-0">
            {t('createForm.expiryLabel')}
          </Label>
          <Select
            value={expiry}
            onValueChange={(val) => {
              setExpiry(val)
              setCustomDateInvalid(false)
            }}
          >
            <SelectTrigger
              data-testid="public-link-expiry-select"
              aria-labelledby={`${ids}-expiry`}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {EXPIRY_DAYS.map((days) => (
                <SelectItem key={days} value={String(days)}>
                  {t('createForm.expiryDays', { count: days })}
                </SelectItem>
              ))}
              <SelectItem value={EXPIRY_NEVER}>
                {t('createForm.expiryNever')}
              </SelectItem>
              <SelectItem value={EXPIRY_CUSTOM}>
                {t('createForm.expiryCustom')}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
      </div>
      {expiry === EXPIRY_CUSTOM && (
        <div className="flex flex-wrap items-center gap-2 sm:justify-end">
          <Label htmlFor={`${ids}-date`} className="shrink-0">
            {t('createForm.expiryDateLabel')}
          </Label>
          <Input
            ref={customDateRef}
            id={`${ids}-date`}
            type="date"
            className="w-auto"
            // Keeps the picker from offering past days. Create still checks
            // the day: the form can stay open past midnight.
            min={todayDateInputValue()}
            value={customDate}
            onChange={(e) => {
              setCustomDate(e.target.value)
              setCustomDateInvalid(false)
            }}
            aria-invalid={customDateInvalid}
            aria-describedby={
              customDateInvalid ? `${ids}-date-error` : undefined
            }
            data-testid="public-link-expiry-date"
          />
          {customDateInvalid && (
            <p
              id={`${ids}-date-error`}
              className="text-destructive w-full text-sm sm:text-right"
              data-testid="public-link-expiry-date-error"
            >
              {t('createForm.expiryDateError')}
            </p>
          )}
        </div>
      )}
      {includeChildren && (
        <div
          className="space-y-2 rounded border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900"
          data-testid="public-link-subtree-warning"
        >
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <span>{t('createForm.subtreeWarning')}</span>
          </div>
          <div className="flex items-start gap-2">
            <Checkbox
              id={`${ids}-confirm`}
              className="mt-0.5"
              data-testid="public-link-confirm-subtree"
              checked={confirmSubtree}
              onCheckedChange={(val) => setConfirmSubtree(!!val)}
            />
            <Label htmlFor={`${ids}-confirm`} className="leading-snug">
              {t('createForm.confirmSubtreeLabel')}
            </Label>
          </div>
        </div>
      )}
      {error && (
        <p
          className="text-destructive text-sm"
          role="alert"
          data-testid="public-link-create-error"
        >
          {error}
        </p>
      )}
      <div className="flex justify-end">
        <Button
          type="button"
          onClick={handleCreate}
          disabled={submitting || (includeChildren && !confirmSubtree)}
          data-testid="public-link-create-button"
        >
          {t('createForm.createButton')}
        </Button>
      </div>
    </div>
  )
}

// Returns null for a custom day that is missing or already over; nothing is
// sent then.
function buildInput(
  includeChildren: boolean,
  expiry: string,
  customDate: string,
): CreateShareLinkInput | null {
  const input: CreateShareLinkInput = {}
  if (includeChildren) {
    // The button stays disabled until the subtree is confirmed.
    input.includeChildren = true
    input.confirmSubtree = true
  }
  if (expiry === EXPIRY_CUSTOM) {
    const expiresAt = endOfLocalDayRFC3339(customDate)
    if (!expiresAt || Date.parse(expiresAt) <= Date.now()) return null
    input.expiresAt = expiresAt
  } else if (expiry !== EXPIRY_NEVER) {
    input.expiresAt = new Date(
      Date.now() + Number(expiry) * DAY_MS,
    ).toISOString()
  }
  return input
}

// Today in the user's timezone as an <input type="date"> value (YYYY-MM-DD).
function todayDateInputValue(): string {
  const now = new Date()
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`
}

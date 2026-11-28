import i18next from './i18n'
import {
  isApiValidationErrorResponse,
  mapApiError,
  translateApiMessage,
} from './api/errors'
import { toast } from 'sonner'

/**
 * Handles a validation error response and optionally maps field errors.
 */
export function handleFieldErrors(
  err: unknown,
  setFieldErrors: ((errors: Record<string, string>) => void) | undefined,
  fallbackMessage: string,
) {
  console.warn('Error:', err)

  if (isApiValidationErrorResponse(err)) {
    const errorMap: Record<string, string> = {}
    for (const e of err.fields) {
      errorMap[e.field] = translateApiMessage(e.message)
    }
    setFieldErrors?.(errorMap)
    toast.error(i18next.t('validation.failedToast', { ns: 'common' }))
  } else {
    const mapped = mapApiError(err, fallbackMessage)
    toast.error(mapped.message)
  }
}

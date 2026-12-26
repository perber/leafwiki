import copy from 'copy-to-clipboard'
import { toast } from 'sonner'

// Copies text to the clipboard and confirms it with a toast. The messages
// are already translated; they never contain the copied text, which may be a
// secret (a share link's token).
export function copyWithToast(
  text: string,
  successMessage: string,
  errorMessage: string,
): boolean {
  if (!copy(text)) {
    toast.error(errorMessage)
    return false
  }
  toast.success(successMessage)
  return true
}

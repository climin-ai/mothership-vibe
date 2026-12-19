/**
 * G1 — copy text with a guarded modern path and a safe legacy fallback.
 *
 * `navigator.clipboard.writeText` is available in secure contexts (the app runs
 * over HTTPS or localhost). If it is missing or rejects, a temporary textarea
 * and `document.execCommand('copy')` are tried; failure is reported as `false`
 * rather than throwing into the UI.
 */
export async function copyTextToClipboard(text: string): Promise<boolean> {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the legacy path.
  }

  try {
    if (typeof document === 'undefined') return false;

    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.setAttribute('readonly', '');
    textarea.style.position = 'fixed';
    textarea.style.top = '0';
    textarea.style.insetInlineStart = '0';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.select();
    const copied = typeof document.execCommand === 'function' && document.execCommand('copy');
    document.body.removeChild(textarea);
    return copied;
  } catch {
    return false;
  }
}

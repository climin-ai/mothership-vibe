import { isTauri } from './bootstrap';

/**
 * Favicon URL for a citation's host — `null` when the app must not fetch it.
 *
 * Inside the Tauri webview the production CSP pins `img-src 'self' data: blob:`
 * (apps/desktop/src-tauri/tauri.conf.json), so the old `https://<host>/favicon.ico`
 * request was always blocked with a console CSP violation. Return `null` there
 * and the citation's `<Globe />` fallback renders cleanly; a plain browser
 * session (Vite dev, no Tauri shell) keeps real favicons.
 */
export function getFaviconUrl(value: string) {
  if (isTauri()) return null;
  try {
    return new URL('/favicon.ico', value).toString();
  } catch {
    return null;
  }
}

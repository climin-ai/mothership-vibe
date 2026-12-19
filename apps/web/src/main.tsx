import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

// DESIGN.md §3 — fonts are bundled locally and served from the app origin so the
// production CSP can stay `default-src 'self'` with no external font hosts.
// Geist carries the UI at the three weights the type scale uses (400 body, 500
// UI/micro, 600 titles); Geist Mono carries code, diffs and telemetry.
import '@fontsource/geist/400.css';
import '@fontsource/geist/500.css';
import '@fontsource/geist/600.css';
import '@fontsource/geist-mono/400.css';
import '@fontsource/geist-mono/600.css';

import './index.css';
import { App } from './App';
import { ErrorBoundary } from './components/ErrorBoundary';
import { initializeThemeRuntime } from './lib/theme';

const container = document.getElementById('root');

if (!container) {
  throw new Error('Root container #root is missing from index.html');
}

// E2: take over from the pre-paint bootstrap. The asset already applied the
// stored preference before paint; this re-reads it and starts the OS listener,
// which runs only while the preference is `system`.
initializeThemeRuntime();

createRoot(container).render(
  <StrictMode>
    {/* Last resort: without this, any render throw blanks the whole app. */}
    <ErrorBoundary scope="Mothership Code">
      <App />
    </ErrorBoundary>
  </StrictMode>,
);

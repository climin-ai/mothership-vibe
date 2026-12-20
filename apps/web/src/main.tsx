import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

// DESIGN.md §3 — fonts are bundled locally and served from the app origin so the
// production CSP can stay `default-src 'self'` with no external font hosts.
// DM Sans Variable carries the UI at every weight the type scale uses (450
// body, 550 UI/micro, 600 titles); JetBrains Mono Variable carries code, diffs
// and telemetry.
import '@fontsource-variable/dm-sans';
import '@fontsource-variable/jetbrains-mono';

import { AnimateUIProvider } from '@animate-ui/react/provider';

import './index.css';
import { App } from './App';
import { ErrorBoundary } from './components/ErrorBoundary';
import { initializeThemeRuntime } from './lib/theme';
import { initializeInputModality } from './lib/input-modality';

const container = document.getElementById('root');

if (!container) {
  throw new Error('Root container #root is missing from index.html');
}

// E2: take over from the pre-paint bootstrap. The asset already applied the
// stored preference before paint; this re-reads it and starts the OS listener,
// which runs only while the preference is `system`.
initializeThemeRuntime();
// Focus rings follow keyboard navigation only — pointer clicks stay clean.
initializeInputModality();

createRoot(container).render(
  <StrictMode>
    {/* Last resort: without this, any render throw blanks the whole app. */}
    <ErrorBoundary scope="Mothership Vibe">
      {/* DESIGN.md §4 — Animate UI's pace and check-animation controls. */}
      <AnimateUIProvider tempo={1} checkAnimation="draw">
        <App />
      </AnimateUIProvider>
    </ErrorBoundary>
  </StrictMode>,
);

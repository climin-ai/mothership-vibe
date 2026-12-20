import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import mkcert from 'vite-plugin-mkcert';
import { themeBootstrapPlugin } from './src/lib/theme-bootstrap';

/**
 * Local development serves the SPA over HTTPS on https://localhost:5173 because
 * the session cookie is `Secure` (ARCHITECTURE.md §5.2).
 *
 * `vite-plugin-mkcert` issues a certificate signed by a local CA that the
 * browser trusts, so `https://localhost:5173` loads without a warning. The CA is
 * installed once into the user's certificate stores; nothing here affects the
 * production deployment, where Caddy terminates real Let's Encrypt traffic.
 *
 * Set DEV_HTTPS=false only when a trusted certificate cannot be installed. The
 * app still works because `localhost` is a secure context, so the Secure cookie
 * is accepted over plain HTTP.
 */
const packageVersion: string = JSON.parse(
  readFileSync(new URL('./package.json', import.meta.url), 'utf8'),
).version;

export default defineConfig(() => {
  const useHttps = process.env.DEV_HTTPS !== 'false';
  // scripts/dev-web.mjs starts the Go sidecar with a random per-launch bearer
  // token and passes it here; the proxy injects it so the browser never sees it
  // and the API stays authenticated even on loopback.
  const apiToken = process.env.VIBE_DEV_API_TOKEN?.trim() ?? '';
  const apiProxy = {
    target: `http://127.0.0.1:${process.env.PORT ?? '3000'}`,
    // The Go sidecar's loopback guard requires Host to be its own loopback
    // host:port (apps/server-go/internal/httpapi/middleware.go), so rewrite it
    // to the proxy target instead of forwarding the Vite origin's Host header.
    changeOrigin: true,
    secure: false,
    ...(apiToken ? { headers: { Authorization: `Bearer ${apiToken}` } } : {}),
  };

  return {
    define: {
      // Surface the app version (package.json) in the UI (Settings → About).
      __APP_VERSION__: JSON.stringify(packageVersion),
    },
    plugins: [
      ...(useHttps ? [react(), tailwindcss(), mkcert()] : [react(), tailwindcss()]),
      // E2: emits the pre-paint appearance asset at `/theme.js` and serves it in dev.
      themeBootstrapPlugin(),
    ],
    resolve: {
      alias: {
        '@': fileURLToPath(new URL('./src', import.meta.url)),
      },
    },
    server: {
      // Loopback only: never bind the dev server to the LAN. `localhost`
      // (rather than 0.0.0.0) keeps Tauri's devUrl origin (http://localhost:5173)
      // reachable on hosts where localhost resolves to ::1.
      host: 'localhost',
      port: 5173,
      strictPort: true,
      proxy: {
        '/api/v1': apiProxy,
      },
    },
    build: {
      outDir: 'dist',
      // Never ship source maps: the Tauri bundle embeds dist/ and would expose
      // original TypeScript sources and comments.
      sourcemap: false,
      /**
       * PRE-CSP-FONT: never inline an asset as a `data:` URI.
       *
       * Vite inlines anything under 4 kB by default, which turned the tiny
       * JetBrains Mono subsets into `data:font/woff2;base64,…` inside the CSS.
       * `font-src 'self'` refuses `data:`, so every page load logged CSP
       * violations for fonts that were never going to render. Emitting every
       * font as a same-origin file under `/assets/` keeps the strict CSP intact.
       */
      assetsInlineLimit: 0,
      rollupOptions: {
        output: {
          /**
           * Split the bundle so a cold load on a small VPS fetches a few
           * cacheable chunks in parallel instead of one 620 kB file.
           *
           * Matching is on the exact package directory, not a loose substring:
           * `/react/` also matched `@ai-sdk/react`, which put the AI SDK inside
           * the React chunk and created a chunk cycle (react → ai → vendor →
           * react). The app then failed to initialise with an empty #root.
           *
           * The graph must stay a DAG: entry → ai → react, never back.
           */
          manualChunks(id: string): string | undefined {
            if (!id.includes('/node_modules/')) return undefined;

            if (
              id.includes('/node_modules/@ai-sdk/') ||
              id.includes('/node_modules/ai/') ||
              id.includes('/node_modules/zod/')
            ) {
              return 'ai';
            }

            if (
              id.includes('/node_modules/react/') ||
              id.includes('/node_modules/react-dom/') ||
              id.includes('/node_modules/scheduler/')
            ) {
              return 'react';
            }

            return 'vendor';
          },
        },
      },
    },
    /**
     * `vite preview` serves the production build. It mirrors the dev proxy so a
     * built bundle can be exercised end to end before it is containerised.
     */
    preview: {
      host: 'localhost',
      port: 4173,
      strictPort: true,
      proxy: {
        '/api/v1': apiProxy,
      },
    },
  };
});

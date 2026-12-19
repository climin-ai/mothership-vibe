import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';

/**
 * Test config for the SPA.
 *
 * Deliberately separate from `vite.config.ts`: that file loads
 * `vite-plugin-mkcert`, which runs `mkcert -install` when the config is
 * evaluated. Under Vitest that surfaces as a sudo prompt and fails the run, and
 * a unit test has no need for a dev-server certificate anyway.
 */
export default defineConfig({
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
  },
});

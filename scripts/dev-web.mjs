#!/usr/bin/env node
/* global process, console, fetch, setTimeout */
/**
 * Browser dev runner: starts the Go API sidecar on the Vite proxy port
 * (127.0.0.1:3000 by default) and then the Vite dev server for apps/web.
 *
 * The Tauri shell normally spawns the sidecar itself, but a plain browser
 * preview (`pnpm dev` / `pnpm dev:web`) has no desktop bootstrap, so the SPA
 * talks to the sidecar through Vite's same-origin `/api/v1` proxy.
 */

import { spawn, spawnSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(SCRIPT_DIR, '..');
const SERVER_DIR = path.join(REPO_ROOT, 'apps/server-go');
const WEB_DIR = path.join(REPO_ROOT, 'apps/web');
const BIN_PATH = path.join(SERVER_DIR, 'bin/vibe-server');
const PORT = process.env.PORT ?? '3000';
const HEALTH_URL = `http://127.0.0.1:${PORT}/api/v1/health`;
// The Go sidecar always requires a bearer token: generate a random per-launch
// token (or reuse an explicit VIBE_API_TOKEN) and hand it to the Vite proxy via
// VIBE_DEV_API_TOKEN so the browser never holds it. Never run the API
// unauthenticated.
const EXPLICIT_TOKEN = process.env.VIBE_API_TOKEN?.trim() ?? '';
const API_TOKEN = EXPLICIT_TOKEN || randomBytes(32).toString('hex');

function log(message) {
  process.stdout.write(`[dev-web] ${message}\n`);
}

async function isHealthy() {
  try {
    const response = await fetch(HEALTH_URL);
    if (!response.ok) return false;
    const body = await response.json();
    return body?.status === 'ok';
  } catch {
    return false;
  }
}

function newestMtime(dir) {
  let newest = 0;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      newest = Math.max(newest, newestMtime(full));
    } else if (entry.name.endsWith('.go') || entry.name === 'go.mod') {
      newest = Math.max(newest, fs.statSync(full).mtimeMs);
    }
  }
  return newest;
}

function ensureServerBinary() {
  const needsBuild =
    !fs.existsSync(BIN_PATH) || fs.statSync(BIN_PATH).mtimeMs < newestMtime(SERVER_DIR);
  if (!needsBuild) return;

  log('building Go sidecar…');
  const result = spawnSync('go', ['build', '-o', BIN_PATH, './cmd/vibe-server'], {
    cwd: SERVER_DIR,
    stdio: 'inherit',
  });
  if (result.status !== 0) {
    throw new Error('go build failed for apps/server-go');
  }
}

async function main() {
  let sidecar = null;

  if (await isHealthy()) {
    if (!EXPLICIT_TOKEN) {
      throw new Error(
        `an API sidecar is already listening on 127.0.0.1:${PORT} but its bearer token is unknown; ` +
          'stop it or set VIBE_API_TOKEN to its token to reuse it',
      );
    }
    log(`reusing API sidecar already listening on 127.0.0.1:${PORT}`);
  } else {
    ensureServerBinary();
    log(`starting Go API sidecar on 127.0.0.1:${PORT}`);
    sidecar = spawn(BIN_PATH, [], {
      cwd: SERVER_DIR,
      env: {
        ...process.env,
        VIBE_API_PORT: PORT,
        VIBE_API_TOKEN: API_TOKEN,
        VIBE_DEV_ORIGINS: '1',
      },
      stdio: 'inherit',
    });
    sidecar.on('exit', (code, signal) => {
      if (code !== 0 && signal !== 'SIGTERM' && signal !== 'SIGINT') {
        log(`Go sidecar exited unexpectedly (code=${code ?? 'null'} signal=${signal ?? 'null'})`);
      }
    });

    const deadline = Date.now() + 15_000;
    while (!(await isHealthy())) {
      if (sidecar.exitCode !== null || Date.now() > deadline) {
        sidecar.kill('SIGTERM');
        throw new Error(`Go sidecar did not become healthy at ${HEALTH_URL}`);
      }
      await new Promise((resolve) => setTimeout(resolve, 150));
    }
  }

  const vite = spawn('pnpm', ['exec', 'vite'], {
    cwd: WEB_DIR,
    env: {
      ...process.env,
      TRUST_STORES: process.env.TRUST_STORES ?? 'nss',
      VIBE_DEV_API_TOKEN: API_TOKEN,
    },
    stdio: 'inherit',
  });

  let shuttingDown = false;
  function shutdown(signal) {
    if (shuttingDown) return;
    shuttingDown = true;
    if (sidecar && sidecar.exitCode === null) sidecar.kill('SIGTERM');
    if (vite.exitCode === null) vite.kill(signal);
  }

  process.on('SIGINT', () => shutdown('SIGINT'));
  process.on('SIGTERM', () => shutdown('SIGTERM'));

  vite.on('exit', (code, signal) => {
    if (sidecar && sidecar.exitCode === null) sidecar.kill('SIGTERM');
    process.exit(code ?? (signal ? 0 : 1));
  });
}

main().catch((error) => {
  console.error(`[dev-web] ${error instanceof Error ? error.message : String(error)}`);
  process.exit(1);
});

import { afterEach, describe, expect, it, vi } from 'vitest';
import { getBootstrap, isTauri, loadBootstrap, resetBootstrapForTests } from '../bootstrap';

const g = globalThis as unknown as { window?: Record<string, unknown> };

afterEach(() => {
  resetBootstrapForTests();
  delete g.window;
});

describe('bootstrap (P0.5)', () => {
  it('falls back to same-origin dev mode outside Tauri', async () => {
    expect(isTauri()).toBe(false);
    const info = await loadBootstrap();
    expect(info).toEqual({ apiBaseUrl: '', token: '', dataDir: '' });
    expect(getBootstrap()).toEqual(info);
  });

  it('invokes vibe_bootstrap inside Tauri and caches the result', async () => {
    const invoke = vi.fn().mockResolvedValue({
      apiBaseUrl: 'http://127.0.0.1:47613',
      token: 'abc123',
      dataDir: '/home/u/.local/share/mothership-vibe',
    });
    g.window = { __TAURI_INTERNALS__: { invoke } };

    expect(isTauri()).toBe(true);
    const first = await loadBootstrap();
    const second = await loadBootstrap();

    expect(invoke).toHaveBeenCalledTimes(1);
    expect(invoke).toHaveBeenCalledWith('vibe_bootstrap');
    expect(first).toEqual({
      apiBaseUrl: 'http://127.0.0.1:47613',
      token: 'abc123',
      dataDir: '/home/u/.local/share/mothership-vibe',
    });
    expect(second).toBe(first);
  });

  it('rejects a malformed bootstrap response', async () => {
    const invoke = vi.fn().mockResolvedValue({ nope: true });
    g.window = { __TAURI_INTERNALS__: { invoke } };
    await expect(loadBootstrap()).rejects.toThrow(/Invalid bootstrap response/);
    expect(getBootstrap()).toBeNull();
  });
});

import fs from 'node:fs';
import path from 'node:path';
import { transformWithEsbuild, type Plugin, type ResolvedConfig } from 'vite';

/**
 * E2 — the pre-paint appearance asset.
 *
 * `DESIGN.md` §2.6 requires an explicitly saved Light or System preference to
 * apply **before first paint**. A `type="module"` script is deferred, so it
 * paints after the stylesheet; an inline script is forbidden by the CSP
 * (`default-src 'self'`, with no `script-src` exception). The answer is a
 * same-origin **classic** script at `/theme.js`, loaded synchronously from
 * `<head>`.
 *
 * The asset is compiled from `src/lib/theme.ts` itself rather than a hand-written
 * copy, so there is exactly one definition of the key, the accepted values, the
 * default and the validation:
 *
 * * `transformWithEsbuild` compiles the TypeScript.
 * * `format: 'iife'` turns the module's exports into local declarations, which
 *   is what makes the output executable as a classic script, and puts the
 *   appended entry call inside the same scope.
 *
 * Nothing here is a new dependency: both APIs ship with Vite.
 */

/** The URL the asset is served from, in dev, preview and production. */
export const THEME_BOOTSTRAP_URL = '/theme.js';

/** Where the compiled source lives, relative to the web package root. */
export const THEME_SOURCE_PATH = 'src/lib/theme.ts';

/** The entry call appended to the compiled module, inside the IIFE scope. */
const BOOTSTRAP_ENTRY = `
// E2: apply the stored preference before the first paint. The markup default is
// dark, so any failure here leaves the operator on the approved default.
try {
  applyPreferredTheme();
} catch {
  // Storage or the DOM being unavailable must never blank the application.
}
`;

/**
 * Compile `theme.ts` into the classic pre-paint script.
 *
 * `root` is the web package directory; Vite passes its resolved `root` and the
 * tests pass the package directory they run from.
 */
export async function compileThemeBootstrap(root: string): Promise<string> {
  const source = await fs.promises.readFile(path.resolve(root, THEME_SOURCE_PATH), 'utf8');

  const { code } = await transformWithEsbuild(
    `${source}\n${BOOTSTRAP_ENTRY}`,
    'theme.ts',
    // `format: 'iife'` converts `export const` into local declarations, which is
    // what makes the result executable without `type="module"`.
    { loader: 'ts', target: 'es2020', format: 'iife' },
  );

  // The asset must not keep a module statement: a classic script cannot run one.
  if (/^\s*(import|export)\b/m.test(code)) {
    throw new Error('The theme bootstrap must compile to a classic script');
  }

  return code.trim();
}

/**
 * Vite plugin: serve the asset in dev and emit it into the build output.
 *
 * `vite preview` and the production Hono static layer both serve `dist/`, so a
 * file at the dist root is enough for those two; only dev needs a middleware.
 */
export function themeBootstrapPlugin(): Plugin {
  let root = process.cwd();
  let outDir = 'dist';
  let compiled: Promise<string> | null = null;

  /** Compile once, and recompile when the source changes during dev. */
  const compiledScript = (): Promise<string> => {
    compiled ??= compileThemeBootstrap(root);
    return compiled;
  };

  return {
    name: 'mothership-theme-bootstrap',

    configResolved(config: ResolvedConfig): void {
      // Both are absolute once resolved, which keeps the emitted path independent
      // of where the config file was evaluated from.
      root = config.root;
      outDir = path.resolve(config.root, config.build.outDir);
    },

    configureServer(server): void {
      const source = path.resolve(root, THEME_SOURCE_PATH);

      // A change to theme.ts invalidates the cached compilation.
      server.watcher.on('change', (file) => {
        if (path.resolve(file) === source) compiled = null;
      });

      server.middlewares.use(async (request, response, next) => {
        const url = (request.url ?? '').split('?')[0];

        if (url !== THEME_BOOTSTRAP_URL) {
          next();
          return;
        }

        try {
          response.setHeader('Content-Type', 'text/javascript; charset=utf-8');
          response.setHeader('Cache-Control', 'no-cache');
          response.end(await compiledScript());
        } catch (error) {
          response.statusCode = 500;
          response.end(String(error));
        }
      });
    },

    async closeBundle(): Promise<void> {
      await fs.promises.mkdir(outDir, { recursive: true });
      await fs.promises.writeFile(path.join(outDir, 'theme.js'), await compiledScript(), 'utf8');
    },
  };
}

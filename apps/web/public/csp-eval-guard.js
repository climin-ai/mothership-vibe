/* global navigator, window */
/**
 * G6: keep strict-CSP consoles clean while Zod v4's `allowsEval` probe runs.
 *
 * Zod's v4 core checks `navigator.userAgent` for a no-eval runtime and otherwise
 * probes `new Function("")` while schemas are constructed at module load. The
 * production CSP (`default-src 'self'`, no `unsafe-eval`) correctly refuses the
 * probe and Zod catches the throw, but Chrome still emits a `security` console
 * entry. Exposing the no-eval UA signal only during initial module evaluation
 * avoids that probe; the real UA is restored on `load`.
 *
 * Loaded synchronously as a same-origin classic script before the module bundle,
 * mirroring the E2 `/theme.js` bootstrap. Nothing is inlined, so the strict CSP
 * remains unchanged.
 */
(function installCspEvalGuard() {
  if (typeof navigator === 'undefined' || typeof window === 'undefined') return;

  var originalUserAgent = navigator.userAgent;
  if (originalUserAgent.indexOf('Cloudflare') !== -1) return;

  Object.defineProperty(navigator, 'userAgent', {
    configurable: true,
    get: function () {
      return originalUserAgent + ' Cloudflare';
    },
  });

  window.addEventListener(
    'load',
    function () {
      try {
        delete navigator.userAgent;
      } catch {
        // A locked-down environment can keep the shadow; the value is inert.
      }
    },
    { once: true },
  );
})();

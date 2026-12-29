import react from '@vitejs/plugin-react';
import { loadEnv, type ProxyOptions } from 'vite';
import { defineConfig } from 'vitest/config';
import { demoApi } from './demo/demoApi.ts';
import { thirdPartyNotices } from './notices.mjs';

export default defineConfig(({ mode }) => {
  // The server serves web/dist from its own origin, so the page calls /api/... without any CORS or server address.
  // Development and preview forward to the deployed HTTPS API, which answers tailnet devices only:
  // run them on a device of an allowed tailnet login.
  const env = loadEnv(mode, '.', 'DASHBOARD_');
  const apiTarget = env.DASHBOARD_API_PROXY ?? 'https://ser8.tail2ba958.ts.net';
  const targetOrigin = new URL(apiTarget).origin;
  const proxy = {
    '/api': {
      target: apiTarget,
      changeOrigin: true,
      bypass(request) {
        // Translate only same-origin local requests; preserve hostile origins
        // so the upstream CSRF check continues to reject cross-site writes.
        const origin = request.headers.origin;
        const host = request.headers.host;
        if (host && (origin === `http://${host}` || origin === `https://${host}`)) {
          request.headers.origin = targetOrigin;
        }
      },
    },
  } satisfies Record<string, ProxyOptions>;

  return {
    // Relative asset URLs keep the build independent of the path it is served from.
    base: './',
    // `npm run demo` (mode "demo") answers /api itself with example data; the proxy is then never reached.
    plugins: [react(), thirdPartyNotices(), mode === 'demo' && demoApi()],
    server: { proxy },
    preview: { proxy },
    test: { include: ['src/**/*.test.ts'] },
  };
});

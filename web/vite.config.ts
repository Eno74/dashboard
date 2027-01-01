import react from '@vitejs/plugin-react';
import { loadEnv, type ProxyOptions } from 'vite';
import { defineConfig } from 'vitest/config';
import { demoApi } from './demo/demoApi.ts';
import { thirdPartyNotices } from './notices.mjs';

function apiProxy(target: string): Record<string, ProxyOptions> {
  const targetOrigin = new URL(target).origin;
  return {
    '/api': {
      target,
      changeOrigin: true,
      bypass(request) {
        // Never relay a developer machine's device identity for the monitor.
        if (request.url?.split('?')[0] === '/api/quota') return false;
        // Translate only same-origin local requests; preserve hostile origins
        // so the upstream CSRF check continues to reject cross-site writes.
        const origin = request.headers.origin;
        const host = request.headers.host;
        if (host && (origin === `http://${host}` || origin === `https://${host}`)) {
          request.headers.origin = targetOrigin;
        }
      },
    },
  };
}

export default defineConfig(({ command, mode }) => {
  // The server serves web/dist from its own origin, so the page calls /api/... without any CORS or server address.
  // Development and preview forward to the deployed HTTPS API, which answers tailnet devices only:
  // run them on a device of an allowed tailnet login. Its address is not in the repository.
  const env = loadEnv(mode, '.', 'DASHBOARD_');
  const apiTarget = env.DASHBOARD_API_PROXY;
  // Builds, tests and the demo never reach the API.
  if (!apiTarget && command === 'serve' && mode !== 'demo' && mode !== 'test') {
    throw new Error(
      'DASHBOARD_API_PROXY is not set. Put the HTTPS address of the deployed dashboard in web/.env.local'
        + ' (copy web/.env.example) or in the environment. `npm run demo` needs no server.',
    );
  }
  const proxy = apiTarget ? apiProxy(apiTarget) : undefined;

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

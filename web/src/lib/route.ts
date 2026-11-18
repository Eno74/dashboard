import { useSyncExternalStore } from 'react';

// One HTML page, three views. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the previous view.
export type Route = 'start' | 'dashboard' | 'stocks';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';
export const STOCKS_HASH = '#/stocks';

export function routeOf(hash: string): Route {
  if (hash === DASHBOARD_HASH) return 'dashboard';
  if (hash === STOCKS_HASH) return 'stocks';
  return 'start';
}

function subscribe(listener: () => void): () => void {
  addEventListener('hashchange', listener);
  return () => removeEventListener('hashchange', listener);
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, () => routeOf(location.hash));
}

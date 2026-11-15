import { useSyncExternalStore } from 'react';

// One HTML page, two views. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the start screen.
export type Route = 'start' | 'dashboard';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';

export function routeOf(hash: string): Route {
  return hash === DASHBOARD_HASH ? 'dashboard' : 'start';
}

function subscribe(listener: () => void): () => void {
  addEventListener('hashchange', listener);
  return () => removeEventListener('hashchange', listener);
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, () => routeOf(location.hash));
}

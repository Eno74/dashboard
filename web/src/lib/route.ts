import { useSyncExternalStore } from 'react';

// One HTML page, five views. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the previous view.
export type Route = 'start' | 'dashboard' | 'stocks' | 'hackathons' | 'mail';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';
export const STOCKS_HASH = '#/stocks';
export const HACKATHONS_HASH = '#/hackathons';
export const MAIL_HASH = '#/mail';

export function routeOf(hash: string): Route {
  if (hash === DASHBOARD_HASH) return 'dashboard';
  if (hash === STOCKS_HASH) return 'stocks';
  if (hash === HACKATHONS_HASH) return 'hackathons';
  if (hash === MAIL_HASH) return 'mail';
  return 'start';
}

function subscribe(listener: () => void): () => void {
  addEventListener('hashchange', listener);
  return () => removeEventListener('hashchange', listener);
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, () => routeOf(location.hash));
}

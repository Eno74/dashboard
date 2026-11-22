import { useSyncExternalStore } from 'react';

// One HTML page, six views. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the previous view.
export type Route = 'start' | 'dashboard' | 'stocks' | 'hackathons' | 'mail' | 'layout';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';
export const STOCKS_HASH = '#/stocks';
export const HACKATHONS_HASH = '#/hackathons';
export const MAIL_HASH = '#/mail';
/** Preview of every page's layout from lib/layoutConfig.ts. */
export const LAYOUT_HASH = '#/layout';

export function routeOf(hash: string): Route {
  if (hash === DASHBOARD_HASH) return 'dashboard';
  if (hash === STOCKS_HASH) return 'stocks';
  if (hash === HACKATHONS_HASH) return 'hackathons';
  if (hash === MAIL_HASH) return 'mail';
  if (hash === LAYOUT_HASH) return 'layout';
  return 'start';
}

/**
 * Decides a hash change away from the shown view: a promise keeps that view on screen
 * until it settles (its exit transition), null shows the next view at once.
 */
export type LeaveHandler = (to: string) => Promise<void> | null;

/** Hash the views show; trails location.hash while a leave handler's exit plays. Null until subscribed. */
let shown: string | null = null;
let changes = 0;
let leave: LeaveHandler | null = null;
const listeners = new Set<() => void>();

function show(hash: string): void {
  shown = hash;
  for (const listener of listeners) listener();
}

function onHashChange(): void {
  const change = ++changes;
  const to = location.hash;
  const exit = leave?.(to) ?? null;
  if (exit === null) {
    show(to);
    return;
  }
  // A later change (browser forward during the exit) supersedes this one.
  const settle = () => { if (change === changes) show(location.hash); };
  void exit.then(settle, settle);
}

function subscribe(listener: () => void): () => void {
  if (shown === null) {
    shown = location.hash;
    // The views place their own scroll (a page at its top, the dashboard back under the widget it
    // opened). Browser restoration on back/forward would jump the view that is still leaving.
    history.scrollRestoration = 'manual';
    // Registered once at app start, so it runs before the hashchange listeners added later.
    addEventListener('hashchange', onHashChange);
  }
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/**
 * Lets the shown view play an exit before the next view replaces it, for every way of
 * leaving (its own button, the browser's back button). Returns the unregister function.
 */
export function holdRoute(handler: LeaveHandler): () => void {
  leave = handler;
  return () => { if (leave === handler) leave = null; };
}

export function useRoute(): Route {
  return useSyncExternalStore(subscribe, () => routeOf(shown ?? location.hash));
}

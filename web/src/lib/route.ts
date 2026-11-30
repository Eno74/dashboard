import { useSyncExternalStore } from 'react';

// One HTML page, six views. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the previous view. A view
// may have sub-pages under its hash ('#/stocks/schedule'); those stay on the view.
export type Route = 'start' | 'dashboard' | 'stocks' | 'hackathons' | 'mail' | 'layout';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';
export const STOCKS_HASH = '#/stocks';
export const HACKATHONS_HASH = '#/hackathons';
export const MAIL_HASH = '#/mail';
/** Preview of every page's layout from lib/layoutConfig.ts. */
export const LAYOUT_HASH = '#/layout';

/** Hash of the view a hash belongs to: '#/stocks/schedule' → '#/stocks'. */
export function pageHash(hash: string): string {
  const sub = hash.indexOf('/', 2);
  return sub === -1 ? hash : hash.slice(0, sub);
}

export function routeOf(full: string): Route {
  const hash = pageHash(full);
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

/** The shown hash, sub-page included, for views that read their own sub-pages. */
export function useShownHash(): string {
  return useSyncExternalStore(subscribe, () => shown ?? location.hash);
}

/** Pushes a history entry for a sub-page, except for the page already shown (no duplicate back step). */
export function pushHash(hash: string): void {
  if (location.hash !== hash) location.hash = hash;
}

export type StocksTab = 'home' | 'stock' | 'schedule';

/** A stocks sub-page; `symbol` is the stock tab's symbol, null for its default. */
export type StocksView = { tab: StocksTab; symbol: string | null };

const STOCKS_TABS: readonly StocksTab[] = ['stock', 'schedule'];

/**
 * '#/stocks' is home, '#/stocks/schedule' a tab, '#/stocks/stock/005930' one symbol.
 * Anything else under '#/stocks' falls back to home.
 */
export function stocksViewOf(hash: string): StocksView {
  const [tab, symbol] = hash.slice(STOCKS_HASH.length + 1).split('/');
  if (pageHash(hash) !== STOCKS_HASH || !STOCKS_TABS.includes(tab as StocksTab)) return { tab: 'home', symbol: null };
  if (tab !== 'stock' || !symbol) return { tab: tab as StocksTab, symbol: null };
  try {
    return { tab, symbol: decodeURIComponent(symbol) };
  } catch {
    return { tab, symbol: null };
  }
}

export function stocksHash(tab: StocksTab, symbol: string | null = null): string {
  if (tab === 'home') return STOCKS_HASH;
  if (tab === 'stock' && symbol) return `${STOCKS_HASH}/stock/${encodeURIComponent(symbol)}`;
  return `${STOCKS_HASH}/${tab}`;
}

/**
 * The stocks service's page for a dashboard stocks hash, on the service's own hashes ('#/',
 * '#/stock/<symbol>', '#/schedule'): '#/stocks/stock/005930' → `${origin}/#/stock/005930`.
 */
export function stocksServiceHref(origin: string, hash: string): string {
  const { tab, symbol } = stocksViewOf(hash);
  if (tab === 'home') return `${origin}/#/`;
  if (tab === 'stock' && symbol !== null) return `${origin}/#/stock/${encodeURIComponent(symbol)}`;
  return `${origin}/#/${tab}`;
}

export type HackathonsTab = 'apply' | 'runner' | 'briefs';

const HACKATHONS_TABS: readonly HackathonsTab[] = ['runner', 'briefs'];

/** '#/hackathons' is the contest list (apply), '#/hackathons/runner' and '#/hackathons/briefs' the other tabs. */
export function hackathonsTabOf(hash: string): HackathonsTab {
  const tab = hash.slice(HACKATHONS_HASH.length + 1);
  return pageHash(hash) === HACKATHONS_HASH && HACKATHONS_TABS.includes(tab as HackathonsTab) ? tab as HackathonsTab : 'apply';
}

export function hackathonsHash(tab: HackathonsTab): string {
  return tab === 'apply' ? HACKATHONS_HASH : `${HACKATHONS_HASH}/${tab}`;
}

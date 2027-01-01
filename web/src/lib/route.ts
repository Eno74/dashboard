import { useSyncExternalStore } from 'react';

// One HTML page. The hash picks the view, so the server needs no
// route table and the browser's back button returns to the previous view. A view
// may have sub-pages under its hash ('#/hackathons/progress'); those stay on the view.
// Any other hash shows the start screen.
export type Route = 'start' | 'dashboard' | 'stocks' | 'hackathons' | 'mail' | 'server' | 'quota' | 'theme';

export const DASHBOARD_HASH = '#/dashboard';
export const START_HASH = '#/';
/** Old address of the stocks pages, kept so bookmarks move to the stocks service. */
const STOCKS_HASH = '#/stocks';
export const HACKATHONS_HASH = '#/hackathons';
export const MAIL_HASH = '#/mail';
/** Details of the server's own machine, opened from the server status widget. */
export const SERVER_STATUS_HASH = '#/server';
export const QUOTA_HASH = '#/quota';
/** The account's colour theme editor, opened from the dashboard's tools. */
export const THEME_HASH = '#/theme';

/** Hash of the view a hash belongs to: '#/hackathons/progress' → '#/hackathons'. */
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
  if (hash === SERVER_STATUS_HASH) return 'server';
  if (hash === QUOTA_HASH) return 'quota';
  if (hash === THEME_HASH) return 'theme';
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

/**
 * Puts a sub-page in the address without a history entry, so back still leaves the view.
 * The shown hash keeps the address the view was opened with: the view already shows the new sub-page.
 */
export function replaceHash(hash: string): void {
  if (location.hash !== hash) history.replaceState(history.state, '', hash);
}

/** Pushes a history entry for a sub-page, except for the page already shown (no duplicate back step). */
export function pushHash(hash: string): void {
  if (location.hash !== hash) location.hash = hash;
}

/** The stocks service's home ('#/') or one symbol's page ('#/stock/<symbol>'). */
export function stocksServicePage(origin: string, symbol: string | null = null): string {
  return symbol === null ? `${origin}/#/` : `${origin}/#/stock/${encodeURIComponent(symbol)}`;
}

/**
 * The stocks service's page for a dashboard stocks address, old bookmarks included ('#/stocks',
 * '#/stocks/stock/<symbol>', '#/stocks/schedule'), on the service's own hashes: '#/stocks/stock/005930'
 * → `${origin}/#/stock/005930`. Anything else under '#/stocks' is the service's home.
 */
export function stocksServiceHref(origin: string, hash: string): string {
  const [tab, symbol] = hash.slice(STOCKS_HASH.length + 1).split('/');
  if (pageHash(hash) !== STOCKS_HASH || (tab !== 'stock' && tab !== 'schedule')) return stocksServicePage(origin);
  if (tab === 'stock' && symbol) {
    try {
      return stocksServicePage(origin, decodeURIComponent(symbol));
    } catch {
      // a malformed symbol opens the stock tab's default
    }
  }
  return `${origin}/#/${tab}`;
}

export type HackathonsTab = 'apply' | 'progress' | 'attention';

const HACKATHONS_TABS: readonly HackathonsTab[] = ['progress', 'attention'];

/** '#/hackathons' is the contest list (apply); '#/hackathons/<tab>' the other tabs. */
export function hackathonsTabOf(hash: string): HackathonsTab {
  const tab = hash.slice(HACKATHONS_HASH.length + 1);
  return pageHash(hash) === HACKATHONS_HASH && HACKATHONS_TABS.includes(tab as HackathonsTab) ? tab as HackathonsTab : 'apply';
}

export function hackathonsHash(tab: HackathonsTab): string {
  return tab === 'apply' ? HACKATHONS_HASH : `${HACKATHONS_HASH}/${tab}`;
}

/** One message on the mail page: its mailbox (`MailAccount.id`) and its provider message id. */
export interface MailLink {
  accountId: string;
  messageId: string;
}

/** '#/mail/<accountId>/<messageId>' opens that message on the mail page; null is the page's default. */
export function mailHash(link: MailLink | null): string {
  return link === null ? MAIL_HASH : `${MAIL_HASH}/${encodeURIComponent(link.accountId)}/${encodeURIComponent(link.messageId)}`;
}

/** The message a mail page hash names; null for '#/mail' and malformed addresses. */
export function mailLinkOf(hash: string): MailLink | null {
  if (pageHash(hash) !== MAIL_HASH) return null;
  const parts = hash.slice(MAIL_HASH.length + 1).split('/');
  if (parts.length !== 2 || parts[0] === '' || parts[1] === '') return null;
  try {
    return { accountId: decodeURIComponent(parts[0] as string), messageId: decodeURIComponent(parts[1] as string) };
  } catch {
    return null;
  }
}

export type ServerTab = 'ser8' | 'oracle';

const SERVER_TABS: readonly ServerTab[] = ['ser8', 'oracle'];

/** '#/server/<tab>'; '#/server' and unknown sub-addresses are the server's own tab. */
export function serverTabOf(hash: string): ServerTab {
  const tab = hash.slice(SERVER_STATUS_HASH.length + 1);
  return pageHash(hash) === SERVER_STATUS_HASH && SERVER_TABS.includes(tab as ServerTab) ? tab as ServerTab : 'ser8';
}

export function serverHash(tab: ServerTab): string {
  return `${SERVER_STATUS_HASH}/${tab}`;
}

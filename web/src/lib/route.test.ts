import { afterEach, expect, it, vi } from 'vitest';
import {
  hackathonsHash, hackathonsTabOf, mailHash, mailLinkOf, routeOf, serverHash, serverTabOf, stocksServiceHref, stocksServicePage,
} from './route.ts';

type Store = { subscribe: (listener: () => void) => () => void; snapshot: () => string };
let store: Store | null = null;

vi.mock('react', () => ({
  useSyncExternalStore: (subscribe: Store['subscribe'], snapshot: Store['snapshot']) => {
    store = { subscribe, snapshot };
    return snapshot();
  },
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
  store = null;
});

async function stage() {
  const events = new EventTarget();
  vi.stubGlobal('location', { hash: '#/mail' });
  vi.stubGlobal('history', { scrollRestoration: 'auto' });
  vi.stubGlobal('addEventListener', events.addEventListener.bind(events));
  // Fresh module per test: the shown hash is module state.
  const route = await import('./route.ts');
  // biome-ignore lint/correctness/useHookAtTopLevel: useSyncExternalStore is mocked to reach the route store without a DOM renderer
  route.useRoute();
  if (store === null) throw new Error('useRoute did not subscribe');
  const { subscribe, snapshot } = store;
  subscribe(() => {});
  const exit = Promise.withResolvers<void>();
  route.holdRoute((to) => to === route.DASHBOARD_HASH ? exit.promise : null);
  return {
    go(hash: string) {
      location.hash = hash;
      events.dispatchEvent(new Event('hashchange'));
    },
    /** Ends the exit; the route's own callback on it runs before this resolves. */
    async finish() {
      exit.resolve();
      await exit.promise;
    },
    shown: snapshot,
  };
}

it('keeps the page on screen until its exit to the dashboard settles', async () => {
  const route = await stage();
  route.go('#/dashboard');
  expect(route.shown()).toBe('mail');
  await route.finish();
  expect(route.shown()).toBe('dashboard');
});

it('stays on the page when the browser goes forward again during the exit', async () => {
  const route = await stage();
  route.go('#/dashboard');
  route.go('#/mail');
  await route.finish();
  expect(route.shown()).toBe('mail');
});

it('keeps the old stocks addresses on the stocks view', () => {
  for (const hash of ['#/stocks', '#/stocks/stock', '#/stocks/stock/BRK.B', '#/stocks/schedule']) expect(routeOf(hash)).toBe('stocks');
  expect(routeOf('#/stocksx')).toBe('start');
});

it('shows the start screen for unknown and removed addresses', () => {
  for (const hash of ['', '#/', '#/layout', '#/layout/x', '#/nope']) expect(routeOf(hash)).toBe('start');
});

it('maps every dashboard stocks address, old bookmarks included, to the same stocks service page', () => {
  const origin = 'https://stocks.example.com';
  for (const [hash, href] of [
    ['#/stocks', '#/'],
    ['#/stocks/stock/005930', '#/stock/005930'],
    ['#/stocks/stock/BRK.B', '#/stock/BRK.B'],
    ['#/stocks/stock/A%2FB', '#/stock/A%2FB'],
    ['#/stocks/stock', '#/stock'],
    ['#/stocks/schedule', '#/schedule'],
    ['#/stocks/holdings', '#/'],
    ['#/stocks/stock/%E0%A4%A', '#/stock'],
  ] as const) {
    expect(stocksServiceHref(origin, hash)).toBe(`${origin}/${href}`);
  }
  expect(stocksServicePage(origin, 'A/B')).toBe(`${origin}/#/stock/A%2FB`);
});

it('keeps the contest tabs on the contests view and reads each one back', () => {
  for (const tab of ['apply', 'progress', 'attention'] as const) {
    expect(routeOf(hackathonsHash(tab))).toBe('hackathons');
    expect(hackathonsTabOf(hackathonsHash(tab))).toBe(tab);
  }
  expect(hackathonsHash('apply')).toBe('#/hackathons');
  expect(hackathonsTabOf('#/hackathons/unknown')).toBe('apply');
  expect(hackathonsTabOf('#/stocks/runner')).toBe('apply');
});

it('keeps a linked message on the mail view and reads it back, ids with slashes included', () => {
  const link = { accountId: 'b1e2c3d4-0000-4000-8000-000000000000', messageId: 'AAMk/a+b=' };
  const hash = mailHash(link);
  expect(routeOf(hash)).toBe('mail');
  expect(mailLinkOf(hash)).toEqual(link);
  expect(mailHash(null)).toBe('#/mail');
  for (const bad of ['#/mail', '#/mail/acct', '#/mail/acct/', '#/mail//1', '#/mail/a/1/x', '#/mail/a/%E0%A4%A', '#/server/a/1']) {
    expect(mailLinkOf(bad)).toBeNull();
  }
});

it('keeps the server tabs on the server view, ser8 by default', () => {
  for (const tab of ['ser8', 'oracle'] as const) {
    expect(routeOf(serverHash(tab))).toBe('server');
    expect(serverTabOf(serverHash(tab))).toBe(tab);
  }
  expect(serverHash('oracle')).toBe('#/server/oracle');
  expect(serverTabOf('#/server')).toBe('ser8');
  expect(serverTabOf('#/server/unknown')).toBe('ser8');
  expect(serverTabOf('#/hackathons/oracle')).toBe('ser8');
});

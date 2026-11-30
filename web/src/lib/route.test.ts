import { afterEach, expect, it, vi } from 'vitest';
import { hackathonsHash, hackathonsTabOf, routeOf, stocksHash, stocksServiceHref, stocksViewOf } from './route.ts';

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
  vi.stubGlobal('location', { hash: '#/stocks' });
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
  expect(route.shown()).toBe('stocks');
  await route.finish();
  expect(route.shown()).toBe('dashboard');
});

it('stays on the page when the browser goes forward again during the exit', async () => {
  const route = await stage();
  route.go('#/dashboard');
  route.go('#/stocks');
  await route.finish();
  expect(route.shown()).toBe('stocks');
});

it('keeps the stocks sub-pages on the stocks view and reads each one back', () => {
  for (const [tab, symbol] of [['home', null], ['stock', null], ['stock', 'BRK.B'], ['schedule', null]] as const) {
    const hash = stocksHash(tab, symbol);
    expect(routeOf(hash)).toBe('stocks');
    expect(stocksViewOf(hash)).toEqual({ tab, symbol });
  }
  expect(stocksHash('home')).toBe('#/stocks');
  expect(stocksViewOf('#/stocks/unknown')).toEqual({ tab: 'home', symbol: null });
  // The withdrawn holdings and trades tabs open home.
  expect(stocksViewOf('#/stocks/holdings')).toEqual({ tab: 'home', symbol: null });
  expect(stocksViewOf('#/stocks/trades')).toEqual({ tab: 'home', symbol: null });
  expect(routeOf('#/stocksx')).toBe('start');
});

it('maps every dashboard stocks address, old bookmarks included, to the same stocks service page', () => {
  const origin = 'https://stocks.example.com';
  for (const [hash, href] of [
    ['#/stocks', '#/'],
    ['#/stocks/stock/005930', '#/stock/005930'],
    ['#/stocks/stock/BRK.B', '#/stock/BRK.B'],
    [stocksHash('stock', 'A/B'), '#/stock/A%2FB'],
    ['#/stocks/stock', '#/stock'],
    ['#/stocks/schedule', '#/schedule'],
    ['#/stocks/holdings', '#/'],
    ['#/stocks/stock/%E0%A4%A', '#/stock'],
  ] as const) {
    expect(stocksServiceHref(origin, hash)).toBe(`${origin}/${href}`);
  }
});

it('keeps the contest tabs on the contests view and reads each one back', () => {
  for (const tab of ['apply', 'runner', 'briefs'] as const) {
    expect(routeOf(hackathonsHash(tab))).toBe('hackathons');
    expect(hackathonsTabOf(hackathonsHash(tab))).toBe(tab);
  }
  expect(hackathonsHash('apply')).toBe('#/hackathons');
  expect(hackathonsTabOf('#/hackathons/unknown')).toBe('apply');
  expect(hackathonsTabOf('#/stocks/runner')).toBe('apply');
});

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { refreshLinks } from '../sources/server/index.ts';
import { memoryStorage } from '../test/memoryStorage.ts';
import { caches, deviceLayoutStore, getMealsCache, layoutStoreFor } from './cache.ts';
import {
  accountStore, activeAccount, canRefresh, checkSession, getSession, subscribeSession, watchSession,
} from './session.ts';

const account = { id: 1, email: 'a@example.com' };
const links = [{ title: 'eclass', url: 'https://eclass.seoultech.ac.kr/', home: true, icon: '', monitor: true }];
const layout = { version: 1 as const, widgets: [], layouts: {} };
let stopWatching: (() => void) | undefined;

beforeEach(async () => {
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 403 })));
  await checkSession();
});

afterEach(() => {
  stopWatching?.();
  stopWatching = undefined;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function allowed(): Promise<void> {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json(account)));
  await checkSession();
  caches.links.set({ data: links, fetchedAt: 1, error: null });
}

describe('session checks', () => {
  it('stores the account the server names and adopts the device layout', async () => {
    deviceLayoutStore.set(layout);
    await allowed();
    expect(getSession()).toEqual({ kind: 'allowed', account });
    expect(activeAccount()).toEqual(account);
    expect(canRefresh()).toBe(true);
    expect(JSON.parse(localStorage.getItem(accountStore.key) ?? 'null')).toEqual(account);
    expect(layoutStoreFor(1).get()).toEqual(layout);
    expect(localStorage.getItem(deviceLayoutStore.key)).toBeNull();
  });

  it('shares an in-progress request and notifies on each completed check', async () => {
    const response = Promise.withResolvers<Response>();
    const fetchMock = vi.fn(() => response.promise);
    vi.stubGlobal('fetch', fetchMock);
    const listener = vi.fn();
    const stop = subscribeSession(listener);
    try {
      const first = checkSession();
      expect(checkSession()).toBe(first);
      response.resolve(Response.json(account));
      await first;
      expect(fetchMock).toHaveBeenCalledOnce();
      expect(listener).toHaveBeenCalledOnce();
      fetchMock.mockImplementation(async () => Response.json(account));
      await checkSession();
      expect(listener).toHaveBeenCalledTimes(2);
    } finally {
      stop();
    }
  });

  it('clears account caches on account changes but preserves layouts and public caches', async () => {
    await allowed();
    layoutStoreFor(1).set(layout);
    caches.weather.set({ data: null, fetchedAt: 2, error: null });
    getMealsCache('kb').set({ data: { dorm: 'kb', week: '2026-11-16', days: [] }, fetchedAt: 3, error: null });
    const weather = caches.weather.get();
    const meals = getMealsCache('kb').get();
    const next = { id: 2, email: 'b@example.com' };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(next)));
    await checkSession();
    expect(getSession()).toEqual({ kind: 'allowed', account: next });
    expect(caches.links.get().data).toBeNull();
    expect(localStorage.getItem(caches.links.key)).toBeNull();
    expect(layoutStoreFor(1).get()).toEqual(layout);
    expect(caches.weather.get()).toEqual(weather);
    expect(getMealsCache('kb').get()).toEqual(meals);
  });

  it('preserves cache data when the account has not changed', async () => {
    await allowed();
    await checkSession();
    expect(caches.links.get().data).toEqual(links);
  });

  it('clears the account and caches when the server refuses the tailnet login', async () => {
    await allowed();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 403 })));
    expect(await checkSession()).toEqual({ kind: 'denied' });
    expect(activeAccount()).toBeNull();
    expect(accountStore.get()).toBeNull();
    expect(caches.links.get().data).toBeNull();
    expect(canRefresh()).toBe(false);
  });

  it('invalidates old requests when another tab has already replaced the stored account', async () => {
    await allowed();
    const response = Promise.withResolvers<Response>();
    const started = Promise.withResolvers<void>();
    vi.stubGlobal('fetch', vi.fn(() => {
      started.resolve();
      return response.promise;
    }));
    const refresh = refreshLinks();
    await started.promise;
    const next = { id: 2, email: 'b@example.com' };
    localStorage.setItem(accountStore.key, JSON.stringify(next));
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(next)));
    await checkSession();
    response.resolve(Response.json(links));
    expect(await refresh).toBe(false);
    expect(getSession()).toEqual({ kind: 'allowed', account: next });
    expect(caches.links.get().data).toBeNull();
  });

  it('keeps the saved account and cache while the server is unreachable', async () => {
    await allowed();
    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('offline'); }));
    expect(await checkSession()).toMatchObject({ kind: 'offline' });
    expect(activeAccount()).toEqual(account);
    expect(accountStore.get()).toEqual(account);
    expect(caches.links.get().data).toEqual(links);
    expect(canRefresh()).toBe(true);
  });

  it('does not refresh offline without a saved account', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 500 })));
    expect(await checkSession()).toMatchObject({ kind: 'offline' });
    expect(activeAccount()).toBeNull();
    expect(canRefresh()).toBe(false);
  });
});

describe('session watching', () => {
  it('checks storage changes from other tabs and removes its listener on cleanup', async () => {
    await allowed();
    const events = new EventTarget();
    vi.stubGlobal('addEventListener', events.addEventListener.bind(events));
    vi.stubGlobal('removeEventListener', events.removeEventListener.bind(events));
    stopWatching = watchSession();
    const fetchMock = vi.fn(async () => new Response(null, { status: 403 }));
    vi.stubGlobal('fetch', fetchMock);
    events.dispatchEvent(Object.assign(new Event('storage'), { key: 'dashboard:settings' }));
    expect(fetchMock).not.toHaveBeenCalled();
    events.dispatchEvent(Object.assign(new Event('storage'), { key: accountStore.key }));
    await checkSession();
    expect(getSession()).toEqual({ kind: 'denied' });
    expect(fetchMock).toHaveBeenCalledOnce();
    stopWatching();
    stopWatching = undefined;
    fetchMock.mockClear();
    events.dispatchEvent(Object.assign(new Event('storage'), { key: null }));
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('keeps the account when one resource is refused', async () => {
    await allowed();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 403 })));
    expect(await refreshLinks()).toBe(false);
    expect(getSession()).toEqual({ kind: 'allowed', account });
    expect(accountStore.get()).toEqual(account);
  });
});

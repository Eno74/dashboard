import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { refreshLinks } from '../sources/server/index.ts';
import { memoryStorage } from '../test/memoryStorage.ts';
import { setUnauthorizedHandler } from './api.ts';
import { caches, deviceLayoutStore, getMealsCache, layoutStoreFor } from './cache.ts';
import {
  accountStore, activeAccount, canRefresh, checkSession, consumeLoginResult, getSession,
  signOut, subscribeSession, watchSession,
} from './session.ts';

const account = { id: 1, email: 'a@example.com' };
const links = [{ title: 'eclass', url: 'https://eclass.seoultech.ac.kr/', home: true, icon: '' }];
const layout = { version: 1 as const, widgets: [], layouts: {} };
let stopWatching: (() => void) | undefined;

beforeEach(async () => {
  vi.stubGlobal('localStorage', memoryStorage());
  setUnauthorizedHandler(null);
  vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
  await checkSession();
  vi.stubGlobal('location', { pathname: '/', search: '', hash: '#/dashboard' });
  vi.stubGlobal('history', { state: { page: 1 }, replaceState: vi.fn() });
});

afterEach(() => {
  stopWatching?.();
  stopWatching = undefined;
  setUnauthorizedHandler(null);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function signedIn(): Promise<void> {
  vi.stubGlobal('fetch', vi.fn(async () => Response.json(account)));
  await checkSession();
  caches.links.set({ data: links, fetchedAt: 1, error: null });
}

describe('session checks', () => {
  it('stores the signed-in account and adopts the device layout', async () => {
    deviceLayoutStore.set(layout);
    await signedIn();
    expect(getSession()).toEqual({ kind: 'signedIn', account });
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
    await signedIn();
    layoutStoreFor(1).set(layout);
    caches.weather.set({ data: null, fetchedAt: 2, error: null });
    getMealsCache('kb').set({ data: { dorm: 'kb', week: '2026-11-16', days: [] }, fetchedAt: 3, error: null });
    const weather = caches.weather.get();
    const meals = getMealsCache('kb').get();
    const next = { id: 2, email: 'b@example.com' };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(next)));
    await checkSession();
    expect(getSession()).toEqual({ kind: 'signedIn', account: next });
    expect(caches.links.get().data).toBeNull();
    expect(localStorage.getItem(caches.links.key)).toBeNull();
    expect(layoutStoreFor(1).get()).toEqual(layout);
    expect(caches.weather.get()).toEqual(weather);
    expect(getMealsCache('kb').get()).toEqual(meals);
  });

  it('preserves cache data when the account has not changed', async () => {
    await signedIn();
    await checkSession();
    expect(caches.links.get().data).toEqual(links);
  });

  it('clears the account and caches on 401', async () => {
    await signedIn();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
    expect(await checkSession()).toEqual({ kind: 'signedOut', message: null });
    expect(activeAccount()).toBeNull();
    expect(accountStore.get()).toBeNull();
    expect(caches.links.get().data).toBeNull();
    expect(canRefresh()).toBe(false);
  });

  it('invalidates old requests when another tab has already replaced the stored account', async () => {
    await signedIn();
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
    expect(getSession()).toEqual({ kind: 'signedIn', account: next });
    expect(caches.links.get().data).toBeNull();
  });

  it('keeps the saved account and cache while the server is unreachable', async () => {
    await signedIn();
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

describe('login result consumption', () => {
  it.each([
    ['failed', 'Google 로그인에 실패했습니다. 다시 시도해 주세요.'],
    ['denied', 'Google 로그인을 취소했습니다.'],
  ])('consumes %s once and preserves the remaining URL', async (result, message) => {
    vi.stubGlobal('location', { pathname: '/', search: `?login=${result}&keep=1`, hash: '#/dashboard' });
    consumeLoginResult();
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/?keep=1#/dashboard');
    expect(await checkSession()).toEqual({ kind: 'signedOut', message });
    expect(await checkSession()).toEqual({ kind: 'signedOut', message: null });
  });

  it('clears prior account data after successful login', async () => {
    await signedIn();
    vi.stubGlobal('location', { pathname: '/', search: '?login=ok', hash: '#/dashboard' });
    consumeLoginResult();
    expect(accountStore.get()).toBeNull();
    expect(caches.links.get().data).toBeNull();
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/#/dashboard');
  });

  it('does not retain a failed login message after an offline check', async () => {
    vi.stubGlobal('location', { pathname: '/', search: '?login=failed', hash: '#/dashboard' });
    consumeLoginResult();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 500 })));
    await checkSession();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
    expect(await checkSession()).toEqual({ kind: 'signedOut', message: null });
  });
});

describe('sign out and session watching', () => {
  it('signs out before clearing caches and retains account layouts', async () => {
    await signedIn();
    layoutStoreFor(1).set(layout);
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })));
    const states: string[] = [];
    const stop = caches.links.subscribe(() => { states.push(getSession().kind); });
    try {
      expect(await signOut()).toBe(true);
    } finally {
      stop();
    }
    expect(states).toEqual(['signedOut']);
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
    expect(accountStore.get()).toBeNull();
    expect(caches.links.get().data).toBeNull();
    expect(layoutStoreFor(1).get()).toEqual(layout);
  });

  it('retains the session and data when logout fails', async () => {
    await signedIn();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 500 })));
    expect(await signOut()).toBe(false);
    expect(getSession()).toEqual({ kind: 'signedIn', account });
    expect(accountStore.get()).toEqual(account);
    expect(caches.links.get().data).toEqual(links);
  });

  it('clears data after a resource receives 401 without caching that old failure', async () => {
    await signedIn();
    stopWatching = watchSession();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
    expect(await refreshLinks()).toBe(false);
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
    expect(accountStore.get()).toBeNull();
    expect(caches.links.get()).toEqual({ data: null, fetchedAt: null, error: null });
    expect(localStorage.getItem(caches.links.key)).toBeNull();
  });

  it('checks storage changes from other tabs and removes its listeners on cleanup', async () => {
    await signedIn();
    const events = new EventTarget();
    vi.stubGlobal('addEventListener', events.addEventListener.bind(events));
    vi.stubGlobal('removeEventListener', events.removeEventListener.bind(events));
    stopWatching = watchSession();
    const fetchMock = vi.fn(async () => new Response(null, { status: 401 }));
    vi.stubGlobal('fetch', fetchMock);
    events.dispatchEvent(Object.assign(new Event('storage'), { key: 'dashboard:settings' }));
    expect(fetchMock).not.toHaveBeenCalled();
    events.dispatchEvent(Object.assign(new Event('storage'), { key: accountStore.key }));
    await checkSession();
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
    expect(fetchMock).toHaveBeenCalledOnce();
    stopWatching();
    stopWatching = undefined;
    fetchMock.mockClear();
    events.dispatchEvent(Object.assign(new Event('storage'), { key: null }));
    expect(fetchMock).not.toHaveBeenCalled();
    await signedIn();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
    await refreshLinks();
    expect(getSession()).toEqual({ kind: 'signedIn', account });
  });

  it('does not restore a session from a check that started before logout', async () => {
    await signedIn();
    const response = Promise.withResolvers<Response>();
    vi.stubGlobal('fetch', vi.fn(() => response.promise));
    const check = checkSession();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })));
    expect(await signOut()).toBe(true);
    response.resolve(Response.json(account));
    await check;
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
    expect(accountStore.get()).toBeNull();
  });

  it('does not turn a signed-out session offline when an older check fails', async () => {
    await signedIn();
    const response = Promise.withResolvers<Response>();
    vi.stubGlobal('fetch', vi.fn(() => response.promise));
    const check = checkSession();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })));
    await signOut();
    const error = new Error('timeout');
    error.name = 'TimeoutError';
    response.reject(error);
    await check;
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
  });

  it('does not restore a session from a check that started before a resource 401', async () => {
    await signedIn();
    stopWatching = watchSession();
    const response = Promise.withResolvers<Response>();
    vi.stubGlobal('fetch', vi.fn(() => response.promise));
    const check = checkSession();
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 401 })));
    await refreshLinks();
    response.resolve(Response.json(account));
    await check;
    expect(getSession()).toEqual({ kind: 'signedOut', message: null });
    expect(accountStore.get()).toBeNull();
  });
});

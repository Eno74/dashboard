import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import { caches, refreshCache, settings, STORAGE_ERROR, updateSettings } from './cache.ts';
import type { Link } from './model.ts';

const link: Link = { title: 'eclass', url: 'https://eclass.seoultech.ac.kr/' };

describe('refreshCache', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
    vi.useFakeTimers({ toFake: ['Date'] });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('replaces the data and clears the previous error on success', async () => {
    caches.links.set({ data: [], fetchedAt: 1, error: { message: 'offline', at: 2 } });
    vi.setSystemTime(1000);

    expect(await refreshCache(caches.links, async () => [link])).toBe(true);

    expect(caches.links.get()).toEqual({ data: [link], fetchedAt: 1000, error: null });
  });

  it('keeps the last data and records the error on failure', async () => {
    vi.setSystemTime(1000);
    await refreshCache(caches.links, async () => [link]);
    vi.setSystemTime(2000);

    expect(await refreshCache(caches.links, () => Promise.reject(new Error('offline')))).toBe(false);

    expect(caches.links.get()).toEqual({ data: [link], fetchedAt: 1000, error: { message: 'offline', at: 2000 } });
  });

  it('survives a reload: the last successful data is read back from localStorage', async () => {
    vi.setSystemTime(1000);
    await refreshCache(caches.links, async () => [link]);
    await refreshCache(caches.links, () => Promise.reject(new Error('server down')));

    // The page reads the same localStorage again after a reload.
    const raw = localStorage.getItem(caches.links.key);
    expect(JSON.parse(raw ?? 'null')).toMatchObject({ data: [link], fetchedAt: 1000, error: { message: 'server down' } });
    expect(caches.links.get().data).toEqual([link]);
  });

  it('records the error when nothing was cached yet', async () => {
    vi.setSystemTime(3000);

    await refreshCache(caches.weather, () => Promise.reject('timeout'));

    expect(caches.weather.get()).toEqual({ data: null, fetchedAt: null, error: { message: 'timeout', at: 3000 } });
  });

  it('keeps a null result (no document) as a successful refresh', async () => {
    vi.setSystemTime(4000);

    expect(await refreshCache(caches.layout, async () => null)).toBe(true);

    expect(caches.layout.get()).toEqual({ data: null, fetchedAt: 4000, error: null });
  });

  it('runs overlapping refreshes of one item in call order', async () => {
    const older: Link = { title: 'old', url: 'https://old.example/' };
    const olderResponse = Promise.withResolvers<Link[]>();

    const first = refreshCache(caches.links, () => olderResponse.promise);
    const second = refreshCache(caches.links, async () => [link]);
    olderResponse.resolve([older]);
    await Promise.all([first, second]);

    expect(caches.links.get().data).toEqual([link]);
  });

  it('reports a refresh that localStorage could not keep, and still shows the data', async () => {
    vi.stubGlobal('localStorage', memoryStorage({ rejectWrites: true }));
    vi.setSystemTime(5000);

    expect(await refreshCache(caches.links, async () => [link])).toBe(false);

    const cached = caches.links.get();
    expect(cached.data).toEqual([link]);
    expect(cached.error?.message).toBe(STORAGE_ERROR);
  });
});

describe('settings', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });


  it('persists a location and supports clearing it', () => {
    const seoul = { name: '서울', latitude: 37.57, longitude: 126.98 };
    expect(updateSettings({ weatherLocation: seoul })).toBe(true);
    expect(settings.get()).toEqual({ weatherLocation: seoul, calendarViews: {} });
    expect(updateSettings({ weatherLocation: null })).toBe(true);
    expect(settings.get()).toEqual({ weatherLocation: null, calendarViews: {} });
  });

  it('falls back to defaults for an unusable stored value', () => {
    localStorage.setItem(settings.key, JSON.stringify({ weatherLocation: 'x', calendarViews: { a: 'month', b: 'x' } }));

    expect(settings.get()).toEqual({ weatherLocation: null, calendarViews: { a: 'month' } });
  });

  it('reports false when the browser refuses to store the change', () => {
    vi.stubGlobal('localStorage', memoryStorage({ rejectWrites: true }));

    const place = { name: '서울', latitude: 37.57, longitude: 126.98 };
    expect(updateSettings({ weatherLocation: place })).toBe(false);
    expect(settings.get().weatherLocation).toEqual(place);
  });
});

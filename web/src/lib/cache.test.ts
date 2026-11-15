import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import {
  adoptLegacyLayout,
  caches,
  getMealsCache,
  getTimetableCache,
  layoutStore,
  refreshCache,
  settings,
  STORAGE_ERROR,
  updateSettings,
} from './cache.ts';
import type { Dorm, Link } from './model.ts';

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

  it('isolates timetable data, timestamps, and failures by semester', async () => {
    const first = getTimetableCache('2027-1');
    const second = getTimetableCache('2027-2');
    expect(getTimetableCache('2027-1')).toBe(first);
    await refreshCache(first, async () => ({ semester: '2027-1', entries: [] }));
    const good = first.get();
    await refreshCache(second, () => Promise.reject(new Error('offline')));
    expect(first.get()).toEqual(good);
    expect(second.get()).toMatchObject({ data: null, fetchedAt: null, error: { message: 'offline' } });
    await refreshCache(second, async () => ({ semester: '2027-2', entries: [] }));
    await refreshCache(first, () => Promise.reject(new Error('first failed')));
    expect(first.get()).toMatchObject({ data: good.data, fetchedAt: good.fetchedAt, error: { message: 'first failed' } });
    expect(second.get()).toMatchObject({ data: { semester: '2027-2' }, error: null });
  });

  it('isolates dormitory data and errors', async () => {
    const kb = getMealsCache('kb');
    const surim = getMealsCache('surim');
    await refreshCache(kb, async () => ({ dorm: 'kb' as const, week: '2027-01-04', days: [] }));
    await refreshCache(surim, () => Promise.reject(new Error('offline')));
    expect(kb.get()).toMatchObject({ data: { dorm: 'kb' }, error: null });
    expect(surim.get()).toMatchObject({ data: null, error: { message: 'offline' } });
  });

  it('rejects invalid keys instead of creating an unrelated cache', () => {
    expect(() => getTimetableCache('2026-3')).toThrow('학기 형식이 올바르지 않습니다.');
    expect(() => getMealsCache('other' as Dorm)).toThrow('생활관 구분이 올바르지 않습니다.');
  });

  it('rejects a stored value belonging to another key', () => {
    const item = getTimetableCache('2028-1');
    localStorage.setItem(item.key, JSON.stringify({ data: { semester: '2028-2', entries: [] }, fetchedAt: 1, error: null }));
    expect(item.get().data).toBeNull();
    const meal = getMealsCache('sunglim');
    localStorage.setItem(meal.key, JSON.stringify({ data: { dorm: 'kb', week: '', days: [] }, fetchedAt: 1, error: null }));
    expect(meal.get().data).toBeNull();
  });

  it('moves a legacy timetable only to its matching key', () => {
    const cached = { data: { semester: '2029-1', entries: [] }, fetchedAt: 10, error: null };
    localStorage.setItem('dashboard:cache:timetable', JSON.stringify(cached));
    expect(getTimetableCache('2029-2').get().data).toBeNull();
    expect(localStorage.getItem('dashboard:cache:timetable')).not.toBeNull();
    expect(getTimetableCache('2029-1').get()).toEqual(cached);
    expect(localStorage.getItem('dashboard:cache:timetable')).toBeNull();
  });

  it('moves the legacy menu only to its dormitory key', () => {
    const cached = { data: { dorm: 'sunglim', week: '', days: [] }, fetchedAt: 10, error: null };
    localStorage.setItem('dashboard:cache:meals', JSON.stringify(cached));
    expect(getMealsCache('kb').get().data).toBeNull();
    expect(localStorage.getItem('dashboard:cache:meals')).not.toBeNull();
    expect(getMealsCache('sunglim').get()).toEqual(cached);
    expect(localStorage.getItem('dashboard:cache:meals')).toBeNull();
  });

  it('keeps the legacy cache backup until a failed keyed write is later persisted', async () => {
    const storage = localStorage;
    const cached = { data: { semester: '2030-1', entries: [] }, fetchedAt: 10, error: null };
    storage.setItem('dashboard:cache:timetable', JSON.stringify(cached));
    vi.stubGlobal('localStorage', { ...storage, setItem: () => { throw new Error('quota'); } });
    expect(getTimetableCache('2030-1').get()).toEqual(cached);
    getTimetableCache('2030-1');
    expect(storage.getItem('dashboard:cache:timetable')).toBe(JSON.stringify(cached));
    expect(storage.getItem('dashboard:cache:timetable:2030-1')).toBeNull();
    vi.stubGlobal('localStorage', storage);
    await refreshCache(getTimetableCache('2030-1'), async () => cached.data);
    getTimetableCache('2030-1');
    expect(storage.getItem('dashboard:cache:timetable')).toBeNull();
    expect(JSON.parse(storage.getItem('dashboard:cache:timetable:2030-1') ?? 'null').data).toEqual(cached.data);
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

  it('starts a device layout from the old cached server layout once, then drops the old copy', () => {
    const layout = { version: 1, widgets: [{ id: 'w1', type: 'links', config: {} }], layouts: { lg: [] } };
    localStorage.setItem('dashboard:cache:layout', JSON.stringify({ data: layout, fetchedAt: 1, error: null }));

    adoptLegacyLayout();

    expect(layoutStore.get()).toEqual(layout);
    expect(localStorage.getItem('dashboard:cache:layout')).toBeNull();
  });

  it('keeps an existing device layout over the old cached server layout', () => {
    const own = { version: 1 as const, widgets: [], layouts: {} };
    layoutStore.set(own);
    localStorage.setItem(
      'dashboard:cache:layout',
      JSON.stringify({ data: { version: 1, widgets: [{ id: 'x', type: 'memo', config: {} }], layouts: {} } }),
    );

    adoptLegacyLayout();

    expect(layoutStore.get()).toEqual(own);
    expect(localStorage.getItem('dashboard:cache:layout')).toBeNull();
  });

  it('keeps a valid legacy layout when persistence fails, even on a repeated attempt', () => {
    const storage = localStorage;
    const layout = { version: 1 as const, widgets: [], layouts: {} };
    const backup = JSON.stringify({ data: layout, fetchedAt: 1, error: null });
    storage.setItem('dashboard:cache:layout', backup);
    vi.stubGlobal('localStorage', { ...storage, setItem: () => { throw new Error('quota'); } });
    adoptLegacyLayout();
    adoptLegacyLayout();
    expect(layoutStore.get()).toEqual(layout);
    expect(storage.getItem('dashboard:cache:layout')).toBe(backup);
    expect(storage.getItem(layoutStore.key)).toBeNull();
    vi.stubGlobal('localStorage', storage);
    adoptLegacyLayout();
    expect(storage.getItem('dashboard:cache:layout')).toBeNull();
    expect(JSON.parse(storage.getItem(layoutStore.key) ?? 'null')).toEqual(layout);
  });

  it('does not throw or discard the layout backup when storage reads or removal fail', () => {
    const storage = localStorage;
    const layout = { version: 1 as const, widgets: [], layouts: {} };
    const backup = JSON.stringify({ data: layout, fetchedAt: 1, error: null });
    storage.setItem('dashboard:cache:layout', backup);
    vi.stubGlobal('localStorage', { ...storage, getItem: () => { throw new Error('denied'); } });
    expect(() => adoptLegacyLayout()).not.toThrow();
    expect(storage.getItem('dashboard:cache:layout')).toBe(backup);
    vi.stubGlobal('localStorage', { ...storage, removeItem: () => { throw new Error('denied'); } });
    expect(() => adoptLegacyLayout()).not.toThrow();
    expect(storage.getItem('dashboard:cache:layout')).toBe(backup);
    expect(JSON.parse(storage.getItem(layoutStore.key) ?? 'null')).toEqual(layout);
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
    expect(settings.get()).toEqual({ weatherLocation: seoul });
    expect(updateSettings({ weatherLocation: null })).toBe(true);
    expect(settings.get()).toEqual({ weatherLocation: null });
  });

  it('falls back to defaults for an unusable stored value', () => {
    localStorage.setItem(settings.key, JSON.stringify({ weatherLocation: 'x', calendarViews: { a: 'month', b: 'x' } }));

    expect(settings.get()).toEqual({ weatherLocation: null });
  });

  it('reports false when the browser refuses to store the change', () => {
    vi.stubGlobal('localStorage', memoryStorage({ rejectWrites: true }));

    const place = { name: '서울', latitude: 37.57, longitude: 126.98 };
    expect(updateSettings({ weatherLocation: place })).toBe(false);
    expect(settings.get().weatherLocation).toEqual(place);
  });
});

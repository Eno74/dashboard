import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import {
  adoptDeviceLayout,
  adoptLegacyLayout,
  caches,
  clearAccountCaches,
  DEFAULT_HACKATHON_FILTER,
  getMailCache,
  getMealsCache,
  getTimetableCache,
  deviceLayoutStore,
  layoutStoreFor,
  refreshCache,
  settings,
  STORAGE_ERROR,
  updateSettings,
} from './cache.ts';
import type { Dorm, Link } from './model.ts';
import type { HackathonFilter } from '../hackathons/model.ts';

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

    expect(deviceLayoutStore.get()).toEqual(layout);
    expect(localStorage.getItem('dashboard:cache:layout')).toBeNull();
  });

  it('keeps an existing device layout over the old cached server layout', () => {
    const own = { version: 1 as const, widgets: [], layouts: {} };
    deviceLayoutStore.set(own);
    localStorage.setItem(
      'dashboard:cache:layout',
      JSON.stringify({ data: { version: 1, widgets: [{ id: 'x', type: 'memo', config: {} }], layouts: {} } }),
    );

    adoptLegacyLayout();

    expect(deviceLayoutStore.get()).toEqual(own);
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
    expect(deviceLayoutStore.get()).toEqual(layout);
    expect(storage.getItem('dashboard:cache:layout')).toBe(backup);
    expect(storage.getItem(deviceLayoutStore.key)).toBeNull();
    vi.stubGlobal('localStorage', storage);
    adoptLegacyLayout();
    expect(storage.getItem('dashboard:cache:layout')).toBeNull();
    expect(JSON.parse(storage.getItem(deviceLayoutStore.key) ?? 'null')).toEqual(layout);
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
    expect(JSON.parse(storage.getItem(deviceLayoutStore.key) ?? 'null')).toEqual(layout);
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

describe('account cache boundaries', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
    clearAccountCaches();
    deviceLayoutStore.set(null);
    layoutStoreFor(7).set(null);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('starts account timetable settings unfetched', () => {
    expect(caches.timetableSettings.key).toBe('dashboard:cache:timetableSettings');
    expect(caches.timetableSettings.get()).toEqual({ data: null, fetchedAt: null, error: null });
  });

  it('clears all account keys, including unopened semesters, and not unrelated data', () => {
    caches.links.set({ data: [link], fetchedAt: 1, error: null });
    caches.timetableSettings.set({ data: { semester: '2026-1', eclassCourses: {} }, fetchedAt: 1, error: null });
    const accountKeys = [
      'dashboard:cache:memo', 'dashboard:cache:todos', 'dashboard:cache:calendar',
      'dashboard:cache:timetable', 'dashboard:cache:timetable:2031-1', 'dashboard:cache:contestMarks',
      'dashboard:cache:mail:4f1c2a9e-0000-4000-8000-000000000001',
    ];
    const preservedKeys = [
      'dashboard:cache:weather', 'dashboard:cache:meals:kb', 'dashboard:cache:hackathons', 'dashboard:settings', 'dashboard:layout:8', 'dashboard:contests:seenAt',
      'dashboard:mailAccounts:8',
    ];
    for (const key of [...accountKeys, ...preservedKeys]) localStorage.setItem(key, 'saved');
    const listener = vi.fn();
    const stop = caches.links.subscribe(listener);
    clearAccountCaches();
    stop();
    expect(caches.links.get()).toEqual({ data: null, fetchedAt: null, error: null });
    expect(caches.timetableSettings.get()).toEqual({ data: null, fetchedAt: null, error: null });
    expect(listener).toHaveBeenCalledOnce();
    for (const key of [...accountKeys, caches.links.key, caches.timetableSettings.key]) expect(localStorage.getItem(key)).toBeNull();
    for (const key of preservedKeys) expect(localStorage.getItem(key)).toBe('saved');
  });

  it('hides old in-memory and persisted values when removal fails', () => {
    caches.links.set({ data: [link], fetchedAt: 1, error: null });
    vi.spyOn(localStorage, 'removeItem').mockImplementation(() => { throw new Error('denied'); });
    clearAccountCaches();
    expect(caches.links.get().data).toBeNull();
    expect(localStorage.getItem(caches.links.key)).not.toBeNull();
  });

  it('resets memory-only stores when storage cannot be accessed', () => {
    vi.stubGlobal('localStorage', memoryStorage({ rejectWrites: true }));
    caches.links.set({ data: [link], fetchedAt: 1, error: null });
    vi.stubGlobal('localStorage', undefined);
    clearAccountCaches();
    expect(caches.links.get().data).toBeNull();
  });

  it.each([false, true])('discards an old account refresh after clearing (failure: %s)', async (failure) => {
    const response = Promise.withResolvers<Link[]>();
    const started = Promise.withResolvers<void>();
    const refresh = refreshCache(caches.links, () => {
      started.resolve();
      return response.promise;
    });
    await started.promise;
    clearAccountCaches();
    if (failure) response.reject(new Error('old account failure'));
    else response.resolve([link]);
    expect(await refresh).toBe(false);
    expect(caches.links.get()).toEqual({ data: null, fetchedAt: null, error: null });
    expect(localStorage.getItem(caches.links.key)).toBeNull();
  });

  it('skips queued old requests but allows new account requests', async () => {
    const pending = Promise.withResolvers<Link[]>();
    const started = Promise.withResolvers<void>();
    const first = refreshCache(caches.links, () => {
      started.resolve();
      return pending.promise;
    });
    await started.promise;
    const oldFetch = vi.fn(async () => [link]);
    const queued = refreshCache(caches.links, oldFetch);
    clearAccountCaches();
    const current = refreshCache(caches.links, async () => []);
    pending.resolve([link]);
    expect(await first).toBe(false);
    expect(await queued).toBe(false);
    expect(oldFetch).not.toHaveBeenCalled();
    expect(await current).toBe(true);
    expect(caches.links.get().data).toEqual([]);
  });

  it('does not invalidate a pending public cache refresh', async () => {
    const item = getMealsCache('kb');
    const pending = Promise.withResolvers<null>();
    const refresh = refreshCache(item, () => pending.promise);
    clearAccountCaches();
    pending.resolve(null);
    expect(await refresh).toBe(true);
    expect(item.get().error).toBeNull();
  });

  it('adopts the device layout for only the first account', () => {
    const layout = { version: 1 as const, widgets: [{ id: 'links', type: 'links', config: {} }], layouts: {} };
    deviceLayoutStore.set(layout);
    adoptDeviceLayout(7);
    expect(layoutStoreFor(7).get()).toEqual(layout);
    expect(layoutStoreFor(7)).toBe(layoutStoreFor(7));
    expect(deviceLayoutStore.get()).toBeNull();
    expect(localStorage.getItem(deviceLayoutStore.key)).toBeNull();
    adoptDeviceLayout(8);
    expect(layoutStoreFor(8).get()).toBeNull();
  });

  it('keeps an existing account layout and removes the device copy', () => {
    const own = { version: 1 as const, widgets: [], layouts: {} };
    layoutStoreFor(7).set(own);
    deviceLayoutStore.set({ ...own, widgets: [{ id: 'memo', type: 'memo', config: {} }] });
    adoptDeviceLayout(7);
    expect(layoutStoreFor(7).get()).toEqual(own);
    expect(localStorage.getItem(deviceLayoutStore.key)).toBeNull();
  });

  it('retains the device backup across repeated refused writes, then retries', () => {
    const layout = { version: 1 as const, widgets: [], layouts: {} };
    deviceLayoutStore.set(layout);
    const storage = localStorage;
    vi.stubGlobal('localStorage', { ...storage, setItem: memoryStorage({ rejectWrites: true }).setItem });
    adoptDeviceLayout(7);
    adoptDeviceLayout(7);
    expect(storage.getItem(deviceLayoutStore.key)).toBe(JSON.stringify(layout));
    expect(storage.getItem(layoutStoreFor(7).key)).toBe('null');
    vi.stubGlobal('localStorage', storage);
    adoptDeviceLayout(7);
    expect(storage.getItem(layoutStoreFor(7).key)).toBe(JSON.stringify(layout));
    expect(storage.getItem(deviceLayoutStore.key)).toBeNull();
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
    expect(settings.get()).toEqual({ weatherLocation: seoul, hackathonFilter: DEFAULT_HACKATHON_FILTER });
    expect(updateSettings({ weatherLocation: null })).toBe(true);
    expect(settings.get()).toEqual({ weatherLocation: null, hackathonFilter: DEFAULT_HACKATHON_FILTER });
  });

  it('falls back to defaults for an unusable stored value', () => {
    localStorage.setItem(settings.key, JSON.stringify({ weatherLocation: 'x', calendarViews: { a: 'month', b: 'x' } }));

    expect(settings.get()).toEqual({ weatherLocation: null, hackathonFilter: DEFAULT_HACKATHON_FILTER });
  });

  it('defaults the hackathon filter to every source, online and the capital area', () => {
    expect(settings.get().hackathonFilter).toEqual({
      hiddenSources: [], hiddenFields: [], hiddenTargets: [], online: true, places: ['KR:서울', 'KR:경기', 'KR:인천'], freeOnly: false, showEvents: false,
    });
  });

  it('falls back to the default hackathon filter when its shape is wrong', () => {
    for (const hackathonFilter of ['x', null, { hiddenSources: 'devpost', online: true, places: [], freeOnly: false },
      { sources: 'devpost', online: true, places: [], freeOnly: false },
      { online: true, places: [], freeOnly: false },
      { hiddenSources: [], online: 'yes', places: [], freeOnly: false }, { hiddenSources: [], online: true, places: {}, freeOnly: false },
      { hiddenSources: [], online: true, regions: {}, freeOnly: false }, { hiddenSources: [], online: true, freeOnly: false },
      { hiddenSources: [], online: true, places: [] }]) {
      localStorage.setItem(settings.key, JSON.stringify({ weatherLocation: null, hackathonFilter }));
      expect(settings.get().hackathonFilter).toEqual(DEFAULT_HACKATHON_FILTER);
    }
  });

  it('drops unknown hidden sources and malformed or repeated places', () => {
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null,
      hackathonFilter: {
        hiddenSources: ['mlh', 'meetup', 'mlh', 3, 'devpost'], online: false,
        places: ['KR:부산', 'US', 'US:California', '', 'kr', 'KR:', 'KOR', '서울', 7, null, 'KR:부산'], freeOnly: true,
      },
    }));
    expect(settings.get().hackathonFilter).toEqual({ hiddenSources: ['mlh', 'devpost'], hiddenFields: [], hiddenTargets: [], online: false, places: ['KR:부산', 'US', 'US:California'], freeOnly: true, showEvents: false });
  });

  it('drops unknown and repeated hidden fields', () => {
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null,
      hackathonFilter: { hiddenSources: [], hiddenFields: ['design', 'sports', 'design', 3, 'it', 'event'], online: true, places: [], freeOnly: false },
    }));
    // Events are decided by showEvents, never hidden as a field; an older filter does not show them.
    expect(settings.get().hackathonFilter.hiddenFields).toEqual(['design', 'it']);
    expect(settings.get().hackathonFilter.showEvents).toBe(false);
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null, hackathonFilter: { hiddenSources: [], hiddenFields: 'it', online: true, places: [], freeOnly: false },
    }));
    expect(settings.get().hackathonFilter.hiddenFields).toEqual([]);
  });

  it('drops unknown and repeated hidden targets, and defaults a missing set to none', () => {
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null,
      hackathonFilter: { hiddenSources: [], hiddenTargets: ['adult', 'kid', 'adult', 1, 'teen'], online: true, places: [], freeOnly: false },
    }));
    expect(settings.get().hackathonFilter.hiddenTargets).toEqual(['adult', 'teen']);
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null, hackathonFilter: { hiddenSources: [], hiddenTargets: 'teen', online: true, places: [], freeOnly: false },
    }));
    expect(settings.get().hackathonFilter.hiddenTargets).toEqual([]);
  });

  it('migrates old Korean region names and drops other names', () => {
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null,
      hackathonFilter: { hiddenSources: [], online: true, regions: ['부산', '서울', 'India', '', 7, '부산', '서울시'], freeOnly: false },
    }));
    expect(settings.get().hackathonFilter).toEqual({ hiddenSources: [], hiddenFields: [], hiddenTargets: [], online: true, places: ['KR:부산', 'KR:서울'], freeOnly: false, showEvents: false });
  });

  it('prefers places over old regions when both are stored', () => {
    localStorage.setItem(settings.key, JSON.stringify({
      weatherLocation: null, hackathonFilter: { hiddenSources: [], online: true, places: ['US'], regions: ['부산'], freeOnly: false },
    }));
    expect(settings.get().hackathonFilter.places).toEqual(['US']);
  });

  it('migrates an old sources pick to hidden sources', () => {
    for (const [sources, hiddenSources] of [
      [['devpost'], ['devevent']], [[], ['devevent', 'devpost']], [['devevent', 'devpost'], []],
    ]) {
      localStorage.setItem(settings.key, JSON.stringify({
        weatherLocation: null, hackathonFilter: { sources, online: true, regions: [], freeOnly: false },
      }));
      expect(settings.get().hackathonFilter).toEqual({ hiddenSources, hiddenFields: [], hiddenTargets: [], online: true, places: [], freeOnly: false, showEvents: false });
    }
  });

  it('keeps an all-hidden source and empty place pick', () => {
    const hackathonFilter: HackathonFilter = {
      hiddenSources: ['devevent', 'devpost', 'devfolio', 'unstop', 'mlh', 'contestkorea', 'linkareer', 'thinkgood', 'allcon', 'wevity'],
      hiddenFields: ['hackathon', 'it', 'science', 'idea', 'design', 'etc'], hiddenTargets: ['teen', 'university', 'adult'], online: true, places: [], freeOnly: false, showEvents: true,
    };
    expect(updateSettings({ hackathonFilter })).toBe(true);
    expect(settings.get().hackathonFilter).toEqual(hackathonFilter);
    expect(JSON.parse(localStorage.getItem(settings.key) ?? '{}').hackathonFilter).toEqual(hackathonFilter);
  });

  it('reports false when the browser refuses to store the change', () => {
    vi.stubGlobal('localStorage', memoryStorage({ rejectWrites: true }));

    const place = { name: '서울', latitude: 37.57, longitude: 126.98 };
    expect(updateSettings({ weatherLocation: place })).toBe(false);
    expect(settings.get().weatherLocation).toEqual(place);
  });
});

describe('hackathons cache', () => {
  beforeEach(() => vi.stubGlobal('localStorage', memoryStorage()));
  afterEach(() => vi.unstubAllGlobals());

  const hackathon = {
    id: 'devevent:https://example.org/contest', source: 'devevent', title: '해커톤', url: 'https://example.org/contest', host: '',
    online: false, free: true, tags: [], prize: '', periodKind: 'apply', fields: ['hackathon'], start: null, end: '2026-11-22',
    targets: ['university'], others: [{ id: 'linkareer:1', source: 'linkareer', url: 'https://linkareer.com/activity/1' }], addedAt: 0, previousEnd: null,
  };

  it('keeps a stored listing in the current shape', () => {
    const data = { items: [{ ...hackathon, places: [{ country: 'KR', region: '서울', label: '서울 강남구' }] }], failed: [] };
    localStorage.setItem(caches.hackathons.key, JSON.stringify({ data, fetchedAt: 1, error: null }));
    expect(caches.hackathons.get()).toEqual({ data, fetchedAt: 1, error: null });
  });

  it('treats a stored listing of an older item shape as uncollected', () => {
    const gangnam = [{ country: 'KR', region: '서울', label: '서울 강남구' }];
    for (const items of [[{ ...hackathon, locations: ['서울 강남구'] }], [{ ...hackathon, places: [{ country: 'Korea', region: '', label: '' }] }],
      [{ ...hackathon, places: gangnam, fields: undefined }], [{ ...hackathon, places: gangnam, fields: [] }],
      [{ ...hackathon, places: gangnam, fields: ['sports'] }],
      [{ ...hackathon, places: gangnam, targets: undefined, others: undefined, addedAt: undefined, previousEnd: undefined }],
      [{ ...hackathon, places: gangnam, targets: ['kid'] }], [{ ...hackathon, places: gangnam, others: [{ id: 'x', source: 'meetup', url: 'https://x' }] }]]) {
      localStorage.setItem(caches.hackathons.key, JSON.stringify({ data: { items, failed: [] }, fetchedAt: 1, error: null }));
      expect(caches.hackathons.get()).toEqual({ data: null, fetchedAt: null, error: null });
    }
  });
});

describe('contest marks cache', () => {
  beforeEach(() => vi.stubGlobal('localStorage', memoryStorage()));
  afterEach(() => vi.unstubAllGlobals());

  it('keeps marks with their contest and drops a list stored before marks kept it', () => {
    const data = [{ id: 'devpost:1', status: 'applied', updatedAt: 5, title: '해커톤', url: 'https://devpost.com/1', end: null }];
    localStorage.setItem(caches.contestMarks.key, JSON.stringify({ data, fetchedAt: 1, error: null }));
    expect(caches.contestMarks.get().data).toEqual(data);
    localStorage.setItem(caches.contestMarks.key, JSON.stringify({ data: [{ id: 'devpost:1', status: 'applied', updatedAt: 5 }], fetchedAt: 1, error: null }));
    expect(caches.contestMarks.get()).toEqual({ data: null, fetchedAt: null, error: null });
  });
});

describe('stocks indices cache', () => {
  beforeEach(() => vi.stubGlobal('localStorage', memoryStorage()));
  afterEach(() => vi.unstubAllGlobals());

  const kospi = { code: 'KOSPI', name: '코스피', value: 2600, change: 10, changeRate: 0.4, at: null, error: null };

  it('keeps stored indices with sparkline history and drops the shape from before it', () => {
    const data = [{ ...kospi, history: [{ date: '2026-11-19', close: 2590 }, { date: '2026-11-20', close: 2600 }] }];
    localStorage.setItem(caches.stocksIndices.key, JSON.stringify({ data, fetchedAt: 1, error: null }));
    expect(caches.stocksIndices.get()).toEqual({ data, fetchedAt: 1, error: null });

    localStorage.setItem(caches.stocksIndices.key, JSON.stringify({ data: [kospi], fetchedAt: 2, error: null }));
    expect(caches.stocksIndices.get()).toEqual({ data: null, fetchedAt: null, error: null });
  });
});

describe('stocks ledger caches', () => {
  beforeEach(() => vi.stubGlobal('localStorage', memoryStorage()));
  afterEach(() => vi.unstubAllGlobals());

  const manual = { id: 'manual:1', broker: 'manual', name: '미래에셋증권', holdings: [] };
  const trade = {
    id: 'manual:1', accountId: 'manual:1', broker: 'manual', date: '2026-11-01', symbol: '005930', name: '삼성전자',
    side: 'buy', quantity: 1, price: 100, amount: 100, fee: 0, currency: 'KRW',
  };

  it('drops stored broker accounts and fills from before account linking was withdrawn', () => {
    const toss = { ...manual, id: 'toss:1', broker: 'toss', name: '토스증권 ··8901', error: null };
    localStorage.setItem(caches.stocksPortfolio.key, JSON.stringify({
      data: { brokers: { toss: true, kis: false }, usdKrw: 1400, accounts: [toss, manual] }, fetchedAt: 1, error: null,
    }));
    expect(caches.stocksPortfolio.get().data).toBeNull();
    localStorage.setItem(caches.stocksTrades.key, JSON.stringify({
      data: { trades: [{ ...trade, id: 'toss:o1', accountId: 'toss:1', broker: 'toss' }, trade], failed: [] }, fetchedAt: 1, error: null,
    }));
    expect(caches.stocksTrades.get().data).toBeNull();

    const portfolio = { usdKrw: 1400, accounts: [manual] };
    localStorage.setItem(caches.stocksPortfolio.key, JSON.stringify({ data: portfolio, fetchedAt: 2, error: null }));
    expect(caches.stocksPortfolio.get()).toEqual({ data: portfolio, fetchedAt: 2, error: null });
    localStorage.setItem(caches.stocksTrades.key, JSON.stringify({ data: { trades: [trade] }, fetchedAt: 2, error: null }));
    expect(caches.stocksTrades.get().data).toEqual({ trades: [trade] });
  });
});

describe('mail cache', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  const current = {
    id: '1', from: 'Sender', fromAddress: 'sender@example.com', subject: 'hi', preview: 'Hello there',
    date: '2026-11-20T00:00:00Z', unread: true, url: 'https://mail.google.com/x',
  };

  it('keeps a stored inbox in the current shape', () => {
    const item = getMailCache('4f1c2a9e-0000-4000-8000-0000000000a1');
    const stored = { data: { unread: 1, messages: [current] }, fetchedAt: 1, error: null };
    localStorage.setItem(item.key, JSON.stringify(stored));
    expect(item.get()).toEqual(stored);
  });

  it('reads an inbox cached before the sender address and preview as empty fields', () => {
    const item = getMailCache('4f1c2a9e-0000-4000-8000-0000000000a2');
    const { fromAddress: _address, preview: _preview, ...old } = current;
    const error = { message: 'offline', at: 2 };
    localStorage.setItem(item.key, JSON.stringify({ data: { unread: 1, messages: [old] }, fetchedAt: 1, error }));
    expect(item.get()).toEqual({ data: { unread: 1, messages: [{ ...current, fromAddress: '', preview: '' }] }, fetchedAt: 1, error });
  });

  it('treats a stored inbox of another shape as uncollected', () => {
    const item = getMailCache('4f1c2a9e-0000-4000-8000-0000000000a3');
    for (const message of [{ ...current, preview: 3 }, { ...current, fromAddress: null }, { ...current, subject: undefined }, 'mail']) {
      localStorage.setItem(item.key, JSON.stringify({ data: { unread: 1, messages: [message] }, fetchedAt: 1, error: null }));
      expect(item.get()).toEqual({ data: null, fetchedAt: null, error: null });
    }
  });
});

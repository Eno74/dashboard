import { isRecord } from './guards.ts';
import type {
  CalendarEvent,
  CalendarView,
  DashboardLayout,
  DormMenu,
  GeoLocation,
  Link,
  MemoSection,
  Settings,
  Timetable,
  Weather,
} from './model.ts';
import { defineStore, type Store } from './store.ts';

export interface CacheError {
  message: string;
  /** Epoch milliseconds. */
  at: number;
}

/**
 * Cached copy of one data source. A failed refresh keeps the last good data,
 * so a widget can still show it with its age next to the error.
 */
export interface Cached<T> {
  data: T | null;
  /** Epoch milliseconds of the refresh that produced data. */
  fetchedAt: number | null;
  error: CacheError | null;
}

export type CacheItem<T> = Store<Cached<T>>;

const EMPTY: Cached<never> = { data: null, fetchedAt: null, error: null };

function parseCached<T>(raw: unknown): Cached<T> | undefined {
  if (!isRecord(raw) || !('data' in raw)) return undefined;
  const { fetchedAt, error } = raw;
  if (fetchedAt !== null && typeof fetchedAt !== 'number') return undefined;
  if (error !== null && !(isRecord(error) && typeof error.message === 'string' && typeof error.at === 'number')) {
    return undefined;
  }
  return raw as unknown as Cached<T>;
}

function defineCache<T>(name: string): CacheItem<T> {
  return defineStore<Cached<T>>(`dashboard:cache:${name}`, EMPTY, parseCached);
}

export const caches = {
  links: defineCache<Link[]>('links'),
  memo: defineCache<MemoSection[]>('memo'),
  layout: defineCache<DashboardLayout>('layout'),
  timetable: defineCache<Timetable>('timetable'),
  weather: defineCache<Weather>('weather'),
  calendar: defineCache<CalendarEvent[]>('calendar'),
  meals: defineCache<DormMenu>('meals'),
};

// ---- settings ----

const DEFAULT_SETTINGS: Settings = { weatherLocation: null, calendarViews: {} };

function parseLocation(value: unknown): GeoLocation | null {
  if (!isRecord(value)) return null;
  const { name, latitude, longitude } = value;
  if (typeof name !== 'string' || typeof latitude !== 'number' || typeof longitude !== 'number') return null;
  return { name, latitude, longitude };
}

function parseCalendarViews(value: unknown): Record<string, CalendarView> {
  if (!isRecord(value)) return {};
  const views: Record<string, CalendarView> = {};
  for (const [id, view] of Object.entries(value)) {
    if (view === 'month' || view === 'agenda') views[id] = view;
  }
  return views;
}

function parseSettings(raw: unknown): Settings | undefined {
  if (!isRecord(raw)) return undefined;
  return { weatherLocation: parseLocation(raw.weatherLocation), calendarViews: parseCalendarViews(raw.calendarViews) };
}

/** Per-browser settings. Not synced to the server. */
export const settings = defineStore<Settings>('dashboard:settings', DEFAULT_SETTINGS, parseSettings);

/** Changes some settings and returns false when the browser did not keep them. */
export function updateSettings(change: Partial<Settings>): boolean {
  return settings.set({ ...settings.get(), ...change });
}

// ---- refreshing ----

/** Shown when a refreshed value could not be written to localStorage. */
export const STORAGE_ERROR = '브라우저 저장소에 자료를 저장하지 못했습니다. 이 탭에서만 유지됩니다.';

// Refreshes of one key run one at a time in call order, so a slow, older
// response can never overwrite newer data. The next fetch starts only after
// the previous one finished, which also means a refresh requested after a save
// always reads what the save wrote.
const queues = new Map<string, Promise<unknown>>();

/**
 * Stores the result of fetchData in item and resolves true when the item then
 * holds no error. fetchData may resolve null for "no document" (a successful
 * refresh without data). When fetchData rejects, the previous data and
 * fetchedAt stay and only the error is recorded, and the returned promise still
 * resolves, so one broken source cannot stop the others from refreshing.
 * Calls for the same item run one after another.
 */
export function refreshCache<T>(item: CacheItem<T>, fetchData: () => Promise<T | null>): Promise<boolean> {
  const run = (queues.get(item.key) ?? Promise.resolve()).then(() => store(item, fetchData));
  queues.set(item.key, run);
  return run;
}

async function store<T>(item: CacheItem<T>, fetchData: () => Promise<T | null>): Promise<boolean> {
  let data: T | null;
  try {
    data = await fetchData();
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    item.set({ ...item.get(), error: { message, at: Date.now() } });
    return false;
  }
  const fresh: Cached<T> = { data, fetchedAt: Date.now(), error: null };
  if (item.set(fresh)) return true;
  item.set({ ...fresh, error: { message: STORAGE_ERROR, at: Date.now() } });
  return false;
}

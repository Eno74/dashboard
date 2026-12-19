import { isDorm, isLinkStatusList, isSemester } from './api.ts';
import {
  isContestField,
  isContestMarkList,
  isContestTarget,
  isHackathonList,
  isHackathonSource,
  isHarnessStatus,
} from '../hackathons/api.ts';
import { isMailBox } from '../mail/api.ts';
import { isCustomApiData, isCustomApiList } from '../customapi/api.ts';
import { isStocksLink, isStocksSummary } from '../stockslink/api.ts';
import { isServerStatus } from '../serverstatus/api.ts';
import { isGithubRepoReportList } from '../github/api.ts';
import { isTheme } from '../theme/api.ts';
import type { Theme } from '../theme/model.ts';
import { KOREAN_REGIONS } from '../hackathons/hackathons.ts';
import { isRecord } from './guards.ts';
import type {
  CalendarEvent,
  CryptoTicker,
  DashboardLayout,
  Dorm,
  DormMenu,
  EconomyIndicator,
  GeoLocation,
  Link,
  LinkStatus,
  MemoSection,
  Settings,
  StoredDashboard,
  Timetable,
  TimetableSettings,
  Todo,
  Weather,
} from './model.ts';
import type {
  ContestField,
  ContestMark,
  ContestTarget,
  HackathonFilter,
  HackathonList,
  HackathonSource,
  HarnessStatus,
} from '../hackathons/model.ts';
import type { MailBox } from '../mail/model.ts';
import type { CustomApi, CustomApiData } from '../customapi/model.ts';
import type { StocksLink, StocksSummary } from '../stockslink/model.ts';
import type { ServerStatus } from '../serverstatus/model.ts';
import type { GithubRepoReport } from '../github/model.ts';
import { defineStore, removeStoredValues, type Store } from './store.ts';
import { isDashboardLayout } from './layout.ts';
import { isDashboardPages } from './pages.ts';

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

/** `isData` rejects stored data of an outdated shape; the cache then starts uncollected. */
function parseCached<T>(raw: unknown, isData?: (data: unknown) => data is T): Cached<T> | undefined {
  if (!isRecord(raw) || !('data' in raw)) return undefined;
  const { data, fetchedAt, error } = raw;
  if (fetchedAt !== null && typeof fetchedAt !== 'number') return undefined;
  if (error !== null && !(isRecord(error) && typeof error.message === 'string' && typeof error.at === 'number')) {
    return undefined;
  }
  if (data !== null && isData !== undefined && !isData(data)) return undefined;
  return raw as unknown as Cached<T>;
}

function defineCache<T>(name: string, isData?: (data: unknown) => data is T): CacheItem<T> {
  return defineStore<Cached<T>>(`dashboard:cache:${name}`, EMPTY, (raw) => parseCached(raw, isData));
}

export const caches = {
  links: defineCache<Link[]>('links'),
  /** The server's latest check of the account's monitored links; malformed stored shapes are dropped. */
  linkStatus: defineCache<LinkStatus[]>('linkStatus', isLinkStatusList),
  memo: defineCache<MemoSection[]>('memo'),
  weather: defineCache<Weather>('weather'),
  calendar: defineCache<CalendarEvent[]>('calendar'),
  todos: defineCache<Todo[]>('todos'),
  timetableSettings: defineCache<TimetableSettings>('timetableSettings'),
  /** Where the stocks service lives (server setting, not account data); a stored shape without a URL is dropped. */
  stocksLink: defineCache<StocksLink>('stocksLink', isStocksLink),
  /** The stocks service's summary for the stocks owner's summary card; malformed stored shapes are dropped. */
  stocksSummary: defineCache<StocksSummary>('stocksSummary', isStocksSummary),
  /** Tickers of every market shown by any crypto widget; each widget picks its own. */
  crypto: defineCache<CryptoTicker[]>('crypto'),
  economy: defineCache<EconomyIndicator[]>('economy'),
  /** Summaries of every repository any GitHub widget on screen shows; each widget picks its own. Malformed stored shapes are dropped. */
  githubRepos: defineCache<GithubRepoReport[]>('githubRepos', isGithubRepoReportList),
  /** Public listing from all sources; shown through `settings.hackathonFilter`. Older stored shapes are dropped. */
  hackathons: defineCache<HackathonList>('hackathons', isHackathonList),
  /** This account's interested / applied / hidden marks on contests; a list stored before marks kept their contest is dropped. */
  contestMarks: defineCache<ContestMark[]>('contestMarks', isContestMarkList),
  /** The contest harness snapshot as the server last pulled it; owner controls differ by account, so it is cleared with the account's caches. */
  contestHarness: defineCache<HarnessStatus>('contestHarness', isHarnessStatus),
  /** The status owner's view of the server's machine; cleared with the account's caches. Malformed stored shapes are dropped. */
  serverStatus: defineCache<ServerStatus>('serverStatus', isServerStatus),
  /** The account's custom API widget sources (header values masked); malformed stored shapes are dropped. */
  customApis: defineCache<CustomApi[]>('customApis', isCustomApiList),
  /** The account's colour theme; null data is no saved theme (the default shows). Applied before the first paint. */
  theme: defineCache<Theme>('theme', isTheme),
};

/** When this device last opened the contests page; null before the first visit. */
export const contestsSeenAt = defineStore<number | null>('dashboard:contests:seenAt', null, (raw) =>
  typeof raw === 'number' && Number.isFinite(raw) ? raw : undefined);

const timetableCaches = new Map<string, CacheItem<Timetable>>();
const mealsCaches = new Map<Dorm, CacheItem<DormMenu>>();
const mailCaches = new Map<string, CacheItem<MailBox>>();
const MAIL_CACHE_PREFIX = 'dashboard:cache:mail:';
const customApiCaches = new Map<number, CacheItem<CustomApiData>>();
const CUSTOM_API_CACHE_PREFIX = 'dashboard:cache:customApi:';

// The stocks* names other than stocksSummary belong to the stocks pages that moved to the stocks service
// (and the holdings, trade records and rules withdrawn before); values stored before then are still
// cleared with the account's caches.
function isAccountCacheKey(key: string): boolean {
  return /^dashboard:cache:(links|linkStatus|memo|todos|calendar|timetable|timetableSettings|stocksWatchlist|stocksQuotes|stocksIndices|stocksPortfolio|stocksTrades|stocksAccounts|stocksEvents|stocksWeather|stocksGrades|stocksRules|stocksSummary|contestMarks|contestHarness|serverStatus|customApis|theme)$/.test(key) ||
    key.startsWith('dashboard:cache:timetable:') || key.startsWith(MAIL_CACHE_PREFIX) || key.startsWith(CUSTOM_API_CACHE_PREFIX);
}

let generation = 0;

export function clearAccountCaches(): void {
  generation += 1;
  removeStoredValues(isAccountCacheKey);
}

/** Moves only a matching legacy value, retaining the backup if storage refuses the write. */
function adoptLegacyCache<T>(item: CacheItem<T>, legacyKey: string, matches: (data: unknown) => boolean): void {
  try {
    const storage = globalThis.localStorage;
    const raw = storage?.getItem(legacyKey);
    if (raw == null) return;
    const cached = parseCached<T>(JSON.parse(raw));
    if (cached === undefined || !matches(cached.data)) return;
    // Probe reads too: a denied read must not be mistaken for an empty cache.
    const persisted = storage.getItem(item.key);
    const current = item.get();
    if (current.data === null) {
      if (!item.set(cached)) return;
    } else if (persisted !== JSON.stringify(current)) {
      // A prior failed migration already lives in memory. Do not notify subscribers
      // again during render, or discard its backup before a later refresh persists it.
      return;
    }
    storage.removeItem(legacyKey);
  } catch {
    // An inaccessible or unreadable backup is left intact.
  }
}

export function getTimetableCache(semester: string): CacheItem<Timetable> {
  if (!isSemester(semester)) throw new Error('학기 형식이 올바르지 않습니다.');
  let item = timetableCaches.get(semester);
  if (item === undefined) {
    item = defineStore<Cached<Timetable>>(`dashboard:cache:timetable:${semester}`, EMPTY, (raw) => {
      const cached = parseCached<Timetable>(raw);
      return cached?.data === null || (isRecord(cached?.data) && cached.data.semester === semester &&
        Array.isArray(cached.data.entries)) ? cached : undefined;
    });
    timetableCaches.set(semester, item);
  }
  adoptLegacyCache(item, 'dashboard:cache:timetable', (data) =>
    isRecord(data) && data.semester === semester && Array.isArray(data.entries));
  return item;
}

export function getMealsCache(dorm: Dorm): CacheItem<DormMenu> {
  if (!isDorm(dorm)) throw new Error('생활관 구분이 올바르지 않습니다.');
  let item = mealsCaches.get(dorm);
  if (item === undefined) {
    item = defineStore<Cached<DormMenu>>(`dashboard:cache:meals:${dorm}`, EMPTY, (raw) => {
      const cached = parseCached<DormMenu>(raw);
      return cached?.data === null || (isRecord(cached?.data) && cached.data.dorm === dorm &&
        typeof cached.data.week === 'string' && Array.isArray(cached.data.days)) ? cached : undefined;
    });
    mealsCaches.set(dorm, item);
  }
  adoptLegacyCache(item, 'dashboard:cache:meals', (data) =>
    isRecord(data) && data.dorm === dorm && typeof data.week === 'string' && Array.isArray(data.days));
  return item;
}

/** Upgrade only absent fields on the freshly deserialized JSON; reject malformed values as usual. */
function parseMailCache(raw: unknown): Cached<MailBox> | undefined {
  if (isRecord(raw) && isRecord(raw.data) && Array.isArray(raw.data.messages)) {
    for (const message of raw.data.messages) {
      if (!isRecord(message)) continue;
      if (!('fromAddress' in message)) message.fromAddress = '';
      if (!('preview' in message)) message.preview = '';
    }
  }
  return parseCached(raw, isMailBox);
}

/** Inbox summary of one mail account (MailAccount.id); an account cache, cleared on account switch. */
export function getMailCache(mailAccountId: string): CacheItem<MailBox> {
  let item = mailCaches.get(mailAccountId);
  if (item === undefined) {
    item = defineStore<Cached<MailBox>>(`${MAIL_CACHE_PREFIX}${mailAccountId}`, EMPTY, parseMailCache);
    mailCaches.set(mailAccountId, item);
  }
  return item;
}

/** The last answer of one custom API source (CustomApi.id); an account cache. */
export function getCustomApiDataCache(id: number): CacheItem<CustomApiData> {
  let item = customApiCaches.get(id);
  if (item === undefined) {
    item = defineCache<CustomApiData>(`customApi:${id}`, isCustomApiData);
    customApiCaches.set(id, item);
  }
  return item;
}

/** Drops the cached answer of a deleted custom API source. */
export function removeCustomApiDataCache(id: number): void {
  const key = `${CUSTOM_API_CACHE_PREFIX}${id}`;
  removeStoredValues((candidate) => candidate === key);
}

/** Drops the cached summary of a removed mail account. */
export function removeMailCache(mailAccountId: string): void {
  const key = `${MAIL_CACHE_PREFIX}${mailAccountId}`;
  removeStoredValues((candidate) => candidate === key);
}

// ---- layout ----

/** The pre-account device layout, kept only until its first account migration. */
export const deviceLayoutStore = defineStore<DashboardLayout | null>('dashboard:layout', null, (raw) =>
  isDashboardLayout(raw) ? raw : undefined,
);

const accountLayouts = new Map<number, Store<StoredDashboard | null>>();

/** The account's dashboard on this device: its pages, or a single-grid layout saved before pages (read as the first page). */
export function layoutStoreFor(accountId: number): Store<StoredDashboard | null> {
  let item = accountLayouts.get(accountId);
  if (item === undefined) {
    item = defineStore<StoredDashboard | null>(`dashboard:layout:${accountId}`, null, (raw) =>
      isDashboardLayout(raw) || isDashboardPages(raw) ? raw : undefined);
    accountLayouts.set(accountId, item);
  }
  return item;
}

/** The first account on this device adopts its old layout without replacing an existing one. */
export function adoptDeviceLayout(accountId: number): void {
  try {
    const storage = globalThis.localStorage;
    storage?.getItem(deviceLayoutStore.key);
    const legacy = deviceLayoutStore.get();
    if (legacy === null || storage === undefined) return;
    const item = layoutStoreFor(accountId);
    const persisted = storage.getItem(item.key);
    const current = item.get();
    // Retry an earlier memory-only write before discarding the original.
    if ((current === null || persisted !== JSON.stringify(current)) && !item.set(current ?? legacy)) return;
    removeStoredValues((key) => key === deviceLayoutStore.key);
  } catch {
    // Preserve the original while storage is inaccessible.
  }
}

/** Key of the copy of the old server-side layout that browsers cached before layouts became per device. */
const LEGACY_LAYOUT_CACHE_KEY = 'dashboard:cache:layout';

/**
 * One-time move: a browser without its own layout starts from the server layout
 * it had cached, so the arrangement survives the switch. The old cache entry is
 * removed only after the device layout has been persisted successfully.
 */
export function adoptLegacyLayout(): void {
  try {
    const storage = globalThis.localStorage;
    const raw = storage?.getItem(LEGACY_LAYOUT_CACHE_KEY);
    if (raw == null) return;
    storage.getItem(deviceLayoutStore.key);
    let layout = deviceLayoutStore.get();
    if (layout === null) {
      const cached: unknown = JSON.parse(raw);
      const data = isRecord(cached) ? cached.data : null;
      if (!isDashboardLayout(data)) return;
      layout = data;
    }
    if (!deviceLayoutStore.set(layout)) return;
    storage.removeItem(LEGACY_LAYOUT_CACHE_KEY);
  } catch {
    // Keep the backup when reads, parsing, or removal are unavailable.
  }
}

// ---- settings ----

export const DEFAULT_HACKATHON_FILTER: HackathonFilter = {
  hiddenSources: [],
  hiddenFields: [],
  hiddenTargets: [],
  online: true,
  places: ['KR:서울', 'KR:경기', 'KR:인천'],
  freeOnly: false,
  showEvents: false,
};

const DEFAULT_SETTINGS: Settings = {
  weatherLocation: null,
  hackathonFilter: DEFAULT_HACKATHON_FILTER,
  statusBar: true,
  linksOnlyPages: [],
};

/** Where the weather is for while no location is set. */
export const DEFAULT_WEATHER_LOCATION: GeoLocation = { name: '서울', latitude: 37.57, longitude: 126.98 };

function parseLocation(value: unknown): GeoLocation | null {
  if (!isRecord(value)) return null;
  const { name, latitude, longitude } = value;
  if (typeof name !== 'string' || typeof latitude !== 'number' || typeof longitude !== 'number') return null;
  return { name, latitude, longitude };
}

const LEGACY_HACKATHON_SOURCES: readonly HackathonSource[] = ['devevent', 'devpost'];

/**
 * A missing or malformed filter falls back to the default; unknown sources and malformed places are dropped.
 * Unknown or repeated hidden fields and targets are dropped, and a filter stored before fields existed hides none.
 * `event` is never a hidden field; a filter stored before events existed does not show them.
 * An old `sources` pick (only Dev-Event and Devpost existed) becomes the hidden set of those two, and old
 * `regions` (Korean 시/도 names) become `KR:<name>` when `places` is absent; other names are dropped.
 */
function parseHackathonFilter(value: unknown): HackathonFilter {
  if (!isRecord(value)) return DEFAULT_HACKATHON_FILTER;
  const { hiddenSources, hiddenFields, hiddenTargets, sources, online, places, regions, freeOnly, showEvents } = value;
  if (typeof online !== 'boolean' || typeof freeOnly !== 'boolean') return DEFAULT_HACKATHON_FILTER;
  let picked: string[];
  if (Array.isArray(places)) {
    picked = places.filter((p): p is string => typeof p === 'string' && /^[A-Z]{2}(:.+)?$/.test(p));
  } else if (places === undefined && Array.isArray(regions)) {
    picked = regions.filter((r): r is string => typeof r === 'string' && (KOREAN_REGIONS as readonly string[]).includes(r))
      .map((r) => `KR:${r}`);
  } else return DEFAULT_HACKATHON_FILTER;
  let hidden: HackathonSource[];
  if (Array.isArray(hiddenSources)) hidden = [...new Set(hiddenSources.filter(isHackathonSource))];
  else if (hiddenSources === undefined && Array.isArray(sources)) hidden = LEGACY_HACKATHON_SOURCES.filter((s) => !sources.includes(s));
  else return DEFAULT_HACKATHON_FILTER;
  return {
    hiddenSources: hidden,
    hiddenFields: Array.isArray(hiddenFields)
      ? [...new Set<ContestField>(hiddenFields.filter((f): f is ContestField => isContestField(f) && f !== 'event'))] : [],
    hiddenTargets: Array.isArray(hiddenTargets) ? [...new Set<ContestTarget>(hiddenTargets.filter(isContestTarget))] : [],
    online,
    places: [...new Set(picked)],
    freeOnly,
    showEvents: showEvents === true,
  };
}

function parseSettings(raw: unknown): Settings | undefined {
  if (!isRecord(raw)) return undefined;
  return {
    weatherLocation: parseLocation(raw.weatherLocation),
    hackathonFilter: parseHackathonFilter(raw.hackathonFilter),
    // Settings stored before the bar existed show it.
    statusBar: raw.statusBar !== false,
    linksOnlyPages: Array.isArray(raw.linksOnlyPages)
      ? [...new Set(raw.linksOnlyPages.filter((id): id is string => typeof id === 'string' && id !== ''))]
      : [],
  };
}

/** Per-browser settings. Not synced to the server. */
export const settings = defineStore<Settings>('dashboard:settings', DEFAULT_SETTINGS, parseSettings);

/**
 * Moves old per-widget calendar preferences into the device layout. Persist the
 * layout first; a refused write leaves the old settings intact for the next run.
 */
export function adoptLegacyCalendarViews(): void {
  try {
    const storage = globalThis.localStorage;
    const raw: unknown = JSON.parse(storage?.getItem(settings.key) ?? 'null');
    if (!isRecord(raw) || !Object.hasOwn(raw, 'calendarViews')) return;
    storage?.getItem(deviceLayoutStore.key);
    const layout = deviceLayoutStore.get();
    if (layout !== null && isRecord(raw.calendarViews)) {
      const views = raw.calendarViews;
      const widgets = layout.widgets.map((widget) => {
        if (widget.type !== 'calendar-month' ||
          widget.config.view === 'month' || widget.config.view === 'agenda') return widget;
        const view = Object.hasOwn(views, widget.id) ? views[widget.id] : undefined;
        return view === 'month' || view === 'agenda'
          ? { ...widget, config: { ...widget.config, view } }
          : widget;
      });
      // Retry the write even when an earlier failed attempt already changed memory.
      if (!deviceLayoutStore.set({ ...layout, widgets })) return;
    }
    const next = parseSettings(raw);
    if (next !== undefined) settings.set(next);
  } catch {
    // A failed read, parse, or migration must not discard the previous preferences.
  }
}

/** Changes some settings and returns false when the browser did not keep them. */
export function updateSettings(change: Partial<Settings>): boolean {
  adoptLegacyCalendarViews();
  const next = { ...settings.get(), ...change };
  let persisted: string | null;
  try {
    persisted = globalThis.localStorage?.getItem(settings.key) ?? null;
  } catch {
    return false;
  }
  let raw: unknown;
  try {
    raw = JSON.parse(persisted ?? 'null');
  } catch {
    raw = null;
  }
  if (isRecord(raw) && Object.hasOwn(raw, 'calendarViews')) {
    // Weather can still be changed while a layout migration is pending.
    return settings.set({ ...next, ...{ calendarViews: raw.calendarViews } });
  }
  return settings.set(next);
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
  const startedGeneration = generation;
  const run = (queues.get(item.key) ?? Promise.resolve()).then(() => store(item, fetchData, startedGeneration));
  queues.set(item.key, run);
  return run;
}

async function store<T>(item: CacheItem<T>, fetchData: () => Promise<T | null>, startedGeneration: number): Promise<boolean> {
  const stale = () => isAccountCacheKey(item.key) && startedGeneration !== generation;
  if (stale()) return false;
  let data: T | null;
  try {
    data = await fetchData();
  } catch (err) {
    if (stale()) return false;
    const message = err instanceof Error ? err.message : String(err);
    item.set({ ...item.get(), error: { message, at: Date.now() } });
    return false;
  }
  if (stale()) return false;
  const fresh: Cached<T> = { data, fetchedAt: Date.now(), error: null };
  if (item.set(fresh)) return true;
  item.set({ ...fresh, error: { message: STORAGE_ERROR, at: Date.now() } });
  return false;
}

// Data model shared by the dashboard screens. Spec: docs/data-model.md.
// The stocks link, contests and mail features keep their own types in their folder's model.ts.
// Timestamps are RFC 3339 strings unless noted.

import type { HackathonFilter } from '../hackathons/model.ts';

// ---- ser8 server resources ----

/** The account of this device's tailnet login (GET /api/auth/me). `id` is the server's account id, `email` the login. */
export interface Account {
  id: number;
  email: string;
}

/** One saved link. The list order is the display order. */
export interface Link {
  title: string;
  url: string;
  /** Shown as a shortcut on the start screen; the dashboard links widget lists every link. */
  home: boolean;
  /**
   * Custom icon as a PNG, JPEG, GIF, WebP, ICO or BMP `data:` URL; '' uses the site's favicon.
   * Missing only in lists cached before custom icons: saved without it, the link keeps
   * the server's icon for its URL.
   */
  icon?: string;
  /**
   * The server checks the URL for the links widget's status dot. Missing only in lists cached
   * before the flag: saved without it, the server turns checking on.
   */
  monitor: boolean;
}

/** Why a checked link gave no answer. */
export type LinkStatusError = 'timeout' | 'dns' | 'refused' | 'tls' | 'network';

/** The server's latest check of one monitored link URL (GET /api/links/status). */
export interface LinkStatus {
  url: string;
  /** Answered below 400, or 401, 403 or 429 (alive behind a login or a rate limit). */
  up: boolean;
  /** HTTP status; 0 when there was no answer. */
  code: number;
  /** Set when `code` is 0. */
  error: LinkStatusError | '';
  /** Milliseconds to the response headers (or to the failure). */
  ms: number;
  /** Epoch milliseconds. */
  checkedAt: number;
}

export interface MemoSection {
  id: number;
  name: string;
  body: string;
  /** 0-based display order. */
  position: number;
  updatedAt: string;
}

/** One to-do item. The server lists them in id (creation) order. */
export interface Todo {
  id: number;
  title: string;
  done: boolean;
}

/** ISO weekday: 1 = Monday … 7 = Sunday. */
export type Weekday = 1 | 2 | 3 | 4 | 5 | 6 | 7;

export interface TimetableEntry {
  course: string;
  day: Weekday;
  /** 'HH:MM' */
  start: string;
  /** 'HH:MM' */
  end: string;
  room: string;
  professor: string;
  /** FOR-S course code (SUBJ_CD, 6 digits) of the imported confirmation; '' when unknown. */
  subjectCode: string;
  /** FOR-S section number (LECT_NUMB, 5 digits); '' when unknown. With subjectCode it gives the eclass id. */
  section: string;
}

export interface Timetable {
  /** '{year}-{term}', term is 1, 2, summer or winter, e.g. '2026-2'. */
  semester: string;
  entries: TimetableEntry[];
}

/**
 * The account's timetable view (GET/PUT /api/timetable-settings), shared by every device of the
 * account. `semester` is the shown semester (null: none chosen yet); `eclassCourses` maps
 * semester → course name → eclass course id (e.g. 'A2026310900411002').
 */
export interface TimetableSettings {
  semester: string | null;
  eclassCourses: Record<string, Record<string, string>>;
}

/** Widgets of one dashboard grid and their positions. */
export interface PageGrid {
  widgets: WidgetInstance[];
  /** Breakpoint name (lg, md, sm, ...) → grid positions, in react-grid-layout form. */
  layouts: Record<string, GridItem[]>;
}

/** Single-grid dashboard document stored before pages; read as one page named FIRST_PAGE_NAME. */
export interface DashboardLayout extends PageGrid {
  version: 1;
}

/** One dashboard page (tab) with its own widgets and grid. */
export interface DashboardPage extends PageGrid {
  /** Unique in the document; a page made from a version 1 layout is 'main'. */
  id: string;
  /** Tab label, trimmed, 1 to PAGE_NAME_MAX characters. */
  name: string;
}

/** Dashboard pages of one account on this device. */
export interface DashboardPages {
  version: 2;
  /** At least one page, in tab order. Widget ids are unique across pages. */
  pages: DashboardPage[];
  /** Id of the page shown last on this device; an unknown id shows the first page. */
  active: string;
}

/** What the browser keeps under dashboard:layout:<accountId>: the old single grid or the pages. */
export type StoredDashboard = DashboardLayout | DashboardPages;

export interface WidgetInstance {
  id: string;
  /** Widget registry key. */
  type: string;
  config: Record<string, unknown>;
}

export interface GridItem {
  /** WidgetInstance.id */
  i: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

// ---- this browser only ----

/** Per-browser settings kept in localStorage. Not synced to the server. */
export interface Settings {
  weatherLocation: GeoLocation | null;
  /** Which hackathons the widget and the hackathons page show. */
  hackathonFilter: HackathonFilter;
  /** Whether the dashboard shows its top status bar (clock, weather, server). */
  statusBar: boolean;
  /** Ids of the dashboard pages shown as links only (links, eclass rooms) instead of widgets (dashboard/viewMode.ts). */
  linksOnlyPages: string[];
}

/** 'month': titles in a full-height month grid. 'agenda': two-week strip over the list by day. */
export type CalendarView = 'month' | 'agenda';

export interface GeoLocation {
  name: string;
  latitude: number;
  longitude: number;
}

/** Open-Meteo forecast: °C, km/h, WMO weather codes. */
export interface Weather {
  location: string;
  current: CurrentWeather;
  daily: DailyForecast[];
}

export interface CurrentWeather {
  time: string;
  temperature: number;
  weatherCode: number;
  windSpeed: number;
}

export interface DailyForecast {
  /** 'YYYY-MM-DD' */
  date: string;
  weatherCode: number;
  min: number;
  max: number;
  /** Percent. */
  precipitationProbability: number;
}

/** One occurrence of a Google Calendar event (recurring events are expanded by the server). */
export interface CalendarEvent {
  /** Google event id; unique per occurrence. */
  id: string;
  title: string;
  /** RFC 3339 date-time, or 'YYYY-MM-DD' when allDay. */
  start: string;
  /** Same format as start; exclusive end date when allDay. */
  end: string;
  allDay: boolean;
  location?: string;
}

/** Body of POST /api/calendar/events and PATCH /api/calendar/events/{id}; '' location clears it. */
export interface CalendarEventInput {
  title: string;
  start: string;
  end: string;
  allDay: boolean;
  location: string;
}

/** Dormitory restaurant of SeoulTech housing (foodtype on housing.seoultech.ac.kr). */
export type Dorm = 'kb' | 'sunglim' | 'surim';

/** One week of a dormitory menu, scraped by the server from the housing site. */
export interface DormMenu {
  dorm: Dorm;
  /** Heading as the site shows it, e.g. '2026년 11월 2주'. */
  week: string;
  /** Monday to Sunday in order; a meal the site leaves empty is []. */
  days: DormMenuDay[];
}

export interface DormMenuDay {
  /** 'YYYY-MM-DD' */
  date: string;
  breakfast: string[];
  lunch: string[];
  dinner: string[];
}

/** Latest Upbit trade of one market against the previous 00:00 KST close. `changeRate` is a percentage. */
export interface CryptoTicker {
  /** Upbit market code, quote currency first: `KRW-BTC`. */
  market: string;
  price: number;
  previousClose: number;
  change: number;
  changeRate: number;
  /** Traded value of the last 24 hours in the quote currency. */
  tradeValue24h: number;
  /** RFC 3339 time of the trade. */
  at: string;
}

/** One row of the Bank of Korea ECOS key statistics list. */
export interface EconomyIndicator {
  category: string;
  name: string;
  /** null when ECOS has no number for the latest period. */
  value: number | null;
  unit: string;
  /** ECOS period as given: YYYY, YYYYQn, YYYYMM or YYYYMMDD. */
  period: string;
}

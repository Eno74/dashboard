// Requests to the server that served this page (same origin, /api/...). Errors
// carry only a fixed description and the HTTP status; the response body is
// never read into an error or a log.
import { isRecord } from './guards.ts';
import type {
  CalendarEvent,
  DashboardLayout,
  Dorm,
  DormMenu,
  DormMenuDay,
  GridItem,
  Link,
  MemoSection,
  TimetableEntry,
  WidgetInstance,
} from './model.ts';

const TIMEOUT_MS = 10_000;

/** A non-2xx answer from the server. The message is fixed text; the body is never kept. */
export class ServerError extends Error {
  readonly status: number;

  constructor(status: number) {
    super(`서버가 오류를 반환했습니다. (HTTP ${status})`);
    this.name = 'ServerError';
    this.status = status;
  }
}

const RETRY_DELAY_MS = 300;

function send(path: string, init: RequestInit): Promise<Response> {
  return fetch(path, { ...init, signal: AbortSignal.timeout(TIMEOUT_MS), credentials: 'same-origin' });
}

async function request(path: string, init: RequestInit): Promise<Response> {
  let response: Response;
  try {
    try {
      response = await send(path, init);
    } catch (err) {
      // Firefox sometimes drops the first reads right after the start screen
      // hands over to the dashboard. A read is safe to repeat once; a timeout
      // is not retried and a write is never repeated.
      const read = init.method === undefined || init.method === 'GET';
      if (!read || (err instanceof Error && err.name === 'TimeoutError')) throw err;
      const delay = Promise.withResolvers<void>();
      setTimeout(delay.resolve, RETRY_DELAY_MS);
      await delay.promise;
      response = await send(path, init);
    }
  } catch (err) {
    // The kind tells apart a timeout (TimeoutError), a cancelled request (AbortError) and a network failure (TypeError).
    throw new Error(`서버에 연결할 수 없습니다. (${err instanceof Error ? err.name : 'unknown'})`);
  }
  if (!response.ok) throw new ServerError(response.status);
  return response;
}

async function readJson(response: Response): Promise<unknown> {
  try {
    return await response.json();
  } catch {
    throw new Error('서버 응답을 해석할 수 없습니다.');
  }
}

const BAD_SHAPE = '서버 응답의 형식이 올바르지 않습니다.';

const JSON_HEADERS = { Accept: 'application/json' };
const JSON_BODY_HEADERS = { Accept: 'application/json', 'Content-Type': 'application/json' };

// ---- links ----

function isLink(value: unknown): value is Link {
  if (!isRecord(value)) return false;
  return typeof value.title === 'string' && typeof value.url === 'string';
}

/** GET /api/links */
export async function getLinks(): Promise<Link[]> {
  const body = await readJson(await request('/api/links', { headers: JSON_HEADERS }));
  if (!Array.isArray(body) || !body.every(isLink)) throw new Error(BAD_SHAPE);
  return body.map(({ title, url }) => ({ title, url }));
}

/** PUT /api/links replaces the whole list in array order. Resolves only on a 204 success. */
export async function putLinks(links: Link[]): Promise<void> {
  await request('/api/links', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(links),
  });
}

// ---- memo ----

function isMemoSection(value: unknown): value is MemoSection {
  if (!isRecord(value)) return false;
  return (
    typeof value.id === 'number' &&
    typeof value.name === 'string' &&
    typeof value.body === 'string' &&
    typeof value.position === 'number' &&
    typeof value.updatedAt === 'string'
  );
}

function toMemoSection(value: MemoSection): MemoSection {
  const { id, name, body, position, updatedAt } = value;
  return { id, name, body, position, updatedAt };
}

/** GET /api/memo/sections, in position order. */
export async function getMemoSections(): Promise<MemoSection[]> {
  const body = await readJson(await request('/api/memo/sections', { headers: JSON_HEADERS }));
  if (!Array.isArray(body) || !body.every(isMemoSection)) throw new Error(BAD_SHAPE);
  return body.map(toMemoSection);
}

async function readMemoSection(response: Response): Promise<MemoSection> {
  const body = await readJson(response);
  if (!isMemoSection(body)) throw new Error(BAD_SHAPE);
  return toMemoSection(body);
}

/** POST /api/memo/sections appends an empty section. */
export async function createMemoSection(name: string): Promise<MemoSection> {
  return readMemoSection(
    await request('/api/memo/sections', {
      method: 'POST',
      headers: JSON_BODY_HEADERS,
      body: JSON.stringify({ name }),
    }),
  );
}

/** PATCH /api/memo/sections/{id}. Only the given fields change; position is the 0-based target index. */
export async function updateMemoSection(
  id: number,
  change: { name?: string; body?: string; position?: number },
): Promise<MemoSection> {
  return readMemoSection(
    await request(`/api/memo/sections/${encodeURIComponent(String(id))}`, {
      method: 'PATCH',
      headers: JSON_BODY_HEADERS,
      body: JSON.stringify(change),
    }),
  );
}

/** DELETE /api/memo/sections/{id}. Resolves only on a 204 success. */
export async function deleteMemoSection(id: number): Promise<void> {
  await request(`/api/memo/sections/${encodeURIComponent(String(id))}`, { method: 'DELETE' });
}

// ---- layout ----

function isNonNegativeInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

function isGridItem(value: unknown): value is GridItem {
  if (!isRecord(value)) return false;
  return (
    typeof value.i === 'string' &&
    isNonNegativeInt(value.x) &&
    isNonNegativeInt(value.y) &&
    isNonNegativeInt(value.w) &&
    value.w > 0 &&
    isNonNegativeInt(value.h) &&
    value.h > 0
  );
}

function isWidgetInstance(value: unknown): value is WidgetInstance {
  if (!isRecord(value)) return false;
  return typeof value.id === 'string' && typeof value.type === 'string' && isRecord(value.config);
}

function isDashboardLayout(value: unknown): value is DashboardLayout {
  if (!isRecord(value) || value.version !== 1) return false;
  const { widgets, layouts } = value;
  if (!Array.isArray(widgets) || !widgets.every(isWidgetInstance)) return false;
  if (!isRecord(layouts)) return false;
  return Object.values(layouts).every((items) => Array.isArray(items) && items.every(isGridItem));
}

/** GET /api/layout. Resolves null when the server has no saved layout yet (404). */
export async function getLayout(): Promise<DashboardLayout | null> {
  let response: Response;
  try {
    response = await request('/api/layout', { headers: JSON_HEADERS });
  } catch (err) {
    if (err instanceof ServerError && err.status === 404) return null;
    throw err;
  }
  const body = await readJson(response);
  if (!isDashboardLayout(body)) throw new Error(BAD_SHAPE);
  return body;
}

/** PUT /api/layout replaces the whole document. Resolves only on a 204 success. */
export async function putLayout(layout: DashboardLayout): Promise<void> {
  await request('/api/layout', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(layout),
  });
}

// ---- timetable ----

/** '{year}-{1|2|summer|winter}', e.g. '2026-2'. */
export function isSemester(value: string): boolean {
  return /^\d{4}-(1|2|summer|winter)$/.test(value);
}

function isTimetableEntry(value: unknown): value is TimetableEntry {
  if (!isRecord(value)) return false;
  return (
    typeof value.course === 'string' &&
    typeof value.day === 'number' &&
    Number.isInteger(value.day) &&
    value.day >= 1 &&
    value.day <= 7 &&
    typeof value.start === 'string' &&
    typeof value.end === 'string' &&
    typeof value.room === 'string' &&
    typeof value.professor === 'string'
  );
}

/** GET /api/timetable/{semester}. A semester nothing was saved for is an empty array. */
export async function getTimetable(semester: string): Promise<TimetableEntry[]> {
  if (!isSemester(semester)) throw new Error('학기 형식이 올바르지 않습니다.');
  const body = await readJson(
    await request(`/api/timetable/${encodeURIComponent(semester)}`, { headers: JSON_HEADERS }),
  );
  if (!Array.isArray(body) || !body.every(isTimetableEntry)) throw new Error(BAD_SHAPE);
  return body.map(({ course, day, start, end, room, professor }) => ({ course, day, start, end, room, professor }));
}

/** Replaces only the selected semester; other semesters are preserved. */
export async function putTimetable(semester: string, entries: readonly TimetableEntry[]): Promise<void> {
  if (!isSemester(semester)) throw new Error('학기 형식이 올바르지 않습니다.');
  await request(`/api/timetable/${encodeURIComponent(semester)}`, {
    method: 'PUT',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify(entries),
  });
}

// ---- calendar ----

function isCalendarEvent(value: unknown): value is CalendarEvent {
  if (!isRecord(value)) return false;
  return (
    typeof value.id === 'string' &&
    typeof value.title === 'string' &&
    typeof value.start === 'string' &&
    typeof value.end === 'string' &&
    typeof value.allDay === 'boolean' &&
    (value.location === undefined || typeof value.location === 'string')
  );
}

/** GET /api/calendar/events, sorted by start. Answers 503 while the server has no Google credentials. */
export async function getCalendarEvents(days = 14): Promise<CalendarEvent[]> {
  const body = await readJson(
    await request(`/api/calendar/events?days=${encodeURIComponent(String(days))}`, { headers: JSON_HEADERS }),
  );
  if (!Array.isArray(body) || !body.every(isCalendarEvent)) throw new Error(BAD_SHAPE);
  return body.map(({ id, title, start, end, allDay, location }) =>
    location === undefined ? { id, title, start, end, allDay } : { id, title, start, end, allDay, location },
  );
}

// ---- meals ----

export function isDorm(value: unknown): value is Dorm {
  return value === 'kb' || value === 'sunglim' || value === 'surim';
}

function isStringArray(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === 'string');
}

function isDormMenuDay(value: unknown): value is DormMenuDay {
  if (!isRecord(value)) return false;
  return (
    typeof value.date === 'string' &&
    /^\d{4}-\d{2}-\d{2}$/.test(value.date) &&
    isStringArray(value.breakfast) &&
    isStringArray(value.lunch) &&
    isStringArray(value.dinner)
  );
}

/** GET /api/meals?dorm=. The server answers 502 when the dormitory page failed or had no menu. */
export async function getMeals(dorm: Dorm): Promise<DormMenu> {
  if (!isDorm(dorm)) throw new Error('생활관 구분이 올바르지 않습니다.');
  const body = await readJson(await request(`/api/meals?dorm=${encodeURIComponent(dorm)}`, { headers: JSON_HEADERS }));
  if (!isRecord(body) || body.dorm !== dorm || typeof body.week !== 'string') throw new Error(BAD_SHAPE);
  const { days } = body;
  if (!Array.isArray(days) || days.length !== 7 || !days.every(isDormMenuDay)) throw new Error(BAD_SHAPE);
  return {
    dorm,
    week: body.week,
    days: days.map(({ date, breakfast, lunch, dinner }) => ({ date, breakfast, lunch, dinner })),
  };
}

// Requests to the server that served this page (same origin, /api/...). Errors
// carry only a fixed description and the HTTP status; the response body is
// never read into an error or a log.
import { isNum, isNumOrNull, isRecord, isStringArray } from './guards.ts';
import { noteNoAnswer, noteServerAnswer, serverErrorMessage, unreachableMessage } from './serverReach.ts';
import type {
  Account,
  CalendarEvent,
  CalendarEventInput,
  CryptoTicker,
  Dorm,
  DormMenu,
  DormMenuDay,
  EconomyIndicator,
  Link,
  LinkStatus,
  MemoSection,
  TimetableEntry,
  TimetableSettings,
  Todo,
} from './model.ts';

export const TIMEOUT_MS = 10_000;
/** Starts Google's consent for the calendar; the server returns the browser to the dashboard. */
export const CALENDAR_CONNECT_PATH = '/api/calendar/connect';
export const CALENDAR_NOT_CONNECTED = 'Google 캘린더가 연결되어 있지 않습니다.';

/** Header a server error may carry with a fixed word for its cause (lowercase letters, digits and `-`). */
const REASON_HEADER = 'X-Dashboard-Reason';

/** A non-2xx answer from the server. The message is fixed text; the body is never kept. */
export class ServerError extends Error {
  readonly status: number;
  /** The server's X-Dashboard-Reason word, or null; any other shape is dropped. */
  readonly reason: string | null;

  constructor(status: number, reason: string | null = null) {
    super(serverErrorMessage(status));
    this.name = 'ServerError';
    this.status = status;
    this.reason = reason !== null && /^[a-z0-9-]{1,32}$/.test(reason) ? reason : null;
  }
}

/** Waits before each repeat of a read that got no answer. */
export const RETRY_DELAYS_MS = [300, 1500] as const;

/** A caller's own `init.signal` replaces the default timeout (mail bodies with images take longer). */
function send(path: string, init: RequestInit): Promise<Response> {
  return fetch(path, { ...init, signal: init.signal ?? AbortSignal.timeout(TIMEOUT_MS), credentials: 'same-origin' });
}

/**
 * Sends once. A successful read's body is read here too: Firefox can drop the
 * connection after the headers (NS_ERROR_NET_UNCLEAN_SHUTDOWN), most often in the
 * middle of a large body such as the contest list or an inbox. That is no answer,
 * repeated like a failed send, not a body that cannot be parsed.
 */
async function attempt(path: string, init: RequestInit, read: boolean): Promise<Response> {
  const response = await send(path, init);
  if (!read || !response.ok || response.body === null) return response;
  const body = await response.arrayBuffer();
  return new Response(body, { status: response.status, statusText: response.statusText, headers: response.headers });
}

let retryTail: Promise<unknown> = Promise.resolve();

/**
 * Runs repeats one at a time across the page. Firefox can fail a whole burst of
 * parallel requests at once (Local Network Access checks on a tailnet address,
 * a dropped HTTP/2 connection); repeating them all together again fails the same
 * way and turns one refresh into a storm of new connections.
 */
function alone(run: () => Promise<Response>): Promise<Response> {
  const sent = retryTail.then(run);
  retryTail = sent.catch(() => undefined);
  return sent;
}

function wait(ms: number): Promise<void> {
  const delay = Promise.withResolvers<void>();
  setTimeout(delay.resolve, ms);
  return delay.promise;
}

export async function request(path: string, init: RequestInit): Promise<Response> {
  const read = init.method === undefined || init.method === 'GET';
  let response: Response | undefined;
  try {
    try {
      response = await attempt(path, init, read);
    } catch (err) {
      // A read is safe to repeat; a timeout or a cancelled request is not
      // retried and a write is never repeated.
      if (!read || (err instanceof Error && (err.name === 'TimeoutError' || err.name === 'AbortError'))) throw err;
      let last = err;
      for (const delay of RETRY_DELAYS_MS) {
        await wait(delay);
        try {
          response = await alone(() => attempt(path, init, read));
          break;
        } catch (retryErr) {
          last = retryErr;
          if (retryErr instanceof Error && (retryErr.name === 'TimeoutError' || retryErr.name === 'AbortError')) break;
        }
      }
      if (response === undefined) throw last;
    }
  } catch (err) {
    // The kind tells apart a timeout (TimeoutError), a cancelled request (AbortError) and a network failure (TypeError).
    const kind = err instanceof Error ? err.name : 'unknown';
    if (kind !== 'AbortError') noteNoAnswer();
    throw new Error(unreachableMessage(kind));
  }
  noteServerAnswer(response.status);
  if (!response.ok) throw new ServerError(response.status, response.headers.get(REASON_HEADER));
  return response;
}

/** A read's body is already in memory (see attempt); a write's body may still fail to arrive. */
export async function readJson(response: Response): Promise<unknown> {
  let text: string;
  try {
    text = await response.text();
  } catch (err) {
    throw new Error(unreachableMessage(err instanceof Error ? err.name : 'unknown'));
  }
  try {
    return JSON.parse(text);
  } catch {
    throw new Error('서버 응답을 해석할 수 없습니다.');
  }
}

export const BAD_SHAPE = '서버 응답의 형식이 올바르지 않습니다.';

export const JSON_HEADERS = { Accept: 'application/json' };
export const JSON_BODY_HEADERS = { Accept: 'application/json', 'Content-Type': 'application/json' };

// ---- account ----

export function isAccount(value: unknown): value is Account {
  return isRecord(value) && Number.isInteger(value.id) && typeof value.id === 'number' &&
    value.id > 0 && typeof value.email === 'string';
}

/** GET /api/auth/me: the account of this device's tailnet login, or null when the server does not allow the login (403). */
export async function getAccount(): Promise<Account | null> {
  let response: Response;
  try {
    response = await request('/api/auth/me', { headers: JSON_HEADERS });
  } catch (error) {
    if (error instanceof ServerError && error.status === 403) return null;
    throw error;
  }
  const body = await readJson(response);
  if (!isAccount(body)) throw new Error(BAD_SHAPE);
  return { id: body.id, email: body.email };
}

// ---- links ----

function isLink(value: unknown): value is Link {
  if (!isRecord(value)) return false;
  return (
    typeof value.title === 'string' &&
    typeof value.url === 'string' &&
    typeof value.home === 'boolean' &&
    typeof value.icon === 'string' &&
    typeof value.monitor === 'boolean'
  );
}

/** GET /api/links */
export async function getLinks(): Promise<Link[]> {
  const body = await readJson(await request('/api/links', { headers: JSON_HEADERS }));
  if (!Array.isArray(body) || !body.every(isLink)) throw new Error(BAD_SHAPE);
  return body.map(({ title, url, home, icon, monitor }) => ({ title, url, home, icon, monitor }));
}

const LINK_STATUS_ERRORS: readonly string[] = ['', 'timeout', 'dns', 'refused', 'tls', 'network'];

function isLinkStatus(value: unknown): value is LinkStatus {
  return isRecord(value) && typeof value.url === 'string' && typeof value.up === 'boolean' &&
    isNum(value.code) && typeof value.error === 'string' && LINK_STATUS_ERRORS.includes(value.error) &&
    isNum(value.ms) && isNum(value.checkedAt);
}

/** Also guards the cached copy. */
export function isLinkStatusList(value: unknown): value is LinkStatus[] {
  return Array.isArray(value) && value.every(isLinkStatus);
}

/** GET /api/links/status: the latest check of each of the account's monitored links checked so far. */
export async function getLinkStatus(): Promise<LinkStatus[]> {
  const body = await readJson(await request('/api/links/status', { headers: JSON_HEADERS }));
  if (!isLinkStatusList(body)) throw new Error(BAD_SHAPE);
  return body.map(({ url, up, code, error, ms, checkedAt }) => ({ url, up, code, error, ms, checkedAt }));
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

// ---- todos ----

function isTodo(value: unknown): value is Todo {
  if (!isRecord(value)) return false;
  return typeof value.id === 'number' && typeof value.title === 'string' && typeof value.done === 'boolean';
}

function toTodo({ id, title, done }: Todo): Todo {
  return { id, title, done };
}

async function readTodo(response: Response): Promise<Todo> {
  const body = await readJson(response);
  if (!isTodo(body)) throw new Error(BAD_SHAPE);
  return toTodo(body);
}

/** GET /api/todos, in id (creation) order. */
export async function getTodos(): Promise<Todo[]> {
  const body = await readJson(await request('/api/todos', { headers: JSON_HEADERS }));
  if (!Array.isArray(body) || !body.every(isTodo)) throw new Error(BAD_SHAPE);
  return body.map(toTodo);
}

/** POST /api/todos. The server rejects an empty title with 400. */
export async function createTodo(item: { title: string; done?: boolean }): Promise<Todo> {
  return readTodo(
    await request('/api/todos', {
      method: 'POST',
      headers: JSON_BODY_HEADERS,
      body: JSON.stringify(item),
    }),
  );
}

/** PATCH /api/todos/{id}. Only the given fields change. */
export async function updateTodo(id: number, change: { title?: string; done?: boolean }): Promise<Todo> {
  return readTodo(
    await request(`/api/todos/${encodeURIComponent(String(id))}`, {
      method: 'PATCH',
      headers: JSON_BODY_HEADERS,
      body: JSON.stringify(change),
    }),
  );
}

/** DELETE /api/todos/{id}. Resolves only on a 204 success. */
export async function deleteTodo(id: number): Promise<void> {
  await request(`/api/todos/${encodeURIComponent(String(id))}`, { method: 'DELETE' });
}

// ---- timetable ----

/** '{year}-{1|2|summer|winter}', e.g. '2026-2'. */
export function isSemester(value: string): boolean {
  return /^\d{4}-(1|2|summer|winter)$/.test(value);
}

export function isTimetableSettings(value: unknown): value is TimetableSettings {
  if (!isRecord(value) || !(value.semester === null ||
    (typeof value.semester === 'string' && isSemester(value.semester))) || !isRecord(value.eclassCourses)) return false;
  return Object.entries(value.eclassCourses).every(([semester, courses]) =>
    isSemester(semester) && isRecord(courses) && Object.entries(courses).every(([name, id]) =>
      name !== '' && typeof id === 'string' && /^A\d+$/.test(id)));
}

/** GET /api/timetable-settings returns the account's shared view and course links. */
export async function getTimetableSettings(): Promise<TimetableSettings> {
  const body = await readJson(await request('/api/timetable-settings', { headers: JSON_HEADERS }));
  if (!isTimetableSettings(body)) throw new Error(BAD_SHAPE);
  return { semester: body.semester, eclassCourses: body.eclassCourses };
}

/** Replaces the account's whole settings document. */
export async function putTimetableSettings(settings: TimetableSettings): Promise<void> {
  const response = await request('/api/timetable-settings', {
    method: 'PUT',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify(settings),
  });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}

function isTimetableEntry(
  value: unknown,
): value is Omit<TimetableEntry, 'subjectCode' | 'section'> & Partial<Pick<TimetableEntry, 'subjectCode' | 'section'>> {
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
    typeof value.professor === 'string' &&
    (value.subjectCode === undefined || typeof value.subjectCode === 'string') &&
    (value.section === undefined || typeof value.section === 'string')
  );
}

/** GET /api/timetable lists semesters that have saved entries. */
export async function getTimetableSemesters(): Promise<string[]> {
  const body = await readJson(await request('/api/timetable', { headers: JSON_HEADERS }));
  if (!Array.isArray(body) || !body.every((value) => typeof value === 'string' && isSemester(value))) {
    throw new Error(BAD_SHAPE);
  }
  return body;
}

/** GET /api/timetable/{semester}. A semester nothing was saved for is an empty array. */
export async function getTimetable(semester: string): Promise<TimetableEntry[]> {
  if (!isSemester(semester)) throw new Error('학기 형식이 올바르지 않습니다.');
  const body = await readJson(
    await request(`/api/timetable/${encodeURIComponent(semester)}`, { headers: JSON_HEADERS }),
  );
  if (!Array.isArray(body) || !body.every(isTimetableEntry)) throw new Error(BAD_SHAPE);
  // An older server omits the codes.
  return body.map(({ course, day, start, end, room, professor, subjectCode, section }) => ({
    course, day, start, end, room, professor, subjectCode: subjectCode ?? '', section: section ?? '',
  }));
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

/**
 * GET /api/calendar/events, sorted by start: events from `past` days before today (Seoul) to
 * `days` days from now. A 403 means this account needs to connect Calendar.
 */
export async function getCalendarEvents(days: number, past: number): Promise<CalendarEvent[]> {
  let response: Response;
  try {
    response = await request(`/api/calendar/events?days=${days}&past=${past}`, { headers: JSON_HEADERS });
  } catch (error) {
    if (error instanceof ServerError && error.status === 403) throw new Error(CALENDAR_NOT_CONNECTED);
    throw error;
  }
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isCalendarEvent)) throw new Error(BAD_SHAPE);
  return body.map(toCalendarEvent);
}

function toCalendarEvent({ id, title, start, end, allDay, location }: CalendarEvent): CalendarEvent {
  return location === undefined ? { id, title, start, end, allDay } : { id, title, start, end, allDay, location };
}

/** Sends one calendar write; a 403 means the grant lacks write access and must be connected again. */
async function writeCalendar(path: string, init: RequestInit): Promise<Response> {
  try {
    return await request(`/api/calendar/events${path}`, init);
  } catch (error) {
    if (error instanceof ServerError && error.status === 403) throw new Error(CALENDAR_NOT_CONNECTED);
    throw error;
  }
}

async function readCalendarEvent(response: Response): Promise<CalendarEvent> {
  const body = await readJson(response);
  if (!isCalendarEvent(body)) throw new Error(BAD_SHAPE);
  return toCalendarEvent(body);
}

export async function createCalendarEvent(input: CalendarEventInput): Promise<CalendarEvent> {
  return readCalendarEvent(await writeCalendar('', { method: 'POST', headers: JSON_BODY_HEADERS, body: JSON.stringify(input) }));
}

/** Changes title, place and time; for a recurring event only this occurrence. */
export async function updateCalendarEvent(id: string, input: CalendarEventInput): Promise<CalendarEvent> {
  return readCalendarEvent(await writeCalendar(`/${encodeURIComponent(id)}`, {
    method: 'PATCH', headers: JSON_BODY_HEADERS, body: JSON.stringify(input),
  }));
}

export async function deleteCalendarEvent(id: string): Promise<void> {
  await writeCalendar(`/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// ---- meals ----

export function isDorm(value: unknown): value is Dorm {
  return value === 'kb' || value === 'sunglim' || value === 'surim';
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

// ---- market data (Upbit, ECOS) ----

export const CRYPTO_MAX_MARKETS = 20;
export const CRYPTO_UNKNOWN_MARKET = '업비트에 없는 마켓이 들어 있습니다.';
export const ECONOMY_NOT_CONFIGURED = '한국은행 ECOS API 키가 서버에 설정되지 않았습니다.';

/** Upbit market code such as `KRW-BTC`; the server accepts the same pattern. */
export function isCryptoMarket(value: unknown): value is string {
  return typeof value === 'string' && /^(KRW|BTC|USDT)-[A-Z0-9]{1,15}$/.test(value);
}

function isCryptoTicker(v: unknown): v is CryptoTicker {
  return isRecord(v) && isCryptoMarket(v.market) && isNum(v.price) && isNum(v.previousClose) &&
    isNum(v.change) && isNum(v.changeRate) && isNum(v.tradeValue24h) && typeof v.at === 'string';
}

function isEconomyIndicator(v: unknown): v is EconomyIndicator {
  return isRecord(v) && typeof v.category === 'string' && typeof v.name === 'string' && isNumOrNull(v.value) &&
    typeof v.unit === 'string' && typeof v.period === 'string';
}

/** GET /api/crypto/tickers in request order. A market Upbit does not list fails the whole request (404). */
export async function getCryptoTickers(markets: readonly string[]): Promise<CryptoTicker[]> {
  if (markets.length === 0 || markets.length > CRYPTO_MAX_MARKETS || !markets.every(isCryptoMarket)) {
    throw new Error('마켓 목록이 올바르지 않습니다.');
  }
  let response: Response;
  try {
    response = await request(`/api/crypto/tickers?markets=${encodeURIComponent(markets.join(','))}`, { headers: JSON_HEADERS });
  } catch (error) {
    if (error instanceof ServerError && error.status === 404) throw new Error(CRYPTO_UNKNOWN_MARKET);
    throw error;
  }
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isCryptoTicker)) throw new Error(BAD_SHAPE);
  return body.map(({ market, price, previousClose, change, changeRate, tradeValue24h, at }) =>
    ({ market, price, previousClose, change, changeRate, tradeValue24h, at }));
}

/** GET /api/economy/indicators: the latest ECOS key statistics. 503 when the server has no ECOS key. */
export async function getEconomyIndicators(): Promise<EconomyIndicator[]> {
  let response: Response;
  try {
    response = await request('/api/economy/indicators', { headers: JSON_HEADERS });
  } catch (error) {
    if (error instanceof ServerError && error.status === 503) throw new Error(ECONOMY_NOT_CONFIGURED);
    throw error;
  }
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isEconomyIndicator)) throw new Error(BAD_SHAPE);
  return body.map(({ category, name, value, unit, period }) => ({ category, name, value, unit, period }));
}

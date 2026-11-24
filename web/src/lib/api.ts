// Requests to the server that served this page (same origin, /api/...). Errors
// carry only a fixed description and the HTTP status; the response body is
// never read into an error or a log.
import { isRecord } from './guards.ts';
import { CONTEST_FIELDS, CONTEST_TARGETS, HACKATHON_SOURCES } from './hackathons.ts';
import type {
  Account,
  CalendarEvent,
  CryptoTicker,
  CalendarEventInput,
  Dorm,
  DormMenu,
  EconomyIndicator,
  DormMenuDay,
  ContestField,
  ContestMark,
  ContestMarkStatus,
  ContestTarget,
  Hackathon,
  HackathonAlias,
  HackathonList,
  HackathonPlace,
  HackathonSource,
  GmailAccount,
  IndexClose,
  ImapMailRequest,
  Link,
  MailBody,
  MailBox,
  MailImage,
  MailMessage,
  MemoSection,
  TimetableEntry,
  ManualAccount,
  ManualTrade,
  ManualTradeInput,
  MarketIndex,
  MarketPoint,
  MarketSignalId,
  MarketWeather,
  MarketWeatherSignal,
  MarketSentiment,
  SentimentIndicator,
  SentimentIndicatorId,
  SentimentSource,
  SentimentSourceId,
  SentimentStatus,
  StockNewsItem,
  StockNewsList,
  BrokerConsensus,
  ConsensusChange,
  ConsensusSnapshot,
  FundamentalField,
  FundamentalReason,
  FundamentalsSnapshot,
  InvestorFlowWindow,
  LendingBalance,
  ShortSaleWindow,
  Portfolio,
  PortfolioAccount,
  StockCandle,
  StockHolding,
  StockEvent,
  StockEventList,
  StockEventSource,
  StockInterval,
  StockConsensus,
  StockFlows,
  StockFundamentals,
  StockOpinion,
  StockQuote,
  StockSearchResult,
  StockTrade,
  StockTradeList,
  BacktestScale,
  GradeBacktest,
  GradeBasis,
  GradeFactor,
  GradeFactorId,
  GradeMetric,
  GradePoint,
  PerHorizon,
  StockGrade,
  StockGradeHistory,
  StockGradeList,
  StockGradeOne,
  StockGradeValue,
  StockRule,
  StockRuleInput,
  StockRuleKind,
  TimetableSettings,
  Todo,
} from './model.ts';

const TIMEOUT_MS = 10_000;
export const LOGIN_PATH = '/api/auth/login';
export const CALENDAR_NOT_CONNECTED = 'Google 캘린더가 연결되어 있지 않습니다.';

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(handler: (() => void) | null): void {
  unauthorizedHandler = handler;
}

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

/** A caller's own `init.signal` replaces the default timeout (mail bodies with images take longer). */
function send(path: string, init: RequestInit): Promise<Response> {
  return fetch(path, { ...init, signal: init.signal ?? AbortSignal.timeout(TIMEOUT_MS), credentials: 'same-origin' });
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
  if (response.status === 401) unauthorizedHandler?.();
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

// ---- account ----

export function isAccount(value: unknown): value is Account {
  return isRecord(value) && Number.isInteger(value.id) && typeof value.id === 'number' &&
    value.id > 0 && typeof value.email === 'string';
}

export async function getAccount(): Promise<Account | null> {
  let response: Response;
  try {
    response = await request('/api/auth/me', { headers: JSON_HEADERS });
  } catch (error) {
    if (error instanceof ServerError && error.status === 401) return null;
    throw error;
  }
  const body = await readJson(response);
  if (!isAccount(body)) throw new Error(BAD_SHAPE);
  return { id: body.id, email: body.email };
}

/** Ends this session, or with `everywhere` every session of the account on all devices. */
export async function logout(everywhere = false): Promise<void> {
  const response = await request(everywhere ? '/api/auth/logout-all' : '/api/auth/logout', { method: 'POST' });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}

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

/** GET /api/calendar/events, sorted by start. A 403 means this account needs to connect Calendar. */
export async function getCalendarEvents(days = 14): Promise<CalendarEvent[]> {
  let response: Response;
  try {
    response = await request(`/api/calendar/events?days=${encodeURIComponent(String(days))}`, { headers: JSON_HEADERS });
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

// ---- stocks ----

export const STOCKS_NOT_ALLOWED = '이 계정에서는 주식 기능을 쓸 수 없습니다.';
export const STOCKS_NOT_CONFIGURED = '토스증권 Open API가 서버에 설정되지 않았습니다.';
export const STOCKS_OVERSOLD = '그 날짜의 보유 수량보다 많이 파는 기록이 생깁니다.';
export const STOCK_RULE_EXISTS = '같은 종류·같은 대상의 규칙이 이미 있습니다.';

const STOCK_ERRORS: Readonly<Record<number, string>> = {
  403: STOCKS_NOT_ALLOWED,
  503: STOCKS_NOT_CONFIGURED,
  409: STOCKS_OVERSOLD,
};

const STOCK_RULE_ERRORS: Readonly<Record<number, string>> = { ...STOCK_ERRORS, 409: STOCK_RULE_EXISTS };

/** request() with the stock-specific statuses turned into fixed messages; the body is never read. */
async function stocksRequest(path: string, init: RequestInit, errors = STOCK_ERRORS): Promise<Response> {
  try {
    return await request(`/api/stocks${path}`, init);
  } catch (error) {
    const message = error instanceof ServerError ? errors[error.status] : undefined;
    if (message !== undefined) throw new Error(message);
    throw error;
  }
}

async function readStocks(path: string): Promise<unknown> {
  return readJson(await stocksRequest(path, { headers: JSON_HEADERS }));
}

function isNum(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value);
}

function isNumOrNull(value: unknown): value is number | null {
  return value === null || isNum(value);
}

function isStrOrNull(value: unknown): value is string | null {
  return value === null || typeof value === 'string';
}

function isCurrency(value: unknown): value is 'KRW' | 'USD' {
  return value === 'KRW' || value === 'USD';
}

function isBroker(value: unknown): value is 'manual' {
  return value === 'manual';
}

function isSide(value: unknown): value is 'buy' | 'sell' {
  return value === 'buy' || value === 'sell';
}

function isStockQuote(v: unknown): v is StockQuote {
  return isRecord(v) && typeof v.symbol === 'string' && typeof v.name === 'string' && typeof v.market === 'string' &&
    isCurrency(v.currency) && isNum(v.price) && isNumOrNull(v.previousClose) && isNumOrNull(v.change) &&
    isNumOrNull(v.changeRate) && isStrOrNull(v.at);
}

function isStockCandle(v: unknown): v is StockCandle {
  return isRecord(v) && typeof v.date === 'string' && isNum(v.open) && isNum(v.high) && isNum(v.low) &&
    isNum(v.close) && isNum(v.volume);
}

function isStockSearchResult(v: unknown): v is StockSearchResult {
  return isRecord(v) && typeof v.symbol === 'string' && typeof v.name === 'string' && typeof v.market === 'string';
}

function isIndexClose(v: unknown): v is IndexClose {
  return isRecord(v) && typeof v.date === 'string' && isNum(v.close);
}

function isMarketIndex(v: unknown): v is MarketIndex {
  return isRecord(v) &&
    (v.code === 'KOSPI' || v.code === 'KOSDAQ' || v.code === 'SPX' || v.code === 'COMP' || v.code === 'DJI') &&
    typeof v.name === 'string' && isNumOrNull(v.value) && isNumOrNull(v.change) && isNumOrNull(v.changeRate) &&
    isStrOrNull(v.at) && (v.error === null || v.error === 'not-configured' || v.error === 'upstream') &&
    Array.isArray(v.history) && v.history.every(isIndexClose);
}

/** Also rejects cached lists stored before `history` existed. */
export function isMarketIndexList(v: unknown): v is MarketIndex[] {
  return Array.isArray(v) && v.every(isMarketIndex);
}

function isStockHolding(v: unknown): v is StockHolding {
  return isRecord(v) && typeof v.symbol === 'string' && typeof v.name === 'string' && isCurrency(v.currency) &&
    isNum(v.quantity) && isNum(v.averagePrice) && isNumOrNull(v.price) && isNumOrNull(v.marketValue) &&
    isNumOrNull(v.profitLoss) && isNumOrNull(v.profitRate);
}

function isPortfolioAccount(v: unknown): v is PortfolioAccount {
  return isRecord(v) && typeof v.id === 'string' && isBroker(v.broker) && typeof v.name === 'string' &&
    Array.isArray(v.holdings) && v.holdings.every(isStockHolding);
}

/** Also rejects cached portfolios from before account linking was withdrawn that hold broker accounts. */
export function isPortfolio(v: unknown): v is Portfolio {
  return isRecord(v) && isNumOrNull(v.usdKrw) && Array.isArray(v.accounts) && v.accounts.every(isPortfolioAccount);
}

function isStockTrade(v: unknown): v is StockTrade {
  return isRecord(v) && typeof v.id === 'string' && typeof v.accountId === 'string' && isBroker(v.broker) &&
    typeof v.date === 'string' && typeof v.symbol === 'string' && typeof v.name === 'string' && isSide(v.side) &&
    isNum(v.quantity) && isNumOrNull(v.price) && isNumOrNull(v.amount) && isNumOrNull(v.fee) &&
    isCurrency(v.currency);
}

function isManualAccount(v: unknown): v is ManualAccount {
  return isRecord(v) && Number.isInteger(v.id) && typeof v.name === 'string';
}

function isManualTrade(v: unknown): v is ManualTrade {
  return isRecord(v) && Number.isInteger(v.id) && Number.isInteger(v.accountId) && typeof v.date === 'string' &&
    typeof v.symbol === 'string' && isSide(v.side) && isNum(v.quantity) && isNum(v.price) && isNum(v.fee);
}

function toQuote(q: StockQuote): StockQuote {
  const { symbol, name, market, currency, price, previousClose, change, changeRate, at } = q;
  return { symbol, name, market, currency, price, previousClose, change, changeRate, at };
}

function toHolding(h: StockHolding): StockHolding {
  const { symbol, name, currency, quantity, averagePrice, price, marketValue, profitLoss, profitRate } = h;
  return { symbol, name, currency, quantity, averagePrice, price, marketValue, profitLoss, profitRate };
}

function toManualAccount({ id, name }: ManualAccount): ManualAccount {
  return { id, name };
}

function toManualTrade(t: ManualTrade): ManualTrade {
  const { id, accountId, date, symbol, side, quantity, price, fee } = t;
  return { id, accountId, date, symbol, side, quantity, price, fee };
}

async function readManualAccount(response: Response): Promise<ManualAccount> {
  const body = await readJson(response);
  if (!isManualAccount(body)) throw new Error(BAD_SHAPE);
  return toManualAccount(body);
}

async function readManualTrade(response: Response): Promise<ManualTrade> {
  const body = await readJson(response);
  if (!isManualTrade(body)) throw new Error(BAD_SHAPE);
  return toManualTrade(body);
}

/** GET /api/stocks/watchlist in display order. */
export async function getStockWatchlist(): Promise<string[]> {
  const body = await readStocks('/watchlist');
  if (!isStringArray(body)) throw new Error(BAD_SHAPE);
  return [...body];
}

/** PUT /api/stocks/watchlist replaces the whole list. */
export async function putStockWatchlist(symbols: readonly string[]): Promise<void> {
  await stocksRequest('/watchlist', { method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify(symbols) });
}

export async function searchStocks(query: string): Promise<StockSearchResult[]> {
  const body = await readStocks(`/search?q=${encodeURIComponent(query)}`);
  if (!Array.isArray(body) || !body.every(isStockSearchResult)) throw new Error(BAD_SHAPE);
  return body.map(({ symbol, name, market }) => ({ symbol, name, market }));
}

export async function getStockQuotes(symbols: readonly string[]): Promise<StockQuote[]> {
  const body = await readStocks(`/quotes?symbols=${encodeURIComponent(symbols.join(','))}`);
  if (!Array.isArray(body) || !body.every(isStockQuote)) throw new Error(BAD_SHAPE);
  return body.map(toQuote);
}

export async function getStockCandles(symbol: string, interval: StockInterval): Promise<StockCandle[]> {
  const body = await readStocks(
    `/candles?symbol=${encodeURIComponent(symbol)}&interval=${encodeURIComponent(interval)}`,
  );
  if (!Array.isArray(body) || !body.every(isStockCandle)) throw new Error(BAD_SHAPE);
  return body.map(({ date, open, high, low, close, volume }) => ({ date, open, high, low, close, volume }));
}

export async function getMarketIndices(): Promise<MarketIndex[]> {
  const body = await readStocks('/indices');
  if (!isMarketIndexList(body)) throw new Error(BAD_SHAPE);
  return body.map(({ code, name, value, change, changeRate, at, error, history }) =>
    ({ code, name, value, change, changeRate, at, error, history: history.map(({ date, close }) => ({ date, close })) }));
}

export async function getPortfolio(): Promise<Portfolio> {
  const body = await readStocks('/portfolio');
  if (!isPortfolio(body)) throw new Error(BAD_SHAPE);
  return {
    usdKrw: body.usdKrw,
    accounts: body.accounts.map(({ id, broker, name, holdings }) => ({ id, broker, name, holdings: holdings.map(toHolding) })),
  };
}

/** Also rejects cached trade lists from before account linking was withdrawn that hold broker fills. */
export function isStockTradeList(v: unknown): v is StockTradeList {
  return isRecord(v) && Array.isArray(v.trades) && v.trades.every(isStockTrade);
}

export async function getStockTrades(): Promise<StockTradeList> {
  const body = await readStocks('/trades');
  if (!isStockTradeList(body)) throw new Error(BAD_SHAPE);
  return {
    trades: body.trades.map(({ id, accountId, broker, date, symbol, name, side, quantity, price, amount, fee, currency }) =>
      ({ id, accountId, broker, date, symbol, name, side, quantity, price, amount, fee, currency })),
  };
}

const EVENT_SOURCES: readonly unknown[] = ['edgar', 'alphavantage', 'dart', 'datagokr', 'toss'];

function isStockEvent(v: unknown): v is StockEvent {
  return isRecord(v) && typeof v.symbol === 'string' && typeof v.name === 'string' &&
    (v.kind === 'earnings' || v.kind === 'dividend' || v.kind === 'lockup') && typeof v.date === 'string' &&
    typeof v.estimated === 'boolean' && (v.timing === null || v.timing === 'pre' || v.timing === 'post') &&
    isNumOrNull(v.amount) && isStrOrNull(v.exDate) && isNumOrNull(v.shares) && EVENT_SOURCES.includes(v.source);
}

function isStockEventSource(v: unknown): v is StockEventSource {
  return isRecord(v) && EVENT_SOURCES.includes(v.id) &&
    (v.status === 'ok' || v.status === 'unconfigured' || v.status === 'pending' || v.status === 'failed') &&
    isStrOrNull(v.updatedAt);
}

export function isStockEventList(v: unknown): v is StockEventList {
  return isRecord(v) && Array.isArray(v.events) && v.events.every(isStockEvent) &&
    Array.isArray(v.sources) && v.sources.every(isStockEventSource);
}

/** GET /api/stocks/events: earnings, dividend and lock-up dates of the watchlist and holdings. */
export async function getStockEvents(): Promise<StockEventList> {
  const body = await readStocks('/events');
  if (!isStockEventList(body)) throw new Error(BAD_SHAPE);
  return {
    events: body.events.map(({ symbol, name, kind, date, estimated, timing, amount, exDate, shares, source }) =>
      ({ symbol, name, kind, date, estimated, timing, amount, exDate, shares, source })),
    sources: body.sources.map(({ id, status, updatedAt }) => ({ id, status, updatedAt })),
  };
}

const MARKET_SIGNALS: readonly MarketSignalId[] = ['curve', 'highYield', 'vix', 'us10y'];

function isMarketPoint(v: unknown): v is MarketPoint {
  return isRecord(v) && typeof v.date === 'string' && isNum(v.value);
}

function isMarketWeatherSignal(v: unknown): v is MarketWeatherSignal {
  return isRecord(v) && MARKET_SIGNALS.includes(v.id as MarketSignalId) && typeof v.series === 'string' &&
    isNumOrNull(v.value) && isStrOrNull(v.date) && isNumOrNull(v.change) && isNum(v.threshold) &&
    (v.risk === null || typeof v.risk === 'boolean') && Array.isArray(v.history) && v.history.every(isMarketPoint);
}

export function isMarketWeather(v: unknown): v is MarketWeather {
  return isRecord(v) && (v.status === 'ok' || v.status === 'unconfigured' || v.status === 'pending' || v.status === 'failed') &&
    (v.weather === null || v.weather === 'clear' || v.weather === 'partly-cloudy' || v.weather === 'rain') &&
    isNum(v.risks) && isStrOrNull(v.updatedAt) && Array.isArray(v.signals) &&
    v.signals.length === MARKET_SIGNALS.length && v.signals.every((s, i) => isMarketWeatherSignal(s) && s.id === MARKET_SIGNALS[i]);
}

/** GET /api/stocks/market-weather: the stored FRED signals and the weather they give. */
export async function getMarketWeather(): Promise<MarketWeather> {
  const body = await readStocks('/market-weather');
  if (!isMarketWeather(body)) throw new Error(BAD_SHAPE);
  return {
    status: body.status,
    weather: body.weather,
    risks: body.risks,
    updatedAt: body.updatedAt,
    signals: body.signals.map(({ id, series, value, date, change, threshold, risk, history }) =>
      ({ id, series, value, date, change, threshold, risk, history: history.map(({ date, value }) => ({ date, value })) })),
  };
}

const SENTIMENT_SOURCES: readonly SentimentSourceId[] = ['datagokr-options', 'datagokr-index', 'kis', 'fred', 'ecos'];
const SENTIMENT_STATUSES: readonly SentimentStatus[] = ['ok', 'unconfigured', 'unregistered', 'pending', 'failed'];
const SENTIMENT_INDICATORS: readonly SentimentIndicatorId[] =
  ['putCallVolume', 'putCallOpenInterest', 'vkospi', 'atmIv', 'vxn', 'dram', 'flash', 'stockIv'];

function isSentimentSource(v: unknown): v is SentimentSource {
  return isRecord(v) && SENTIMENT_SOURCES.includes(v.id as SentimentSourceId) &&
    SENTIMENT_STATUSES.includes(v.status as SentimentStatus) && isStrOrNull(v.updatedAt);
}

function isSentimentIndicator(v: unknown): v is SentimentIndicator {
  return isRecord(v) && SENTIMENT_INDICATORS.includes(v.id as SentimentIndicatorId) &&
    SENTIMENT_SOURCES.includes(v.source as SentimentSourceId) && typeof v.series === 'string' && isStrOrNull(v.symbol) &&
    Array.isArray(v.history) && v.history.every(isMarketPoint);
}

/** GET /api/stocks/sentiment: the stored auxiliary indicators and each source's status. */
export async function getMarketSentiment(): Promise<MarketSentiment> {
  const body = await readStocks('/sentiment');
  if (!isRecord(body) || !Array.isArray(body.sources) || !body.sources.every(isSentimentSource) ||
    !Array.isArray(body.indicators) || !body.indicators.every(isSentimentIndicator)) throw new Error(BAD_SHAPE);
  return {
    sources: body.sources.map(({ id, status, updatedAt }) => ({ id, status, updatedAt })),
    indicators: body.indicators.map(({ id, source, series, symbol, history }) =>
      ({ id, source, series, symbol, history: history.map(({ date, value }) => ({ date, value })) })),
  };
}

function isStockNewsItem(v: unknown): v is StockNewsItem {
  return isRecord(v) && typeof v.id === 'string' && typeof v.symbol === 'string' && typeof v.name === 'string' &&
    typeof v.title === 'string' && typeof v.press === 'string' && typeof v.at === 'string' && Number.isFinite(Date.parse(v.at));
}

/** GET /api/stocks/news: headlines of symbol, or of every symbol the account tracks when omitted. */
export async function getStockNews(symbol?: string): Promise<StockNewsList> {
  const body = await readStocks(symbol === undefined ? '/news' : `/news?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.configured !== 'boolean' || typeof body.tracked !== 'boolean' ||
    !isStrOrNull(body.fetchedAt) || !Array.isArray(body.items) || !body.items.every(isStockNewsItem)) throw new Error(BAD_SHAPE);
  return {
    configured: body.configured,
    tracked: body.tracked,
    fetchedAt: body.fetchedAt,
    items: body.items.map(({ id, symbol, name, title, press, at }) => ({ id, symbol, name, title, press, at })),
  };
}

const STOCK_OPINIONS: readonly StockOpinion[] = ['strong-sell', 'sell', 'hold', 'buy', 'strong-buy'];

function isOpinion(v: unknown): v is StockOpinion {
  return STOCK_OPINIONS.includes(v as StockOpinion);
}

function isOpinionOrNull(v: unknown): v is StockOpinion | null {
  return v === null || isOpinion(v);
}

function isBrokerConsensus(v: unknown): v is BrokerConsensus {
  return isRecord(v) && typeof v.broker === 'string' && isOpinionOrNull(v.opinion) && isNumOrNull(v.targetPrice) &&
    isStrOrNull(v.reportDate);
}

function isConsensusSnapshot(v: unknown): v is ConsensusSnapshot {
  return isRecord(v) && typeof v.date === 'string' && typeof v.source === 'string' && isOpinionOrNull(v.opinion) &&
    isNumOrNull(v.targetPrice) && isNumOrNull(v.eps12m) && Array.isArray(v.brokers) && v.brokers.every(isBrokerConsensus);
}

function toConsensusChange(v: unknown): ConsensusChange | null {
  if (!isRecord(v) || typeof v.date !== 'string' || !isStrOrNull(v.broker) ||
    (v.direction !== 'up' && v.direction !== 'down')) return null;
  const { date, broker, direction } = v;
  if (v.field === 'opinion' && isOpinion(v.from) && isOpinion(v.to)) {
    return { date, broker, direction, field: 'opinion', from: v.from, to: v.to };
  }
  if ((v.field === 'target' || v.field === 'eps') && isNum(v.from) && isNum(v.to)) {
    return { date, broker, direction, field: v.field, from: v.from, to: v.to };
  }
  return null;
}

/** GET /api/stocks/consensus: stored broker consensus of one symbol; never calls a broker. */
export async function getStockConsensus(symbol: string): Promise<StockConsensus> {
  const body = await readStocks(`/consensus?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.symbol !== 'string' || !isCurrency(body.currency) ||
    typeof body.configured !== 'boolean' || typeof body.covered !== 'boolean' ||
    !(body.latest === null || isConsensusSnapshot(body.latest)) ||
    !Array.isArray(body.epsHistory) || !Array.isArray(body.changes)) throw new Error(BAD_SHAPE);
  const epsHistory = body.epsHistory.map((p: unknown) =>
    isRecord(p) && typeof p.date === 'string' && isNum(p.value) ? { date: p.date, value: p.value } : null);
  const changes = body.changes.map(toConsensusChange);
  if (epsHistory.includes(null) || changes.includes(null)) throw new Error(BAD_SHAPE);
  const latest = body.latest;
  return {
    symbol: body.symbol,
    currency: body.currency,
    configured: body.configured,
    covered: body.covered,
    latest: latest === null ? null : {
      date: latest.date,
      source: latest.source,
      opinion: latest.opinion,
      targetPrice: latest.targetPrice,
      eps12m: latest.eps12m,
      brokers: latest.brokers.map(({ broker, opinion, targetPrice, reportDate }) => ({ broker, opinion, targetPrice, reportDate })),
    },
    epsHistory: epsHistory.filter((p) => p !== null),
    changes: changes.filter((c) => c !== null),
  };
}

const GRADE_FACTORS: readonly GradeFactorId[] = ['momentum', 'revision', 'value', 'quality', 'flow'];
const GRADE_METRICS: readonly GradeMetric[] = [
  'return12m1m', 'earningsYield', 'eps12m', 'epsTrailing', 'roe', 'epsRevision', 'targetRevision',
  'netBuy20d', 'netBuy5d',
];

function isGradeValue(v: unknown): v is StockGradeValue {
  return Number.isInteger(v) && (v as number) >= -3 && (v as number) <= 3;
}

function isGradeBasis(v: unknown): v is GradeBasis {
  return v === 'peers' || v === 'history' || v === 'universe';
}

function toGradePoint(v: unknown): GradePoint | null {
  return isRecord(v) && typeof v.date === 'string' && isGradeValue(v.grade) ? { date: v.date, grade: v.grade } : null;
}

const GRADE_STATUSES: readonly GradeFactor['status'][] = ['ok', 'accumulating', 'no-data', 'no-source'];

/** A grade factor; `remaining` and `waitFor` are absent from grades cached before the accumulating status. */
function toGradeFactor(v: unknown, id: GradeFactorId): GradeFactor | null {
  if (!isRecord(v) || v.id !== id || !GRADE_STATUSES.includes(v.status as GradeFactor['status']) ||
    !isNumOrNull(v.percentile) || !(v.basis === null || isGradeBasis(v.basis)) || !isRecord(v.metrics) ||
    (v.status === 'ok') !== (v.percentile !== null && v.basis !== null)) return null;
  const remaining = v.remaining ?? null;
  const waitFor = v.waitFor ?? null;
  if (!isNumOrNull(remaining) || !(waitFor === null || waitFor === 'history' || waitFor === 'input') ||
    (v.status === 'accumulating') !== (remaining !== null && waitFor !== null)) return null;
  const metrics: GradeFactor['metrics'] = {};
  for (const [name, value] of Object.entries(v.metrics)) {
    if (!GRADE_METRICS.includes(name as GradeMetric) || !isNum(value)) return null;
    metrics[name as GradeMetric] = value;
  }
  return { id, status: v.status as GradeFactor['status'], percentile: v.percentile, basis: v.basis, metrics, remaining, waitFor };
}

function toStockGrade(v: unknown): StockGrade | null {
  if (!isRecord(v) || typeof v.symbol !== 'string' || typeof v.date !== 'string' || !isGradeValue(v.grade) ||
    !isNum(v.score) || !isGradeBasis(v.basis) || !isNumOrNull(v.rank) || !isNum(v.count) ||
    !isNumOrNull(v.nextUp) || !isNumOrNull(v.fallBelow) ||
    !(v.direction === null || v.direction === 'up' || v.direction === 'down' || v.direction === 'same') ||
    !Array.isArray(v.factors) || v.factors.length !== GRADE_FACTORS.length) return null;
  const monthAgo = v.monthAgo === null ? null : toGradePoint(v.monthAgo);
  const factors = GRADE_FACTORS.map((id, i) => toGradeFactor((v.factors as unknown[])[i], id));
  if ((v.monthAgo !== null && monthAgo === null) || factors.includes(null)) return null;
  return {
    symbol: v.symbol, date: v.date, grade: v.grade, score: v.score, basis: v.basis, rank: v.rank, count: v.count,
    nextUp: v.nextUp, fallBelow: v.fallBelow, monthAgo, direction: v.direction,
    factors: factors.filter((f) => f !== null),
    // Lists cached before the field existed hold stored grades only.
    preview: v.preview === true,
  };
}

/** Normalized grade list, or null for any other shape. */
function toStockGradeList(v: unknown): StockGradeList | null {
  if (!isRecord(v) || !Array.isArray(v.grades)) return null;
  const grades = v.grades.map(toStockGrade);
  return grades.includes(null) ? null : { grades: grades.filter((g) => g !== null) };
}

export function isStockGradeList(v: unknown): v is StockGradeList {
  return toStockGradeList(v) !== null;
}

/** GET /api/stocks/grades: newest stored grade of each tracked symbol; the server grades once a day. */
export async function getStockGrades(): Promise<StockGradeList> {
  const list = toStockGradeList(await readStocks('/grades'));
  if (list === null) throw new Error(BAD_SHAPE);
  return list;
}

/** GET /api/stocks/grades/history: one symbol's stored grades over six months, oldest first. */
export async function getStockGradeHistory(symbol: string): Promise<StockGradeHistory> {
  const body = await readStocks(`/grades/history?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.symbol !== 'string' || !Array.isArray(body.points)) throw new Error(BAD_SHAPE);
  const points = body.points.map(toGradePoint);
  if (points.includes(null)) throw new Error(BAD_SHAPE);
  return { symbol: body.symbol, points: points.filter((p) => p !== null) };
}

/** GET /api/stocks/grades/symbol: a tracked symbol's stored grade, or any other's computed on request. */
export async function getStockGrade(symbol: string): Promise<StockGradeOne> {
  const body = await readStocks(`/grades/symbol?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.symbol !== 'string') throw new Error(BAD_SHAPE);
  const grade = body.grade === null ? null : toStockGrade(body.grade);
  if (body.grade !== null && grade === null) throw new Error(BAD_SHAPE);
  return { symbol: body.symbol, grade };
}

const FUNDAMENTAL_FIELDS: readonly FundamentalField[] = [
  'price', 'shares', 'marketCap', 'eps', 'bps', 'dps', 'per', 'pbr', 'dividendYield', 'roe', 'foreignRate',
];
const FUNDAMENTAL_REASONS: readonly FundamentalReason[] = [
  'not-configured', 'not-covered', 'not-applicable', 'no-data', 'deficit', 'impaired', 'upstream',
];

/** A snapshot whose every figure is a number or null with a known reason; unknown reasons fail. */
function toFundamentalsSnapshot(v: unknown): FundamentalsSnapshot | null {
  if (!isRecord(v) || typeof v.date !== 'string' || !isCurrency(v.currency) || !isStrOrNull(v.period) ||
    typeof v.quoteSource !== 'string' || !isStrOrNull(v.statementSource) || !isRecord(v.missing)) return null;
  const missing: FundamentalsSnapshot['missing'] = {};
  const figures: Partial<Record<FundamentalField, number | null>> = {};
  for (const field of FUNDAMENTAL_FIELDS) {
    const value = v[field];
    const reason = v.missing[field];
    if (!isNumOrNull(value)) return null;
    if (value === null) {
      if (!FUNDAMENTAL_REASONS.includes(reason as FundamentalReason)) return null;
      missing[field] = reason as FundamentalReason;
    }
    figures[field] = value;
  }
  const num = (field: FundamentalField) => figures[field] ?? null;
  return {
    date: v.date,
    currency: v.currency,
    price: num('price'),
    shares: num('shares'),
    marketCap: num('marketCap'),
    eps: num('eps'),
    bps: num('bps'),
    dps: num('dps'),
    per: num('per'),
    pbr: num('pbr'),
    dividendYield: num('dividendYield'),
    roe: num('roe'),
    foreignRate: num('foreignRate'),
    period: v.period,
    quoteSource: v.quoteSource,
    statementSource: v.statementSource,
    missing,
  };
}

/** GET /api/stocks/fundamentals: the stored daily fundamentals of one symbol; never calls a source. */
export async function getStockFundamentals(symbol: string): Promise<StockFundamentals> {
  const body = await readStocks(`/fundamentals?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.symbol !== 'string' || !isCurrency(body.currency) ||
    typeof body.configured !== 'boolean' || typeof body.tracked !== 'boolean') throw new Error(BAD_SHAPE);
  const latest = body.latest === null ? null : toFundamentalsSnapshot(body.latest);
  if (body.latest !== null && latest === null) throw new Error(BAD_SHAPE);
  return { symbol: body.symbol, currency: body.currency, configured: body.configured, tracked: body.tracked, latest };
}

function isInvestorFlowWindow(v: unknown): v is InvestorFlowWindow {
  return isRecord(v) && Number.isInteger(v.days) && typeof v.from === 'string' && typeof v.to === 'string' &&
    isNum(v.individual) && isNum(v.foreign) && isNum(v.institution) && isNum(v.tradedValue);
}

function isShortSaleWindow(v: unknown): v is ShortSaleWindow {
  return isRecord(v) && Number.isInteger(v.days) && typeof v.from === 'string' && typeof v.to === 'string' &&
    isNum(v.volume) && isNum(v.shortVolume) && isNumOrNull(v.share);
}

function isLendingBalance(v: unknown): v is LendingBalance {
  return isRecord(v) && typeof v.date === 'string' && isNum(v.balance) && isNumOrNull(v.value) &&
    isNumOrNull(v.change5d) && isNumOrNull(v.change20d);
}

/** GET /api/stocks/flows: the stored investor flows of one symbol over 5 and 20 trading days; never calls a source. */
export async function getStockFlows(symbol: string): Promise<StockFlows> {
  const body = await readStocks(`/flows?symbol=${encodeURIComponent(symbol)}`);
  if (!isRecord(body) || typeof body.symbol !== 'string' || typeof body.configured !== 'boolean' ||
    typeof body.covered !== 'boolean' || typeof body.tracked !== 'boolean' ||
    !Array.isArray(body.investors) || !body.investors.every(isInvestorFlowWindow) ||
    !Array.isArray(body.shortSales) || !body.shortSales.every(isShortSaleWindow) ||
    !(body.lending === null || isLendingBalance(body.lending))) throw new Error(BAD_SHAPE);
  return {
    symbol: body.symbol, configured: body.configured, covered: body.covered, tracked: body.tracked,
    investors: body.investors, shortSales: body.shortSales, lending: body.lending,
  };
}

function isPerHorizon<T>(v: unknown, is: (x: unknown) => x is T): v is PerHorizon<T> {
  return Array.isArray(v) && v.length === 3 && v.every(is);
}

const isCount = (v: unknown): v is number => Number.isInteger(v) && (v as number) >= 0;
const isBoolOrNull = (v: unknown): v is boolean | null => v === null || typeof v === 'boolean';

function isBacktestScale(v: unknown, steps: 7 | 5): v is BacktestScale {
  const top = (steps - 1) / 2;
  return isRecord(v) && v.steps === steps && Array.isArray(v.grades) && v.grades.length === steps &&
    v.grades.every((g: unknown, i) => isRecord(g) && g.grade === top - i && isPerHorizon(g.count, isCount) &&
      isPerHorizon(g.mean, isNumOrNull) && isPerHorizon(g.excess, isNumOrNull) && isPerHorizon(g.hit, isNumOrNull)) &&
    isPerHorizon(v.ordered, isBoolOrNull) && isPerHorizon(v.spread, isNumOrNull);
}

/** True for a GradeBacktest answer: both scales with every grade, best first. */
export function isGradeBacktest(v: unknown): v is GradeBacktest {
  return isRecord(v) && typeof v.from === 'string' && typeof v.to === 'string' && isCount(v.symbols) &&
    isCount(v.rebalances) && (v.basis === '' || v.basis === 'mixed' || isGradeBasis(v.basis)) &&
    Array.isArray(v.factors) && v.factors.every((f) => GRADE_FACTORS.includes(f as GradeFactorId)) &&
    isPerHorizon(v.horizons, isCount) && isRecord(v.hold) && isPerHorizon(v.hold.count, isCount) &&
    isPerHorizon(v.hold.mean, isNumOrNull) && Array.isArray(v.scales) && v.scales.length === 2 &&
    isBacktestScale(v.scales[0], 7) && isBacktestScale(v.scales[1], 5) &&
    (v.recommended === 'seven' || v.recommended === 'five' || v.recommended === 'none' || v.recommended === 'insufficient');
}

/** GET /api/stocks/grades/backtest: walk-forward backtest of the account's grades on stored candles. */
export async function getGradeBacktest(): Promise<GradeBacktest> {
  const body = await readStocks('/grades/backtest');
  if (!isGradeBacktest(body)) throw new Error(BAD_SHAPE);
  return body;
}

export async function getStockAccounts(): Promise<ManualAccount[]> {
  const body = await readStocks('/accounts');
  if (!Array.isArray(body) || !body.every(isManualAccount)) throw new Error(BAD_SHAPE);
  return body.map(toManualAccount);
}

export async function createStockAccount(name: string): Promise<ManualAccount> {
  return readManualAccount(await stocksRequest('/accounts', {
    method: 'POST', headers: JSON_BODY_HEADERS, body: JSON.stringify({ name }),
  }));
}

export async function renameStockAccount(id: number, name: string): Promise<ManualAccount> {
  return readManualAccount(await stocksRequest(`/accounts/${encodeURIComponent(String(id))}`, {
    method: 'PATCH', headers: JSON_BODY_HEADERS, body: JSON.stringify({ name }),
  }));
}

export async function deleteStockAccount(id: number): Promise<void> {
  await stocksRequest(`/accounts/${encodeURIComponent(String(id))}`, { method: 'DELETE' });
}

export async function createManualTrade(input: ManualTradeInput): Promise<ManualTrade> {
  return readManualTrade(await stocksRequest('/manual-trades', {
    method: 'POST', headers: JSON_BODY_HEADERS, body: JSON.stringify(input),
  }));
}

export async function updateManualTrade(id: number, input: ManualTradeInput): Promise<ManualTrade> {
  return readManualTrade(await stocksRequest(`/manual-trades/${encodeURIComponent(String(id))}`, {
    method: 'PATCH', headers: JSON_BODY_HEADERS, body: JSON.stringify(input),
  }));
}

export async function deleteManualTrade(id: number): Promise<void> {
  await stocksRequest(`/manual-trades/${encodeURIComponent(String(id))}`, { method: 'DELETE' });
}

const STOCK_RULE_KINDS: readonly StockRuleKind[] = ['stopLoss', 'weightCap', 'earningsBlackout', 'cashFloor'];

function isStockRule(v: unknown): v is StockRule {
  return isRecord(v) && isNum(v.id) && STOCK_RULE_KINDS.includes(v.kind as StockRuleKind) && isStrOrNull(v.symbol) &&
    isNum(v.value) && isNumOrNull(v.cash);
}

/** Also rejects stored rule lists of another shape. */
export function isStockRuleList(v: unknown): v is StockRule[] {
  return Array.isArray(v) && v.every(isStockRule);
}

function toStockRule({ id, kind, symbol, value, cash }: StockRule): StockRule {
  return { id, kind, symbol, value, cash };
}

async function readStockRule(response: Response): Promise<StockRule> {
  const body = await readJson(response);
  if (!isStockRule(body)) throw new Error(BAD_SHAPE);
  return toStockRule(body);
}

/** GET /api/stocks/rules: the account's rules in creation order. */
export async function getStockRules(): Promise<StockRule[]> {
  const body = await readStocks('/rules');
  if (!isStockRuleList(body)) throw new Error(BAD_SHAPE);
  return body.map(toStockRule);
}

export async function createStockRule(input: StockRuleInput): Promise<StockRule> {
  return readStockRule(await stocksRequest('/rules', {
    method: 'POST', headers: JSON_BODY_HEADERS, body: JSON.stringify(input),
  }, STOCK_RULE_ERRORS));
}

export async function updateStockRule(id: number, input: StockRuleInput): Promise<StockRule> {
  return readStockRule(await stocksRequest(`/rules/${encodeURIComponent(String(id))}`, {
    method: 'PATCH', headers: JSON_BODY_HEADERS, body: JSON.stringify(input),
  }, STOCK_RULE_ERRORS));
}

export async function deleteStockRule(id: number): Promise<void> {
  await stocksRequest(`/rules/${encodeURIComponent(String(id))}`, { method: 'DELETE' }, STOCK_RULE_ERRORS);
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

// ---- search ----

/**
 * GET /api/search/suggest?q=: Google autocomplete for the search box. Unlike `request`, a
 * signed-out or offline start screen just gets no suggestions: 401 never triggers sign-in.
 */
export async function getSearchSuggestions(query: string, signal: AbortSignal): Promise<string[]> {
  const response = await fetch(`/api/search/suggest?q=${encodeURIComponent(query)}`, {
    headers: JSON_HEADERS,
    credentials: 'same-origin',
    signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
  });
  if (!response.ok) throw new ServerError(response.status);
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every((s) => typeof s === 'string')) throw new Error(BAD_SHAPE);
  return body;
}

// ---- hackathons ----

export function isHackathonSource(value: unknown): value is HackathonSource {
  return (HACKATHON_SOURCES as readonly unknown[]).includes(value);
}

export function isContestField(value: unknown): value is ContestField {
  return (CONTEST_FIELDS as readonly unknown[]).includes(value);
}

export function isContestTarget(value: unknown): value is ContestTarget {
  return (CONTEST_TARGETS as readonly unknown[]).includes(value);
}

function isHackathonAlias(v: unknown): v is HackathonAlias {
  return isRecord(v) && typeof v.id === 'string' && isHackathonSource(v.source) &&
    typeof v.url === 'string' && v.url.startsWith('https://');
}

function isHackathonPlace(v: unknown): v is HackathonPlace {
  return isRecord(v) && typeof v.country === 'string' && (v.country === '' || /^[A-Z]{2}$/.test(v.country)) &&
    typeof v.region === 'string' && typeof v.label === 'string';
}

function isHackathon(v: unknown): v is Hackathon {
  return isRecord(v) && typeof v.id === 'string' && isHackathonSource(v.source) && typeof v.title === 'string' &&
    typeof v.url === 'string' && v.url.startsWith('https://') && typeof v.host === 'string' &&
    typeof v.online === 'boolean' && Array.isArray(v.places) && v.places.every(isHackathonPlace) &&
    (typeof v.free === 'boolean' || v.free === null) &&
    isStringArray(v.tags) && typeof v.prize === 'string' &&
    Array.isArray(v.fields) && v.fields.length > 0 && v.fields.every(isContestField) &&
    (v.periodKind === 'apply' || v.periodKind === 'event' || v.periodKind === 'submission') &&
    (typeof v.start === 'string' || v.start === null) && typeof v.end === 'string' &&
    Array.isArray(v.targets) && v.targets.every(isContestTarget) &&
    Array.isArray(v.others) && v.others.every(isHackathonAlias) &&
    typeof v.addedAt === 'number' && Number.isFinite(v.addedAt) &&
    (typeof v.previousEnd === 'string' || v.previousEnd === null);
}

/** Also guards the stored hackathons cache, which may hold an older item shape. */
export function isHackathonList(v: unknown): v is HackathonList {
  return isRecord(v) && Array.isArray(v.items) && v.items.every(isHackathon) &&
    Array.isArray(v.failed) && v.failed.every(isHackathonSource);
}

/** GET /api/hackathons: all sources merged, soonest end first; `failed` lists sources serving stale items. */
export async function getHackathons(): Promise<HackathonList> {
  const response = await request('/api/hackathons', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!isHackathonList(body)) throw new Error(BAD_SHAPE);
  return {
    items: body.items.map(({ id, source, title, url, host, online, places, free, tags, prize, periodKind, fields, start, end,
      targets, others, addedAt, previousEnd }) =>
      ({ id, source, title, url, host, online, places: places.map(({ country, region, label }) => ({ country, region, label })),
        free, tags, prize, periodKind, fields: [...fields], start, end,
        targets: [...targets], others: others.map(({ id, source, url }) => ({ id, source, url })), addedAt, previousEnd })),
    failed: body.failed,
  };
}

const CONTEST_MARK_STATUSES: readonly unknown[] = ['interested', 'applied', 'hidden'] satisfies ContestMarkStatus[];

function isContestMark(v: unknown): v is ContestMark {
  return isRecord(v) && typeof v.id === 'string' && CONTEST_MARK_STATUSES.includes(v.status) &&
    typeof v.updatedAt === 'number' && Number.isFinite(v.updatedAt) && typeof v.title === 'string' &&
    typeof v.url === 'string' && (typeof v.end === 'string' || v.end === null);
}

/** A stored list of marks; one cached before marks kept their contest is dropped and fetched again. */
export function isContestMarkList(v: unknown): v is ContestMark[] {
  return Array.isArray(v) && v.every(isContestMark);
}

/** GET /api/contest-marks: this account's marks, latest first. */
export async function getContestMarks(): Promise<ContestMark[]> {
  const response = await request('/api/contest-marks', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!isContestMarkList(body)) throw new Error(BAD_SHAPE);
  return body.map(({ id, status, updatedAt, title, url, end }) => ({
    id, status, updatedAt, title, url: url.startsWith('https://') ? url : '', end,
  }));
}

/** What a mark keeps of its contest (`ContestMark.title`, `url`, `end`). */
export type ContestMarkSnapshot = Pick<ContestMark, 'title' | 'url' | 'end'>;

/**
 * PUT /api/contest-marks sets one mark with the contest as shown; a null status removes it. The title is cut and an
 * over-long link dropped to fit the server's limits (500 characters, 1000 bytes).
 */
export async function putContestMark(id: string, status: ContestMarkStatus | null, contest: ContestMarkSnapshot): Promise<void> {
  const url = new TextEncoder().encode(contest.url).length <= 1000 ? contest.url : '';
  const body = { id, status, title: [...contest.title].slice(0, 500).join(''), url, end: contest.end };
  await request('/api/contest-marks', { method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify(body) });
}

// ---- mail ----

export const MAIL_NOT_CONNECTED = '메일 계정이 연결되지 않았습니다. 다시 연결하세요.';
export const MAIL_LOGIN_FAILED = '메일 서버가 로그인을 거부했습니다. 아이디와 앱 비밀번호를 확인하세요.';
export const MICROSOFT_MAIL_NOT_CONFIGURED = '서버에 Microsoft 메일 연동이 설정되지 않았습니다.';
const MAIL_REQUEST_INVALID = '메일 서버 주소나 계정 정보가 올바르지 않습니다.';
const MAIL_TOO_MANY_REQUESTS = '메일 조회 요청이 너무 많습니다. 잠시 후 다시 시도하세요.';
const MAIL_MESSAGE_GONE = '메일을 찾을 수 없습니다. 목록을 새로 고치세요.';
/** A Gmail connected with the older metadata-only consent can list mail but not read bodies. */
export const MAIL_BODY_NEEDS_RECONNECT = '이 Gmail은 본문을 읽을 권한 없이 연결되어 있습니다. \'Gmail 다시 연결\'을 눌러 같은 계정으로 다시 동의하세요.';
// Bodies with inline images, and IMAP logins, take longer than other reads.
const MAIL_BODY_TIMEOUT_MS = 30_000;
const MAIL_IMAGE_TYPES: readonly unknown[] = [
  'image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif', 'image/bmp',
] satisfies MailImage['contentType'][];

/** Starts the Microsoft consent; the server redirects back to `/?mail=...&provider=microsoft#/mail`. */
export const MICROSOFT_MAIL_CONNECT_URL = '/api/mail/microsoft/connect';
/** Starts the Gmail-only Google consent; the server redirects back to `/?mail=...&provider=gmail#/mail`. */
export const GMAIL_CONNECT_URL = '/api/mail/gmail/connect';
/** `GmailAccount.id`: the Google account id (`sub`). */
export const GMAIL_ID_PATTERN = /^[0-9]{1,64}$/;

function isMailMessage(v: unknown): v is MailMessage {
  return isRecord(v) && typeof v.id === 'string' && typeof v.from === 'string' && typeof v.fromAddress === 'string' &&
    typeof v.subject === 'string' && typeof v.preview === 'string' && (v.date === null || typeof v.date === 'string') &&
    typeof v.unread === 'boolean' && typeof v.url === 'string' && (v.url === '' || v.url.startsWith('https://'));
}

/** Also guards the stored mail caches, after `getMailCache` fills fields older caches lack. */
export function isMailBox(v: unknown): v is MailBox {
  return isRecord(v) &&
    (v.unread === null || (typeof v.unread === 'number' && Number.isInteger(v.unread) && v.unread >= 0)) &&
    Array.isArray(v.messages) && v.messages.every(isMailMessage);
}

/** Copies only the known fields; a link that is not https is dropped so it can never open another scheme. */
function toMailBox({ unread, messages }: MailBox): MailBox {
  return {
    unread,
    messages: messages.map(({ id, from, fromAddress, subject, preview, date, unread: isUnread, url }) =>
      ({ id, from, fromAddress, subject, preview, date, unread: isUnread, url: url.startsWith('https://') ? url : '' })),
  };
}

/** request() with the mail statuses turned into fixed messages; the body is never read into an error. */
async function readMail<T>(
  path: string, init: RequestInit, errors: Readonly<Record<number, string>>, guard: (v: unknown) => v is T, copy: (v: T) => T,
): Promise<T> {
  let response: Response;
  try {
    response = await request(path, init);
  } catch (error) {
    const message = error instanceof ServerError ? errors[error.status] : undefined;
    if (message !== undefined) throw new Error(message);
    throw error;
  }
  const body = await readJson(response);
  if (!guard(body)) throw new Error(BAD_SHAPE);
  return copy(body);
}

function readMailBox(path: string, init: RequestInit, errors: Readonly<Record<number, string>>): Promise<MailBox> {
  return readMail(path, init, errors, isMailBox, toMailBox);
}

function isMailImage(v: unknown): v is MailImage {
  return isRecord(v) && typeof v.contentId === 'string' && MAIL_IMAGE_TYPES.includes(v.contentType) &&
    typeof v.data === 'string';
}

function isMailBody(v: unknown): v is MailBody {
  return isRecord(v) && (v.contentType === 'text' || v.contentType === 'html') && typeof v.content === 'string' &&
    Array.isArray(v.images) && v.images.every(isMailImage);
}

function readMailBody(path: string, init: RequestInit, errors: Readonly<Record<number, string>>): Promise<MailBody> {
  return readMail(path, { ...init, signal: AbortSignal.timeout(MAIL_BODY_TIMEOUT_MS) }, errors, isMailBody,
    ({ contentType, content, images }) => ({
      contentType, content, images: images.map(({ contentId, contentType: type, data }) => ({ contentId, contentType: type, data })),
    }));
}

/** GET /api/mail/gmail/{id}/messages/{messageId}: 403 when the consent is gone or cannot read bodies (older gmail.metadata). */
export function getGmailMessage(id: string, messageId: string): Promise<MailBody> {
  return readMailBody(`/api/mail/gmail/${encodeURIComponent(id)}/messages/${encodeURIComponent(messageId)}`,
    { headers: JSON_HEADERS }, { 403: MAIL_BODY_NEEDS_RECONNECT, 404: MAIL_NOT_CONNECTED });
}

/** GET /api/mail/microsoft/messages/{messageId}. */
export function getMicrosoftMessage(messageId: string): Promise<MailBody> {
  return readMailBody(`/api/mail/microsoft/messages/${encodeURIComponent(messageId)}`, { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 503: MICROSOFT_MAIL_NOT_CONFIGURED });
}

/** POST /api/mail/imap/messages/{uid}: the password travels only in this request body, as for the inbox. */
export function postImapMessage({ host, username, password }: ImapMailRequest, uid: string): Promise<MailBody> {
  return readMailBody(`/api/mail/imap/messages/${encodeURIComponent(uid)}`, {
    method: 'POST',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify({ host, username, password }),
  }, { 400: MAIL_REQUEST_INVALID, 403: MAIL_LOGIN_FAILED, 404: MAIL_MESSAGE_GONE, 429: MAIL_TOO_MANY_REQUESTS });
}

/** Path of the server's remote-image fetcher (`GET /api/mail/image?url=`); the mail frame may load images only from it. */
export const MAIL_IMAGE_PATH = '/api/mail/image';

function isGmailAccount(v: unknown): v is GmailAccount {
  return isRecord(v) && typeof v.id === 'string' && GMAIL_ID_PATTERN.test(v.id) && typeof v.email === 'string';
}

/** GET /api/mail/gmail: the Gmail accounts connected to this dashboard account, in connection order. */
export async function getGmailAccounts(): Promise<GmailAccount[]> {
  const response = await request('/api/mail/gmail', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isGmailAccount)) throw new Error(BAD_SHAPE);
  return body.map(({ id, email }) => ({ id, email }));
}

/** GET /api/mail/gmail/{id}/inbox: 403 when the consent is gone, 404 when the server no longer has this Gmail. */
export function getGmailInbox(id: string): Promise<MailBox> {
  return readMailBox(`/api/mail/gmail/${encodeURIComponent(id)}/inbox`, { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 404: MAIL_NOT_CONNECTED });
}

/** DELETE /api/mail/gmail/{id} removes that Gmail token. Resolves only on a 204. */
export async function disconnectGmail(id: string): Promise<void> {
  const response = await request(`/api/mail/gmail/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}

/** GET /api/mail/microsoft: 403 when no Microsoft account is connected, 503 when the server lacks the app. */
export function getMicrosoftMailBox(): Promise<MailBox> {
  return readMailBox('/api/mail/microsoft', { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 503: MICROSOFT_MAIL_NOT_CONFIGURED });
}

/** POST /api/mail/imap: the password travels only in this request body and is never repeated or logged. */
export function postImapMailBox({ host, username, password }: ImapMailRequest): Promise<MailBox> {
  return readMailBox('/api/mail/imap', {
    method: 'POST',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify({ host, username, password }),
  }, { 400: MAIL_REQUEST_INVALID, 403: MAIL_LOGIN_FAILED, 429: MAIL_TOO_MANY_REQUESTS });
}

/** DELETE /api/mail/microsoft removes this account's Microsoft token. Resolves only on a 204. */
export async function disconnectMicrosoftMail(): Promise<void> {
  const response = await request('/api/mail/microsoft', { method: 'DELETE' });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}

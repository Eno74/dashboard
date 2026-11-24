// Data model of the web app. Spec: docs/data-model.md.
// Timestamps are RFC 3339 strings unless noted.

// ---- ser8 server resources ----

/** The signed-in Google account (GET /api/auth/me). `id` is the server's account id. */
export interface Account {
  id: number;
  email: string;
}

/** One start-screen link. The list order is the display order. */
export interface Link {
  title: string;
  url: string;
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

/** Dashboard widget placement. The server stores it as an opaque document. */
export interface DashboardLayout {
  version: 1;
  widgets: WidgetInstance[];
  /** Breakpoint name (lg, md, sm, ...) → grid positions, in react-grid-layout form. */
  layouts: Record<string, GridItem[]>;
}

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
}

/**
 * An item passes when one of its sources (its own or a merged one in `others`) is not
 * hidden, at least one of its fields is shown (`event` only while `showEvents` is on, any
 * other field unless hidden), it has no targets or one of them is not hidden, it is free or
 * `freeOnly` is off, and it is online while `online` is on, offline with no place of a known
 * country, or has a place matching one of `places`. Sources, fields and targets are stored
 * as hidden so newly added ones show up; events are the exception and start hidden.
 */
export interface HackathonFilter {
  hiddenSources: HackathonSource[];
  /** Never holds `event`; `showEvents` decides it. */
  hiddenFields: ContestField[];
  hiddenTargets: ContestTarget[];
  online: boolean;
  /**
   * Picked places: a country code (`'KR'`, every region of it, including places whose
   * region is unknown) or `<country>:<region>` (`'KR:서울'`, `'US:California'`).
   */
  places: string[];
  freeOnly: boolean;
  /** Show notices that are not contests (`event` field); off unless picked. */
  showEvents: boolean;
}

/** 'month': titles in a full-height grid. 'agenda': compact grid with the selected day's events. */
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

// ---- stocks (DASHBOARD_STOCKS_EMAIL account only) ----

/** Currency used for a stock's prices, amounts and fees. */
export type StockCurrency = 'KRW' | 'USD';

/** Aggregation interval of stock chart candles. */
export type StockInterval = 'day' | 'week' | 'month';

/** Source of an account or trade. Only the manual ledger exists: no brokerage account is linked or read. */
export type StockBroker = 'manual';

/** Supported domestic and US market indices. */
export type MarketIndexCode = 'KOSPI' | 'KOSDAQ' | 'SPX' | 'COMP' | 'DJI';

/** Latest stock price with nullable previous-close changes in percent. */
export interface StockQuote {
  symbol: string;
  name: string;
  market: string;
  currency: StockCurrency;
  price: number;
  previousClose: number | null;
  change: number | null;
  changeRate: number | null;
  at: string | null;
}

/** OHLCV candle dated by the market's local trading day. */
export interface StockCandle {
  date: string;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

/** Listed stock matching a symbol or company-name search. */
export interface StockSearchResult {
  symbol: string;
  name: string;
  market: string;
}

/** Latest index value with an independent integration error. */
export interface MarketIndex {
  code: MarketIndexCode;
  name: string;
  value: number | null;
  change: number | null;
  changeRate: number | null;
  at: string | null;
  error: 'not-configured' | 'upstream' | null;
  /** Collected daily closes of about the last three months, oldest first; empty without a candle source. */
  history: IndexClose[];
}

/** One point of an index sparkline. */
export interface IndexClose {
  date: string;
  close: number;
}

/** Account position with nullable valuation and percentage return. */
export interface StockHolding {
  symbol: string;
  name: string;
  currency: StockCurrency;
  quantity: number;
  averagePrice: number;
  price: number | null;
  marketValue: number | null;
  profitLoss: number | null;
  profitRate: number | null;
}

/** Manually maintained account with its holdings valued at current quotes. */
export interface PortfolioAccount {
  id: string;
  broker: StockBroker;
  name: string;
  holdings: StockHolding[];
}

/** The session account's manual accounts and the current USD-to-KRW rate. */
export interface Portfolio {
  usdKrw: number | null;
  accounts: PortfolioAccount[];
}

/** Manually entered trade. */
export interface StockTrade {
  id: string;
  accountId: string;
  broker: StockBroker;
  date: string;
  symbol: string;
  name: string;
  side: 'buy' | 'sell';
  quantity: number;
  price: number | null;
  amount: number | null;
  fee: number | null;
  currency: StockCurrency;
}

/** The session account's trade history. */
export interface StockTradeList {
  trades: StockTrade[];
}

/** Kind of a per-symbol event: earnings release, dividend record date, or lock-up release. */
export type StockEventKind = 'earnings' | 'dividend' | 'lockup';

/** Upstream of stock events; 'toss' estimates US lock-ups from the listing date. */
export type StockEventSourceId = 'edgar' | 'alphavantage' | 'dart' | 'datagokr' | 'toss';

/** One dated event of a tracked symbol. `date` is the market-local date (Seoul or New York). */
export interface StockEvent {
  symbol: string;
  name: string;
  kind: StockEventKind;
  date: string;
  /** Projected from past reports or rules, not announced. */
  estimated: boolean;
  /** Earnings only: before the open or after the close. */
  timing: 'pre' | 'post' | null;
  /** Dividend per share in the symbol's currency. */
  amount: number | null;
  /** US ex-dividend date. */
  exDate: string | null;
  /** Shares released from lock-up. */
  shares: number | null;
  source: StockEventSourceId;
}

/** State of one upstream: 'unconfigured' means its server key is not set. */
export interface StockEventSource {
  id: StockEventSourceId;
  status: 'ok' | 'unconfigured' | 'pending' | 'failed';
  updatedAt: string | null;
}

/** Events of the stocks owner's watchlist and holdings, by date, and the state of every source. */
export interface StockEventList {
  events: StockEvent[];
  sources: StockEventSource[];
}

/** FRED series behind the market weather: 10Y−2Y curve, high-yield spread, VIX and the US 10-year yield. */
export type MarketSignalId = 'curve' | 'highYield' | 'vix' | 'us10y';

/** One daily FRED observation; `date` is the US date. */
export interface MarketPoint {
  date: string;
  value: number;
}

/** One risk signal. `value`, `date`, `change` and `risk` are null before the series is stored. */
export interface MarketWeatherSignal {
  id: MarketSignalId;
  /** FRED series id, e.g. `T10Y2Y`. */
  series: string;
  /** Percent (curve, spread, yield) or index points (VIX). */
  value: number | null;
  date: string | null;
  /** Change against the last observation at least 30 days before `date`. */
  change: number | null;
  /** Risk when curve < threshold, spread or VIX > threshold, or the 10-year `change` ≥ threshold. */
  threshold: number;
  risk: boolean | null;
  /** The last 92 days up to `date`, oldest first. */
  history: MarketPoint[];
}

/** 'clear' 0 risks, 'partly-cloudy' 1, 'rain' 2+; null unless every signal has a value. */
export type MarketWeatherKind = 'clear' | 'partly-cloudy' | 'rain';

/** GET /api/stocks/market-weather. `status` 'unconfigured': the server has no FRED_API_KEY. */
export interface MarketWeather {
  status: 'ok' | 'unconfigured' | 'pending' | 'failed';
  weather: MarketWeatherKind | null;
  risks: number;
  /** Oldest series fetch (RFC 3339); null until every series is stored. */
  updatedAt: string | null;
  /** Always the four signals in `MarketSignalId` order. */
  signals: MarketWeatherSignal[];
}

/** Sources of the auxiliary sentiment indicators (#24), each with its own key and status. */
export type SentimentSourceId = 'datagokr-options' | 'datagokr-index' | 'kis' | 'fred' | 'ecos';

/**
 * 'unconfigured': the server has no key for it; 'unregistered': data.go.kr 활용신청 is not approved yet;
 * 'pending': not fetched since the server started and nothing stored; 'failed': the last run failed
 * (stored points are still served).
 */
export type SentimentStatus = 'ok' | 'unconfigured' | 'unregistered' | 'pending' | 'failed';

export interface SentimentSource {
  id: SentimentSourceId;
  status: SentimentStatus;
  /** Last successful fetch since the server started (RFC 3339). */
  updatedAt: string | null;
}

/**
 * putCallVolume/putCallOpenInterest: KOSPI200 regular option put ÷ call (data.go.kr, a business day late);
 * vkospi; atmIv: KOSPI200 front-month at-the-money implied volatility (KIS, same day); vxn: Cboe Nasdaq-100
 * volatility; dram/flash: ECOS producer price index (2020=100, monthly, dated the 1st); stockIv: Cboe
 * single-stock volatility of `symbol`.
 */
export type SentimentIndicatorId =
  | 'putCallVolume' | 'putCallOpenInterest' | 'vkospi' | 'atmIv' | 'vxn' | 'dram' | 'flash' | 'stockIv';

export interface SentimentIndicator {
  id: SentimentIndicatorId;
  source: SentimentSourceId;
  series: string;
  /** Set for 'stockIv'. */
  symbol: string | null;
  /** Stored points, oldest first: the last 92 days (about 15 months for dram/flash); the newest is the value. */
  history: MarketPoint[];
}

/** GET /api/stocks/sentiment: auxiliary indicators only, never part of the grades. */
export interface MarketSentiment {
  sources: SentimentSource[];
  /** The fixed indicators in order, then 'stockIv' for each tracked US symbol Cboe covers. */
  indicators: SentimentIndicator[];
}

/** One KIS headline: title, press and time only (KIS gives no article link). `at` is RFC 3339. */
export interface StockNewsItem {
  id: string;
  symbol: string;
  name: string;
  title: string;
  press: string;
  at: string;
}

/**
 * GET /api/stocks/news. `configured`: the server has a KIS key. `tracked`: the session account tracks the
 * asked symbol (true for the account-wide list). `fetchedAt`: oldest last fetch of the listed symbols.
 */
export interface StockNewsList {
  configured: boolean;
  tracked: boolean;
  fetchedAt: string | null;
  items: StockNewsItem[];
}

/** Normalized broker investment opinion, most negative first. */
export type StockOpinion = 'strong-sell' | 'sell' | 'hold' | 'buy' | 'strong-buy';

/** One broker's latest opinion and target price in the stock's currency; `reportDate` is that report's date. */
export interface BrokerConsensus {
  broker: string;
  opinion: StockOpinion | null;
  targetPrice: number | null;
  reportDate: string | null;
}

/** Broker consensus of one stock on one Seoul date; `targetPrice` is the mean broker target. */
export interface ConsensusSnapshot {
  date: string;
  source: string;
  opinion: StockOpinion | null;
  targetPrice: number | null;
  eps12m: number | null;
  brokers: BrokerConsensus[];
}

/** One stored 12-month forward EPS estimate. */
export interface ConsensusPoint {
  date: string;
  value: number;
}

/** A move against the previous snapshot; `broker` null is the consensus itself. */
export type ConsensusChange = { date: string; broker: string | null; direction: 'up' | 'down' } & (
  | { field: 'opinion'; from: StockOpinion; to: StockOpinion }
  | { field: 'target' | 'eps'; from: number; to: number }
);

/**
 * Stored consensus of a stock: newest snapshot, EPS history (oldest first) and changes (newest first).
 * `covered` is whether the configured source serves this stock's market at all.
 */
export interface StockConsensus {
  symbol: string;
  currency: StockCurrency;
  configured: boolean;
  covered: boolean;
  latest: ConsensusSnapshot | null;
  epsHistory: ConsensusPoint[];
  changes: ConsensusChange[];
}

/** Seven-step grade: +3 very favorable to -3 very unfavorable. */
export type StockGradeValue = -3 | -2 | -1 | 0 | 1 | 2 | 3;

/** Grade factors in display order; equal weights. */
export type GradeFactorId = 'momentum' | 'revision' | 'value' | 'quality' | 'flow';

/**
 * `peers`: ranked among the account's tracked symbols; `universe`: among the grade universe of the
 * symbol's market (122 domestic large caps or the S&P 100) with the account's symbols there, for an
 * account tracking fewer than 10; `history`: against the symbol's own past year.
 */
export type GradeBasis = 'peers' | 'history' | 'universe';

/**
 * Inputs behind a factor, as fractions (0.12 = 12%); `eps12m` (consensus 12-month forward) and
 * `epsTrailing` (fundamentals) are in the stock's currency, `roe` is a fraction. `netBuy20d` and
 * `netBuy5d` are the foreign and institutional net buying over the 20 and 5 trading days before the
 * graded day, as fractions of the traded value.
 */
export type GradeMetric =
  | 'return12m1m' | 'earningsYield' | 'eps12m' | 'epsTrailing' | 'roe'
  | 'epsRevision' | 'targetRevision' | 'netBuy20d' | 'netBuy5d';

/**
 * One factor of a grade. `ok` has a percentile (1 = most favorable) and its basis; `accumulating`:
 * still building up, `remaining` more days to the next requirement, which `waitFor` names (`history`:
 * own past values to rank against, trading days; `input`: the input history the value needs, calendar
 * days of consensus for revision, trading days otherwise); `no-data`: this symbol lacks it that day;
 * `no-source`: the server has no feed for it (revision and flow of US stocks; grades of the previous
 * model also say so for quality and domestic flows).
 */
export interface GradeFactor {
  id: GradeFactorId;
  status: 'ok' | 'accumulating' | 'no-data' | 'no-source';
  percentile: number | null;
  basis: GradeBasis | null;
  metrics: Partial<Record<GradeMetric, number>>;
  /** Days still needed when `accumulating`, else null. */
  remaining: number | null;
  /** What an `accumulating` factor waits for, else null. */
  waitFor: 'history' | 'input' | null;
}

/** The grade of one trading day. */
export interface GradePoint {
  date: string;
  grade: StockGradeValue;
}

/**
 * Newest grade of one symbol. `score` (0..1, 1 best) is the rank of the factor mean;
 * `rank` (1 best) and `count` are among the peers, or `count` own past days for basis `history`.
 * `nextUp` is the score that reaches the next grade, `fallBelow` the score under which this one
 * drops (null at the ends). `direction` compares with `monthAgo`, the grade 30 days earlier.
 * `preview`: computed on request for a symbol the account does not track, against its tracked ones
 * (counted in `count` with it): newest day only, no hysteresis (`fallBelow` is the band's lower bound),
 * no `monthAgo` and no history.
 */
export interface StockGrade {
  symbol: string;
  date: string;
  grade: StockGradeValue;
  score: number;
  basis: GradeBasis;
  rank: number | null;
  count: number;
  nextUp: number | null;
  fallBelow: number | null;
  monthAgo: GradePoint | null;
  direction: 'up' | 'down' | 'same' | null;
  factors: GradeFactor[];
  preview: boolean;
}

/** One symbol's grade; null when it has none (too few candles). */
export interface StockGradeOne {
  symbol: string;
  grade: StockGrade | null;
}

/** Newest grades of the account's tracked symbols, best first. */
export interface StockGradeList {
  grades: StockGrade[];
}

/** Stored grades of one symbol over the last six months, oldest first. */
export interface StockGradeHistory {
  symbol: string;
  points: GradePoint[];
}

/** Figures of a fundamentals snapshot; each null one has its reason in `missing`. */
export type FundamentalField =
  | 'price' | 'shares' | 'marketCap' | 'eps' | 'bps' | 'dps'
  | 'per' | 'pbr' | 'dividendYield' | 'roe' | 'foreignRate';

/**
 * Why a fundamentals figure is null: the source's key is not set, the source does not list the stock,
 * the market has no such figure (US foreign ownership), the source has no figure for the stock,
 * EPS at or below zero (no PER), BPS at or below zero (no PBR or ROE), or the source failed.
 */
export type FundamentalReason =
  | 'not-configured' | 'not-covered' | 'not-applicable' | 'no-data' | 'deficit' | 'impaired' | 'upstream';

/**
 * Stored fundamentals of one stock on one Seoul date, in its currency. `dividendYield`, `roe` and
 * `foreignRate` are percentages. `period` is the fiscal year of the DART business report (KR).
 */
export interface FundamentalsSnapshot {
  date: string;
  currency: StockCurrency;
  price: number | null;
  shares: number | null;
  marketCap: number | null;
  eps: number | null;
  bps: number | null;
  dps: number | null;
  per: number | null;
  pbr: number | null;
  dividendYield: number | null;
  roe: number | null;
  foreignRate: number | null;
  period: string | null;
  quoteSource: string;
  /** Source of EPS, BPS and dividend per share: `dart` (KR) or `kis` (US). */
  statementSource: string | null;
  missing: Partial<Record<FundamentalField, FundamentalReason>>;
}

/** Stored fundamentals of a stock; `tracked` is whether the account watches or holds it. */
export interface StockFundamentals {
  symbol: string;
  currency: StockCurrency;
  configured: boolean;
  tracked: boolean;
  latest: FundamentalsSnapshot | null;
}

/** Net buying by investor type over `days` trading days `from`..`to`, in KRW. */
export interface InvestorFlowWindow {
  days: number;
  from: string;
  to: string;
  individual: number;
  foreign: number;
  institution: number;
  tradedValue: number;
}

/** Short selling over `days` trading days; `share` is the percent of the volume sold short. */
export interface ShortSaleWindow {
  days: number;
  from: string;
  to: string;
  volume: number;
  shortVolume: number;
  share: number | null;
}

/** Newest lending balance in shares (`value` in KRW) and its change over 5 and 20 trading days. */
export interface LendingBalance {
  date: string;
  balance: number;
  value: number | null;
  change5d: number | null;
  change20d: number | null;
}

/**
 * Stored investor flows of a stock. `covered`: its market has a source (domestic stocks only);
 * windows are the complete 5- and 20-day ones, shortest first.
 */
export interface StockFlows {
  symbol: string;
  configured: boolean;
  covered: boolean;
  tracked: boolean;
  investors: InvestorFlowWindow[];
  shortSales: ShortSaleWindow[];
  lending: LendingBalance | null;
}

/** One value per backtest horizon: 1, 2 and 3 months. */
export type PerHorizon<T> = [T, T, T];

/** Forward returns of one grade per horizon, as fractions; null without observations. */
export interface BacktestGrade {
  grade: StockGradeValue;
  count: PerHorizon<number>;
  mean: PerHorizon<number | null>;
  /** Mean return minus the same date's hold return. */
  excess: PerHorizon<number | null>;
  /** Share of observations beating the same date's hold return. */
  hit: PerHorizon<number | null>;
}

/**
 * One grade scale: seven steps, or five (±3 merged into ±2), best grade first. `ordered`: the excess
 * return falls strictly from the best to the worst grade with 20+ observations; null under three such
 * grades. `spread` is the best such grade's excess minus the worst's.
 */
export interface BacktestScale {
  steps: 7 | 5;
  grades: BacktestGrade[];
  ordered: PerHorizon<boolean | null>;
  spread: PerHorizon<number | null>;
}

/**
 * Walk-forward backtest of the account's grades on stored daily candles, momentum and chart only.
 * Every 21 trading days each graded symbol is bought at the next close and held `horizons` trading
 * days; `hold` holds every graded symbol in equal weight.
 */
export interface GradeBacktest {
  from: string;
  to: string;
  symbols: number;
  rebalances: number;
  basis: GradeBasis | 'mixed' | '';
  factors: GradeFactorId[];
  horizons: PerHorizon<number>;
  hold: { count: PerHorizon<number>; mean: PerHorizon<number | null> };
  scales: [BacktestScale, BacktestScale];
  recommended: 'seven' | 'five' | 'none' | 'insufficient';
}

/** Manually maintained brokerage account owned by the signed-in user. */
export interface ManualAccount {
  id: number;
  name: string;
}

/** Complete input for creating or replacing a manually entered trade. */
export interface ManualTradeInput {
  accountId: number;
  date: string;
  symbol: string;
  side: 'buy' | 'sell';
  quantity: number;
  price: number;
  fee: number;
}

/** Stored manual trade with its server-issued ID. */
export interface ManualTrade extends ManualTradeInput {
  id: number;
}

/**
 * 'stopLoss': loss % from the average price; 'weightCap': max % of the priced holdings; 'earningsBlackout':
 * no new buys this many days before an earnings date; 'cashFloor': min cash % of holdings plus cash.
 */
export type StockRuleKind = 'stopLoss' | 'weightCap' | 'earningsBlackout' | 'cashFloor';

/** Complete input for creating or replacing a rule (POST/PATCH /api/stocks/rules). */
export interface StockRuleInput {
  kind: StockRuleKind;
  /** Null covers every holding (every tracked symbol for earningsBlackout); a symbol's own rule replaces it. Always null for cashFloor. */
  symbol: string | null;
  value: number;
  /** Won cash weighed by cashFloor; null for every other kind. */
  cash: number | null;
}

/** Stored rule with its server-issued ID. */
export interface StockRule extends StockRuleInput {
  id: number;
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

/**
 * Dev-Event (Korean curated list, `대회` items), Devpost (online), Devfolio, Unstop,
 * MLH (online events), Contest Korea (IT contests), Linkareer (student contests),
 * ThinkGood (씽굿), All-Con (올콘) and Wevity (위비티).
 */
export type HackathonSource =
  | 'devevent'
  | 'devpost'
  | 'devfolio'
  | 'unstop'
  | 'mlh'
  | 'contestkorea'
  | 'linkareer'
  | 'thinkgood'
  | 'allcon'
  | 'wevity';

/** What `start`..`end` spans: registration, the event itself, or the submission window. */
export type HackathonPeriodKind = 'apply' | 'event' | 'submission';

/**
 * Contest field. 'hackathon': hackathons and other development contests; 'it': IT·SW·game
 * contests that are not hackathons; 'science': science·engineering·data·AI; 'idea': planning·
 * idea·startup·marketing; 'design': design·video·photo·art·character; 'etc': everything else;
 * 'event': a notice that is not a contest (promotion, race, call for members), never with
 * another field.
 */
export type ContestField = 'hackathon' | 'it' | 'science' | 'idea' | 'design' | 'etc' | 'event';

/** Who may enter: 'teen' (초·중·고·청소년), 'university' (대학·대학원생), 'adult' (일반인·직장인). */
export type ContestTarget = 'teen' | 'university' | 'adult';

/** The same contest as listed by another source, merged into one item. */
export interface HackathonAlias {
  id: string;
  source: HackathonSource;
  /** https URL of that source's page. */
  url: string;
}

/** One open or upcoming contest (hackathons included) gathered by the server; read-only. */
export interface Hackathon {
  /** `<source>:<upstream id or url>`; unique within a list. */
  id: string;
  source: HackathonSource;
  title: string;
  /** https URL of the event page. */
  url: string;
  /** Organizer; '' when the source gives none. */
  host: string;
  online: boolean;
  /** Offline venues. Empty for online-only events and offline ones without a known place. */
  places: HackathonPlace[];
  /** null when the source does not say (Devpost). */
  free: boolean | null;
  /** Topic tags (Dev-Event) or themes (Devpost). */
  tags: string[];
  /** Prize as plain text, e.g. '$100,000'; '' when none is given. */
  prize: string;
  periodKind: HackathonPeriodKind;
  /** One or more fields, never empty; hackathon-only sources give ['hackathon']. */
  fields: ContestField[];
  /** `YYYY-MM-DD` when the source gives no time, otherwise RFC 3339 with +09:00. */
  start: string | null;
  /** Same format as `start`; a date-only end lasts until 24:00 Asia/Seoul of that day. */
  end: string;
  /** In the order teen, university, adult, no repeats; [] when the source does not say, all three for 누구나. */
  targets: ContestTarget[];
  /** Other sources listing the same contest, merged into this item; [] when none. */
  others: HackathonAlias[];
  /** Unix ms the server first saw the contest; 0 when it was already listed when tracking began. */
  addedAt: number;
  /** `end` before it changed within the last 14 days; null when it did not. */
  previousEnd: string | null;
}

export type ContestMarkStatus = 'interested' | 'applied' | 'hidden';

/** GET/PUT /api/contest-marks: a mark an account puts on a contest, saved on the server. */
export interface ContestMark {
  /** `Hackathon.id` (or the id of one of its `others`). */
  id: string;
  status: ContestMarkStatus;
  /** Unix ms. */
  updatedAt: number;
  /** The contest as it was when marked, so the mark still shows after the contest leaves the list; '' when not saved. */
  title: string;
  /** https link, '' when not saved. */
  url: string;
  /** `Hackathon.end` when marked, null when not saved. */
  end: string | null;
}

/** One offline venue. */
export interface HackathonPlace {
  /** ISO 3166-1 alpha-2 code, e.g. 'KR', 'US'; '' when the country could not be identified. */
  country: string;
  /**
   * KR: one of the 17 short 시/도 names (서울 부산 대구 인천 광주 대전 울산 세종 경기 강원 충북 충남 전북 전남 경북 경남 제주).
   * Elsewhere the state/province in English, US and CA abbreviations expanded ('California', 'Ontario'). '' when unknown.
   */
  region: string;
  /** Place as the source gives it, for display: '서울 강남구', 'London, Ontario'. */
  label: string;
}

/** GET /api/hackathons: items ending soonest first; `failed` lists sources whose latest fetch failed. */
export interface HackathonList {
  items: Hackathon[];
  failed: HackathonSource[];
}

/** Gmail and Microsoft connect through their own OAuth on the server; naver and imap use an app password kept in this browser. */
export type MailProvider = 'gmail' | 'microsoft' | 'naver' | 'imap';

/**
 * One mailbox listed on this device (`dashboard:mailAccounts:<accountId>`). Never holds a password:
 * IMAP app passwords live encrypted in IndexedDB `dashboard-mail` under the same id.
 */
export interface MailAccount {
  /** Browser-made UUID; also the key of its cache and password. */
  id: string;
  provider: MailProvider;
  /** Display name chosen by the user, 1-40 characters. */
  label: string;
  /** IMAP host (`imap.naver.com` for naver); '' for gmail and microsoft. */
  host: string;
  /** IMAP login name; for gmail the connected `GmailAccount.id`; '' for microsoft. */
  username: string;
}

/** GET /api/mail/gmail: a Gmail mailbox connected to this dashboard account, independent of the login Google account. */
export interface GmailAccount {
  /** Google account id (`sub`), digits only. */
  id: string;
  /** Gmail address, shown as the default label. */
  email: string;
}

/** One inbox message summary with a one-line plain-text preview of the body; the full body comes as `MailBody` when opened. */
export interface MailMessage {
  /** Provider message id (IMAP: UID), unique within its mailbox. */
  id: string;
  /** Sender display name, or the address when there is no name. */
  from: string;
  /** Sender address; '' when unknown. */
  fromAddress: string;
  /** '' when the message has no subject. */
  subject: string;
  /** Start of the body as plain text on one line (whitespace collapsed, HTML stripped), at most 200 characters; '' when none. */
  preview: string;
  /** RFC 3339 receive time; null when the provider gave none that parses. */
  date: string | null;
  unread: boolean;
  /** https link that opens the message in the provider's webmail; '' when there is none (IMAP). */
  url: string;
}

/** GET /api/mail/gmail, GET /api/mail/microsoft, POST /api/mail/imap: newest first, at most 20. */
export interface MailBox {
  /** Unread messages in the inbox; null when the provider did not report it. */
  unread: number | null;
  messages: MailMessage[];
}

/**
 * GET /api/mail/gmail/{id}/messages/{messageId}, GET /api/mail/microsoft/messages/{messageId},
 * POST /api/mail/imap/messages/{uid}: the full body of one opened message, attachments excluded.
 * Kept only in memory while the mail page is open, never in browser storage.
 */
export interface MailBody {
  /** 'html' is untrusted markup, shown only sanitized in a sandboxed frame. */
  contentType: 'text' | 'html';
  /** The body decoded to text, at most 4 MiB of UTF-8; '' when the message has no text part. */
  content: string;
  /** Inline images the HTML references as `cid:<contentId>`; [] for text. */
  images: MailImage[];
}

/** One inline (cid:) image of an HTML body: a raster type, never SVG. */
export interface MailImage {
  /** Content-ID without angle brackets. */
  contentId: string;
  contentType: 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp' | 'image/avif' | 'image/bmp';
  /** Standard base64 of the image bytes. */
  data: string;
}

/** POST /api/mail/imap and POST /api/mail/imap/messages/{uid} body. Port is always 993 (implicit TLS). */
export interface ImapMailRequest {
  host: string;
  username: string;
  password: string;
}

// Wires the page to its data sources. This is the only place that imports
// sources, so widgets stay independent of them (docs/architecture.md section 2).
// There is no background process on the web: the open page itself refreshes
// the caches, on start and then on a timer while the page is visible.
import { adoptLegacyCalendarViews, adoptLegacyLayout, settings } from './lib/cache.ts';
import { isRefreshTargetActive, registerRefreshers } from './lib/refresh.ts';
import {
  activeAccount,
  canRefresh,
  checkSession,
  consumeLoginResult,
  getSession,
  subscribeSession,
  watchSession,
} from './lib/session.ts';
import {
  refreshCalendar,
  refreshContestMarks,
  refreshCrypto,
  refreshEconomy,
  refreshHackathons,
  refreshLinks,
  refreshMail,
  refreshMealsFor,
  refreshMemo,
  refreshServer,
  refreshStocksEvents,
  refreshStocksGrades,
  refreshStocksLedger,
  refreshStocksMarket,
  refreshStocksPortfolio,
  refreshStocksRules,
  refreshStocksWeather,
  refreshTimetableFor,
  refreshTimetableSettings,
  refreshTodos,
} from './sources/server/index.ts';
import { refreshWeather, WEATHER_REFRESH_MINUTES } from './sources/weather/index.ts';

const SERVER_PERIOD_MS = 15 * 60_000;
const WEATHER_PERIOD_MS = WEATHER_REFRESH_MINUTES * 60_000;
// The timer checks once a minute, so these leave 5 seconds of slack.
const STOCKS_MARKET_PERIOD_MS = 55_000;
const STOCKS_PORTFOLIO_PERIOD_MS = 295_000;
/** Mail summaries; also covered by every server refresh, which restarts this period. */
const MAIL_PERIOD_MS = 295_000;
/** Crypto trades around the clock; its own timer polls while a crypto widget is on screen. */
const CRYPTO_PERIOD_MS = 10_000;
/** How often the timer checks whether a source is due. */
const CHECK_MS = 60_000;

/**
 * Registers the refreshers and starts the periodic refresh. Sources are
 * independent: each refresh runs on its own and records its own failure.
 * Returns a function that stops everything.
 */
export function startApp(): () => void {
  adoptLegacyLayout();
  adoptLegacyCalendarViews();
  consumeLoginResult();
  const unwatchSession = watchSession();
  registerRefreshers({
    links: () => canRefresh() ? refreshLinks() : Promise.resolve(false),
    memo: () => canRefresh() ? refreshMemo() : Promise.resolve(false),
    timetable: (options) => canRefresh() ? refreshTimetableFor(options) : Promise.resolve(false),
    timetableSettings: () => canRefresh() ? refreshTimetableSettings() : Promise.resolve(false),
    calendar: () => canRefresh() ? refreshCalendar() : Promise.resolve(false),
    meals: refreshMealsFor,
    todos: () => canRefresh() ? refreshTodos() : Promise.resolve(false),
    stocksMarket: () => canRefresh() ? refreshStocksMarket() : Promise.resolve(false),
    stocksPortfolio: () => canRefresh() ? refreshStocksPortfolio() : Promise.resolve(false),
    stocksLedger: () => canRefresh() ? refreshStocksLedger() : Promise.resolve(false),
    stocksEvents: () => canRefresh() ? refreshStocksEvents() : Promise.resolve(false),
    stocksWeather: () => canRefresh() ? refreshStocksWeather() : Promise.resolve(false),
    stocksGrades: () => canRefresh() ? refreshStocksGrades() : Promise.resolve(false),
    stocksRules: () => canRefresh() ? refreshStocksRules() : Promise.resolve(false),
    crypto: () => canRefresh() ? refreshCrypto() : Promise.resolve(false),
    economy: () => canRefresh() ? refreshEconomy() : Promise.resolve(false),
    hackathons: () => canRefresh() ? refreshHackathons() : Promise.resolve(false),
    contestMarks: () => canRefresh() ? refreshContestMarks() : Promise.resolve(false),
    mail: (options) => canRefresh() ? refreshMail(options) : Promise.resolve(false),
  });

  let serverAt = 0;
  let weatherAt = 0;
  let stocksMarketAt = 0;
  let stocksPortfolioAt = 0;
  let mailAt = 0;
  let checkedAt = Date.now();
  let refreshedFor: string | null = null;
  const unsubscribeSession = subscribeSession(() => {
    const account = activeAccount();
    const key = canRefresh() && account !== null ? `${getSession().kind}:${account.id}` : null;
    if (key !== null && key !== refreshedFor) {
      refreshedFor = key;
      serverAt = Date.now();
      mailAt = serverAt;
      void refreshServer();
    } else if (key === null) {
      refreshedFor = null;
    }
  });
  void checkSession();
  const refreshDue = () => {
    if (document.hidden) return;
    const now = Date.now();
    if (getSession().kind === 'offline' && now - checkedAt >= CHECK_MS) {
      checkedAt = now;
      void checkSession();
    }
    if (canRefresh() && now - serverAt >= SERVER_PERIOD_MS) {
      serverAt = now;
      mailAt = now;
      void refreshServer();
    }
    if (canRefresh() && isRefreshTargetActive('stocksMarket') && now - stocksMarketAt >= STOCKS_MARKET_PERIOD_MS) {
      stocksMarketAt = now;
      void refreshStocksMarket();
    }
    if (canRefresh() && isRefreshTargetActive('stocksPortfolio') &&
      now - stocksPortfolioAt >= STOCKS_PORTFOLIO_PERIOD_MS) {
      stocksPortfolioAt = now;
      void refreshStocksPortfolio();
    }
    if (canRefresh() && isRefreshTargetActive('mail') && now - mailAt >= MAIL_PERIOD_MS) {
      mailAt = now;
      void refreshMail();
    }
    if (now - weatherAt >= WEATHER_PERIOD_MS) {
      weatherAt = now;
      void refreshWeather();
    }
  };

  // A changed weather location re-fetches right away; other settings do not.
  let location = JSON.stringify(settings.get().weatherLocation);
  const unwatch = settings.subscribe(() => {
    const next = JSON.stringify(settings.get().weatherLocation);
    if (next === location) return;
    location = next;
    weatherAt = Date.now();
    void refreshWeather();
  });

  refreshDue();
  const timer = window.setInterval(refreshDue, CHECK_MS);
  const cryptoTimer = window.setInterval(() => {
    if (!document.hidden && canRefresh() && isRefreshTargetActive('crypto')) void refreshCrypto();
  }, CRYPTO_PERIOD_MS);
  document.addEventListener('visibilitychange', refreshDue);

  return () => {
    window.clearInterval(timer);
    window.clearInterval(cryptoTimer);
    document.removeEventListener('visibilitychange', refreshDue);
    unwatch();
    unsubscribeSession();
    unwatchSession();
  };
}

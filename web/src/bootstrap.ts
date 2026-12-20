// Wires the page to its data sources. This is the only place that imports
// sources, so widgets stay independent of them (docs/architecture.md section 2).
// There is no background process on the web: the open page itself refreshes
// the caches, on start and then on a timer while the page is visible.
import { adoptLegacyCalendarViews, adoptLegacyLayout, settings } from './lib/cache.ts';
import { isRefreshTargetActive, registerRefreshers } from './lib/refresh.ts';
import { getServerReach, probeServer, subscribeServerReach } from './lib/serverReach.ts';
import {
  activeAccount,
  canRefresh,
  checkSession,
  getSession,
  subscribeSession,
  watchSession,
} from './lib/session.ts';
import {
  refreshCalendar,
  refreshContestHarness,
  refreshActiveCustomApiData,
  refreshContestMarks,
  refreshCrypto,
  refreshCustomApiDataFor,
  refreshCustomApis,
  refreshEconomy,
  refreshGithubRepos,
  refreshHackathons,
  refreshLinks,
  refreshLinkStatus,
  refreshMail,
  refreshMealsFor,
  refreshMemo,
  refreshServer,
  refreshStocksLink,
  refreshServerStatus,
  refreshStocksSummary,
  refreshTimetableFor,
  refreshTheme,
  refreshTimetableSettings,
  refreshTodos,
} from './sources/server/index.ts';
import { refreshWeather, WEATHER_REFRESH_MINUTES } from './sources/weather/index.ts';

const SERVER_PERIOD_MS = 15 * 60_000;
const WEATHER_PERIOD_MS = WEATHER_REFRESH_MINUTES * 60_000;
// The timer checks once a minute, so these leave 5 seconds of slack.
const STOCKS_SUMMARY_PERIOD_MS = 55_000;
/** The server reads its own machine once a minute. */
const SERVER_STATUS_PERIOD_MS = 55_000;
/** The server checks each link every 5 minutes; a shown links widget reads the results about once a minute. */
const LINK_STATUS_PERIOD_MS = 55_000;
/** The server pulls the contest harness every 5 minutes; a shown widget or contests page reads it about once a minute. */
const CONTEST_HARNESS_PERIOD_MS = 55_000;
/** Answers of shown custom API widgets; the server serves each from its cache within the source's own interval. */
const CUSTOM_API_PERIOD_MS = 55_000;
/** Mail summaries; also covered by every server refresh, which restarts this period. */
const MAIL_PERIOD_MS = 295_000;
/** Crypto trades around the clock; its own timer polls while a crypto widget is on screen. */
const CRYPTO_PERIOD_MS = 10_000;
/** How often the timer checks whether a source is due. */
const CHECK_MS = 60_000;
/**
 * Least time between two full refreshes after outages. Without it, a connection
 * that keeps failing part of each refresh ends an "outage" on every answer and
 * starts the next full refresh at once, a loop of thousands of requests a minute.
 */
const RECOVERY_REFRESH_GAP_MS = 60_000;

/**
 * Registers the refreshers and starts the periodic refresh. Sources are
 * independent: each refresh runs on its own and records its own failure.
 * Returns a function that stops everything.
 */
export function startApp(): () => void {
  adoptLegacyLayout();
  adoptLegacyCalendarViews();
  const unwatchSession = watchSession();
  registerRefreshers({
    links: () => canRefresh() ? refreshLinks() : Promise.resolve(false),
    linkStatus: () => canRefresh() ? refreshLinkStatus() : Promise.resolve(false),
    memo: () => canRefresh() ? refreshMemo() : Promise.resolve(false),
    timetable: (options) => canRefresh() ? refreshTimetableFor(options) : Promise.resolve(false),
    timetableSettings: () => canRefresh() ? refreshTimetableSettings() : Promise.resolve(false),
    calendar: () => canRefresh() ? refreshCalendar() : Promise.resolve(false),
    meals: refreshMealsFor,
    todos: () => canRefresh() ? refreshTodos() : Promise.resolve(false),
    stocksLink: () => canRefresh() ? refreshStocksLink() : Promise.resolve(false),
    stocksSummary: () => canRefresh() ? refreshStocksSummary() : Promise.resolve(false),
    crypto: () => canRefresh() ? refreshCrypto() : Promise.resolve(false),
    economy: () => canRefresh() ? refreshEconomy() : Promise.resolve(false),
    githubRepos: () => canRefresh() ? refreshGithubRepos() : Promise.resolve(false),
    hackathons: () => canRefresh() ? refreshHackathons() : Promise.resolve(false),
    contestMarks: () => canRefresh() ? refreshContestMarks() : Promise.resolve(false),
    contestHarness: () => canRefresh() ? refreshContestHarness() : Promise.resolve(false),
    mail: (options) => canRefresh() ? refreshMail(options) : Promise.resolve(false),
    serverStatus: () => canRefresh() ? refreshServerStatus() : Promise.resolve(false),
    customApis: () => canRefresh() ? refreshCustomApis() : Promise.resolve(false),
    customApiData: (options) => canRefresh() ? refreshCustomApiDataFor(options) : Promise.resolve(false),
    theme: () => canRefresh() ? refreshTheme() : Promise.resolve(false),
  });

  let serverAt = 0;
  let weatherAt = 0;
  let stocksSummaryAt = 0;
  let mailAt = 0;
  let serverStatusAt = 0;
  let contestHarnessAt = 0;
  let linkStatusAt = 0;
  let customApiAt = 0;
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

  // Back from an outage: every source fetches again, so no widget waits up to a full period;
  // at most once per RECOVERY_REFRESH_GAP_MS, later ones wait for the end of the gap.
  let recoveryTimer: number | null = null;
  const refreshAfterOutage = () => {
    recoveryTimer = null;
    if (getServerReach().downSince !== null || !canRefresh()) return;
    serverAt = Date.now();
    mailAt = serverAt;
    void refreshServer();
  };
  let down = getServerReach().downSince !== null;
  const unsubscribeReach = subscribeServerReach(() => {
    const wasDown = down;
    down = getServerReach().downSince !== null;
    if (!wasDown || down) return;
    // A session that could not be checked during the outage refreshes through its own change above.
    if (getSession().kind !== 'allowed') {
      void checkSession();
    } else if (canRefresh() && recoveryTimer === null) {
      recoveryTimer = window.setTimeout(refreshAfterOutage, Math.max(0, serverAt + RECOVERY_REFRESH_GAP_MS - Date.now()));
    }
  });

  const refreshDue = () => {
    if (document.hidden) return;
    const now = Date.now();
    // While the server is down nothing else polls it; this notices it coming back.
    if (getServerReach().downSince !== null) void probeServer();
    if (getSession().kind === 'offline' && now - checkedAt >= CHECK_MS) {
      checkedAt = now;
      void checkSession();
    }
    if (canRefresh() && now - serverAt >= SERVER_PERIOD_MS) {
      serverAt = now;
      mailAt = now;
      void refreshServer();
    }
    // The server caches the summary for a minute, so the card asks about as often.
    if (canRefresh() && isRefreshTargetActive('stocksSummary') && now - stocksSummaryAt >= STOCKS_SUMMARY_PERIOD_MS) {
      stocksSummaryAt = now;
      void refreshStocksSummary();
    }
    if (canRefresh() && isRefreshTargetActive('mail') && now - mailAt >= MAIL_PERIOD_MS) {
      mailAt = now;
      void refreshMail();
    }
    if (canRefresh() && isRefreshTargetActive('serverStatus') && now - serverStatusAt >= SERVER_STATUS_PERIOD_MS) {
      serverStatusAt = now;
      void refreshServerStatus();
    }
    if (canRefresh() && isRefreshTargetActive('linkStatus') && now - linkStatusAt >= LINK_STATUS_PERIOD_MS) {
      linkStatusAt = now;
      void refreshLinkStatus();
    }
    if (canRefresh() && isRefreshTargetActive('customApiData') && now - customApiAt >= CUSTOM_API_PERIOD_MS) {
      customApiAt = now;
      void refreshActiveCustomApiData();
    }
    if (canRefresh() && isRefreshTargetActive('contestHarness') && now - contestHarnessAt >= CONTEST_HARNESS_PERIOD_MS) {
      contestHarnessAt = now;
      void refreshContestHarness();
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
    if (recoveryTimer !== null) window.clearTimeout(recoveryTimer);
    document.removeEventListener('visibilitychange', refreshDue);
    unwatch();
    unsubscribeReach();
    unsubscribeSession();
    unwatchSession();
  };
}

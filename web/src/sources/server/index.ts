// Refreshes the caches of data owned by this page's server. Each resource is
// refreshed on its own, so one failing resource cannot stop the others.
import {
  CRYPTO_MAX_MARKETS,
  getCalendarEvents,
  getCryptoTickers,
  getEconomyIndicators,
  getLinks,
  getMeals,
  getMemoSections,
  getTimetable,
  getTimetableSettings,
  getTodos,
  isCryptoMarket,
  isDorm,
  isSemester,
} from '../../lib/api.ts';
import { getContestMarks, getHackathons } from '../../hackathons/api.ts';
import { getGmailInbox, getMicrosoftMailBox, postImapMailBox } from '../../mail/api.ts';
import {
  getMarketIndices,
  getMarketWeather,
  getStockEvents,
  getStockGrades,
  getStockQuotes,
  getStockWatchlist,
} from '../../stocks/api.ts';
import { getStocksLink, getStocksSummary } from '../../stockslink/api.ts';
import { caches, getMailCache, getMealsCache, getTimetableCache, layoutStoreFor, refreshCache } from '../../lib/cache.ts';
import { keepFailedSources } from '../../hackathons/hackathons.ts';
import { MAIL_PASSWORD_MISSING, mailAccountsStoreFor, readMailPassword } from '../../mail/mailAccounts.ts';
import type { Dorm } from '../../lib/model.ts';
import type { MailAccount, MailBox } from '../../mail/model.ts';
import { activeRefreshOptions, isRefreshTargetActive, type RefreshOptions } from '../../lib/refresh.ts';
import { activeAccount } from '../../lib/session.ts';

export function refreshLinks(): Promise<boolean> {
  return refreshCache(caches.links, getLinks);
}

export function refreshMemo(): Promise<boolean> {
  return refreshCache(caches.memo, getMemoSections);
}

export function refreshTodos(): Promise<boolean> {
  return refreshCache(caches.todos, getTodos);
}

export function refreshTimetableSettings(): Promise<boolean> {
  return refreshCache(caches.timetableSettings, getTimetableSettings);
}

/** Fetches one semester without replacing another semester's last good data. */
export function refreshTimetable(semester: string): Promise<boolean> {
  return refreshCache(getTimetableCache(semester), async () => ({ semester, entries: await getTimetable(semester) }));
}

/** Upcoming events of the next 60 days (the server maximum), enough for the month widget. */
export function refreshCalendar(): Promise<boolean> {
  return refreshCache(caches.calendar, () => getCalendarEvents(60));
}

/** Fetches one dormitory menu without replacing another dormitory's last good data. */
export function refreshMeals(dorm: Dorm): Promise<boolean> {
  return refreshCache(getMealsCache(dorm), () => getMeals(dorm));
}

/** The refresher registered for the 'meals' target requires an explicit dormitory. */
export function refreshMealsFor(options: RefreshOptions): Promise<boolean> {
  return options.dorm === undefined ? Promise.resolve(false) : refreshMeals(options.dorm);
}

/** Watchlist, then its quotes, together with the indices. An unknown watchlist leaves the quotes alone. */
export async function refreshStocksMarket(): Promise<boolean> {
  const [quotes, indices] = await Promise.all([
    refreshCache(caches.stocksWatchlist, getStockWatchlist).then((watchlistOk) => {
      const symbols = caches.stocksWatchlist.get().data;
      if (symbols === null) return false;
      return refreshCache(caches.stocksQuotes, async () => symbols.length === 0 ? [] : getStockQuotes(symbols))
        .then((ok) => ok && watchlistOk);
    }),
    refreshCache(caches.stocksIndices, getMarketIndices),
  ]);
  return quotes && indices;
}

export function refreshStocksEvents(): Promise<boolean> {
  return refreshCache(caches.stocksEvents, getStockEvents);
}

export function refreshStocksWeather(): Promise<boolean> {
  return refreshCache(caches.stocksWeather, getMarketWeather);
}

export function refreshStocksGrades(): Promise<boolean> {
  return refreshCache(caches.stocksGrades, getStockGrades);
}

export function refreshStocksLink(): Promise<boolean> {
  return refreshCache(caches.stocksLink, getStocksLink);
}

export function refreshStocksSummary(): Promise<boolean> {
  return refreshCache(caches.stocksSummary, getStocksSummary);
}

/**
 * The stocks widget's data: the stocks service's summary once the service took over, else this
 * server's own watchlist and quotes. Until the hand-off is known (first load offline) it stays on
 * this server's own data.
 */
export async function refreshStocksWidget(): Promise<boolean> {
  const linked = await refreshStocksLink();
  if (caches.stocksLink.get().data?.url) return refreshStocksSummary();
  return (await refreshStocksMarket()) && linked;
}

/** One ticker request per 20 markets for every market an active crypto widget shows. */
export function refreshCrypto(): Promise<boolean> {
  const markets = new Set<string>();
  for (const options of activeRefreshOptions('crypto')) {
    for (const market of options.markets ?? []) if (isCryptoMarket(market)) markets.add(market);
  }
  if (markets.size === 0) return Promise.resolve(true);
  const all = [...markets];
  return refreshCache(caches.crypto, async () => {
    const chunks: string[][] = [];
    for (let i = 0; i < all.length; i += CRYPTO_MAX_MARKETS) chunks.push(all.slice(i, i + CRYPTO_MAX_MARKETS));
    return (await Promise.all(chunks.map(getCryptoTickers))).flat();
  });
}

export function refreshEconomy(): Promise<boolean> {
  return refreshCache(caches.economy, getEconomyIndicators);
}

/** A failed source the server has nothing for keeps its previously cached, still-open items. */
export function refreshHackathons(): Promise<boolean> {
  return refreshCache(caches.hackathons, async () => {
    const next = await getHackathons();
    return keepFailedSources(caches.hackathons.get().data, next, Date.now());
  });
}

export function refreshContestMarks(): Promise<boolean> {
  return refreshCache(caches.contestMarks, getContestMarks);
}

function fetchMailBox(account: MailAccount): Promise<MailBox> {
  if (account.provider === 'gmail') return getGmailInbox(account.username);
  if (account.provider === 'microsoft') return getMicrosoftMailBox();
  return readMailPassword(account.id).then((password) => {
    if (password === null) throw new Error(MAIL_PASSWORD_MISSING);
    return postImapMailBox({ host: account.host, username: account.username, password });
  });
}

/**
 * Each mail account of the active account (or only `options.mailAccountId`) into its own cache.
 * Resolves true when every one succeeded; no signed-in account is a failed refresh.
 */
export async function refreshMail(options: RefreshOptions = {}): Promise<boolean> {
  const account = activeAccount();
  if (account === null) return false;
  const mailAccounts = mailAccountsStoreFor(account.id).get()
    .filter((mail) => options.mailAccountId === undefined || mail.id === options.mailAccountId);
  const results = await Promise.all(mailAccounts.map((mail) => refreshCache(getMailCache(mail.id), () => fetchMailBox(mail))));
  return results.every(Boolean);
}

/** Refresh of everything the server owns. Independent: one failure does not affect the rest. */
export async function refreshServer(): Promise<void> {
  const semesters = new Set<string>();
  const dorms = new Set<Dorm>();
  const account = activeAccount();
  const layout = account === null ? null : layoutStoreFor(account.id).get();
  let stocks = isRefreshTargetActive('stocksMarket') || isRefreshTargetActive('stocksSummary') || isRefreshTargetActive('stocksLink');
  let economy = isRefreshTargetActive('economy');
  let hackathons = isRefreshTargetActive('hackathons');
  let mail = isRefreshTargetActive('mail');
  for (const widget of layout?.widgets ?? []) {
    if (widget.type === 'meals') dorms.add(isDorm(widget.config.dorm) ? widget.config.dorm : 'kb');
    if (widget.type === 'stocks') stocks = true;
    if (widget.type === 'economy') economy = true;
    if (widget.type === 'hackathons') hackathons = true;
    if (widget.type === 'mail') mail = true;
  }
  for (const options of activeRefreshOptions('timetable')) {
    if (typeof options.semester === 'string' && isSemester(options.semester)) semesters.add(options.semester);
  }
  for (const options of activeRefreshOptions('meals')) {
    if (isDorm(options.dorm)) dorms.add(options.dorm);
  }
  await Promise.allSettled([
    refreshLinks(),
    refreshMemo(),
    refreshCalendar(),
    refreshTodos(),
    refreshTimetableSettings().then(async () => {
      const semester = caches.timetableSettings.get().data?.semester;
      if (semester !== undefined && semester !== null && !semesters.has(semester)) await refreshTimetable(semester);
    }),
    ...[...semesters].map(refreshTimetable),
    ...[...dorms].map(refreshMeals),
    ...(stocks ? [refreshStocksWidget()] : []),
    ...(isRefreshTargetActive('stocksEvents') ? [refreshStocksEvents()] : []),
    ...(isRefreshTargetActive('stocksWeather') ? [refreshStocksWeather()] : []),
    ...(isRefreshTargetActive('stocksGrades') ? [refreshStocksGrades()] : []),
    ...(economy ? [refreshEconomy()] : []),
    ...(hackathons ? [refreshHackathons(), refreshContestMarks()] : []),
    ...(mail ? [refreshMail()] : []),
    ...(isRefreshTargetActive('crypto') ? [refreshCrypto()] : []),
  ]);
}

/** The refresher registered for the 'timetable' target; a missing semester is a failed refresh. */
export function refreshTimetableFor(options: RefreshOptions): Promise<boolean> {
  return options.semester === undefined ? Promise.resolve(false) : refreshTimetable(options.semester);
}

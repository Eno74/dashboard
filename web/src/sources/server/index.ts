// Refreshes the caches of data owned by this page's server. Each resource is
// refreshed on its own, so one failing resource cannot stop the others.
import {
  CRYPTO_MAX_MARKETS,
  getCalendarEvents,
  getCryptoTickers,
  getEconomyIndicators,
  getLinks,
  getLinkStatus,
  getMeals,
  getMemoSections,
  getTimetable,
  getTimetableSettings,
  getTodos,
  isCryptoMarket,
  isDorm,
  isSemester,
} from '../../lib/api.ts';
import { getContestMarks, getHackathons, getHarnessStatus } from '../../hackathons/api.ts';
import { getGmailInbox, getMicrosoftMailBox, postImapMailBox } from '../../mail/api.ts';
import { getStocksLink, getStocksSummary } from '../../stockslink/api.ts';
import { getServerStatus } from '../../serverstatus/api.ts';
import { GITHUB_MAX_REPOS, getGithubRepos, isGithubRepo } from '../../github/api.ts';
import { getCustomApiData, getCustomApis } from '../../customapi/api.ts';
import { getTheme } from '../../theme/api.ts';
import {
  caches,
  getCustomApiDataCache,
  getMailCache,
  getMealsCache,
  getTimetableCache,
  layoutStoreFor,
  refreshCache,
} from '../../lib/cache.ts';
import { keepFailedSources } from '../../hackathons/hackathons.ts';
import { MAIL_PASSWORD_MISSING, mailAccountsStoreFor, readMailPassword } from '../../mail/mailAccounts.ts';
import type { Dorm } from '../../lib/model.ts';
import { allWidgets } from '../../lib/pages.ts';
import type { MailAccount, MailBox } from '../../mail/model.ts';
import { activeRefreshOptions, isRefreshTargetActive, type RefreshOptions } from '../../lib/refresh.ts';
import { activeAccount } from '../../lib/session.ts';

export function refreshLinks(): Promise<boolean> {
  return refreshCache(caches.links, getLinks);
}

/** The server checks each monitored link every 5 minutes; the links widget reads the results. */
export function refreshLinkStatus(): Promise<boolean> {
  return refreshCache(caches.linkStatus, getLinkStatus);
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

/** The account's colour theme; every device of the account picks up a change on its next server refresh. */
export function refreshTheme(): Promise<boolean> {
  return refreshCache(caches.theme, getTheme);
}

/** Fetches one semester without replacing another semester's last good data. */
export function refreshTimetable(semester: string): Promise<boolean> {
  return refreshCache(getTimetableCache(semester), async () => ({ semester, entries: await getTimetable(semester) }));
}

/**
 * Events from 40 days back, so this month's grid and the two-week strip show past days, to 60
 * days ahead (the server maximum).
 */
export function refreshCalendar(): Promise<boolean> {
  return refreshCache(caches.calendar, () => getCalendarEvents(60, 40));
}

/** Fetches one dormitory menu without replacing another dormitory's last good data. */
export function refreshMeals(dorm: Dorm): Promise<boolean> {
  return refreshCache(getMealsCache(dorm), () => getMeals(dorm));
}

/** The refresher registered for the 'meals' target requires an explicit dormitory. */
export function refreshMealsFor(options: RefreshOptions): Promise<boolean> {
  return options.dorm === undefined ? Promise.resolve(false) : refreshMeals(options.dorm);
}

export function refreshStocksLink(): Promise<boolean> {
  return refreshCache(caches.stocksLink, getStocksLink);
}

export function refreshStocksSummary(): Promise<boolean> {
  return refreshCache(caches.stocksSummary, getStocksSummary);
}

/** The stocks widget's data: where the stocks service lives and its summary, both through this server. */
export async function refreshStocksWidget(): Promise<boolean> {
  const [linked, summarized] = await Promise.all([refreshStocksLink(), refreshStocksSummary()]);
  return linked && summarized;
}

/** The server's own machine, for the status owner; the server reads it once a minute. */
export function refreshServerStatus(): Promise<boolean> {
  return refreshCache(caches.serverStatus, getServerStatus);
}

/** The account's custom API sources, for the custom API widgets' templates and editing. */
export function refreshCustomApis(): Promise<boolean> {
  return refreshCache(caches.customApis, getCustomApis);
}

function isCustomApiId(id: unknown): id is number {
  return typeof id === 'number' && Number.isInteger(id) && id > 0;
}

/** One source's answer; the server serves it from its cache within the source's refresh interval. */
export function refreshCustomApiData(id: number): Promise<boolean> {
  return refreshCache(getCustomApiDataCache(id), () => getCustomApiData(id));
}

/** The refresher registered for 'customApiData'; a missing source id is a failed refresh. */
export function refreshCustomApiDataFor(options: RefreshOptions): Promise<boolean> {
  return isCustomApiId(options.customApiId) ? refreshCustomApiData(options.customApiId) : Promise.resolve(false);
}

/** The answers of every source a shown custom API widget uses. */
export async function refreshActiveCustomApiData(): Promise<boolean> {
  const ids = new Set<number>();
  for (const options of activeRefreshOptions('customApiData')) if (isCustomApiId(options.customApiId)) ids.add(options.customApiId);
  const results = await Promise.all([...ids].map(refreshCustomApiData));
  return results.every(Boolean);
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

/** Repositories of every GitHub widget on screen, in requests of up to GITHUB_MAX_REPOS; the server caches each. */
export function refreshGithubRepos(): Promise<boolean> {
  const repos = new Map<string, string>();
  for (const options of activeRefreshOptions('githubRepos')) {
    for (const repo of options.githubRepos ?? []) if (isGithubRepo(repo)) repos.set(repo.toLowerCase(), repo);
  }
  if (repos.size === 0) return Promise.resolve(true);
  const all = [...repos.values()];
  return refreshCache(caches.githubRepos, async () => {
    const chunks: string[][] = [];
    for (let i = 0; i < all.length; i += GITHUB_MAX_REPOS) chunks.push(all.slice(i, i + GITHUB_MAX_REPOS));
    return (await Promise.all(chunks.map(getGithubRepos))).flat();
  });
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

/** The contest harness snapshot the server pulls every 5 minutes, for the contests widget and page. */
export function refreshContestHarness(): Promise<boolean> {
  return refreshCache(caches.contestHarness, getHarnessStatus);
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
 * Resolves true when every one succeeded; no account is a failed refresh.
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
  let stocks = isRefreshTargetActive('stocksSummary') || isRefreshTargetActive('stocksLink');
  let economy = isRefreshTargetActive('economy');
  let hackathons = isRefreshTargetActive('hackathons');
  let mail = isRefreshTargetActive('mail');
  let serverStatus = isRefreshTargetActive('serverStatus');
  let linkStatus = isRefreshTargetActive('linkStatus');
  let customApis = isRefreshTargetActive('customApis');
  const customApiIds = new Set<number>();
  for (const widget of layout === null ? [] : allWidgets(layout)) {
    if (widget.type === 'meals') dorms.add(isDorm(widget.config.dorm) ? widget.config.dorm : 'kb');
    if (widget.type === 'stocks') stocks = true;
    if (widget.type === 'economy') economy = true;
    if (widget.type === 'hackathons') hackathons = true;
    if (widget.type === 'mail') mail = true;
    if (widget.type === 'server-status') serverStatus = true;
    if (widget.type === 'links') linkStatus = true;
    if (widget.type === 'custom-api') {
      customApis = true;
      if (isCustomApiId(widget.config.apiId)) customApiIds.add(widget.config.apiId);
    }
  }
  for (const options of activeRefreshOptions('customApiData')) {
    if (isCustomApiId(options.customApiId)) customApiIds.add(options.customApiId);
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
    refreshTheme(),
    refreshTimetableSettings().then(async () => {
      const semester = caches.timetableSettings.get().data?.semester;
      if (semester !== undefined && semester !== null && !semesters.has(semester)) await refreshTimetable(semester);
    }),
    ...[...semesters].map(refreshTimetable),
    ...[...dorms].map(refreshMeals),
    ...(stocks ? [refreshStocksWidget()] : []),
    ...(economy ? [refreshEconomy()] : []),
    ...(hackathons ? [refreshHackathons(), refreshContestMarks(), refreshContestHarness()] : []),
    ...(mail ? [refreshMail()] : []),
    ...(serverStatus ? [refreshServerStatus()] : []),
    ...(linkStatus ? [refreshLinkStatus()] : []),
    ...(customApis ? [refreshCustomApis()] : []),
    ...[...customApiIds].map(refreshCustomApiData),
    ...(isRefreshTargetActive('crypto') ? [refreshCrypto()] : []),
    ...(isRefreshTargetActive('githubRepos') ? [refreshGithubRepos()] : []),
  ]);
}

/** The refresher registered for the 'timetable' target; a missing semester is a failed refresh. */
export function refreshTimetableFor(options: RefreshOptions): Promise<boolean> {
  return options.semester === undefined ? Promise.resolve(false) : refreshTimetable(options.semester);
}

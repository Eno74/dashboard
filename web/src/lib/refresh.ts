import type { Dorm } from './model.ts';

// Lets widgets ask for a re-fetch of a data source without importing the
// source. The page registers the sources once at start-up (see bootstrap.ts);
// widgets call requestRefresh, which reports the outcome only.

export const REFRESH_TARGETS = [
  'links', 'linkStatus', 'memo', 'timetable', 'timetableSettings', 'calendar', 'meals', 'todos',
  'crypto', 'economy', 'githubRepos', 'hackathons', 'contestMarks', 'contestHarness', 'mail', 'stocksLink', 'stocksSummary', 'serverStatus',
  'customApis', 'customApiData', 'theme',
] as const;

export type RefreshTarget = (typeof REFRESH_TARGETS)[number];

export interface RefreshOptions {
  /** Required for 'timetable': the semester to fetch, e.g. '2026-2'. */
  semester?: string;
  /** Required for 'meals': the dormitory to fetch. */
  dorm?: Dorm;
  /** For 'crypto': the Upbit markets one widget shows. Active widgets are fetched together. */
  markets?: readonly string[];
  /** For 'githubRepos': the `owner/name` repositories one widget shows. Active widgets are fetched together. */
  githubRepos?: readonly string[];
  /** For 'mail': refresh only this mail account (MailAccount.id); omitted refreshes every mail account of the active account. */
  mailAccountId?: string;
  /** Required for 'customApiData': the custom API source (CustomApi.id) whose answer to fetch. */
  customApiId?: number;
}

/** Resolves true when the target's cache holds no error afterwards. Never rejects. */
export type Refresher = (options: RefreshOptions) => Promise<boolean>;

let refreshers: Readonly<Record<RefreshTarget, Refresher>> | null = null;

// Mounted widgets may use the default, not-yet-persisted layout.
const activeTargets = new Map<RefreshTarget, Set<RefreshOptions>>();
const NO_OPTIONS: readonly RefreshOptions[] = [];

export function trackRefreshTarget(target: RefreshTarget, options: RefreshOptions): () => void {
  let active = activeTargets.get(target);
  if (active === undefined) {
    active = new Set();
    activeTargets.set(target, active);
  }
  active.add(options);
  return () => {
    if (!active.delete(options)) return;
    if (active.size === 0) activeTargets.delete(target);
  };
}

export function isRefreshTargetActive(target: RefreshTarget): boolean {
  return activeTargets.has(target);
}

export function activeRefreshOptions(target: RefreshTarget): Iterable<RefreshOptions> {
  return activeTargets.get(target) ?? NO_OPTIONS;
}

export function registerRefreshers(next: Readonly<Record<RefreshTarget, Refresher>>): void {
  refreshers = next;
}

/** Re-fetches a target. Resolves false when the refresh failed or no source is registered; it never rejects. */
export async function requestRefresh(target: RefreshTarget, options: RefreshOptions = {}): Promise<boolean> {
  if (refreshers === null) return false;
  try {
    return await refreshers[target](options);
  } catch {
    return false;
  }
}

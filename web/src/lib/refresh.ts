import type { Dorm } from './model.ts';

// Lets widgets ask for a re-fetch of a data source without importing the
// source. The page registers the sources once at start-up (see bootstrap.ts);
// widgets call requestRefresh, which reports the outcome only.

export const REFRESH_TARGETS = ['links', 'memo', 'layout', 'timetable', 'calendar', 'meals'] as const;

export type RefreshTarget = (typeof REFRESH_TARGETS)[number];

export interface RefreshOptions {
  /** Required for 'timetable': the semester to fetch, e.g. '2026-2'. */
  semester?: string;
  /** Optional for 'meals': the dormitory to fetch; defaults to the cached one, then 'kb'. */
  dorm?: Dorm;
}

/** Resolves true when the target's cache holds no error afterwards. Never rejects. */
export type Refresher = (options: RefreshOptions) => Promise<boolean>;

let refreshers: Readonly<Record<RefreshTarget, Refresher>> | null = null;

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

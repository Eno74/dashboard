// Refreshes the caches of data owned by this page's server. Each resource is
// refreshed on its own, so one failing resource cannot stop the others.
import {
  getCalendarEvents,
  getLinks,
  getMeals,
  getMemoSections,
  getTimetable,
  getTimetableSettings,
  getTodos,
  isDorm,
  isSemester,
} from '../../lib/api.ts';
import { caches, getMealsCache, getTimetableCache, layoutStoreFor, refreshCache } from '../../lib/cache.ts';
import type { Dorm } from '../../lib/model.ts';
import { activeRefreshOptions, type RefreshOptions } from '../../lib/refresh.ts';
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

/** Refresh of everything the server owns. Independent: one failure does not affect the rest. */
export async function refreshServer(): Promise<void> {
  const semesters = new Set<string>();
  const dorms = new Set<Dorm>();
  const account = activeAccount();
  const layout = account === null ? null : layoutStoreFor(account.id).get();
  for (const widget of layout?.widgets ?? []) {
    if (widget.type === 'meals') dorms.add(isDorm(widget.config.dorm) ? widget.config.dorm : 'kb');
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
  ]);
}

/** The refresher registered for the 'timetable' target; a missing semester is a failed refresh. */
export function refreshTimetableFor(options: RefreshOptions): Promise<boolean> {
  return options.semester === undefined ? Promise.resolve(false) : refreshTimetable(options.semester);
}

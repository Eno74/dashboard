// Refreshes the caches of data owned by this page's server. Each resource is
// refreshed on its own, so one failing resource cannot stop the others.
import { getCalendarEvents, getLayout, getLinks, getMemoSections, getTimetable } from '../../lib/api.ts';
import { caches, refreshCache } from '../../lib/cache.ts';
import type { RefreshOptions } from '../../lib/refresh.ts';

export function refreshLinks(): Promise<boolean> {
  return refreshCache(caches.links, getLinks);
}

export function refreshMemo(): Promise<boolean> {
  return refreshCache(caches.memo, getMemoSections);
}

/**
 * The server answers 404 until a layout was saved once. That is a successful
 * refresh with no document (data null, fetchedAt set): the dashboard then uses
 * its default layout.
 */
export function refreshLayout(): Promise<boolean> {
  return refreshCache(caches.layout, getLayout);
}

/** Fetches one semester. The cache holds a single semester; a failure keeps whatever it held. */
export function refreshTimetable(semester: string): Promise<boolean> {
  return refreshCache(caches.timetable, async () => ({ semester, entries: await getTimetable(semester) }));
}

/** Upcoming events of the next 60 days (the server maximum), enough for the month widget. A 503 means no calendar source is configured. */
export function refreshCalendar(): Promise<boolean> {
  return refreshCache(caches.calendar, () => getCalendarEvents(60));
}

/** Refresh of everything the server owns. Independent: one failure does not affect the rest. */
export async function refreshServer(): Promise<void> {
  const semester = caches.timetable.get().data?.semester;
  await Promise.allSettled([
    refreshLinks(),
    refreshMemo(),
    refreshLayout(),
    refreshCalendar(),
    ...(semester === undefined ? [] : [refreshTimetable(semester)]),
  ]);
}

/** The refresher registered for the 'timetable' target; a missing semester is a failed refresh. */
export function refreshTimetableFor(options: RefreshOptions): Promise<boolean> {
  return options.semester === undefined ? Promise.resolve(false) : refreshTimetable(options.semester);
}

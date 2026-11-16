// Wires the page to its data sources. This is the only place that imports
// sources, so widgets stay independent of them (docs/architecture.md section 2).
// There is no background process on the web: the open page itself refreshes
// the caches, on start and then on a timer while the page is visible.
import { adoptLegacyCalendarViews, adoptLegacyLayout, settings } from './lib/cache.ts';
import { registerRefreshers } from './lib/refresh.ts';
import {
  refreshCalendar,
  refreshLinks,
  refreshMealsFor,
  refreshMemo,
  refreshServer,
  refreshTimetableFor,
  refreshTodos,
} from './sources/server/index.ts';
import { refreshWeather, WEATHER_REFRESH_MINUTES } from './sources/weather/index.ts';

const SERVER_PERIOD_MS = 15 * 60_000;
const WEATHER_PERIOD_MS = WEATHER_REFRESH_MINUTES * 60_000;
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
  registerRefreshers({
    links: refreshLinks,
    memo: refreshMemo,
    timetable: refreshTimetableFor,
    calendar: refreshCalendar,
    meals: refreshMealsFor,
    todos: refreshTodos,
  });

  let serverAt = 0;
  let weatherAt = 0;
  const refreshDue = () => {
    if (document.hidden) return;
    const now = Date.now();
    if (now - serverAt >= SERVER_PERIOD_MS) {
      serverAt = now;
      void refreshServer();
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
  document.addEventListener('visibilitychange', refreshDue);

  return () => {
    window.clearInterval(timer);
    document.removeEventListener('visibilitychange', refreshDue);
    unwatch();
  };
}

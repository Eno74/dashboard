// Weather source: refreshes caches.weather from Open-Meteo for the location in
// settings. The page calls refreshWeather; it is the only writer of
// caches.weather.
//
// A cached forecast always belongs to the location it was fetched for. That
// location is recorded in `dashboard:cache:weatherOrigin`, and every refresh
// first compares it with the current setting:
//   - different location      -> the old forecast and error are cleared before fetching,
//   - no location set         -> the forecast is for DEFAULT_WEATHER_LOCATION (Seoul),
//   - unusable location set   -> the cache is cleared, an error recorded and nothing fetched,
//   - location changed while a request was in flight -> that response is
//     discarded and a new refresh runs, so an old location can never overwrite
//     the cache of the new one, and a failed fetch for the new location never
//     shows the old location's forecast.
// Refreshes run one at a time (like refreshCache), so a slow older response
// cannot overwrite newer data. Failures keep the last forecast of the same
// location and record only a fixed message; nothing is logged.
import { type Cached, caches, DEFAULT_WEATHER_LOCATION, refreshCache, settings } from '../../lib/cache.ts';
import type { GeoLocation, Weather } from '../../lib/model.ts';
import { defineStore } from '../../lib/store.ts';
import { fetchForecast, WeatherFetchError } from './fetch.ts';
import { WeatherParseError } from './parse.ts';

/** Period of the automatic refresh while the page is open (docs/architecture.md section 5). */
export const WEATHER_REFRESH_MINUTES = 30;

const EMPTY: Cached<Weather> = { data: null, fetchedAt: null, error: null };

function parseOrigin(raw: unknown): GeoLocation | null | undefined {
  if (raw === null) return null;
  return usableLocation(raw as GeoLocation) ?? undefined;
}

/**
 * The location the current caches.weather value was fetched for; null while the
 * cache is empty. Written only here, together with caches.weather.
 */
const origin = defineStore<GeoLocation | null>('dashboard:cache:weatherOrigin', null, parseOrigin);

function sameLocation(a: GeoLocation | null, b: GeoLocation | null): boolean {
  if (a === null || b === null) return a === b;
  return a.name === b.name && a.latitude === b.latitude && a.longitude === b.longitude;
}

/** A trimmed copy of a settings value, or null when it is not a usable location. */
function usableLocation(value: GeoLocation | null | undefined): GeoLocation | null {
  if (!value || typeof value.name !== 'string') return null;
  const name = value.name.trim();
  const { latitude, longitude } = value;
  if (name === '') return null;
  if (typeof latitude !== 'number' || !Number.isFinite(latitude) || latitude < -90 || latitude > 90) return null;
  if (typeof longitude !== 'number' || !Number.isFinite(longitude) || longitude < -180 || longitude > 180) return null;
  return { name, latitude, longitude };
}

function failureMessage(err: unknown): string {
  if (err instanceof WeatherFetchError || err instanceof WeatherParseError) return err.message;
  return '날씨를 가져오지 못했습니다.';
}

/** The set location, or DEFAULT_WEATHER_LOCATION while none is set; null when the set one is unusable. */
function currentLocation(): GeoLocation | null {
  const { weatherLocation } = settings.get();
  return weatherLocation === null ? DEFAULT_WEATHER_LOCATION : usableLocation(weatherLocation);
}

async function runRefresh(): Promise<void> {
  const location = currentLocation();

  // Move the cache to the current location before anything is fetched.
  if (!sameLocation(origin.get(), location)) {
    caches.weather.set(EMPTY);
    origin.set(location);
  }
  if (location === null) {
    // A setting that is present but unusable is reported, not ignored.
    caches.weather.set({ ...EMPTY, error: { message: '날씨 위치 설정이 올바르지 않습니다.', at: Date.now() } });
    return;
  }

  let weather: Weather | null = null;
  let message = '';
  try {
    weather = await fetchForecast(location);
  } catch (err) {
    message = failureMessage(err);
  }

  // The user may have changed the location while the request was running.
  if (!sameLocation(currentLocation(), location)) {
    void refreshWeather();
    return;
  }

  await refreshCache(caches.weather, async () => {
    if (weather !== null) return weather;
    throw new Error(message);
  });
}

let tail: Promise<unknown> = Promise.resolve();
// A refresh that has been queued but has not started. Requests arriving before
// it starts share it, because it reads the settings when it runs.
let queued: Promise<boolean> | null = null;

/**
 * Brings caches.weather in line with the current location setting and fetches
 * a new forecast. Call it on page start, on the WEATHER_REFRESH_MINUTES timer
 * and on every change of `settings`. Resolves true when the weather cache holds
 * no error afterwards; it never rejects, and a failure is recorded in the
 * cache's error so the other sources are unaffected.
 */
export function refreshWeather(): Promise<boolean> {
  if (queued !== null) return queued;
  const run = tail.then(() => {
    queued = null;
    return runRefresh().then(
      () => caches.weather.get().error === null,
      () => false,
    );
  });
  queued = run;
  tail = run;
  return run;
}

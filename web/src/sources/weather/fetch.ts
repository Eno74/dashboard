// Open-Meteo request. Only the user's configured coordinates leave the device;
// no cookies, referrer or other identifiers are sent. Errors carry fixed
// user-facing messages and never include response bodies.
import type { GeoLocation, Weather } from '../../lib/model.ts';
import { parseForecast, WeatherParseError } from './parse.ts';

const ENDPOINT = 'https://api.open-meteo.com/v1/forecast';
const TIMEOUT_MS = 10_000;
const FORECAST_DAYS = 5;

/** A failed Open-Meteo request. `message` is safe to store in the cache and show. */
export class WeatherFetchError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'WeatherFetchError';
  }
}

export function forecastUrl(location: GeoLocation): string {
  const params = new URLSearchParams({
    latitude: String(location.latitude),
    longitude: String(location.longitude),
    current: 'temperature_2m,weather_code,wind_speed_10m',
    daily: 'weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max',
    timezone: 'auto',
    forecast_days: String(FORECAST_DAYS),
  });
  return `${ENDPOINT}?${params}`;
}

/** Fetches and validates the forecast for location. Rejects with a WeatherFetchError or WeatherParseError. */
export async function fetchForecast(location: GeoLocation): Promise<Weather> {
  let response: Response;
  try {
    response = await fetch(forecastUrl(location), {
      credentials: 'omit',
      cache: 'no-store',
      referrerPolicy: 'no-referrer',
      signal: AbortSignal.timeout(TIMEOUT_MS),
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'TimeoutError') {
      throw new WeatherFetchError('Open-Meteo 응답이 시간 내에 오지 않았습니다.');
    }
    throw new WeatherFetchError('Open-Meteo에 연결하지 못했습니다.');
  }
  if (!response.ok) {
    throw new WeatherFetchError(`Open-Meteo가 오류를 반환했습니다. (HTTP ${response.status})`);
  }
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    throw new WeatherParseError();
  }
  return parseForecast(body, location.name);
}

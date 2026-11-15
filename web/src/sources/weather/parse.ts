// Open-Meteo forecast response -> Weather. Pure: no I/O. A response that does
// not have the expected shape is a failed refresh, never partial or default data.
import { isRecord } from '../../lib/guards.ts';
import type { CurrentWeather, DailyForecast, Weather } from '../../lib/model.ts';

/** A response that is not the documented Open-Meteo forecast shape. The message is fixed user-facing text. */
export class WeatherParseError extends Error {
  constructor() {
    super('Open-Meteo 응답 형식이 예상과 다릅니다.');
    this.name = 'WeatherParseError';
  }
}

const LOCAL_MINUTE = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/;
const DATE = /^\d{4}-\d{2}-\d{2}$/;

function fail(): never {
  throw new WeatherParseError();
}

function num(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : fail();
}

function weatherCode(value: unknown): number {
  const code = num(value);
  return Number.isInteger(code) && code >= 0 && code <= 99 ? code : fail();
}

function column(daily: Record<string, unknown>, name: string): unknown[] {
  const values = daily[name];
  return Array.isArray(values) ? values : fail();
}

/** '+09:00' style offset from Open-Meteo's utc_offset_seconds. */
function formatOffset(seconds: number): string {
  if (!Number.isInteger(seconds) || Math.abs(seconds) > 18 * 3600) fail();
  const sign = seconds < 0 ? '-' : '+';
  const total = Math.floor(Math.abs(seconds) / 60);
  const hh = String(Math.floor(total / 60)).padStart(2, '0');
  const mm = String(total % 60).padStart(2, '0');
  return `${sign}${hh}:${mm}`;
}

/**
 * Parses a response of the request built in fetch.ts (iso8601 times in the
 * location's time zone, °C, km/h). Throws WeatherParseError on anything else.
 */
export function parseForecast(raw: unknown, locationName: string): Weather {
  if (!isRecord(raw)) fail();
  const offset = formatOffset(num(raw.utc_offset_seconds));

  const current = raw.current;
  if (!isRecord(current)) fail();
  const time = current.time;
  if (typeof time !== 'string' || !LOCAL_MINUTE.test(time)) fail();
  const now: CurrentWeather = {
    time: `${time}:00${offset}`,
    temperature: num(current.temperature_2m),
    weatherCode: weatherCode(current.weather_code),
    windSpeed: num(current.wind_speed_10m),
  };

  const daily = raw.daily;
  if (!isRecord(daily)) fail();
  const dates = column(daily, 'time');
  const codes = column(daily, 'weather_code');
  const max = column(daily, 'temperature_2m_max');
  const min = column(daily, 'temperature_2m_min');
  const rain = column(daily, 'precipitation_probability_max');
  if (dates.length === 0 || [codes, max, min, rain].some((values) => values.length !== dates.length)) fail();

  const forecast: DailyForecast[] = dates.map((date, index) => {
    if (typeof date !== 'string' || !DATE.test(date)) fail();
    const probability = num(rain[index]);
    if (probability < 0 || probability > 100) fail();
    return {
      date,
      weatherCode: weatherCode(codes[index]),
      min: num(min[index]),
      max: num(max[index]),
      precipitationProbability: probability,
    };
  });

  return { location: locationName, current: now, daily: forecast };
}

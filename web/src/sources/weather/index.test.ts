import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { caches, DEFAULT_WEATHER_LOCATION, updateSettings } from '../../lib/cache.ts';
import type { GeoLocation } from '../../lib/model.ts';
import { memoryStorage } from '../../test/memoryStorage.ts';
import { refreshWeather } from './index.ts';

const seoul: GeoLocation = { name: '서울', latitude: 37.57, longitude: 126.98 };
const busan: GeoLocation = { name: '부산', latitude: 35.18, longitude: 129.08 };

const body = {
  utc_offset_seconds: 32400,
  current: { time: '2026-11-15T12:00', interval: 900, temperature_2m: 7.4, weather_code: 3, wind_speed_10m: 11.2 },
  daily: {
    time: ['2026-11-15'],
    weather_code: [3],
    temperature_2m_max: [9.1],
    temperature_2m_min: [2.3],
    precipitation_probability_max: [10],
  },
};

const ok = async (_input: RequestInfo | URL) => Response.json(body);

describe('refreshWeather', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('caches the forecast for the configured location and sends only its coordinates', async () => {
    const fetchMock = vi.fn(ok);
    vi.stubGlobal('fetch', fetchMock);
    updateSettings({ weatherLocation: seoul });

    expect(await refreshWeather()).toBe(true);

    const cached = caches.weather.get();
    expect(cached.data?.location).toBe('서울');
    expect(cached.data?.current.time).toBe('2026-11-15T12:00:00+09:00');
    expect(cached.error).toBeNull();
    const url = new URL(String(fetchMock.mock.calls[0]?.[0]));
    expect(url.origin).toBe('https://api.open-meteo.com');
    expect(url.searchParams.get('latitude')).toBe('37.57');
    expect(url.searchParams.get('longitude')).toBe('126.98');
  });

  it('keeps the forecast and records a fixed message when Open-Meteo fails', async () => {
    vi.stubGlobal('fetch', vi.fn(ok));
    updateSettings({ weatherLocation: seoul });
    await refreshWeather();
    const before = caches.weather.get();
    vi.stubGlobal('fetch', vi.fn(async () => new Response('secret upstream body', { status: 502 })));

    expect(await refreshWeather()).toBe(false);

    const cached = caches.weather.get();
    expect(cached.data).toEqual(before.data);
    expect(cached.fetchedAt).toBe(before.fetchedAt);
    expect(cached.error?.message).toBe('Open-Meteo가 오류를 반환했습니다. (HTTP 502)');
  });

  it('does not store a response with an unexpected shape', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ error: true })));
    updateSettings({ weatherLocation: seoul });

    await refreshWeather();

    const cached = caches.weather.get();
    expect(cached.data).toBeNull();
    expect(cached.error?.message).toBe('Open-Meteo 응답 형식이 예상과 다릅니다.');
  });

  it('clears the old forecast when the location changes, even if the new fetch fails', async () => {
    vi.stubGlobal('fetch', vi.fn(ok));
    updateSettings({ weatherLocation: seoul });
    await refreshWeather();
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('offline'))));
    updateSettings({ weatherLocation: busan });

    await refreshWeather();

    const cached = caches.weather.get();
    expect(cached.data).toBeNull();
    expect(cached.fetchedAt).toBeNull();
    expect(cached.error?.message).toBe('Open-Meteo에 연결하지 못했습니다.');
  });

  it('fetches Seoul when no location is set, and switches to it when the location is removed', async () => {
    vi.stubGlobal('fetch', vi.fn(ok));
    updateSettings({ weatherLocation: busan });
    await refreshWeather();
    const fetchMock = vi.fn(ok);
    vi.stubGlobal('fetch', fetchMock);
    updateSettings({ weatherLocation: null });

    await refreshWeather();

    expect(caches.weather.get().data?.location).toBe(DEFAULT_WEATHER_LOCATION.name);
    const url = new URL(String(fetchMock.mock.calls[0]?.[0]));
    expect(url.searchParams.get('latitude')).toBe(String(DEFAULT_WEATHER_LOCATION.latitude));
    expect(url.searchParams.get('longitude')).toBe(String(DEFAULT_WEATHER_LOCATION.longitude));
  });

  it('discards a response for a location that was replaced while it was in flight', async () => {
    const held = Promise.withResolvers<Response>();
    const fetchMock = vi.fn(ok).mockImplementationOnce(() => held.promise);
    vi.stubGlobal('fetch', fetchMock);
    updateSettings({ weatherLocation: seoul });

    const first = refreshWeather();
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    updateSettings({ weatherLocation: busan });
    held.resolve(Response.json(body));
    await first;

    // The discarded response is replaced by a refresh for the new location.
    await vi.waitFor(() => expect(caches.weather.get().data?.location).toBe('부산'));
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(String(fetchMock.mock.calls[1]?.[0])).toContain('latitude=35.18');
  });
});

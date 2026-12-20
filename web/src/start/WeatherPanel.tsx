import { type FormEvent, useEffect, useRef, useState } from 'react';
import { type Cached, caches, DEFAULT_WEATHER_LOCATION, settings, updateSettings } from '../lib/cache.ts';
import { CURRENT_LOCATION_NAME, requestCurrentLocation } from './geolocation.ts';
import { fetchPlaceName } from './placeName.ts';
import type { GeoLocation, Weather } from '../lib/model.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { weatherKind } from './weatherCodes.ts';

const DECIMAL = /^-?\d+(\.\d+)?$/;
const MAX_NAME_LENGTH = 60;

type Parsed = { location: GeoLocation } | { error: string };

function parseLocation(name: string, latitude: string, longitude: string): Parsed {
  const label = name.trim();
  if (label === '' || label.length > MAX_NAME_LENGTH) {
    return { error: `표시 이름은 1~${MAX_NAME_LENGTH}자로 입력하세요.` };
  }
  if (!DECIMAL.test(latitude.trim()) || Math.abs(Number(latitude)) > 90) {
    return { error: '위도는 -90 ~ 90 사이의 숫자여야 합니다.' };
  }
  if (!DECIMAL.test(longitude.trim()) || Math.abs(Number(longitude)) > 180) {
    return { error: '경도는 -180 ~ 180 사이의 숫자여야 합니다.' };
  }
  return { location: { name: label, latitude: Number(latitude), longitude: Number(longitude) } };
}

function formatTime(epochMs: number): string {
  return new Date(epochMs).toLocaleString('ko-KR', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function weekday(date: string, first: boolean): string {
  if (first) return '오늘';
  const [year, month, day] = date.split('-').map(Number);
  return new Date(year ?? 0, (month ?? 1) - 1, day ?? 1).toLocaleDateString('ko-KR', { weekday: 'short' });
}

/** Saves the location in this browser's settings; weather.ts re-fetches when settings change. */
export function LocationForm({ initial }: { initial: GeoLocation | null }) {
  const [name, setName] = useState(initial?.name ?? '');
  const [latitude, setLatitude] = useState(initial === null ? '' : String(initial.latitude));
  const [longitude, setLongitude] = useState(initial === null ? '' : String(initial.longitude));
  const [message, setMessage] = useState<{ text: string; ok: boolean } | null>(null);

  const save = (location: GeoLocation | null) => {
    const persisted = updateSettings({ weatherLocation: location });
    if (persisted) {
      setMessage({
        text: location === null ? `위치를 삭제했습니다. ${DEFAULT_WEATHER_LOCATION.name} 날씨를 보여 줍니다.` : '위치를 저장했습니다.',
        ok: true,
      });
    } else {
      setMessage({ text: '브라우저 저장소에 위치를 저장하지 못했습니다. 이 탭에서만 적용됩니다.', ok: false });
    }
  };

  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    const parsed = parseLocation(name, latitude, longitude);
    if ('error' in parsed) {
      setMessage({ text: parsed.error, ok: false });
      return;
    }
    save(parsed.location);
  };

  return (
    <form className="weather-form" onSubmit={onSubmit}>
      <label>
        표시 이름
        <input className="field" type="text" value={name} maxLength={MAX_NAME_LENGTH} onChange={(e) => setName(e.target.value)} />
      </label>
      <label>
        위도
        <input className="field" type="text" inputMode="decimal" value={latitude} onChange={(e) => setLatitude(e.target.value)} />
      </label>
      <label>
        경도
        <input className="field" type="text" inputMode="decimal" value={longitude} onChange={(e) => setLongitude(e.target.value)} />
      </label>
      <div className="weather-form-actions">
        <button type="submit">저장</button>
        {initial !== null && (
          <button type="button" onClick={() => save(null)}>
            위치 삭제
          </button>
        )}
      </div>
      <p className="weather-form-note">설정한 좌표만 Open-Meteo로 전송됩니다. 위치는 이 브라우저에만 저장됩니다.</p>
      {message !== null && (
        <p className={message.ok ? 'weather-form-ok' : 'cache-error'} role="status">
          {message.text}
        </p>
      )}
    </form>
  );
}

/**
 * Asks the browser for the current position and stores it as the weather
 * location. The request is dropped when the panel unmounts or a newer request
 * starts, so a late answer is never saved. Coordinates are never logged, and
 * a failed request leaves the saved location and the manual form untouched.
 */
export function CurrentLocationButton({ configured }: { configured: boolean }) {
  const [pending, setPending] = useState(false);
  const [message, setMessage] = useState<{ text: string; ok: boolean } | null>(null);
  const cancel = useRef<(() => void) | null>(null);

  useEffect(
    () => () => {
      cancel.current?.();
      cancel.current = null;
    },
    [],
  );

  const onClick = () => {
    cancel.current?.();
    setPending(true);
    setMessage(null);
    const lookup = new AbortController();
    const cancelPosition = requestCurrentLocation(globalThis.navigator?.geolocation, async (result) => {
      if ('error' in result) {
        cancel.current = null;
        setPending(false);
        setMessage({ text: result.error, ok: false });
        return;
      }
      // Without a place name the fixed '현재 위치' label stays.
      const name = await fetchPlaceName(result.location.latitude, result.location.longitude, lookup.signal);
      if (lookup.signal.aborted) return;
      cancel.current = null;
      setPending(false);
      const location = name === null ? result.location : { ...result.location, name };
      if (updateSettings({ weatherLocation: location })) {
        setMessage({ text: `${location.name}(으)로 위치를 저장했습니다.`, ok: true });
      } else {
        setMessage({ text: '브라우저 저장소에 위치를 저장하지 못했습니다. 이 탭에서만 적용됩니다.', ok: false });
      }
    });
    cancel.current = () => {
      cancelPosition();
      lookup.abort();
    };
  };

  return (
    <div className="weather-current">
      <button type="button" onClick={onClick} aria-busy={pending}>
        {pending ? '위치 확인 중…' : configured ? '현재 위치로 다시 설정' : '현재 위치 사용'}
      </button>
      {message !== null && (
        <p className={message.ok ? 'weather-form-ok' : 'cache-error'} role="status">
          {message.text}
        </p>
      )}
    </div>
  );
}

function Forecast({ weather }: { weather: Weather }) {
  const now = weatherKind(weather.current.weatherCode);
  return (
    <>
      <p className="weather-now">
        <span aria-hidden="true">{now.icon}</span> <strong>{Math.round(weather.current.temperature)}°C</strong>{' '}
        {now.label}
        <span className="weather-wind"> · 바람 {Math.round(weather.current.windSpeed)}km/h</span>
      </p>
      <details className="weather-settings weather-forecast">
        <summary>주간 예보</summary>
      <ul className="weather-days">
        {weather.daily.map((day, index) => {
          const kind = weatherKind(day.weatherCode);
          return (
            <li key={day.date}>
              <span>{weekday(day.date, index === 0)}</span>
              <span aria-hidden="true">{kind.icon}</span>
              <span className="sr-only">{kind.label}</span>
              <span>
                {Math.round(day.min)}° / {Math.round(day.max)}°
              </span>
              <span className="weather-rain">강수 {Math.round(day.precipitationProbability)}%</span>
            </li>
          );
        })}
      </ul>
      </details>
    </>
  );
}

function Status({ cached, showing }: { cached: Cached<Weather>; showing: Weather | null }) {
  if (cached.error !== null) {
    const age =
      showing !== null && cached.fetchedAt !== null
        ? ` 표시 중인 자료는 ${formatTime(cached.fetchedAt)}에 가져온 것입니다.`
        : '';
    return (
      <p className="cache-error" role="status">
        날씨를 갱신하지 못했습니다: {cached.error.message}
        {age}
      </p>
    );
  }
  if (showing === null) return <p className="weather-empty">날씨를 가져오는 중입니다.</p>;
  if (cached.fetchedAt === null) return null;
  return <p className="weather-updated">{formatTime(cached.fetchedAt)} 기준</p>;
}

/**
 * Weather for the location in settings (DEFAULT_WEATHER_LOCATION while none is
 * set), from the last cached Open-Meteo response. The page's refresh timer
 * fetches it (sources/weather) and keeps the cache of the current location only.
 * Data cached under another location name is not shown while the refresh switches over.
 */
export function WeatherPanel() {
  const cached = useCached(caches.weather);
  const config = useStore(settings);

  const location = config.weatherLocation;

  // A location saved before place names existed is still labelled '현재 위치'; name it once.
  const unnamedLatitude = location?.name === CURRENT_LOCATION_NAME ? location.latitude : null;
  const unnamedLongitude = location?.name === CURRENT_LOCATION_NAME ? location.longitude : null;
  useEffect(() => {
    if (unnamedLatitude === null || unnamedLongitude === null) return;
    const lookup = new AbortController();
    void fetchPlaceName(unnamedLatitude, unnamedLongitude, lookup.signal).then((name) => {
      if (name === null || lookup.signal.aborted) return;
      updateSettings({ weatherLocation: { name, latitude: unnamedLatitude, longitude: unnamedLongitude } });
    });
    return () => lookup.abort();
  }, [unnamedLatitude, unnamedLongitude]);
  const shown = location ?? DEFAULT_WEATHER_LOCATION;
  const showing = cached.data !== null && cached.data.location === shown.name ? cached.data : null;
  return (
    <section className="weather" aria-label="날씨">
      <Status cached={cached} showing={showing} />
      <h2 className="weather-place">{shown.name}</h2>
      {showing !== null && <Forecast weather={showing} />}
      {location === null && (
        <>
          <CurrentLocationButton configured={false} />
          <details className="weather-settings">
            <summary>직접 입력</summary>
            <LocationForm initial={null} />
          </details>
        </>
      )}
    </section>
  );
}

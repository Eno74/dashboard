import { useEffect, useRef, useState } from 'react';
import { caches, DEFAULT_WEATHER_LOCATION, settings } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { SERVER_STATUS_HASH } from '../lib/route.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { STATUS_NOT_OWNER } from '../serverstatus/api.ts';
import type { StatusLimit } from '../serverstatus/model.ts';
import { formatPercent, fullestDisk, limitLevel } from '../serverstatus/serverStatus.ts';
import { CurrentLocationButton, LocationForm } from '../start/WeatherPanel.tsx';
import { weatherKind } from '../start/weatherCodes.ts';

const DATE = new Intl.DateTimeFormat('ko-KR', { month: 'long', day: 'numeric', weekday: 'short' });
const TIME = new Intl.DateTimeFormat('ko-KR', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });

/** The current time, resampled at each minute and whenever the page becomes visible again. */
function useMinute(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = setTimeout(() => setNow(new Date()), 60_000 - (now.getTime() % 60_000));
    return () => clearTimeout(timer);
  }, [now]);
  useEffect(() => {
    const onVisible = () => { if (document.visibilityState === 'visible') setNow(new Date()); };
    document.addEventListener('visibilitychange', onVisible);
    return () => document.removeEventListener('visibilitychange', onVisible);
  }, []);
  return now;
}

function Clock() {
  const now = useMinute();
  return (
    <time className="status-bar-clock" dateTime={now.toISOString()}>
      <span className="status-bar-date">{DATE.format(now)}</span> <strong>{TIME.format(now)}</strong>
    </time>
  );
}

/** Current weather for the set location (Seoul while none is set); the popover changes the location. */
function WeatherItem() {
  const cached = useCached(caches.weather);
  const { weatherLocation } = useStore(settings);
  const shown = weatherLocation ?? DEFAULT_WEATHER_LOCATION;
  const weather = cached.data !== null && cached.data.location === shown.name ? cached.data : null;
  const kind = weather === null ? null : weatherKind(weather.current.weatherCode);
  const menu = useRef<HTMLDetailsElement>(null);

  // The popover closes on a press outside it or Escape, like a menu.
  useEffect(() => {
    const close = (event: Event) => {
      const details = menu.current;
      if (details === null || !details.open) return;
      if (event instanceof KeyboardEvent ? event.key === 'Escape' : !details.contains(event.target as Node)) {
        details.open = false;
      }
    };
    document.addEventListener('pointerdown', close);
    document.addEventListener('keydown', close);
    return () => {
      document.removeEventListener('pointerdown', close);
      document.removeEventListener('keydown', close);
    };
  }, []);

  return (
    <details ref={menu} className="status-bar-weather">
      <summary title={`${shown.name} 날씨 · 눌러서 위치 바꾸기`}>
        {weather === null || kind === null ? (
          <span className="status-bar-muted">{cached.error === null ? '날씨…' : '날씨 없음'}</span>
        ) : (
          <>
            <span aria-hidden="true">{kind.icon}</span>
            <span className="sr-only">{kind.label}</span>
            <strong>{Math.round(weather.current.temperature)}°</strong>
          </>
        )}
        <span className="status-bar-place">{shown.name}</span>
      </summary>
      <div className="status-bar-popover">
        <p className="status-bar-popover-title">날씨 위치: {shown.name}{weatherLocation === null && ' (기본)'}</p>
        <CurrentLocationButton configured={weatherLocation !== null} />
        <LocationForm initial={weatherLocation} />
      </div>
    </details>
  );
}

function Metric({ label, value, limit }: { label: string; value: number | null; limit: StatusLimit }) {
  return (
    <span className="status-bar-metric" data-level={value === null ? 'ok' : limitLevel(value, limit)}>
      <span className="status-bar-label">{label}</span> {value === null ? '—' : formatPercent(value)}
    </span>
  );
}

/** ser8's CPU, memory and fullest disk from the server status cache; nothing for an account that may not see it. */
function ServerItem() {
  const cached = useCached(caches.serverStatus);

  useEffect(() => {
    const stop = trackRefreshTarget('serverStatus', {});
    void requestRefresh('serverStatus');
    return stop;
  }, []);

  const data = cached.error?.message === STATUS_NOT_OWNER ? null : cached.data;
  if (data === null) return null;
  const disk = fullestDisk(data.disks);
  return (
    <a className="status-bar-server" href={SERVER_STATUS_HASH} title="ser8 서버 상태 자세히 보기">
      <span className="status-bar-host">ser8</span>
      <Metric label="CPU" value={data.cpu.percent} limit={data.thresholds.cpu} />
      <Metric label="메모리" value={data.memory?.percent ?? null} limit={data.thresholds.memory} />
      <Metric label="디스크" value={disk?.percent ?? null} limit={data.thresholds.disk} />
    </a>
  );
}

/** The thin bar at the top of the dashboard: clock and date, weather, and the server's load. */
export function StatusBar() {
  return (
    <section className="status-bar" aria-label="상단 상태 막대">
      <Clock />
      <WeatherItem />
      <ServerItem />
    </section>
  );
}

import { type ReactNode, useEffect, useRef, useState } from 'react';
import { caches, DEFAULT_WEATHER_LOCATION, settings } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { SERVER_STATUS_HASH } from '../lib/route.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { STATUS_NOT_OWNER } from '../serverstatus/api.ts';
import type { StatusLimit } from '../serverstatus/model.ts';
import { formatPercent, fullestDisk, limitLevel } from '../serverstatus/serverStatus.ts';
import { CurrentLocationButton, LocationForm } from '../start/WeatherPanel.tsx';
import { type WeatherGlyph, weatherGlyph, weatherKind } from '../start/weatherCodes.ts';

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

/** A 16px line icon in the app's style (24 grid, 2px round strokes, currentColor). */
function Icon({ children }: { children: ReactNode }) {
  return (
    <svg
      className="status-bar-icon"
      viewBox="0 0 24 24"
      width="16"
      height="16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      {children}
    </svg>
  );
}

// A cloud for the sky alone, and a smaller one raised to leave room for what falls from it.
const CLOUD = 'M7.5 19h9a4.5 4.5 0 0 0 .6-8.96 6 6 0 0 0-11.5 1.6A3.75 3.75 0 0 0 7.5 19z';
const SMALL_CLOUD = 'M8 14h8a3.6 3.6 0 0 0 .5-7.17 5 5 0 0 0-9.6 1.3A3 3 0 0 0 8 14z';

const GLYPHS: Record<WeatherGlyph, ReactNode> = {
  clear: (
    <>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2.5v2M12 19.5v2M2.5 12h2M19.5 12h2M5.3 5.3l1.4 1.4M17.3 17.3l1.4 1.4M5.3 18.7l1.4-1.4M17.3 6.7l1.4-1.4" />
    </>
  ),
  partly: (
    <>
      <path d="M8 2.5v1.5M2.5 8H4M4.1 4.1l1 1M11.9 4.1l-1 1M4.6 11.4a3.5 3.5 0 1 1 6.4-3.1" />
      <path d="M10 20.5h7.5a3.5 3.5 0 0 0 .4-6.98 4.6 4.6 0 0 0-8.7 1.2A2.9 2.9 0 0 0 10 20.5z" />
    </>
  ),
  cloud: <path d={CLOUD} />,
  fog: <path d="M4 8h16M2.5 12h19M5 16h14M8 20h8" />,
  rain: <path d={`${SMALL_CLOUD}M8.5 17l-1 3M12.5 17l-1 3M16.5 17l-1 3`} />,
  snow: <path d={`${SMALL_CLOUD}M8 18h.01M12 18h.01M16 18h.01M10 21h.01M14 21h.01`} />,
  storm: <path d={`${SMALL_CLOUD}M12.5 15.5l-2 3h3l-2 3`} />,
};

function Clock() {
  const now = useMinute();
  return (
    <time className="status-bar-clock" dateTime={now.toISOString()}>
      <span className="status-bar-date">{DATE.format(now)}</span>
      <strong>{TIME.format(now)}</strong>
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
            <Icon>{GLYPHS[weatherGlyph(weather.current.weatherCode)]}</Icon>
            <span className="sr-only">{kind.label}</span>
            <strong>{Math.round(weather.current.temperature)}°</strong>
          </>
        )}
        <span className="status-bar-place">{shown.name}</span>
      </summary>
      <div className="popup status-bar-popover">
        <p className="status-bar-popover-title">
          날씨 위치 <span>{shown.name}{weatherLocation === null && ' (기본)'}</span>
        </p>
        <CurrentLocationButton configured={weatherLocation !== null} />
        <LocationForm initial={weatherLocation} />
      </div>
    </details>
  );
}

function Metric({ label, value, limit, wideOnly = false }: { label: string; value: number | null; limit?: StatusLimit; wideOnly?: boolean }) {
  return (
    <span className="status-bar-metric" data-wide-only={wideOnly || undefined} data-level={value === null || limit === undefined ? 'ok' : limitLevel(value, limit)}>
      <span className="status-bar-label">{label}</span>
      <span>{value === null ? '—' : formatPercent(value)}</span>
    </span>
  );
}

/** the server's CPU, memory, graphics card and fullest disk from the server status cache; nothing for an account that may not see it. */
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
    <>
      <span className="status-bar-divider" aria-hidden="true" />
      <a className="status-bar-server" href={SERVER_STATUS_HASH} title="ser8 서버 상태 자세히 보기">
        <Icon>
          <rect x="3" y="4" width="18" height="7" rx="2" />
          <rect x="3" y="13" width="18" height="7" rx="2" />
          <path d="M7 7.5h.01M7 16.5h.01" />
        </Icon>
        <span className="status-bar-host">ser8</span>
        <Metric label="CPU" value={data.cpu.percent} limit={data.thresholds.cpu} />
        <Metric label="메모리" value={data.memory?.percent ?? null} limit={data.thresholds.memory} />
        {data.gpu !== null && data.gpu.percent !== null && <Metric label="그래픽" value={data.gpu.percent} wideOnly />}
        <Metric label="디스크" value={disk?.percent ?? null} limit={data.thresholds.disk} />
      </a>
    </>
  );
}

/** The thin bar at the top of the dashboard: clock and date, weather, and the server's load. */
export function StatusBar() {
  return (
    <section className="status-bar" aria-label="상단 상태 막대">
      <Clock />
      <span className="status-bar-divider" aria-hidden="true" />
      <WeatherItem />
      <ServerItem />
    </section>
  );
}

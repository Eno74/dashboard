import { CALENDAR_CONNECT_PATH, CALENDAR_NOT_CONNECTED } from '../lib/api.ts';
import type { Cached } from '../lib/cache.ts';
import type { CalendarEvent } from '../lib/model.ts';
import { CacheStatus } from './CacheStatus.tsx';

export function CalendarStatus({ cached }: { cached: Cached<CalendarEvent[]> }) {
  if (cached.error?.message === CALENDAR_NOT_CONNECTED) {
    return (
      <p className="calendar-connect" role="status">
        Google 캘린더를 읽으려면 Google 계정의 권한이 필요합니다. 권한이 만료되었으면 다시 연결하세요.{' '}
        <a className="pill pill-primary" href={CALENDAR_CONNECT_PATH}>
          Google 캘린더 연결
        </a>
      </p>
    );
  }
  return <CacheStatus cached={cached} label="일정" />;
}

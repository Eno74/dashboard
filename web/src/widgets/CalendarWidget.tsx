import { useEffect } from 'react';
import { caches } from '../lib/cache.ts';
import type { CalendarEvent } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CalendarStatus } from './CalendarStatus.tsx';
import { dateKey, eventSpan } from './calendarMonth.ts';
import { CardState } from './Card.tsx';

const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

function pad(value: number): string {
  return String(value).padStart(2, '0');
}

/** Local calendar date of an event start as 'YYYY-MM-DD'. */
function dayKey(event: CalendarEvent): string {
  if (event.allDay) return event.start.slice(0, 10);
  const date = new Date(event.start);
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** '11월 15일 (일)' for a 'YYYY-MM-DD' key. */
function dayHeading(key: string): string {
  const [year, month, day] = key.split('-').map(Number);
  const date = new Date(year ?? 0, (month ?? 1) - 1, day ?? 1);
  return `${date.getMonth() + 1}월 ${date.getDate()}일 (${WEEKDAYS[date.getDay()] ?? ''})`;
}

function clock(iso: string): string {
  const date = new Date(iso);
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function timeLabel(event: CalendarEvent): string {
  return event.allDay ? '종일' : `${clock(event.start)}–${clock(event.end)}`;
}

function groupByDay(events: CalendarEvent[]): { key: string; events: CalendarEvent[] }[] {
  const groups: { key: string; events: CalendarEvent[] }[] = [];
  for (const event of events) {
    const key = dayKey(event);
    const last = groups[groups.length - 1];
    if (last !== undefined && last.key === key) last.events.push(event);
    else groups.push({ key, events: [event] });
  }
  return groups;
}

/** Upcoming Google Calendar events, grouped by local date. Read only. */
export function CalendarWidget() {
  const cached = useCached(caches.calendar);

  useEffect(() => {
    void requestRefresh('calendar');
  }, []);

  // The cache also holds past days for the month widget; this list starts now.
  const now = new Date();
  const today = dateKey(now);
  const events = (cached.data ?? []).filter((event) =>
    event.allDay ? eventSpan(event).end >= today : new Date(event.end).getTime() > now.getTime(),
  );
  return (
    <div className="calendar-widget">
      <CalendarStatus cached={cached} />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 일정을 가져오지 않았습니다.</CardState>}
      {cached.data !== null && events.length === 0 && <CardState kind="empty">다가오는 일정이 없습니다.</CardState>}
      {groupByDay(events).map((group) => (
        <section key={group.key}>
          <h3>{dayHeading(group.key)}</h3>
          <ul className="calendar-list">
            {group.events.map((event) => (
              <li key={event.id} className="calendar-event">
                <span className="calendar-time">{timeLabel(event)}</span>
                <span className="calendar-title">{event.title}</span>
                {event.location !== undefined && event.location !== '' && (
                  <span className="calendar-location">{event.location}</span>
                )}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

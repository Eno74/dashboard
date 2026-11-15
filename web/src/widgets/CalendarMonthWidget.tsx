import { useEffect, useMemo, useState } from 'react';
import { caches } from '../lib/cache.ts';
import type { CalendarEvent } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated } from './CacheStatus.tsx';
import {
  dateKey,
  dayHeading,
  eventsOnDay,
  monthMatrix,
  monthTitle,
  parseKey,
  shiftMonth,
  timeLabel,
  WEEKDAYS,
} from './calendarMonth.ts';

const DOT_KEYS = ['first', 'second', 'third'];

/** Month grid of the cached Google Calendar events with the selected day's events below. Read only. */
export function CalendarMonthWidget() {
  const cached = useCached(caches.calendar);
  const todayKey = dateKey(new Date());
  const [view, setView] = useState(() => {
    const today = parseKey(todayKey);
    return { year: today.getFullYear(), month: today.getMonth() };
  });
  const [selected, setSelected] = useState(todayKey);

  useEffect(() => {
    void requestRefresh('calendar');
  }, []);

  const weeks = useMemo(() => monthMatrix(view.year, view.month), [view]);
  const events = useMemo<CalendarEvent[]>(() => cached.data ?? [], [cached.data]);
  const byDay = useMemo(() => {
    const map = new Map<string, CalendarEvent[]>();
    for (const cell of weeks.flat()) map.set(cell.key, eventsOnDay(events, cell.key));
    return map;
  }, [weeks, events]);

  function showMonth(year: number, month: number) {
    setView({ year, month });
    const today = parseKey(todayKey);
    const inToday = today.getFullYear() === year && today.getMonth() === month;
    setSelected(dateKey(new Date(year, month, inToday ? today.getDate() : 1)));
  }

  function shift(delta: number) {
    const next = shiftMonth(view.year, view.month, delta);
    showMonth(next.year, next.month);
  }

  const selectedEvents = byDay.get(selected) ?? eventsOnDay(events, selected);
  return (
    <div className="calendar-month">
      <CacheStatus cached={cached} label="일정" />
      <div className="calendar-month-nav">
        <button type="button" aria-label="이전 달" onClick={() => shift(-1)}>
          ‹
        </button>
        <strong className="calendar-month-title" aria-live="polite">
          {monthTitle(view.year, view.month)}
        </strong>
        <button type="button" aria-label="다음 달" onClick={() => shift(1)}>
          ›
        </button>
      </div>
      <div className="calendar-month-grid">
        {WEEKDAYS.map((weekday) => (
          <span key={weekday} className="calendar-month-weekday">
            {weekday}
          </span>
        ))}
        {weeks.flat().map((cell) => {
          const count = byDay.get(cell.key)?.length ?? 0;
          const classes = ['calendar-month-day'];
          if (!cell.inMonth) classes.push('is-outside');
          if (cell.key === todayKey) classes.push('is-today');
          return (
            <button
              key={cell.key}
              type="button"
              className={classes.join(' ')}
              aria-pressed={cell.key === selected}
              aria-label={`${dayHeading(cell.key)}${count > 0 ? `, 일정 ${count}개` : ''}`}
              onClick={() => {
                if (cell.inMonth) setSelected(cell.key);
                else {
                  const date = parseKey(cell.key);
                  setView({ year: date.getFullYear(), month: date.getMonth() });
                  setSelected(cell.key);
                }
              }}
            >
              <span className="calendar-month-num">{cell.day}</span>
              {count > 0 && (
                <span className="calendar-month-marks" aria-hidden="true">
                  <span className="calendar-month-dots">
                    {DOT_KEYS.slice(0, Math.min(count, DOT_KEYS.length)).map((key) => (
                      <i key={key} className="calendar-month-dot" />
                    ))}
                  </span>
                  <span className="calendar-month-count">{count}</span>
                </span>
              )}
            </button>
          );
        })}
      </div>
      <div className="calendar-month-detail">
        <h3>{dayHeading(selected)}</h3>
        {cached.data === null && cached.error === null && <p>아직 일정을 가져오지 않았습니다.</p>}
        {cached.data !== null && selectedEvents.length === 0 && <p>이 날은 일정이 없습니다.</p>}
        <ul className="calendar-list">
          {selectedEvents.map((event) => (
            <li key={event.id} className="calendar-event">
              <span className="calendar-time">{timeLabel(event)}</span>
              <span className="calendar-title">{event.title}</span>
              {event.location !== undefined && event.location !== '' && (
                <span className="calendar-location">{event.location}</span>
              )}
            </li>
          ))}
        </ul>
      </div>
      <LastUpdated cached={cached} />
    </div>
  );
}

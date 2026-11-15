import { type PointerEvent, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { caches, settings, updateSettings } from '../lib/cache.ts';
import type { CalendarEvent, CalendarView } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached, useStore } from '../lib/useCached.ts';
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
import type { WidgetProps } from './types.ts';

/** Event titles per day in the month view, and bars per day in the agenda view. */
const MAX_CHIPS = 3;
const MAX_BARS = 3;
/** Splitter travel (px) that switches the view on release. */
const SWITCH_DISTANCE = 40;
/** Pointer travel (px) before a press on the splitter counts as a drag instead of a click. */
const DRAG_THRESHOLD = 4;
/** Snap after a drag release or a day pick: ease in and out from where it was. */
const SNAP: KeyframeAnimationOptions = { duration: 220, easing: 'ease-in-out' };
/** Clicking the grip: a strong ease-out, fast start and a long settle. */
const TOGGLE: KeyframeAnimationOptions = { duration: 420, easing: 'cubic-bezier(.16, 1, .3, 1)' };

interface Drag {
  pointerId: number;
  startY: number;
  startHeight: number;
  /** Grid height bounds for this drag. */
  min: number;
  max: number;
  dy: number;
}

/**
 * Month calendar of the cached Google Calendar events. Read only. Dragging the
 * bar between the grid and the day list switches between the full month view and
 * the compact grid with the selected day's agenda; the choice stays in this browser.
 */
export function CalendarMonthWidget({ instance }: WidgetProps) {
  const cached = useCached(caches.calendar);
  const todayKey = dateKey(new Date());
  const [view, setView] = useState(() => {
    const today = parseKey(todayKey);
    return { year: today.getFullYear(), month: today.getMonth() };
  });
  const [selected, setSelected] = useState(todayKey);
  const { calendarViews } = useStore(settings);
  const mode: CalendarView = calendarViews[instance.id] ?? 'agenda';
  const [drag, setDrag] = useState<Drag | null>(null);
  const gridRef = useRef<HTMLDivElement>(null);
  const detailRef = useRef<HTMLDivElement>(null);
  // Grid height in the agenda view, the lower bound when dragging up from the month view.
  const compactHeight = useRef<number | null>(null);
  // Grid height to animate from, and how, on the next render that is not dragging.
  const pending = useRef<{ from: number; timing: KeyframeAnimationOptions } | null>(null);

  useLayoutEffect(() => {
    const grid = gridRef.current;
    if (grid === null || drag !== null) return;
    const to = grid.getBoundingClientRect().height;
    if (mode === 'agenda') compactHeight.current = to;
    const next = pending.current;
    pending.current = null;
    if (next === null || Math.abs(next.from - to) < 1 || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    // flex-basis (not height) because the month view sizes the grid with flex-grow.
    grid.animate(
      [
        { flexGrow: 0, flexShrink: 0, flexBasis: `${next.from}px` },
        { flexGrow: 0, flexShrink: 0, flexBasis: `${to}px` },
      ],
      next.timing,
    );
  });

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

  function setMode(next: CalendarView, timing: KeyframeAnimationOptions = SNAP) {
    if (next === mode) return;
    const from = gridRef.current?.getBoundingClientRect().height;
    if (pending.current === null && from !== undefined) pending.current = { from, timing };
    updateSettings({ calendarViews: { ...calendarViews, [instance.id]: next } });
  }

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

  function selectDay(key: string, inMonth: boolean) {
    if (!inMonth) {
      const date = parseKey(key);
      setView({ year: date.getFullYear(), month: date.getMonth() });
    }
    setSelected(key);
    // Picking a day in the full month view opens its agenda.
    setMode('agenda');
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    const startHeight = gridRef.current?.getBoundingClientRect().height ?? 0;
    // The grid moves only between the two views' heights.
    const [min, max] =
      mode === 'month'
        ? [Math.min(compactHeight.current ?? startHeight * 0.45, startHeight), startHeight]
        : [startHeight, startHeight + (detailRef.current?.getBoundingClientRect().height ?? 0)];
    setDrag({ pointerId: event.pointerId, startY: event.clientY, startHeight, min, max, dy: 0 });
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    const height = Math.min(Math.max(drag.startHeight + event.clientY - drag.startY, drag.min), drag.max);
    setDrag({ ...drag, dy: height - drag.startHeight });
  }

  function onPointerUp(event: PointerEvent<HTMLDivElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    setDrag(null);
    const moved = Math.abs(drag.dy) > DRAG_THRESHOLD;
    // Snap (to the other view or back) from where the pointer left the grid.
    if (moved) pending.current = { from: drag.startHeight + drag.dy, timing: SNAP };
    if (!moved) setMode(mode === 'month' ? 'agenda' : 'month', TOGGLE);
    else if (drag.dy <= -SWITCH_DISTANCE) setMode('agenda');
    else if (drag.dy >= SWITCH_DISTANCE) setMode('month');
  }

  const selectedEvents = byDay.get(selected) ?? eventsOnDay(events, selected);
  // While dragging, the grid follows the pointer; on release it snaps to a view.
  const gridStyle =
    drag !== null && Math.abs(drag.dy) > DRAG_THRESHOLD ? { flex: `0 0 ${drag.startHeight + drag.dy}px` } : undefined;

  return (
    <div className={`calendar-month is-${mode}${drag !== null ? ' is-dragging' : ''}`}>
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
      <div
        ref={gridRef}
        className="calendar-month-grid"
        style={{
          ...gridStyle,
          gridTemplateRows: `auto repeat(${weeks.length}, minmax(0, 1fr))`,
        }}
      >
        {WEEKDAYS.map((weekday) => (
          <span key={weekday} className="calendar-month-weekday">
            {weekday}
          </span>
        ))}
        {weeks.flat().map((cell) => {
          const dayEvents = byDay.get(cell.key) ?? [];
          const count = dayEvents.length;
          const classes = ['calendar-month-day'];
          if (!cell.inMonth) classes.push('is-outside');
          if (cell.key === todayKey) classes.push('is-today');
          const weekday = parseKey(cell.key).getDay();
          if (weekday === 0) classes.push('is-sunday');
          if (weekday === 6) classes.push('is-saturday');
          return (
            <button
              key={cell.key}
              type="button"
              className={classes.join(' ')}
              aria-pressed={cell.key === selected}
              aria-label={`${dayHeading(cell.key)}${count > 0 ? `, 일정 ${count}개` : ''}`}
              onClick={() => selectDay(cell.key, cell.inMonth)}
            >
              <span className="calendar-month-num">{cell.day}</span>
              {count > 0 &&
                (mode === 'month' ? (
                  <span className="calendar-month-chips" aria-hidden="true">
                    {dayEvents.slice(0, MAX_CHIPS).map((event) => (
                      <span
                        key={event.id}
                        className={event.allDay ? 'calendar-month-chip is-all-day' : 'calendar-month-chip'}
                      >
                        {event.title}
                      </span>
                    ))}
                    {count > MAX_CHIPS && <span className="calendar-month-more">+{count - MAX_CHIPS}</span>}
                  </span>
                ) : (
                  <span className="calendar-month-bars" aria-hidden="true">
                    {dayEvents.slice(0, MAX_BARS).map((event) => (
                      <i key={event.id} className="calendar-month-bar" />
                    ))}
                  </span>
                ))}
            </button>
          );
        })}
      </div>
      {/* biome-ignore lint/a11y/useSemanticElements: a draggable splitter has no native element */}
      <div
        className="calendar-month-splitter"
        role="separator"
        aria-orientation="horizontal"
        aria-label={mode === 'month' ? '끌어 올려 일정 목록 보기' : '끌어 내려 달력 크게 보기'}
        title="끌거나 눌러서 달력·일정 보기 전환"
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={() => setDrag(null)}
      >
        <span className="calendar-month-grip" />
      </div>
      {mode === 'agenda' && (
        <div ref={detailRef} className="calendar-month-detail">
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
      )}
      <LastUpdated cached={cached} />
    </div>
  );
}

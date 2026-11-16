import {
  type CSSProperties,
  type PointerEvent,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { caches } from '../lib/cache.ts';
import type { CalendarEvent, CalendarView } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { LastUpdated } from './CacheStatus.tsx';
import { CalendarStatus } from './CalendarStatus.tsx';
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
  startHeight: number;
  /** Grid height bounds for this drag. */
  min: number;
  max: number;
  dy: number;
}

interface ZoomCard {
  key: string;
  left: number;
  top: number;
  width: number;
  height: number;
  /** Where the clicked day sits inside the card, so the card grows out of that cell. */
  originX: number;
  originY: number;
  closing: boolean;
}

const ZOOM_MAX_WIDTH = 280;
const ZOOM_BASE_HEIGHT = 84;
const ZOOM_EVENT_HEIGHT = 56;
const ZOOM_MIN_HEIGHT = 130;
const ZOOM_MAX_HEIGHT = 340;

/**
 * Month calendar of the cached Google Calendar events. Read only. Dragging the
 * bar between the grid and the day list switches between the full month view and
 * the compact grid with the selected day's agenda; the choice stays in this browser.
 */
export function CalendarMonthWidget({ instance, onConfigChange }: WidgetProps) {
  const cached = useCached(caches.calendar);
  const todayKey = dateKey(new Date());
  const [view, setView] = useState(() => {
    const today = parseKey(todayKey);
    return { year: today.getFullYear(), month: today.getMonth() };
  });
  const [selected, setSelected] = useState(todayKey);
  // Month view: the clicked day grows into a card over the grid instead of collapsing the grid.
  const [zoom, setZoom] = useState<ZoomCard | null>(null);
  const mode: CalendarView = instance.config.view === 'month' ? 'month' : 'agenda';
  const gridRef = useRef<HTMLDivElement>(null);
  const detailRef = useRef<HTMLDivElement>(null);
  // Grid height in the agenda view, the lower bound when dragging up from the month view.
  const compactHeight = useRef<number | null>(null);
  // Grid height to animate from, and how, on the next render that is not dragging.
  const pending = useRef<{ from: number; timing: KeyframeAnimationOptions } | null>(null);
  const pointer = usePointerDrag<Drag>({
    threshold: DRAG_THRESHOLD,
    axis: 'y',
    capture: 'down',
    onMove: (press) => {
      const current = press.data;
      const height = Math.min(Math.max(current.startHeight + press.dy, current.min), current.max);
      return { ...current, dy: height - current.startHeight };
    },
    onEnd: (press) => {
      const current = press.data;
      // Keep the splitter's clamped-height switch semantics, not list drop semantics.
      const moved = Math.abs(current.dy) > DRAG_THRESHOLD;
      if (moved) pending.current = { from: current.startHeight + current.dy, timing: SNAP };
      if (!moved) setMode(mode === 'month' ? 'agenda' : 'month', TOGGLE);
      else if (current.dy <= -SWITCH_DISTANCE) setMode('agenda');
      else if (current.dy >= SWITCH_DISTANCE) setMode('month');
    },
  });
  const drag = pointer.drag?.data ?? null;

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

  /** Plays the shrink-out animation, then the card unmounts (see onAnimationEnd). */
  const closeZoom = useCallback(() => {
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
    setZoom((current) => (current === null || reduced ? null : { ...current, closing: true }));
  }, []);

  // The zoom card closes on Escape or a press outside it (a press on a day button toggles it itself).
  useEffect(() => {
    if (zoom === null) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') closeZoom();
    };
    const onPress = (event: Event) => {
      const target = event.target;
      if (target instanceof Element && target.closest('.calendar-month-zoom, .calendar-month-day') !== null) return;
      closeZoom();
    };
    document.addEventListener('keydown', onKey);
    document.addEventListener('pointerdown', onPress);
    return () => {
      document.removeEventListener('keydown', onKey);
      document.removeEventListener('pointerdown', onPress);
    };
  }, [zoom, closeZoom]);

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
    setZoom(null);
    if (next === mode) return;
    const from = gridRef.current?.getBoundingClientRect().height;
    if (pending.current === null && from !== undefined) pending.current = { from, timing };
    onConfigChange({ ...instance.config, view: next });
  }

  function showMonth(year: number, month: number) {
    setView({ year, month });
    const today = parseKey(todayKey);
    const inToday = today.getFullYear() === year && today.getMonth() === month;
    setSelected(dateKey(new Date(year, month, inToday ? today.getDate() : 1)));
  }

  function shift(delta: number) {
    setZoom(null);
    const next = shiftMonth(view.year, view.month, delta);
    showMonth(next.year, next.month);
  }

  function selectDay(key: string, inMonth: boolean, cell: HTMLElement) {
    if (!inMonth) {
      const date = parseKey(key);
      setView({ year: date.getFullYear(), month: date.getMonth() });
    }
    setSelected(key);
    if (mode !== 'month' || !inMonth) {
      closeZoom();
      return;
    }
    const grid = gridRef.current;
    if (grid === null) return;
    if (zoom !== null && !zoom.closing && zoom.key === key) {
      closeZoom();
      return;
    }
    // Height follows the number of events, up to a cap (the card scrolls beyond it).
    const count = byDay.get(key)?.length ?? 0;
    const room = grid.clientHeight - 8;
    const height = Math.min(
      Math.max(ZOOM_BASE_HEIGHT + count * ZOOM_EVENT_HEIGHT, ZOOM_MIN_HEIGHT),
      ZOOM_MAX_HEIGHT,
      room,
    );
    const width = Math.min(grid.clientWidth - 8, ZOOM_MAX_WIDTH);
    const centerX = cell.offsetLeft + cell.offsetWidth / 2;
    const left = Math.min(Math.max(centerX - width / 2, 4), grid.clientWidth - width - 4);
    const top = Math.min(Math.max(cell.offsetTop - 6, 4), Math.max(grid.clientHeight - height - 4, 4));
    setZoom({
      key,
      left,
      top,
      width,
      height,
      originX: centerX - left,
      originY: cell.offsetTop + cell.offsetHeight / 2 - top,
      closing: false,
    });
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    pointer.start(event, () => {
      const startHeight = gridRef.current?.getBoundingClientRect().height ?? 0;
      // The grid moves only between the two views' heights.
      const [min, max] =
        mode === 'month'
          ? [Math.min(compactHeight.current ?? startHeight * 0.45, startHeight), startHeight]
          : [startHeight, startHeight + (detailRef.current?.getBoundingClientRect().height ?? 0)];
      return { startHeight, min, max, dy: 0 };
    });
  }

  const selectedEvents = byDay.get(selected) ?? eventsOnDay(events, selected);
  const zoomEvents = zoom === null ? [] : (byDay.get(zoom.key) ?? []);
  // While dragging, the grid follows the pointer; on release it snaps to a view.
  const gridStyle =
    drag !== null && Math.abs(drag.dy) > DRAG_THRESHOLD ? { flex: `0 0 ${drag.startHeight + drag.dy}px` } : undefined;

  return (
    <div className={`calendar-month is-${mode}${drag !== null ? ' is-dragging' : ''}`}>
      <CalendarStatus cached={cached} />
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
              onClick={(event) => selectDay(cell.key, cell.inMonth, event.currentTarget)}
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
        {zoom !== null && (
          <div
            className={`calendar-month-zoom${zoom.closing ? ' is-closing' : ''}`}
            role="dialog"
            aria-label={dayHeading(zoom.key)}
            onAnimationEnd={(event) => {
              if (zoom.closing && event.target === event.currentTarget) setZoom(null);
            }}
            style={
              {
                left: zoom.left,
                top: zoom.top,
                width: zoom.width,
                height: zoom.height,
                transformOrigin: `${zoom.originX}px ${zoom.originY}px`,
              } as CSSProperties
            }
          >
            <div className="calendar-month-zoom-head">
              <h3>{dayHeading(zoom.key)}</h3>
              <button type="button" aria-label="닫기" onClick={closeZoom}>
                ×
              </button>
            </div>
            {zoomEvents.length === 0 ? (
              <p>이 날은 일정이 없습니다.</p>
            ) : (
              <ul className="calendar-list">
                {zoomEvents.map((event) => (
                  <li key={event.id} className="calendar-event">
                    <span className="calendar-time">{timeLabel(event)}</span>
                    <span className="calendar-title">{event.title}</span>
                    {event.location !== undefined && event.location !== '' && (
                      <span className="calendar-location">{event.location}</span>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </div>
      {/* biome-ignore lint/a11y/useSemanticElements: a draggable splitter has no native element */}
      <div
        className="calendar-month-splitter"
        role="separator"
        aria-orientation="horizontal"
        aria-label={mode === 'month' ? '끌어 올려 일정 목록 보기' : '끌어 내려 달력 크게 보기'}
        title="끌거나 눌러서 달력·일정 보기 전환"
        onPointerDown={onPointerDown}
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

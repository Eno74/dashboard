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
import { CALENDAR_NOT_CONNECTED, createCalendarEvent, deleteCalendarEvent, LOGIN_PATH, updateCalendarEvent } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import type { CalendarEvent, CalendarEventInput, CalendarView } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { CalendarDayEvents } from './CalendarDayEvents.tsx';
import { CalendarStatus } from './CalendarStatus.tsx';
import {
  dateKey,
  dayHeading,
  eventStartKey,
  eventsOnDay,
  monthMatrix,
  monthTitle,
  moveEvent,
  parseKey,
  previewEvent,
  shiftMonth,
  WEEKDAYS,
} from './calendarMonth.ts';
import { CardState } from './Card.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';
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

interface ChipDrag {
  event: CalendarEvent;
  /** Day under the pointer, null outside the grid. */
  over: string | null;
}

interface ZoomCard {
  key: string;
  left: number;
  /** Offset of the clicked cell and the grid height, to place the card again when it grows. */
  cellTop: number;
  gridHeight: number;
  width: number;
  height: number;
  /** Where the clicked day sits inside the card, so the card grows out of that cell. */
  originX: number;
  originY: number;
  closing: boolean;
}

const ZOOM_MAX_WIDTH = 280;
/** Heading and the add button. */
const ZOOM_BASE_HEIGHT = 116;
const ZOOM_EVENT_HEIGHT = 56;
const ZOOM_MIN_HEIGHT = 150;
const ZOOM_MAX_HEIGHT = 340;
/** The event editor needs this much; the card scrolls when the grid is smaller. */
const ZOOM_EDIT_HEIGHT = 330;

function zoomTop(cellTop: number, gridHeight: number, height: number): number {
  return Math.min(Math.max(cellTop - 6, 4), Math.max(gridHeight - height - 4, 4));
}

/**
 * Month calendar of the account's Google Calendar. Clicking a day selects it; in the month view a
 * second click on the selected day opens it as a card over the grid (the agenda view shows it in
 * the list below) where events are added, edited and deleted; a chip
 * dragged onto another day moves that event. Dragging the bar between the grid and the day list
 * switches between the full month view and the compact grid with the selected day's agenda; the
 * choice stays in this browser.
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
  const [zoomEditing, setZoomEditing] = useState(false);
  // Shown instead of the cache from a write until the refetch lands (or the write fails).
  const [pendingEvents, setPendingEvents] = useState<CalendarEvent[] | null>(null);
  const [saveState, setSaveState] = useState<SaveState>({ kind: 'idle' });
  const busy = saveState.kind === 'saving';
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
  const chipPointer = usePointerDrag<ChipDrag>({
    threshold: DRAG_THRESHOLD,
    axis: 'distance',
    // A plain press on a chip still opens its day.
    capture: 'threshold',
    onMove: (press, event) => {
      const cell = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLElement>('.calendar-month-day');
      return { ...press.data, over: cell?.dataset.key ?? null };
    },
    onEnd: (press) => {
      const { event, over } = press.data;
      if (!press.moved || over === null || over === eventStartKey(event)) return;
      const input = moveEvent(event, over);
      void commit(
        events.map((item) => (item.id === event.id ? previewEvent(event.id, input) : item)),
        () => updateCalendarEvent(event.id, input),
      );
    },
  });
  const chipDrag = chipPointer.drag?.moved ? chipPointer.drag.data : null;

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
  const events = useMemo<CalendarEvent[]>(() => pendingEvents ?? cached.data ?? [], [pendingEvents, cached.data]);
  const byDay = useMemo(() => {
    const map = new Map<string, CalendarEvent[]>();
    for (const cell of weeks.flat()) map.set(cell.key, eventsOnDay(events, cell.key));
    return map;
  }, [weeks, events]);

  /** Shows `next` at once, sends the write, then refetches; a failure goes back to the cache. */
  async function commit(next: CalendarEvent[], send: () => Promise<unknown>): Promise<boolean> {
    if (busy) return false;
    setPendingEvents(next);
    setSaveState({ kind: 'saving' });
    try {
      await send();
    } catch (error) {
      setPendingEvents(null);
      setSaveState({ kind: 'failed', message: errorMessage(error) });
      return false;
    }
    const refreshed = await requestRefresh('calendar');
    if (refreshed) setPendingEvents(null);
    setSaveState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    return true;
  }

  const create = (input: CalendarEventInput) =>
    commit([...events, previewEvent('pending-new', input)], () => createCalendarEvent(input));
  const update = (event: CalendarEvent, input: CalendarEventInput) =>
    commit(events.map((item) => (item.id === event.id ? previewEvent(event.id, input) : item)), () =>
      updateCalendarEvent(event.id, input));
  const remove = (event: CalendarEvent) =>
    commit(events.filter((item) => item.id !== event.id), () => deleteCalendarEvent(event.id));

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
    const wasSelected = key === selected;
    setSelected(key);
    // Month view: the first click only highlights the day; a click on the highlighted day opens it.
    if (mode !== 'month' || !inMonth || !wasSelected) {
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
    const gridHeight = grid.clientHeight;
    const height = Math.min(
      Math.max(ZOOM_BASE_HEIGHT + count * ZOOM_EVENT_HEIGHT, ZOOM_MIN_HEIGHT),
      ZOOM_MAX_HEIGHT,
      gridHeight - 8,
    );
    const width = Math.min(grid.clientWidth - 8, ZOOM_MAX_WIDTH);
    const centerX = cell.offsetLeft + cell.offsetWidth / 2;
    const left = Math.min(Math.max(centerX - width / 2, 4), grid.clientWidth - width - 4);
    const top = zoomTop(cell.offsetTop, gridHeight, height);
    setZoomEditing(false);
    setZoom({
      key,
      left,
      cellTop: cell.offsetTop,
      gridHeight,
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
  const zoomHeight = zoom === null ? 0 : zoomEditing ? Math.min(ZOOM_EDIT_HEIGHT, zoom.gridHeight - 8) : zoom.height;
  const zoomTopNow = zoom === null ? 0 : zoomTop(zoom.cellTop, zoom.gridHeight, zoomHeight);
  const dayEventsProps = {
    loaded: cached.data !== null,
    busy,
    onCreate: create,
    onUpdate: update,
    onDelete: remove,
  };
  // While dragging, the grid follows the pointer; on release it snaps to a view.
  const gridStyle =
    drag !== null && Math.abs(drag.dy) > DRAG_THRESHOLD ? { flex: `0 0 ${drag.startHeight + drag.dy}px` } : undefined;

  return (
    <div className={`calendar-month is-${mode}${drag !== null ? ' is-dragging' : ''}${chipDrag !== null ? ' is-moving-event' : ''}`}>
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
          if (chipDrag !== null && chipDrag.over === cell.key) classes.push('is-drop-target');
          return (
            <button
              key={cell.key}
              type="button"
              className={classes.join(' ')}
              data-key={cell.key}
              aria-pressed={cell.key === selected}
              aria-label={`${dayHeading(cell.key)}${count > 0 ? `, 일정 ${count}개` : ''}`}
              onClick={(event) => {
                if (chipPointer.consumeClick(event)) return;
                selectDay(cell.key, cell.inMonth, event.currentTarget);
              }}
            >
              <span className="calendar-month-num">{cell.day}</span>
              {count > 0 &&
                (mode === 'month' ? (
                  <span className="calendar-month-chips" aria-hidden="true">
                    {dayEvents.slice(0, MAX_CHIPS).map((event) => {
                      const chipClasses = ['calendar-month-chip'];
                      if (event.allDay) chipClasses.push('is-all-day');
                      if (chipDrag?.event.id === event.id) chipClasses.push('is-dragging');
                      return (
                        <span
                          key={event.id}
                          className={chipClasses.join(' ')}
                          title="끌어서 다른 날로 옮기기"
                          onPointerDown={(press) => {
                            if (!busy) chipPointer.start(press, () => ({ event, over: null }));
                          }}
                        >
                          {event.title}
                        </span>
                      );
                    })}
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
                top: zoomTopNow,
                width: zoom.width,
                height: zoomHeight,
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
            <CalendarDayEvents
              key={zoom.key}
              dayKey={zoom.key}
              events={zoomEvents}
              onEditingChange={setZoomEditing}
              {...dayEventsProps}
            />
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
          {cached.data === null && cached.error === null && <CardState kind="empty">아직 일정을 가져오지 않았습니다.</CardState>}
          <CalendarDayEvents key={selected} dayKey={selected} events={selectedEvents} {...dayEventsProps} />
        </div>
      )}
      {busy && <Toast>일정을 저장하는 중입니다…</Toast>}
      <SaveMessage state={saveState} />
      {saveState.kind === 'failed' && saveState.message === CALENDAR_NOT_CONNECTED && (
        <p className="calendar-connect" role="status">
          일정을 바꾸려면 쓰기 권한으로 다시 연결해야 합니다.{' '}
          <a className="pill pill-primary" href={LOGIN_PATH}>
            Google 캘린더 다시 연결
          </a>
        </p>
      )}
    </div>
  );
}

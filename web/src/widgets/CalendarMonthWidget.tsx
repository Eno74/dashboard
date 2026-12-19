import { type CSSProperties, useCallback, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { CALENDAR_CONNECT_PATH, CALENDAR_NOT_CONNECTED, createCalendarEvent, deleteCalendarEvent, updateCalendarEvent } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import type { CalendarEvent, CalendarEventInput, CalendarView } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { CalendarDayEvents } from './CalendarDayEvents.tsx';
import { CalendarStatus } from './CalendarStatus.tsx';
import {
  type AgendaGroup,
  type AgendaItem,
  addDays,
  agenda,
  dateKey,
  dayHeading,
  EVENT_KINDS,
  eventKind,
  eventStartKey,
  eventsOnDay,
  isMultiDay,
  layoutWeek,
  monthMatrix,
  monthTitle,
  moveEvent,
  parseKey,
  previewEvent,
  rangeTitle,
  shiftMonth,
  WEEKDAYS,
  type WeekLayout,
  weekKeys,
  weekStart,
} from './calendarMonth.ts';
import { CardState } from './Card.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';
import type { WidgetProps } from './types.ts';

/** Event lanes per week row in the month view, and multi-day bar lanes in the two-week strip. */
const MONTH_LANES = 3;
const STRIP_LANES = 2;
/** Dots per day in the strip. */
const MAX_DOTS = 3;
/** Pointer travel (px) before a press on an event counts as a drag instead of a click. */
const DRAG_THRESHOLD = 4;

const GROUP_NAMES: Record<AgendaGroup['kind'], string> = { today: '오늘', tomorrow: '내일', week: '이번 주', next: '다음 주' };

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

/** The day button under a point; event bars lie over the day buttons. */
function dayAt(x: number, y: number): HTMLElement | null {
  for (const element of document.elementsFromPoint(x, y)) {
    if (element instanceof HTMLElement && element.classList.contains('calendar-month-day')) return element;
  }
  return null;
}

function weekdayClass(key: string): string {
  const weekday = parseKey(key).getDay();
  return weekday === 0 ? ' is-sunday' : weekday === 6 ? ' is-saturday' : '';
}

/** One piece of a bar: square ends where the event goes on into the neighbouring week. */
function barClass(bar: WeekLayout['bars'][number], base: string): string {
  let classes = `${base} is-${eventKind(bar.event)}`;
  if (bar.event.allDay || bar.from !== bar.to || bar.continuesBefore || bar.continuesAfter) classes += ' is-filled';
  if (bar.continuesBefore) classes += ' is-continued-before';
  if (bar.continuesAfter) classes += ' is-continued-after';
  return classes;
}

/**
 * Google Calendar of the account. The default view is a two-week strip (this week and next,
 * past days dimmed) over a list of today, tomorrow and the rest of the two weeks; "월 보기"
 * switches to the month grid, and the choice stays in this browser. Multi-day events are one
 * continuous bar in both grids, wrapping at week rows. A day picked in the strip shows its events
 * below, where they are added, edited and deleted. In the month view a second click on the
 * selected day opens it as a card over the grid, and an event dragged onto another day moves it.
 */
export function CalendarMonthWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const cached = useCached(caches.calendar);
  const todayKey = dateKey(new Date());
  const [view, setView] = useState(() => {
    const today = parseKey(todayKey);
    return { year: today.getFullYear(), month: today.getMonth() };
  });
  const [selected, setSelected] = useState(todayKey);
  // Strip view: the day whose events replace the list, null for the list.
  const [picked, setPicked] = useState<string | null>(null);
  const [showPast, setShowPast] = useState(false);
  // Month view: the clicked day grows into a card over the grid.
  const [zoom, setZoom] = useState<ZoomCard | null>(null);
  const [zoomEditing, setZoomEditing] = useState(false);
  const [grid, setGrid] = useState<HTMLDivElement | null>(null);
  // Shown instead of the cache from a write until the refetch lands (or the write fails).
  const [pendingEvents, setPendingEvents] = useState<CalendarEvent[] | null>(null);
  const [saveState, setSaveState] = useState<SaveState>({ kind: 'idle' });
  const busy = saveState.kind === 'saving';
  const mode: CalendarView = instance.config.view === 'month' ? 'month' : 'agenda';
  const chipPointer = usePointerDrag<ChipDrag>({
    threshold: DRAG_THRESHOLD,
    axis: 'distance',
    // A plain press on an event still opens its day.
    capture: 'threshold',
    onMove: (press, event) => ({ ...press.data, over: dayAt(event.clientX, event.clientY)?.dataset.key ?? null }),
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

  /** Plays the shrink-out animation, then the card unmounts (see onAnimationEnd). */
  const closeZoom = useCallback(() => {
    const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
    setZoom((current) => (current === null || reduced ? null : { ...current, closing: true }));
  }, []);

  // The zoom card closes on Escape or a press outside it (a press on a day toggles it itself).
  useEffect(() => {
    if (zoom === null) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') closeZoom();
    };
    const onPress = (event: Event) => {
      const target = event.target;
      if (target instanceof Element && target.closest('.calendar-month-zoom, .calendar-month-day, .calendar-bar') !== null) return;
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

  const events = useMemo<CalendarEvent[]>(() => pendingEvents ?? cached.data ?? [], [pendingEvents, cached.data]);
  const weeks = useMemo(() => {
    if (mode === 'month') return monthMatrix(view.year, view.month).map((week) => week[0]?.key ?? todayKey);
    const first = weekStart(todayKey);
    return [first, addDays(first, 7)];
  }, [mode, view, todayKey]);
  const layouts = useMemo(
    () =>
      mode === 'month'
        ? weeks.map((first) => layoutWeek(events, first, MONTH_LANES))
        : weeks.map((first) => layoutWeek(events.filter(isMultiDay), first, STRIP_LANES)),
    [mode, weeks, events],
  );
  const list = useMemo(() => agenda(events, todayKey), [events, todayKey]);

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

  function setMode(next: CalendarView) {
    setZoom(null);
    setPicked(null);
    if (next === 'month') {
      const today = parseKey(todayKey);
      setView({ year: today.getFullYear(), month: today.getMonth() });
      setSelected(todayKey);
    }
    onConfigChange({ ...instance.config, view: next });
  }

  function shift(delta: number) {
    setZoom(null);
    const next = shiftMonth(view.year, view.month, delta);
    setView(next);
    const today = parseKey(todayKey);
    const inToday = today.getFullYear() === next.year && today.getMonth() === next.month;
    setSelected(dateKey(new Date(next.year, next.month, inToday ? today.getDate() : 1)));
  }

  function selectDay(key: string, cell: HTMLElement) {
    if (mode === 'agenda') {
      setPicked(picked === key ? null : key);
      return;
    }
    const date = parseKey(key);
    const inMonth = date.getFullYear() === view.year && date.getMonth() === view.month;
    if (!inMonth) setView({ year: date.getFullYear(), month: date.getMonth() });
    const wasSelected = key === selected;
    setSelected(key);
    // The first click only highlights the day; a click on the highlighted day opens it.
    if (!inMonth || !wasSelected) {
      closeZoom();
      return;
    }
    if (grid === null) return;
    if (zoom !== null && !zoom.closing && zoom.key === key) {
      closeZoom();
      return;
    }
    // Height follows the number of events, up to a cap (the card scrolls beyond it).
    const count = eventsOnDay(events, key).length;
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

  const dayEventsProps = {
    loaded: cached.data !== null,
    busy,
    onCreate: create,
    onUpdate: update,
    onDelete: remove,
  };
  const zoomHeight = zoom === null ? 0 : zoomEditing ? Math.min(ZOOM_EDIT_HEIGHT, zoom.gridHeight - 8) : zoom.height;
  const zoomTopNow = zoom === null ? 0 : zoomTop(zoom.cellTop, zoom.gridHeight, zoomHeight);

  function renderWeek(first: string, layout: WeekLayout) {
    const keys = weekKeys(first);
    const lanes = mode === 'month' ? MONTH_LANES : STRIP_LANES;
    // Month: day number, event lanes, '+n'. Strip: day number, dots, multi-day bar lanes.
    const rows = mode === 'month' ? `auto repeat(${lanes + 1}, auto) minmax(0, 1fr)` : `auto auto repeat(${lanes}, auto)`;
    return (
      <div key={first} className="calendar-week" style={{ gridTemplateRows: rows }}>
        {keys.map((key, column) => {
          const dayEvents = eventsOnDay(events, key);
          const date = parseKey(key);
          let classes = `calendar-month-day${weekdayClass(key)}`;
          if (mode === 'month' && (date.getMonth() !== view.month || date.getFullYear() !== view.year)) classes += ' is-outside';
          if (mode === 'agenda' && key < todayKey) classes += ' is-past';
          if (key === todayKey) classes += ' is-today';
          if (chipDrag !== null && chipDrag.over === key) classes += ' is-drop-target';
          const pressed = mode === 'month' ? key === selected : key === picked;
          const dots = mode === 'agenda' ? dayEvents.filter((event) => !isMultiDay(event)).slice(0, MAX_DOTS) : [];
          return [
            <button
              key={key}
              type="button"
              className={classes}
              data-key={key}
              style={{ gridColumn: column + 1, gridRow: mode === 'month' ? '1 / -1' : '1 / 3' }}
              aria-pressed={pressed}
              aria-label={`${dayHeading(key)}${dayEvents.length > 0 ? `, 일정 ${dayEvents.length}개` : ''}`}
              onClick={(event) => {
                if (chipPointer.consumeClick(event)) return;
                selectDay(key, event.currentTarget);
              }}
            />,
            <span
              key={`${key}-num`}
              className={`calendar-day-num${weekdayClass(key)}`}
              style={{ gridColumn: column + 1, gridRow: 1 }}
              aria-hidden="true"
            >
              {date.getDate()}
            </span>,
            dots.length > 0 && (
              <span key={`${key}-dots`} className="calendar-day-dots" style={{ gridColumn: column + 1, gridRow: 2 }} aria-hidden="true">
                {dots.map((event) => (
                  <i key={event.id} className={`calendar-dot is-${eventKind(event)}`} />
                ))}
              </span>
            ),
            mode === 'month' && (layout.hidden[column] ?? 0) > 0 && (
              <span key={`${key}-more`} className="calendar-month-more" style={{ gridColumn: column + 1, gridRow: lanes + 2 }} aria-hidden="true">
                +{layout.hidden[column]}
              </span>
            ),
          ];
        })}
        {layout.bars.map((bar) => {
          const style: CSSProperties = { gridColumn: `${bar.from + 1} / ${bar.to + 2}`, gridRow: bar.lane + (mode === 'month' ? 2 : 3) };
          if (mode === 'agenda') {
            const past = (keys[bar.to] ?? '') < todayKey;
            return (
              <i
                key={bar.event.id}
                className={`${barClass(bar, 'calendar-bar calendar-strip-bar')}${past ? ' is-past' : ''}`}
                style={style}
                aria-hidden="true"
              />
            );
          }
          return (
            <span
              key={bar.event.id}
              className={`${barClass(bar, 'calendar-bar')}${chipDrag?.event.id === bar.event.id ? ' is-dragging' : ''}`}
              style={style}
              title={`${bar.event.title} · 끌어서 다른 날로 옮기기`}
              aria-hidden="true"
              onPointerDown={(press) => {
                if (!busy) chipPointer.start(press, () => ({ event: bar.event, over: null }));
              }}
              onClick={(click) => {
                if (chipPointer.consumeClick(click)) return;
                const cell = dayAt(click.clientX, click.clientY);
                if (cell?.dataset.key !== undefined) selectDay(cell.dataset.key, cell);
              }}
            >
              {bar.event.title}
            </span>
          );
        })}
      </div>
    );
  }

  function renderItem(item: AgendaItem, past = false) {
    const { event } = item;
    return (
      <li key={`${item.dayKey}-${event.id}`}>
        <button
          type="button"
          className={`calendar-agenda-row is-${eventKind(event)}${past ? ' is-past' : ''}`}
          aria-label={`${event.title}, ${dayHeading(item.dayKey)} 일정 보기`}
          onClick={() => setPicked(item.dayKey)}
        >
          <span className="calendar-agenda-time">{item.label}</span>
          <span className="calendar-agenda-title">{event.title}</span>
          {event.location !== undefined && event.location !== '' && <span className="calendar-agenda-sub">{event.location}</span>}
        </button>
      </li>
    );
  }

  function groupMeta(group: AgendaGroup): string {
    if (group.kind === 'today') return `${dayHeading(group.from)} · ${group.items.length > 0 ? `${group.items.length}개` : '일정 없음'}`;
    if (group.kind === 'tomorrow') return `${dayHeading(group.from)} · D-1`;
    return rangeTitle(group.from, group.to);
  }

  const toggle = (
    <button
      type="button"
      className="calendar-view-toggle"
      aria-pressed={mode === 'month'}
      onClick={() => setMode(mode === 'month' ? 'agenda' : 'month')}
    >
      {mode === 'month' ? '2주 보기 ▴' : '월 보기 ▾'}
    </button>
  );

  return (
    <div className={`calendar-month is-${mode}${chipDrag !== null ? ' is-moving-event' : ''}`}>
      {headerActionsTarget ? createPortal(toggle, headerActionsTarget) : toggle}
      <CalendarStatus cached={cached} />
      {mode === 'month' && (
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
      )}
      <div ref={setGrid} className="calendar-month-grid">
        <div className="calendar-weekdays" aria-hidden="true">
          {WEEKDAYS.map((weekday, index) => (
            <span key={weekday} className={index === 0 ? 'is-sunday' : index === 6 ? 'is-saturday' : undefined}>
              {weekday}
            </span>
          ))}
        </div>
        {weeks.map((first, index) => renderWeek(first, layouts[index] ?? { bars: [], hidden: [] }))}
        {zoom !== null && (
          <div
            className={`calendar-month-zoom${zoom.closing ? ' is-closing' : ''}`}
            role="dialog"
            aria-label={dayHeading(zoom.key)}
            onAnimationEnd={(event) => {
              if (zoom.closing && event.target === event.currentTarget) setZoom(null);
            }}
            style={{
              left: zoom.left,
              top: zoomTopNow,
              width: zoom.width,
              height: zoomHeight,
              transformOrigin: `${zoom.originX}px ${zoom.originY}px`,
            }}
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
              events={eventsOnDay(events, zoom.key)}
              onEditingChange={setZoomEditing}
              {...dayEventsProps}
            />
          </div>
        )}
      </div>
      {mode === 'agenda' && (
        <div className="calendar-agenda">
          {picked !== null ? (
            <div className="calendar-agenda-day">
              <div className="calendar-agenda-day-head">
                <h3>{dayHeading(picked)}</h3>
                <button type="button" className="pill pill-quiet" onClick={() => setPicked(null)}>
                  목록
                </button>
              </div>
              <CalendarDayEvents key={picked} dayKey={picked} events={eventsOnDay(events, picked)} {...dayEventsProps} />
            </div>
          ) : cached.data === null && pendingEvents === null ? (
            cached.error === null && <CardState kind="empty">아직 일정을 가져오지 않았습니다.</CardState>
          ) : (
            <>
              {list.groups.map((group) => (
                <section key={group.kind} className="calendar-agenda-group">
                  <h3>
                    <strong className="calendar-agenda-name">{GROUP_NAMES[group.kind]}</strong> {groupMeta(group)}
                  </h3>
                  {group.items.length > 0 && <ul className="calendar-agenda-list">{group.items.map((item) => renderItem(item))}</ul>}
                </section>
              ))}
              {list.past.length > 0 && (
                <section className="calendar-agenda-group">
                  <button type="button" className="calendar-agenda-past" aria-expanded={showPast} onClick={() => setShowPast(!showPast)}>
                    지난 일정 (이번 주 {list.past.length}개) {showPast ? '▾' : '▸'}
                  </button>
                  {showPast && <ul className="calendar-agenda-list">{list.past.map((item) => renderItem(item, true))}</ul>}
                </section>
              )}
            </>
          )}
        </div>
      )}
      {mode === 'agenda' && (
        <ul className="calendar-legend" aria-label="색 구분">
          {EVENT_KINDS.map(({ kind, label }) => (
            <li key={kind} className={`is-${kind}`}>
              {label}
            </li>
          ))}
        </ul>
      )}
      {busy && <Toast>일정을 저장하는 중입니다…</Toast>}
      <SaveMessage state={saveState} />
      {saveState.kind === 'failed' && saveState.message === CALENDAR_NOT_CONNECTED && (
        <p className="calendar-connect" role="status">
          일정을 바꾸려면 쓰기 권한으로 다시 연결해야 합니다.{' '}
          <a className="pill pill-primary" href={CALENDAR_CONNECT_PATH}>
            Google 캘린더 다시 연결
          </a>
        </p>
      )}
    </div>
  );
}

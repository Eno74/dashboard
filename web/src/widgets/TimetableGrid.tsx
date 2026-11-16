import { type CSSProperties, useEffect, useState } from 'react';
import { type CourseIds, courseIdOf } from '../lib/eclassCourses.ts';
import type { TimetableEntry } from '../lib/model.ts';

const DAY_NAMES = ['', '월', '화', '수', '목', '금', '토', '일'];
/** Row granularity in minutes; blocks snap outward to it so they never lose time. */
const STEP = 5;
const ROWS_PER_HOUR = 60 / STEP;
const DEFAULT_START_HOUR = 9;
const DEFAULT_END_HOUR = 17;

interface Placed {
  entry: TimetableEntry;
  start: number;
  end: number;
  lane: number;
  span: number;
}

function toMinutes(time: string): number | null {
  const match = /^(\d{1,2}):(\d{2})$/.exec(time.trim());
  if (match === null) return null;
  const hours = Number(match[1]);
  const minutes = Number(match[2]);
  return hours <= 24 && minutes < 60 ? hours * 60 + minutes : null;
}

function hue(course: string): number {
  let hash = 0;
  for (const char of course) hash = (hash * 31 + char.charCodeAt(0)) % 360;
  return hash;
}

/**
 * Places one day's entries in side-by-side lanes. Entries that overlap in time
 * (transitively) form a cluster; within it each entry takes the first free lane and
 * then widens over the lanes to its right that nothing overlapping occupies.
 */
function layoutDay(entries: { entry: TimetableEntry; start: number; end: number }[]): {
  placed: Placed[];
  lanes: number;
} {
  const sorted = [...entries].sort((a, b) => a.start - b.start || b.end - a.end);
  const placed: Placed[] = [];
  let lanes = 1;
  let laneEnds: number[] = [];
  let clusterEnd = -1;

  for (const candidate of sorted) {
    if (candidate.start >= clusterEnd) {
      laneEnds = [];
      clusterEnd = -1;
    }
    let lane = laneEnds.findIndex((laneEnd) => laneEnd <= candidate.start);
    if (lane === -1) {
      lane = laneEnds.length;
      laneEnds.push(candidate.end);
    } else {
      laneEnds[lane] = candidate.end;
    }
    clusterEnd = Math.max(clusterEnd, candidate.end);
    lanes = Math.max(lanes, lane + 1);
    placed.push({ ...candidate, lane, span: 1 });
  }

  // The day's lane count is only known once every cluster is placed, so widths are set last.
  for (const item of placed) {
    for (let lane = item.lane + 1; lane < lanes; lane += 1) {
      const blocked = placed.some((other) => other.lane === lane && other.start < item.end && other.end > item.start);
      if (blocked) break;
      item.span += 1;
    }
  }
  return { placed, lanes };
}

/** The current time, re-read every 30 seconds so today's markers follow the clock. */
function useMinuteClock(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
}

/** Weekly timetable as a time grid: hour rail on the left, one column group per day. */
export function TimetableGrid({
  entries,
  courseIds,
  onOpenCourse,
}: {
  entries: readonly TimetableEntry[];
  /** Course name → eclass course id. Only courses with an id become clickable. */
  courseIds?: CourseIds;
  /** Called with the course name; blocks stay plain text without it. */
  onOpenCourse?: (course: string) => void;
}) {
  const timed: { entry: TimetableEntry; start: number; end: number }[] = [];
  const untimed: TimetableEntry[] = [];
  for (const entry of entries) {
    const start = toMinutes(entry.start);
    const end = toMinutes(entry.end);
    if (start === null || end === null || end <= start) untimed.push(entry);
    else timed.push({ entry, start: Math.floor(start / STEP) * STEP, end: Math.ceil(end / STEP) * STEP });
  }

  const startHour = timed.length === 0 ? DEFAULT_START_HOUR : Math.floor(Math.min(...timed.map((t) => t.start)) / 60);
  const endHour = Math.max(
    startHour + 1,
    timed.length === 0 ? DEFAULT_END_HOUR : Math.ceil(Math.max(...timed.map((t) => t.end)) / 60),
  );
  const origin = startHour * 60;
  const hours = Array.from({ length: endHour - startHour }, (_, index) => startHour + index);
  const rowOf = (minutes: number) => 2 + (minutes - origin) / STEP;
  // Today's column, the class under way and a line at the current time; refreshed every minute.
  const now = useMinuteClock();
  const today = ((now.getDay() + 6) % 7) + 1;
  const nowMinutes = now.getHours() * 60 + now.getMinutes();

  const lastDay = Math.max(5, ...timed.map((t) => t.entry.day));
  let nextColumn = 2;
  const days = Array.from({ length: lastDay }, (_, index) => {
    const day = index + 1;
    const { placed, lanes } = layoutDay(timed.filter((t) => t.entry.day === day));
    const column = nextColumn;
    nextColumn += lanes;
    return { day, placed, lanes, column };
  });
  const laneCount = nextColumn - 2;
  const todayColumn = days.find((d) => d.day === today);
  const nowLine =
    todayColumn !== undefined && nowMinutes >= origin && nowMinutes < endHour * 60
      ? { column: todayColumn.column, lanes: todayColumn.lanes, row: rowOf(Math.floor(nowMinutes / STEP) * STEP) }
      : null;

  const gridStyle: CSSProperties = {
    gridTemplateColumns: `var(--tt-rail) repeat(${laneCount}, minmax(var(--tt-lane), 1fr))`,
    gridTemplateRows: `auto repeat(${(endHour - startHour) * ROWS_PER_HOUR}, auto)`,
    minWidth: `calc(var(--tt-rail) + ${laneCount} * var(--tt-lane))`,
  };

  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: scrollable timetable must be reachable for keyboard scrolling
    <section className="timetable-grid-scroll" aria-label="주간 시간표" tabIndex={0}>
      <div className="timetable-grid" style={gridStyle}>
        <div className="timetable-grid-corner" aria-hidden="true" />
        {days.map(({ day, lanes, column }) => (
          <div
            key={`head-${day}`}
            className={`timetable-grid-day${day === 6 ? ' is-saturday' : ''}${day === 7 ? ' is-sunday' : ''}${day === today ? ' is-today' : ''}`}
            style={{ gridColumn: `${column} / span ${lanes}`, gridRow: 1 }}
          >
            {DAY_NAMES[day]}
          </div>
        ))}
        {hours.map((hour, index) => {
          const row = 2 + index * ROWS_PER_HOUR;
          return (
            <div
              key={`hour-${hour}`}
              className="timetable-grid-hour"
              style={{ gridColumn: 1, gridRow: `${row} / span ${ROWS_PER_HOUR}` }}
              aria-hidden="true"
            >
              <span>{hour}</span>
            </div>
          );
        })}
        {days.flatMap(({ day, lanes, column }) =>
          hours.map((hour, index) => (
            <div
              key={`cell-${day}-${hour}`}
              className={`timetable-grid-cell${day === today ? ' is-today' : ''}`}
              style={{ gridColumn: `${column} / span ${lanes}`, gridRow: `${2 + index * ROWS_PER_HOUR} / span ${ROWS_PER_HOUR}` }}
              aria-hidden="true"
            />
          )),
        )}
        {nowLine !== null && (
          <div
            className="timetable-now-line"
            aria-hidden="true"
            style={{ gridColumn: `${nowLine.column} / span ${nowLine.lanes}`, gridRow: nowLine.row }}
          />
        )}
        {days.flatMap(({ day, placed, column }) =>
          placed.map(({ entry, start, end, lane, span }, index) => {
            const details = [entry.room, entry.professor].filter((part) => part !== '');
            const linked = onOpenCourse !== undefined && courseIdOf(courseIds, entry.course) !== null;
            const ongoing = day === today && start <= nowMinutes && nowMinutes < end;
            const className = `${linked ? 'timetable-block timetable-block-link' : 'timetable-block'}${ongoing ? ' is-now' : ''}`;
            const style = {
              '--tt-hue': hue(entry.course),
              gridColumn: `${column + lane} / span ${span}`,
              gridRow: `${rowOf(start)} / ${Math.max(rowOf(end), rowOf(start) + 1)}`,
            } as CSSProperties;
            const content = (
              <>
                <span className="sr-only">{DAY_NAMES[day]}요일 </span>
                <strong className="timetable-block-course">{entry.course}</strong>
                {/* The hour rail shows the time; screen readers still get it. */}
                <span className="sr-only">
                  {entry.start}–{entry.end}
                </span>
                {details.map((detail) => (
                  <span key={detail} className="timetable-block-detail">
                    {detail}
                  </span>
                ))}
                {linked && <span className="sr-only"> eclass 강의실을 새 탭에서 열기</span>}
              </>
            );
            const key = `block-${day}-${index}`;
            if (!linked) {
              return (
                <div key={key} className={className} style={style} title={`${entry.course} ${entry.start}–${entry.end}`}>
                  {content}
                </div>
              );
            }
            return (
              <button
                key={key}
                type="button"
                className={className}
                style={style}
                title={`${entry.course} ${entry.start}–${entry.end} · eclass 강의실을 새 탭에서 열기`}
                onClick={() => onOpenCourse?.(entry.course)}
              >
                {content}
              </button>
            );
          }),
        )}
      </div>
      {untimed.length > 0 && (
        <section className="timetable-grid-untimed" aria-label="시간을 표시할 수 없는 수업">
          <h3>시간 정보 없음</h3>
          <ul>
            {untimed.map((entry, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: entries have no id; the list is replaced as a whole
              <li key={index}>
                {entry.course}
                {entry.room !== '' || entry.professor !== ''
                  ? ` · ${[entry.room, entry.professor].filter((part) => part !== '').join(' · ')}`
                  : ''}
              </li>
            ))}
          </ul>
        </section>
      )}
    </section>
  );
}

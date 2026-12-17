import type { CalendarEvent, CalendarEventInput } from '../lib/model.ts';

export const WEEKDAYS: readonly string[] = ['일', '월', '화', '수', '목', '금', '토'];

export interface MonthCell {
  /** Local date as 'YYYY-MM-DD'. */
  key: string;
  /** Day of month, 1-31. */
  day: number;
  /** False for the leading and trailing days of the neighbouring months. */
  inMonth: boolean;
}

function pad(value: number): string {
  return String(value).padStart(2, '0');
}

/** Local calendar date of a Date as 'YYYY-MM-DD'. */
export function dateKey(date: Date): string {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** Parses 'YYYY-MM-DD' into a local Date at midnight. */
export function parseKey(key: string): Date {
  const [year, month, day] = key.split('-').map(Number);
  return new Date(year ?? 0, (month ?? 1) - 1, day ?? 1);
}

/**
 * Weeks (Sunday first) that cover a month. month is 0-based. Always 4 to 6 rows of 7 cells;
 * the first row starts on the Sunday on or before the 1st and the last row ends on the
 * Saturday on or after the last day.
 */
export function monthMatrix(year: number, month: number): MonthCell[][] {
  const first = new Date(year, month, 1);
  const daysInMonth = new Date(year, month + 1, 0).getDate();
  const weekCount = Math.ceil((first.getDay() + daysInMonth) / 7);
  const weeks: MonthCell[][] = [];
  for (let week = 0; week < weekCount; week += 1) {
    const cells: MonthCell[] = [];
    for (let weekday = 0; weekday < 7; weekday += 1) {
      const date = new Date(year, month, 1 - first.getDay() + week * 7 + weekday);
      cells.push({ key: dateKey(date), day: date.getDate(), inMonth: date.getMonth() === month });
    }
    weeks.push(cells);
  }
  return weeks;
}

/** The month shifted by delta months, as { year, month } with a 0-based month. */
export function shiftMonth(year: number, month: number, delta: number): { year: number; month: number } {
  const date = new Date(year, month + delta, 1);
  return { year: date.getFullYear(), month: date.getMonth() };
}

/** '2026년 12월' for a 0-based month. */
export function monthTitle(year: number, month: number): string {
  return `${year}년 ${month + 1}월`;
}

/** '11월 15일 (일)' for a 'YYYY-MM-DD' key. */
export function dayHeading(key: string): string {
  const date = parseKey(key);
  return `${date.getMonth() + 1}월 ${date.getDate()}일 (${WEEKDAYS[date.getDay()] ?? ''})`;
}

const DAY_MS = 86_400_000;

/**
 * First and last local date (inclusive) an event is drawn on. All-day events cover every date
 * from start up to but excluding end (an end not after start still covers the start date).
 * Timed events shorter than a day stay on the local date of their start, as Google Calendar
 * draws them; longer ones cover every date up to the one their end falls in.
 */
export function eventSpan(event: CalendarEvent): { start: string; end: string } {
  if (event.allDay) {
    const start = event.start.slice(0, 10);
    const exclusiveEnd = event.end.slice(0, 10);
    return { start, end: exclusiveEnd > start ? addDays(exclusiveEnd, -1) : start };
  }
  const start = new Date(event.start);
  const startKey = dateKey(start);
  const endMs = new Date(event.end).getTime();
  if (!(endMs - start.getTime() >= DAY_MS)) return { start: startKey, end: startKey };
  return { start: startKey, end: dateKey(new Date(endMs - 1)) };
}

export function isMultiDay(event: CalendarEvent): boolean {
  const span = eventSpan(event);
  return span.end > span.start;
}

/** Whether an event shows on a local date key (see eventSpan). */
export function eventCoversDay(event: CalendarEvent, key: string): boolean {
  const span = eventSpan(event);
  return key >= span.start && key <= span.end;
}

export function eventsOnDay(events: readonly CalendarEvent[], key: string): CalendarEvent[] {
  return events.filter((event) => eventCoversDay(event, key));
}

export function clock(iso: string): string {
  const date = new Date(iso);
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** '종일' for all-day events, otherwise '09:00–10:00' in local time. */
export function timeLabel(event: CalendarEvent): string {
  return event.allDay ? '종일' : `${clock(event.start)}–${clock(event.end)}`;
}

/** The key shifted by whole days (calendar days, across daylight-saving changes too). */
export function addDays(key: string, days: number): string {
  const date = parseKey(key);
  date.setDate(date.getDate() + days);
  return dateKey(date);
}

function dayDiff(from: string, to: string): number {
  return Math.round((parseKey(to).getTime() - parseKey(from).getTime()) / DAY_MS);
}

/** The Sunday that starts the week of a date key. */
export function weekStart(key: string): string {
  return addDays(key, -parseKey(key).getDay());
}

/** Seven date keys from the given first day. */
export function weekKeys(first: string): string[] {
  return Array.from({ length: 7 }, (_, index) => addDays(first, index));
}

/** What an event is, by its title first: the colour of its dot or bar. */
export type EventKind = 'exam' | 'deadline' | 'meeting' | 'allday';

export const EVENT_KINDS: readonly { kind: EventKind; label: string }[] = [
  { kind: 'exam', label: '시험' },
  { kind: 'deadline', label: '마감' },
  { kind: 'meeting', label: '약속' },
  { kind: 'allday', label: '종일' },
];

const EXAM_TITLE = /시험|고사|퀴즈|\bexam|\bquiz|midterm/i;
const DEADLINE_TITLE = /마감|제출|기한|\bdue\b|deadline/i;

export function eventKind(event: CalendarEvent): EventKind {
  if (EXAM_TITLE.test(event.title)) return 'exam';
  if (DEADLINE_TITLE.test(event.title)) return 'deadline';
  return event.allDay ? 'allday' : 'meeting';
}

/** Earlier first; on the same day, longer spans, then all-day events, then by start time. */
export function compareEvents(a: CalendarEvent, b: CalendarEvent): number {
  const spanA = eventSpan(a);
  const spanB = eventSpan(b);
  if (spanA.start !== spanB.start) return spanA.start < spanB.start ? -1 : 1;
  const lengthDiff = dayDiff(spanB.start, spanB.end) - dayDiff(spanA.start, spanA.end);
  if (lengthDiff !== 0) return lengthDiff;
  if (a.allDay !== b.allDay) return a.allDay ? -1 : 1;
  return new Date(a.start).getTime() - new Date(b.start).getTime();
}

/** One event's piece in one week row: columns 0-6, inclusive. */
export interface WeekBar {
  event: CalendarEvent;
  from: number;
  to: number;
  lane: number;
  /** The event goes on before this week / after it, so that end of the bar stays square. */
  continuesBefore: boolean;
  continuesAfter: boolean;
}

export interface WeekLayout {
  bars: WeekBar[];
  /** Per column, events that did not fit in maxLanes. */
  hidden: number[];
}

/**
 * Places the events of one week (Sunday `first`) in lanes so that a multi-day event is one
 * continuous bar. Longer events take the upper lanes; an event goes in the lowest lane free on
 * all its days, and is counted in `hidden` on its days when that lane is maxLanes or below.
 */
export function layoutWeek(events: readonly CalendarEvent[], first: string, maxLanes: number): WeekLayout {
  const last = addDays(first, 6);
  const lanes: boolean[][] = [];
  const bars: WeekBar[] = [];
  const hidden = [0, 0, 0, 0, 0, 0, 0];
  const pieces = events
    .map((event) => {
      const span = eventSpan(event);
      return { event, span, from: Math.max(0, dayDiff(first, span.start)), to: Math.min(6, dayDiff(first, span.end)) };
    })
    .filter(({ span }) => span.start <= last && span.end >= first)
    .sort((a, b) => b.to - b.from - (a.to - a.from) || compareEvents(a.event, b.event));
  for (const { event, span, from, to } of pieces) {
    let lane = 0;
    while (lanes[lane]?.slice(from, to + 1).some(Boolean)) lane += 1;
    if (lane >= maxLanes) {
      for (let column = from; column <= to; column += 1) hidden[column] = (hidden[column] ?? 0) + 1;
      continue;
    }
    const row = lanes[lane] ?? Array<boolean>(7).fill(false);
    lanes[lane] = row;
    for (let column = from; column <= to; column += 1) row[column] = true;
    bars.push({ event, from, to, lane, continuesBefore: span.start < first, continuesAfter: span.end > last });
  }
  return { bars, hidden };
}

/** '20일', or '1월 2일' when the month differs from `sameMonthAs`. */
function shortDay(key: string, sameMonthAs: string): string {
  const date = parseKey(key);
  return key.slice(0, 7) === sameMonthAs.slice(0, 7) ? `${date.getDate()}일` : `${date.getMonth() + 1}월 ${date.getDate()}일`;
}

/** '12월 20일 ~ 26일', '12월 27일 ~ 1월 2일'. */
export function rangeTitle(from: string, to: string): string {
  const start = parseKey(from);
  return `${start.getMonth() + 1}월 ${start.getDate()}일 ~ ${shortDay(to, from)}`;
}

/** Time column of an event in a one-day list: '19:00', '종일', or '2/3일' for a multi-day event. */
export function dayLabel(event: CalendarEvent, key: string): string {
  const span = eventSpan(event);
  if (span.end > span.start) return `${dayDiff(span.start, key) + 1}/${dayDiff(span.start, span.end) + 1}일`;
  return event.allDay ? '종일' : clock(event.start);
}

/** Time column of an event in a list over several days: '22일 14:00', '26일', '20일 ~ 26일'. */
export function rangeLabel(event: CalendarEvent): string {
  const span = eventSpan(event);
  const day = shortDay(span.start, span.start);
  if (span.end > span.start) return `${day} ~ ${shortDay(span.end, span.start)}`;
  return event.allDay ? day : `${day} ${clock(event.start)}`;
}

export interface AgendaItem {
  event: CalendarEvent;
  label: string;
  /** The day the row opens in the day panel. */
  dayKey: string;
}

export type AgendaKind = 'today' | 'tomorrow' | 'week' | 'next';

export interface AgendaGroup {
  kind: AgendaKind;
  from: string;
  to: string;
  items: AgendaItem[];
}

export interface Agenda {
  /** Today always; the others only when they have events. */
  groups: AgendaGroup[];
  /** Events of this week that ended before today. */
  past: AgendaItem[];
}

/**
 * The list under the two-week strip: today and tomorrow day by day, then the rest of this week
 * and next week as ranges. A multi-day event is listed on each of today and tomorrow it covers
 * and once more in the first range that it reaches and that did not list it yet.
 */
export function agenda(events: readonly CalendarEvent[], today: string): Agenda {
  const first = weekStart(today);
  const tomorrow = addDays(today, 1);
  const sorted = [...events].sort(compareEvents);
  const listed = new Set<string>();
  const overlapping = (from: string, to: string) =>
    sorted.filter((event) => {
      const span = eventSpan(event);
      return span.start <= to && span.end >= from;
    });
  const dayGroup = (kind: AgendaKind, key: string): AgendaGroup => {
    const items = overlapping(key, key).map((event) => ({ event, label: dayLabel(event, key), dayKey: key }));
    for (const item of items) listed.add(item.event.id);
    return { kind, from: key, to: key, items };
  };
  const rangeGroup = (kind: AgendaKind, from: string, to: string): AgendaGroup => {
    const items = overlapping(from, to)
      .filter((event) => !listed.has(event.id))
      .map((event) => {
        const offset = Math.max(0, dayDiff(from, eventSpan(event).start));
        return { event, label: rangeLabel(event), dayKey: addDays(from, offset) };
      });
    for (const item of items) listed.add(item.event.id);
    return { kind, from, to, items };
  };
  const groups = [dayGroup('today', today), dayGroup('tomorrow', tomorrow)];
  const nextWeek = addDays(first, 7);
  const afterTomorrow = addDays(today, 2);
  if (afterTomorrow < nextWeek) groups.push(rangeGroup('week', afterTomorrow, addDays(first, 6)));
  // On a Saturday tomorrow is already next week's Sunday.
  groups.push(rangeGroup('next', parseKey(today).getDay() === 6 ? afterTomorrow : nextWeek, addDays(first, 13)));
  const past = sorted.flatMap((event) => {
    const span = eventSpan(event);
    if (span.end >= today || span.end < first) return [];
    return [{ event, label: rangeLabel(event), dayKey: addDays(first, Math.max(0, dayDiff(first, span.start))) }];
  });
  return { groups: groups.filter((group) => group.kind === 'today' || group.items.length > 0), past };
}

/** RFC 3339 in local time with its offset, e.g. '2026-11-20T09:00:00+09:00'. */
export function localIso(date: Date): string {
  const offset = -date.getTimezoneOffset();
  const sign = offset >= 0 ? '+' : '-';
  const abs = Math.abs(offset);
  const time = `${pad(date.getHours())}:${pad(date.getMinutes())}:00`;
  return `${dateKey(date)}T${time}${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

/** The local date an event is drawn on first (its start day). */
export function eventStartKey(event: CalendarEvent): string {
  return eventSpan(event).start;
}

/**
 * The event moved to another day, keeping its length and, for timed events, its local start
 * time. Moving across a daylight-saving change keeps the wall-clock times.
 */
export function moveEvent(event: CalendarEvent, toKey: string): CalendarEventInput {
  const days = dayDiff(eventStartKey(event), toKey);
  const location = event.location ?? '';
  if (event.allDay) {
    return {
      title: event.title, allDay: true, location,
      start: addDays(event.start.slice(0, 10), days), end: addDays(event.end.slice(0, 10), days),
    };
  }
  const start = new Date(event.start);
  const end = new Date(event.end);
  start.setDate(start.getDate() + days);
  end.setDate(end.getDate() + days);
  return { title: event.title, allDay: false, location, start: localIso(start), end: localIso(end) };
}

/** Editor fields. Dates are 'YYYY-MM-DD'; an all-day end date is inclusive here. */
export interface EventForm {
  title: string;
  allDay: boolean;
  startDate: string;
  startTime: string;
  endDate: string;
  endTime: string;
  location: string;
}

/** A one-hour 09:00 event on the given day. */
export function newEventForm(key: string): EventForm {
  return { title: '', allDay: false, startDate: key, startTime: '09:00', endDate: key, endTime: '10:00', location: '' };
}

export function eventToForm(event: CalendarEvent): EventForm {
  const location = event.location ?? '';
  if (event.allDay) {
    const start = event.start.slice(0, 10);
    // The form's end date is inclusive; an end not after start still means the start day.
    const exclusiveEnd = event.end.slice(0, 10);
    const end = exclusiveEnd > start ? addDays(exclusiveEnd, -1) : start;
    return {
      title: event.title, allDay: true, location,
      startDate: start, startTime: '09:00', endDate: end, endTime: '10:00',
    };
  }
  return {
    title: event.title, allDay: false, location,
    startDate: dateKey(new Date(event.start)), startTime: clock(event.start),
    endDate: dateKey(new Date(event.end)), endTime: clock(event.end),
  };
}

const DATE = /^\d{4}-\d{2}-\d{2}$/;
const TIME = /^([01]\d|2[0-3]):[0-5]\d$/;

/** The request body for the form, or a message saying what to fix. */
export function formToInput(form: EventForm): CalendarEventInput | { error: string } {
  const title = form.title.trim();
  if (title === '') return { error: '제목을 입력하세요.' };
  if (!DATE.test(form.startDate) || !DATE.test(form.endDate)) return { error: '날짜를 입력하세요.' };
  const location = form.location.trim();
  if (form.allDay) {
    if (form.endDate < form.startDate) return { error: '끝나는 날이 시작하는 날보다 빠릅니다.' };
    return { title, allDay: true, location, start: form.startDate, end: addDays(form.endDate, 1) };
  }
  if (!TIME.test(form.startTime) || !TIME.test(form.endTime)) return { error: '시간을 입력하세요.' };
  const start = parseKey(form.startDate);
  const end = parseKey(form.endDate);
  const [sh, sm] = form.startTime.split(':').map(Number);
  const [eh, em] = form.endTime.split(':').map(Number);
  start.setHours(sh ?? 0, sm ?? 0);
  end.setHours(eh ?? 0, em ?? 0);
  if (end <= start) return { error: '끝나는 시간이 시작 시간보다 늦어야 합니다.' };
  return { title, allDay: false, location, start: localIso(start), end: localIso(end) };
}

/** How an event reads in the list until the server returns the saved one. */
export function previewEvent(id: string, input: CalendarEventInput): CalendarEvent {
  const { location, ...rest } = input;
  return location === '' ? { id, ...rest } : { id, ...rest, location };
}

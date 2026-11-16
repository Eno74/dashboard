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

/** '2026년 11월' for a 0-based month. */
export function monthTitle(year: number, month: number): string {
  return `${year}년 ${month + 1}월`;
}

/** '11월 15일 (일)' for a 'YYYY-MM-DD' key. */
export function dayHeading(key: string): string {
  const date = parseKey(key);
  return `${date.getMonth() + 1}월 ${date.getDate()}일 (${WEEKDAYS[date.getDay()] ?? ''})`;
}

/**
 * Whether an event shows on a local date key. All-day events cover every date from start up
 * to but excluding end (an end not after start still covers the start date); timed events
 * belong to the local date of their start.
 */
export function eventCoversDay(event: CalendarEvent, key: string): boolean {
  if (event.allDay) {
    const start = event.start.slice(0, 10);
    const end = event.end.slice(0, 10);
    return key >= start && (key < end || key === start);
  }
  return dateKey(new Date(event.start)) === key;
}

export function eventsOnDay(events: readonly CalendarEvent[], key: string): CalendarEvent[] {
  return events.filter((event) => eventCoversDay(event, key));
}

function clock(iso: string): string {
  const date = new Date(iso);
  return `${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** '종일' for all-day events, otherwise '09:00–10:00' in local time. */
export function timeLabel(event: CalendarEvent): string {
  return event.allDay ? '종일' : `${clock(event.start)}–${clock(event.end)}`;
}

/** The key shifted by whole days. */
export function addDays(key: string, days: number): string {
  const date = parseKey(key);
  date.setDate(date.getDate() + days);
  return dateKey(date);
}

function dayDiff(from: string, to: string): number {
  return Math.round((parseKey(to).getTime() - parseKey(from).getTime()) / 86_400_000);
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
  return event.allDay ? event.start.slice(0, 10) : dateKey(new Date(event.start));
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

import type { CalendarEvent } from '../lib/model.ts';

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

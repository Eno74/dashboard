import { describe, expect, it } from 'vitest';
import type { CalendarEvent } from '../lib/model.ts';
import { dateKey, eventCoversDay, eventsOnDay, monthMatrix, shiftMonth, timeLabel } from './calendarMonth.ts';

describe('monthMatrix', () => {
  it('starts weeks on Sunday and pads with neighbouring days (Nov 2026: 5 weeks)', () => {
    const weeks = monthMatrix(2026, 10);
    expect(weeks).toHaveLength(5);
    expect(weeks.every((week) => week.length === 7)).toBe(true);
    // 2026-11-01 is a Sunday.
    expect(weeks[0]?.[0]).toEqual({ key: '2026-11-01', day: 1, inMonth: true });
    expect(weeks[4]?.[6]).toEqual({ key: '2026-12-05', day: 5, inMonth: false });
    expect(weeks[4]?.[0]).toEqual({ key: '2026-11-29', day: 29, inMonth: true });
  });

  it('uses 6 weeks when the month spans them (Aug 2026)', () => {
    const weeks = monthMatrix(2026, 7);
    expect(weeks).toHaveLength(6);
    // 2026-08-01 is a Saturday.
    expect(weeks[0]?.[5]).toEqual({ key: '2026-07-31', day: 31, inMonth: false });
    expect(weeks[0]?.[6]).toEqual({ key: '2026-08-01', day: 1, inMonth: true });
    expect(weeks[5]?.[1]).toEqual({ key: '2026-08-31', day: 31, inMonth: true });
  });

  it('marks only the days of the month as inMonth', () => {
    const cells = monthMatrix(2026, 1).flat();
    expect(cells.filter((cell) => cell.inMonth)).toHaveLength(28);
  });

  it('handles year boundaries', () => {
    expect(shiftMonth(2026, 11, 1)).toEqual({ year: 2027, month: 0 });
    expect(shiftMonth(2026, 0, -1)).toEqual({ year: 2025, month: 11 });
  });
});

describe('eventCoversDay', () => {
  const allDay = (start: string, end: string): CalendarEvent => ({ id: 'x', title: 't', start, end, allDay: true });

  it('covers every day of a multi-day all-day event and excludes the end date', () => {
    const event = allDay('2026-11-15', '2026-11-18');
    expect(eventCoversDay(event, '2026-11-14')).toBe(false);
    expect(eventCoversDay(event, '2026-11-15')).toBe(true);
    expect(eventCoversDay(event, '2026-11-16')).toBe(true);
    expect(eventCoversDay(event, '2026-11-17')).toBe(true);
    expect(eventCoversDay(event, '2026-11-18')).toBe(false);
  });

  it('covers a single all-day event on its own day only', () => {
    const event = allDay('2026-11-16', '2026-11-17');
    expect(eventCoversDay(event, '2026-11-16')).toBe(true);
    expect(eventCoversDay(event, '2026-11-17')).toBe(false);
  });

  it('assigns a timed event to the local date of its start', () => {
    const start = new Date(2026, 10, 15, 23, 30);
    const end = new Date(2026, 10, 16, 0, 30);
    const event: CalendarEvent = { id: 'y', title: 't', start: start.toISOString(), end: end.toISOString(), allDay: false };
    expect(dateKey(start)).toBe('2026-11-15');
    expect(eventCoversDay(event, '2026-11-15')).toBe(true);
    expect(eventCoversDay(event, '2026-11-16')).toBe(false);
  });

  it('filters a list by day', () => {
    const events = [allDay('2026-11-15', '2026-11-17'), allDay('2026-11-16', '2026-11-17')];
    expect(eventsOnDay(events, '2026-11-15')).toHaveLength(1);
    expect(eventsOnDay(events, '2026-11-16')).toHaveLength(2);
    expect(eventsOnDay(events, '2026-11-17')).toHaveLength(0);
  });
});

describe('timeLabel', () => {
  it('shows 종일 for all-day events and a local time range otherwise', () => {
    expect(timeLabel({ id: 'a', title: 't', start: '2026-11-15', end: '2026-11-16', allDay: true })).toBe('종일');
    const start = new Date(2026, 10, 15, 9, 5).toISOString();
    const end = new Date(2026, 10, 15, 10, 0).toISOString();
    expect(timeLabel({ id: 'b', title: 't', start, end, allDay: false })).toBe('09:05–10:00');
  });
});

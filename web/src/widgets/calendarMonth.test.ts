import { describe, expect, it } from 'vitest';
import type { CalendarEvent } from '../lib/model.ts';
import {
  agenda,
  dateKey,
  dayLabel,
  eventCoversDay,
  eventKind,
  eventSpan,
  eventsOnDay,
  eventToForm,
  formToInput,
  layoutWeek,
  localIso,
  monthMatrix,
  moveEvent,
  newEventForm,
  rangeLabel,
  rangeTitle,
  shiftMonth,
  timeLabel,
} from './calendarMonth.ts';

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

describe('moveEvent', () => {
  it('moves an all-day event by whole days, keeping its length', () => {
    const trip: CalendarEvent = { id: 'a', title: 'Trip', start: '2026-11-30', end: '2026-12-02', allDay: true, location: 'Busan' };
    expect(moveEvent(trip, '2026-12-03')).toEqual({
      title: 'Trip', allDay: true, location: 'Busan', start: '2026-12-03', end: '2026-12-05',
    });
  });

  it('keeps the local start time and length of a timed event', () => {
    const start = localIso(new Date(2026, 10, 16, 23, 30));
    const end = localIso(new Date(2026, 10, 17, 0, 30));
    const moved = moveEvent({ id: 'b', title: 'Late', start, end, allDay: false }, '2026-11-14');
    expect(moved).toEqual({
      title: 'Late', allDay: false, location: '',
      start: localIso(new Date(2026, 10, 14, 23, 30)), end: localIso(new Date(2026, 10, 15, 0, 30)),
    });
  });
});

describe('event form', () => {
  it('round-trips an all-day event with an inclusive end date in the form', () => {
    const form = eventToForm({ id: 'a', title: 'Trip', start: '2026-11-21', end: '2026-11-23', allDay: true });
    expect([form.startDate, form.endDate]).toEqual(['2026-11-21', '2026-11-22']);
    expect(formToInput(form)).toEqual({ title: 'Trip', allDay: true, location: '', start: '2026-11-21', end: '2026-11-23' });
  });

  it('builds local RFC 3339 times for a timed event', () => {
    const form = { ...newEventForm('2026-11-20'), title: ' Study ', startTime: '13:00', endTime: '14:30', location: ' Lib ' };
    expect(formToInput(form)).toEqual({
      title: 'Study', allDay: false, location: 'Lib',
      start: localIso(new Date(2026, 10, 20, 13, 0)), end: localIso(new Date(2026, 10, 20, 14, 30)),
    });
  });

  it('names what to fix', () => {
    const form = { ...newEventForm('2026-11-20'), title: 'X' };
    expect(formToInput({ ...form, title: '  ' })).toEqual({ error: '제목을 입력하세요.' });
    expect(formToInput({ ...form, endTime: '09:00' })).toEqual({ error: '끝나는 시간이 시작 시간보다 늦어야 합니다.' });
    expect(formToInput({ ...form, allDay: true, endDate: '2026-11-19' })).toEqual({ error: '끝나는 날이 시작하는 날보다 빠릅니다.' });
  });
});

const allDayEvent = (id: string, title: string, start: string, end: string): CalendarEvent => ({ id, title, start, end, allDay: true });
const timedEvent = (id: string, title: string, start: Date, end: Date): CalendarEvent => ({
  id, title, start: localIso(start), end: localIso(end), allDay: false,
});

describe('eventSpan', () => {
  it('spans every day of a timed event of a day or longer, ending on the day its end falls in', () => {
    const trip = timedEvent('t', 'Trip', new Date(2026, 11, 20, 10, 0), new Date(2026, 11, 22, 18, 0));
    expect(eventSpan(trip)).toEqual({ start: '2026-12-20', end: '2026-12-22' });
    expect(eventCoversDay(trip, '2026-12-21')).toBe(true);
    // Exactly 24 hours ending at midnight stays one day.
    const day = timedEvent('d', 'Day', new Date(2026, 11, 20, 0, 0), new Date(2026, 11, 21, 0, 0));
    expect(eventSpan(day)).toEqual({ start: '2026-12-20', end: '2026-12-20' });
  });

  it('keeps an overnight timed event shorter than a day on its start day', () => {
    const late = timedEvent('l', 'Late', new Date(2026, 11, 20, 23, 0), new Date(2026, 11, 21, 1, 0));
    expect(eventSpan(late)).toEqual({ start: '2026-12-20', end: '2026-12-20' });
  });
});

describe('eventKind', () => {
  it('reads exams and deadlines from the title before falling back to all-day or meeting', () => {
    expect(eventKind(timedEvent('a', '자료구조 기말고사', new Date(2026, 11, 19, 10), new Date(2026, 11, 19, 12)))).toBe('exam');
    expect(eventKind(allDayEvent('b', '기숙사 퇴사 신청 마감', '2026-12-26', '2026-12-27'))).toBe('deadline');
    expect(eventKind(timedEvent('c', '과제 4 제출', new Date(2026, 11, 18, 23, 59), new Date(2026, 11, 19, 0)))).toBe('deadline');
    expect(eventKind(allDayEvent('d', '겨울 계절학기', '2026-12-20', '2026-12-27'))).toBe('allday');
    expect(eventKind(timedEvent('e', '알고리즘 스터디', new Date(2026, 11, 18, 19), new Date(2026, 11, 18, 21)))).toBe('meeting');
  });
});

describe('layoutWeek', () => {
  // 2026-12-13 and 2026-12-20 are Sundays.
  it('draws a multi-day event as one bar per week row, square where it goes on', () => {
    const trip = allDayEvent('trip', 'Trip', '2026-12-17', '2026-12-23');
    const first = layoutWeek([trip], '2026-12-13', 3);
    expect(first.bars).toEqual([{ event: trip, from: 4, to: 6, lane: 0, continuesBefore: false, continuesAfter: true }]);
    const second = layoutWeek([trip], '2026-12-20', 3);
    expect(second.bars).toEqual([{ event: trip, from: 0, to: 2, lane: 0, continuesBefore: true, continuesAfter: false }]);
    expect(layoutWeek([trip], '2026-12-27', 3).bars).toEqual([]);
  });

  it('puts longer events in upper lanes and counts what does not fit per day', () => {
    const long = allDayEvent('long', 'Long', '2026-12-14', '2026-12-18');
    const a = timedEvent('a', 'A', new Date(2026, 11, 15, 9), new Date(2026, 11, 15, 10));
    const b = timedEvent('b', 'B', new Date(2026, 11, 15, 11), new Date(2026, 11, 15, 12));
    const c = timedEvent('c', 'C', new Date(2026, 11, 16, 11), new Date(2026, 11, 16, 12));
    const layout = layoutWeek([a, b, c, long], '2026-12-13', 2);
    expect(layout.bars.map((bar) => [bar.event.id, bar.from, bar.to, bar.lane])).toEqual([
      ['long', 1, 4, 0],
      ['a', 2, 2, 1],
      ['c', 3, 3, 1],
    ]);
    expect(layout.hidden).toEqual([0, 0, 1, 0, 0, 0, 0]);
  });
});

describe('labels', () => {
  it('shows the day of a multi-day event in a one-day list', () => {
    const exams = allDayEvent('x', '기말 기간', '2026-12-17', '2026-12-20');
    expect(dayLabel(exams, '2026-12-18')).toBe('2/3일');
    expect(dayLabel(allDayEvent('y', 'Y', '2026-12-18', '2026-12-19'), '2026-12-18')).toBe('종일');
    expect(dayLabel(timedEvent('z', 'Z', new Date(2026, 11, 18, 19), new Date(2026, 11, 18, 20)), '2026-12-18')).toBe('19:00');
  });

  it('shows dates in a list over several days', () => {
    expect(rangeLabel(allDayEvent('a', 'A', '2026-12-20', '2026-12-27'))).toBe('20일 ~ 26일');
    expect(rangeLabel(allDayEvent('b', 'B', '2026-12-30', '2027-01-03'))).toBe('30일 ~ 1월 2일');
    expect(rangeLabel(allDayEvent('c', 'C', '2026-12-26', '2026-12-27'))).toBe('26일');
    expect(rangeLabel(timedEvent('d', 'D', new Date(2026, 11, 22, 14), new Date(2026, 11, 22, 15)))).toBe('22일 14:00');
    expect(rangeTitle('2026-12-20', '2026-12-26')).toBe('12월 20일 ~ 26일');
    expect(rangeTitle('2026-12-27', '2027-01-02')).toBe('12월 27일 ~ 1월 2일');
  });
});

describe('agenda', () => {
  // Friday 2026-12-18: this week is 13-19, next week 20-26.
  const today = '2026-12-18';
  const study = timedEvent('study', '알고리즘 스터디', new Date(2026, 11, 18, 19), new Date(2026, 11, 18, 21));
  const exam = timedEvent('exam', '자료구조 기말고사', new Date(2026, 11, 19, 10), new Date(2026, 11, 19, 12));
  const season = allDayEvent('season', '겨울 계절학기', '2026-12-20', '2026-12-27');
  const trip = allDayEvent('trip', 'MT', '2026-12-17', '2026-12-20');
  const pastDentist = timedEvent('dentist', '치과', new Date(2026, 11, 15, 15), new Date(2026, 11, 15, 16));
  const lastWeek = allDayEvent('old', '지난주', '2026-12-10', '2026-12-11');
  const later = allDayEvent('later', '신년 모임', '2027-01-02', '2027-01-03');

  it('lists today and tomorrow by day, multi-day events on each day, then next week once', () => {
    const { groups, past } = agenda([season, exam, study, trip, pastDentist, lastWeek, later], today);
    expect(groups.map((group) => [group.kind, group.from, group.to])).toEqual([
      ['today', '2026-12-18', '2026-12-18'],
      ['tomorrow', '2026-12-19', '2026-12-19'],
      ['next', '2026-12-20', '2026-12-26'],
    ]);
    expect(groups[0]?.items.map((item) => [item.event.id, item.label])).toEqual([['trip', '2/3일'], ['study', '19:00']]);
    expect(groups[1]?.items.map((item) => [item.event.id, item.label])).toEqual([['trip', '3/3일'], ['exam', '10:00']]);
    expect(groups[2]?.items.map((item) => [item.event.id, item.label, item.dayKey])).toEqual([['season', '20일 ~ 26일', '2026-12-20']]);
    expect(past.map((item) => [item.event.id, item.label])).toEqual([['dentist', '15일 15:00']]);
  });

  it('keeps an empty today and lists the rest of this week between tomorrow and next week', () => {
    // Monday: tomorrow is Tuesday, this week goes on Wednesday 16 to Saturday 19.
    const { groups } = agenda([exam, season], '2026-12-14');
    expect(groups.map((group) => [group.kind, group.from, group.to, group.items.length])).toEqual([
      ['today', '2026-12-14', '2026-12-14', 0],
      ['week', '2026-12-16', '2026-12-19', 1],
      ['next', '2026-12-20', '2026-12-26', 1],
    ]);
  });

  it('starts next week after tomorrow on a Saturday', () => {
    const sundayEvent = allDayEvent('sun', 'Sun', '2026-12-20', '2026-12-21');
    const mondayEvent = allDayEvent('mon', 'Mon', '2026-12-21', '2026-12-22');
    const { groups } = agenda([sundayEvent, mondayEvent], '2026-12-19');
    expect(groups.map((group) => [group.kind, group.from, group.to, group.items.map((item) => item.event.id)])).toEqual([
      ['today', '2026-12-19', '2026-12-19', []],
      ['tomorrow', '2026-12-20', '2026-12-20', ['sun']],
      ['next', '2026-12-21', '2026-12-26', ['mon']],
    ]);
  });
});

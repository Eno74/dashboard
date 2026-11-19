import { describe, expect, it } from 'vitest';
import { filterHackathons, hackathonDeadlineLabel, hackathonEndMs, hackathonPeriodText, hackathonRegions } from './hackathons.ts';
import type { Hackathon, HackathonFilter } from './model.ts';

const filter: HackathonFilter = { sources: ['devevent', 'devpost'], online: true, regions: ['서울', '경기', '인천'], freeOnly: false };
const now = Date.parse('2026-11-19T12:00:00+09:00');
const item: Hackathon = {
  id: 'devevent:https://example.org/contest', source: 'devevent', title: '해커톤', url: 'https://example.org/contest', host: '',
  online: false, locations: ['서울 강남구'], free: true, tags: [], prize: '', periodKind: 'apply', start: null, end: '2026-11-22',
};

describe('filterHackathons', () => {
  it('matches region prefixes, not substrings, and requires a selected source', () => {
    expect(filterHackathons([item], filter, now)).toEqual([item]);
    expect(filterHackathons([{ ...item, locations: ['부산 서울센터'] }], filter, now)).toEqual([]);
    expect(filterHackathons([item], { ...filter, sources: ['devpost'] }, now)).toEqual([]);
    expect(filterHackathons([item], { ...filter, regions: [] }, now)).toEqual([]);
    // Bare `오프라인` (place unknown) is kept regardless of regions.
    expect(filterHackathons([{ ...item, locations: [] }], { ...filter, regions: [] }, now)).toHaveLength(1);
  });

  it('includes online items only when enabled, or when their offline location matches', () => {
    const online = { ...item, online: true, locations: [] };
    expect(filterHackathons([online], filter, now)).toEqual([online]);
    expect(filterHackathons([online], { ...filter, online: false }, now)).toEqual([]);
    expect(filterHackathons([{ ...item, online: true }], { ...filter, online: false }, now)).toHaveLength(1);
  });

  it('freeOnly excludes paid events but retains unknown fees', () => {
    const free = { ...filter, freeOnly: true };
    expect(filterHackathons([item, { ...item, free: null }, { ...item, free: false }], free, now)).toHaveLength(2);
    expect(filterHackathons([{ ...item, free: false }], filter, now)).toHaveLength(1);
  });

  it('keeps date-only ends through the last instant of the Seoul day', () => {
    const today = { ...item, end: '2026-11-19' };
    expect(hackathonEndMs(today)).toBe(Date.parse('2026-11-20T00:00:00+09:00'));
    expect(filterHackathons([today], filter, Date.parse('2026-11-19T23:59:59.999+09:00'))).toHaveLength(1);
    expect(filterHackathons([today], filter, Date.parse('2026-11-20T00:00:00+09:00'))).toEqual([]);
  });

  it('uses the exact instant for timed ends around Seoul midnight', () => {
    const timed = { ...item, end: '2026-11-20T00:00:00+09:00' };
    expect(filterHackathons([timed], filter, Date.parse('2026-11-19T14:59:59Z'))).toHaveLength(1);
    expect(filterHackathons([timed], filter, Date.parse('2026-11-19T15:00:00Z'))).toEqual([]);
    expect(filterHackathons([{ ...item, end: '2026-11-19T00:00:00+09:00' }], filter, now)).toEqual([]);
  });

  it('sorts by effective end and then title without mutating the source', () => {
    const later = { ...item, title: '나' };
    const earlier = { ...item, title: '가', end: '2026-11-22T18:00:00+09:00' };
    const input = [later, earlier, item];
    expect(filterHackathons(input, filter, now)).toEqual([earlier, later, item]);
    expect(input[0]).toBe(later);
  });
});

describe('hackathon labels', () => {
  it('uses Seoul calendar days for application and submission deadlines', () => {
    expect(hackathonDeadlineLabel(item, now)).toBe('접수 마감 D-3');
    expect(hackathonDeadlineLabel({ ...item, end: '2026-11-19' }, now)).toBe('오늘 마감');
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'submission', end: '2026-12-05' }, now)).toBe('제출 마감 D-16');
    expect(hackathonDeadlineLabel({ ...item, end: '2026-11-20' }, Date.parse('2026-11-19T15:00:00Z'))).toBe('오늘 마감');
  });

  it('shows an upcoming event date with a Korean weekday', () => {
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'event', start: '2026-11-21' }, now)).toBe('행사 11.21(토)');
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'event', start: '2026-11-18', end: '2026-11-19' }, now)).toBe('오늘 종료');
    expect(hackathonDeadlineLabel({ ...item, end: '2026-11-18' }, now)).toBe('마감');
  });

  it('formats full periods and distinct leading location words', () => {
    expect(hackathonPeriodText({ ...item, start: '2026-11-21T09:30:00+09:00' })).toBe('2026.11.21(토) 09:30 ~ 2026.11.22(일)');
    expect(hackathonPeriodText(item)).toBe('~ 2026.11.22(일)');
    expect(hackathonRegions([item, { ...item, locations: ['서울 종로구', '경기 수원시', ''] }])).toEqual(['경기', '서울']);
  });
});

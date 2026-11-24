import { describe, expect, it } from 'vitest';
import {
  contestCalendarInput, contestFieldCounts, countryName, filterHackathons, hackathonCountries, hackathonDeadlineLabel, hackathonEndMs,
  hackathonLocationText, hackathonPeriodText, isContestCalendarEvent, isNewContest, keepFailedSources, markOf, matchesSearch,
  nextHackathonTickMs, placeKey, prizeSortValue, sortHackathons, targetsText,
} from './hackathons.ts';
import type { Hackathon, HackathonFilter, HackathonPlace } from './model.ts';

const filter: HackathonFilter = { hiddenSources: [], hiddenFields: [], hiddenTargets: [], online: true, places: ['KR:서울', 'KR:경기', 'KR:인천'], freeOnly: false, showEvents: false };
const now = Date.parse('2026-11-19T12:00:00+09:00');
const gangnam: HackathonPlace = { country: 'KR', region: '서울', label: '서울 강남구' };
const item: Hackathon = {
  id: 'devevent:https://example.org/contest', source: 'devevent', title: '해커톤', url: 'https://example.org/contest', host: '',
  online: false, places: [gangnam], free: true, tags: [], prize: '', periodKind: 'apply', fields: ['hackathon'], start: null, end: '2026-11-22',
  targets: [], others: [], addedAt: 0, previousEnd: null,
};
const busan: HackathonPlace = { country: 'KR', region: '부산', label: '부산' };
const korea: HackathonPlace = { country: 'KR', region: '', label: '오프라인' };
const london: HackathonPlace = { country: 'CA', region: 'Ontario', label: 'London, Ontario' };
const unknown: HackathonPlace = { country: '', region: '', label: 'Somewhere' };

describe('filterHackathons', () => {
  it('matches picked regions exactly and drops hidden sources', () => {
    expect(filterHackathons([item], filter, now)).toEqual([item]);
    expect(filterHackathons([{ ...item, places: [busan] }], filter, now)).toEqual([]);
    expect(filterHackathons([{ ...item, places: [korea] }], filter, now)).toEqual([]);
    expect(filterHackathons([{ ...item, places: [busan, gangnam] }], filter, now)).toHaveLength(1);
    expect(filterHackathons([item], { ...filter, hiddenSources: ['devevent'] }, now)).toEqual([]);
    expect(filterHackathons([item], { ...filter, places: [] }, now)).toEqual([]);
  });

  it('picks every region of a country, including places with an unknown region', () => {
    const country = { ...filter, places: ['KR'] };
    expect(filterHackathons([item, { ...item, places: [busan] }, { ...item, places: [korea] }], country, now)).toHaveLength(3);
    expect(filterHackathons([{ ...item, places: [london] }], country, now)).toEqual([]);
    expect(filterHackathons([{ ...item, places: [london] }], { ...filter, places: ['CA:Ontario'] }, now)).toHaveLength(1);
  });

  it('keeps offline places whose country is unknown regardless of picks', () => {
    const none = { ...filter, places: [] };
    expect(filterHackathons([{ ...item, places: [] }], none, now)).toHaveLength(1);
    expect(filterHackathons([{ ...item, places: [unknown] }], none, now)).toHaveLength(1);
    expect(filterHackathons([{ ...item, places: [unknown, busan] }], none, now)).toEqual([]);
  });

  it('includes online items only when enabled, or when their offline place matches', () => {
    const online = { ...item, online: true, places: [] };
    expect(filterHackathons([online], filter, now)).toEqual([online]);
    expect(filterHackathons([online], { ...filter, online: false }, now)).toEqual([]);
    expect(filterHackathons([{ ...item, online: true }], { ...filter, online: false }, now)).toHaveLength(1);
    expect(filterHackathons([{ ...item, online: true, places: [busan] }], { ...filter, online: false }, now)).toEqual([]);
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

  it('gives the time of a deadline due today, except for MLH filler times', () => {
    expect(hackathonDeadlineLabel({ ...item, end: '2026-11-19T21:00:00+09:00' }, now)).toBe('오늘 21:00 마감');
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'event', end: '2026-11-19T18:30:00+09:00' }, now)).toBe('오늘 18:30 종료');
    expect(hackathonDeadlineLabel({ ...item, source: 'mlh', periodKind: 'event', end: '2026-11-19T19:11:11+09:00' }, now)).toBe('오늘 종료');
  });

  it('shows an upcoming event date with a Korean weekday', () => {
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'event', start: '2026-11-21' }, now)).toBe('행사 11.21(토)');
    expect(hackathonDeadlineLabel({ ...item, periodKind: 'event', start: '2026-11-18', end: '2026-11-19' }, now)).toBe('오늘 종료');
    expect(hackathonDeadlineLabel({ ...item, end: '2026-11-18' }, now)).toBe('마감');
  });

  it('formats full periods', () => {
    expect(hackathonPeriodText({ ...item, start: '2026-11-21T09:30:00+09:00' })).toBe('2026.11.21(토) 09:30 ~ 2026.11.22(일)');
    expect(hackathonPeriodText(item)).toBe('~ 2026.11.22(일)');
    expect(hackathonPeriodText({ ...item, source: 'mlh', start: '2026-11-21T10:11:11+09:00', end: '2026-11-23T08:59:59+09:00' }))
      .toBe('2026.11.21(토) ~ 2026.11.23(월)');
  });

  it('says where to take part, or nothing when unknown', () => {
    expect(hackathonLocationText(item)).toBe('서울 강남구');
    expect(hackathonLocationText({ online: true, places: [] })).toBe('온라인');
    expect(hackathonLocationText({ online: true, places: [gangnam] })).toBe('온·오프라인 병행 · 서울 강남구');
    expect(hackathonLocationText({ online: false, places: [] })).toBe('');
  });
});

describe('matchesSearch', () => {
  const english = { ...item, title: 'Global AI Hackathon', fields: ['hackathon'] as Hackathon['fields'] };
  const design = { ...item, title: '포스터 공모전', host: '서울시', tags: ['포스터'], fields: ['design'] as Hackathon['fields'] };
  it('finds a hackathon by either name and a contest by its field name', () => {
    expect(matchesSearch(english, '해커톤')).toBe(true);
    expect(matchesSearch({ ...english, title: '청년 해커톤', fields: ['idea'] }, 'hackathon')).toBe(true);
    expect(matchesSearch(design, '디자인')).toBe(true);
    expect(matchesSearch(design, '서울시')).toBe(true);
    expect(matchesSearch(design, '해커톤')).toBe(false);
    expect(matchesSearch(design, '')).toBe(true);
  });
});

describe('hackathon places', () => {
  it('keys places by country and known region', () => {
    expect(placeKey(gangnam)).toBe('KR:서울');
    expect(placeKey(korea)).toBe('KR');
  });

  it('names countries in Korean', () => {
    expect(countryName('KR')).toBe('대한민국');
    expect(countryName('')).toBe('기타');
  });

  it('lists countries Korea first, then by count, with item counts per country and region', () => {
    const us: HackathonPlace = { country: 'US', region: 'California', label: 'San Francisco, CA' };
    const items = [
      { ...item, places: [london] }, { ...item, places: [london] }, { ...item, places: [us] },
      { ...item, places: [busan, gangnam, { ...gangnam, label: '서울 종로구' }] }, { ...item, places: [korea] }, { ...item, places: [unknown] },
    ];
    expect(hackathonCountries(items, ['KR:제주', 'GB'])).toEqual([
      { country: 'KR', count: 2, regions: [{ region: '서울', count: 1 }, { region: '부산', count: 1 }, { region: '제주', count: 0 }] },
      { country: 'CA', count: 2, regions: [{ region: 'Ontario', count: 2 }] },
      { country: 'US', count: 1, regions: [{ region: 'California', count: 1 }] },
      { country: 'GB', count: 0, regions: [] },
    ]);
  });

  it('orders non-Korean regions by count, then name', () => {
    const place = (region: string): HackathonPlace => ({ country: 'US', region, label: region });
    const items = [{ ...item, places: [place('Texas')] }, { ...item, places: [place('Georgia')] }, { ...item, places: [place('Texas')] }];
    expect(hackathonCountries(items, ['US:Alaska'])[0]?.regions.map((r) => r.region)).toEqual(['Texas', 'Georgia', 'Alaska']);
  });
});

describe('contest fields', () => {
  it('keeps an item while any of its fields is shown', () => {
    const both = { ...item, fields: ['hackathon', 'design'] as Hackathon['fields'] };
    expect(filterHackathons([item], { ...filter, hiddenFields: ['hackathon'] }, now)).toEqual([]);
    expect(filterHackathons([both], { ...filter, hiddenFields: ['hackathon'] }, now)).toEqual([both]);
    expect(filterHackathons([both], { ...filter, hiddenFields: ['hackathon', 'design'] }, now)).toEqual([]);
    expect(filterHackathons([item], { ...filter, hiddenFields: ['it', 'etc'] }, now)).toEqual([item]);
  });

  it('shows events only while showEvents is on', () => {
    const event = { ...item, fields: ['event'] as Hackathon['fields'] };
    expect(filterHackathons([event], filter, now)).toEqual([]);
    expect(filterHackathons([event], { ...filter, showEvents: true }, now)).toEqual([event]);
  });

  it('counts an item once in each of its fields', () => {
    const counts = contestFieldCounts([item, { ...item, fields: ['hackathon', 'it', 'it'] }]);
    expect(counts).toEqual({ hackathon: 2, it: 1, science: 0, idea: 0, design: 0, etc: 0, event: 0 });
  });
});

describe('nextHackathonTickMs', () => {
  const hour = 3_600_000;

  it('waits until the next Seoul midnight, at most an hour', () => {
    expect(nextHackathonTickMs([], Date.parse('2026-11-19T23:30:00+09:00'))).toBe(hour / 2);
    expect(nextHackathonTickMs([], now)).toBe(hour);
  });

  it('wakes at the earliest future end or event start', () => {
    const at = Date.parse('2026-11-19T23:00:00+09:00');
    expect(nextHackathonTickMs([{ ...item, end: '2026-11-19T23:10:00+09:00' }], at)).toBe(10 * 60_000);
    expect(nextHackathonTickMs([{ ...item, periodKind: 'event', start: '2026-11-19T23:05:00+09:00' }], at)).toBe(5 * 60_000);
    // An ended item does not hold the timer at the floor.
    expect(nextHackathonTickMs([{ ...item, end: '2026-11-19T22:00:00+09:00' }], at)).toBe(hour);
  });

  it('lets a date-only end expire at Seoul midnight and never waits under a second', () => {
    const at = Date.parse('2026-11-22T23:59:59.500+09:00');
    expect(nextHackathonTickMs([item], at)).toBe(1000);
    expect(nextHackathonTickMs([item], Date.parse('2026-11-22T23:20:00+09:00'))).toBe(40 * 60_000);
  });
});

describe('keepFailedSources', () => {
  const mlh = { ...item, id: 'mlh:1', source: 'mlh' as const, end: '2026-11-20' };
  const endedMlh = { ...mlh, id: 'mlh:2', end: '2026-11-18' };
  const devpost = { ...item, id: 'devpost:1', source: 'devpost' as const };

  it('keeps still-open items of a failed source the response has none for', () => {
    const previous = { items: [mlh, endedMlh, item], failed: [] };
    expect(keepFailedSources(previous, { items: [devpost], failed: ['mlh'] }, now)).toEqual({ items: [mlh, devpost], failed: ['mlh'] });
  });

  it('uses the response as is when the failed source was served or nothing failed', () => {
    const next = { items: [{ ...mlh, id: 'mlh:3' }], failed: ['mlh' as const] };
    expect(keepFailedSources({ items: [mlh], failed: [] }, next, now)).toBe(next);
    const ok = { items: [devpost], failed: [] };
    expect(keepFailedSources({ items: [mlh], failed: [] }, ok, now)).toBe(ok);
    expect(keepFailedSources(null, next, now)).toBe(next);
  });
});

describe('merged sources and targets', () => {
  const merged: Hackathon = { ...item, others: [{ id: 'linkareer:1', source: 'linkareer', url: 'https://linkareer.com/activity/1' }] };

  it('keeps a merged item while any of its sources is shown', () => {
    expect(filterHackathons([merged], { ...filter, hiddenSources: ['devevent'] }, now)).toEqual([merged]);
    expect(filterHackathons([merged], { ...filter, hiddenSources: ['devevent', 'linkareer'] }, now)).toEqual([]);
  });

  it('keeps items without targets and drops items whose targets are all hidden', () => {
    const teen: Hackathon = { ...item, targets: ['teen'] };
    const all: Hackathon = { ...item, targets: ['teen', 'university', 'adult'] };
    const hidden = { ...filter, hiddenTargets: ['teen', 'adult'] } satisfies HackathonFilter;
    expect(filterHackathons([item, teen, all], hidden, now)).toEqual([item, all]);
  });

  it('describes targets', () => {
    expect(targetsText([])).toBe('');
    expect(targetsText(['teen', 'university', 'adult'])).toBe('누구나');
    expect(targetsText(['adult', 'teen'])).toBe('청소년 · 일반인');
  });

  it('does not keep a cached item the next listing merged into another', () => {
    const previous = { items: [{ ...item, id: 'linkareer:1', source: 'linkareer' as const }], failed: [] };
    const next = { items: [merged], failed: ['linkareer' as const] };
    expect(keepFailedSources(previous, next, now)).toBe(next);
  });
});

describe('sorting', () => {
  it('estimates prizes in won', () => {
    expect(prizeSortValue('$27,629')).toBe(27_629 * 1400);
    expect(prizeSortValue('₹245,000')).toBe(245_000 * 16);
    expect(prizeSortValue('1100만 원')).toBe(11_000_000);
    expect(prizeSortValue('')).toBe(0);
  });

  it('reads ranges, won and other currencies', () => {
    // A lone upper bound counts as half; two bounds as their middle.
    expect(prizeSortValue('1천만원 미만')).toBe(5_000_000);
    expect(prizeSortValue('3천만원 미만~1천만원 이상')).toBe(20_000_000);
    expect(prizeSortValue('1억 미만~5천만원 이상')).toBe(75_000_000);
    expect(prizeSortValue('1억이상')).toBe(100_000_000);
    expect(prizeSortValue('천만원')).toBe(10_000_000);
    expect(prizeSortValue('5,000,000원')).toBe(5_000_000);
    expect(prizeSortValue('3,000 만원')).toBe(30_000_000);
    expect(prizeSortValue('2천만 원')).toBe(20_000_000);
    expect(prizeSortValue('$CAD 9,999')).toBe(9_999 * 1000);
    expect(prizeSortValue('US$ 500')).toBe(500 * 1400);
    expect(prizeSortValue('$10K')).toBe(10_000 * 1400);
    expect(prizeSortValue('₹150,000 · $500')).toBe(150_000 * 16 + 500 * 1400);
    expect(prizeSortValue('치킨 모바일 상품권X20명')).toBe(0);
  });

  const soon: Hackathon = { ...item, id: 'a', title: 'a', end: '2026-11-20', prize: '', addedAt: 0 };
  const big: Hackathon = { ...item, id: 'b', title: 'b', end: '2026-11-25', prize: '$1,000', addedAt: 5 };
  const late: Hackathon = { ...item, id: 'c', title: 'c', end: '2026-11-30', prize: '100만 원', addedAt: 9 };

  it('sorts by deadline, prize and first sighting', () => {
    expect(sortHackathons([late, big, soon], 'deadline')).toEqual([soon, big, late]);
    expect(sortHackathons([soon, late, big], 'prize')).toEqual([big, late, soon]);
    expect(sortHackathons([soon, big, late], 'recent')).toEqual([late, big, soon]);
  });
});

describe('marks and new items', () => {
  it('finds the latest mark on the item or a merged source', () => {
    const merged: Hackathon = { ...item, others: [{ id: 'linkareer:1', source: 'linkareer', url: 'https://linkareer.com/activity/1' }] };
    const older = { id: item.id, status: 'hidden' as const, updatedAt: 1, title: '', url: '', end: null };
    const newer = { id: 'linkareer:1', status: 'interested' as const, updatedAt: 2, title: '', url: '', end: null };
    expect(markOf(merged, [older, newer])).toEqual(newer);
    expect(markOf(item, [newer])).toBeNull();
  });

  it('treats items first seen after the last visit as new', () => {
    expect(isNewContest({ addedAt: 5 }, 4)).toBe(true);
    expect(isNewContest({ addedAt: 5 }, 5)).toBe(false);
    expect(isNewContest({ addedAt: 5 }, null)).toBe(false);
  });
});

describe('contestCalendarInput', () => {
  it('puts an all-day event on the last day of the deadline', () => {
    expect(contestCalendarInput(item)).toEqual({
      title: '[마감] 해커톤', start: '2026-11-22', end: '2026-11-23', allDay: true, location: item.url,
    });
    expect(contestCalendarInput({ ...item, end: '2026-11-22T23:59:00+09:00' }).start).toBe('2026-11-22');
    expect(contestCalendarInput({ ...item, end: '2026-11-22T00:00:00+09:00' })).toMatchObject({ start: '2026-11-21', end: '2026-11-22' });
  });

  it('writes the deadline time in the title and still knows events added without it', () => {
    const early = { ...item, end: '2026-11-25T03:29:00+09:00' };
    expect(contestCalendarInput(early)).toMatchObject({ title: '[마감 03:29] 해커톤', start: '2026-11-25' });
    expect(isContestCalendarEvent({ allDay: true, title: '[마감 03:29] 해커톤', start: '2026-11-25' }, early)).toBe(true);
    expect(isContestCalendarEvent({ allDay: true, title: '[마감] 해커톤', start: '2026-11-25' }, early)).toBe(true);
    expect(isContestCalendarEvent({ allDay: true, title: '[마감] 해커톤', start: '2026-11-24' }, early)).toBe(false);
    expect(isContestCalendarEvent({ allDay: false, title: '[마감 03:29] 해커톤', start: '2026-11-25' }, early)).toBe(false);
  });

  it('cuts long titles and drops long links', () => {
    const input = contestCalendarInput({ ...item, title: '가'.repeat(600), url: `https://example.org/${'a'.repeat(1000)}` });
    expect([...input.title]).toHaveLength(500);
    expect(input.location).toBe('');
  });
});

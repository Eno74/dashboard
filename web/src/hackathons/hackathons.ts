import type { CalendarEvent, CalendarEventInput } from '../lib/model.ts';
import type {
  ContestField,
  ContestMark,
  ContestTarget,
  Hackathon,
  HackathonFilter,
  HackathonList,
  HackathonPeriodKind,
  HackathonPlace,
  HackathonSource,
} from './model.ts';

const DAY_MS = 86_400_000;
const SEOUL_OFFSET_MS = 9 * 60 * 60 * 1000;
const DATE_ONLY = /^\d{4}-\d{2}-\d{2}$/;
const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

export const HACKATHON_SOURCES: readonly HackathonSource[] = [
  'devevent', 'devpost', 'devfolio', 'unstop', 'mlh', 'contestkorea', 'linkareer', 'thinkgood', 'allcon', 'wevity',
];
export const HACKATHON_SOURCE_NAMES: Record<HackathonSource, string> = {
  devevent: 'Dev-Event', devpost: 'Devpost', devfolio: 'Devfolio', unstop: 'Unstop', mlh: 'MLH', contestkorea: '콘테스트코리아', linkareer: '링커리어',
  thinkgood: '씽굿', allcon: '올콘', wevity: '위비티',
};
export const HACKATHON_PERIOD_NAMES: Record<HackathonPeriodKind, string> = { apply: '접수 기간', event: '행사 일시', submission: '제출 기간' };

export const CONTEST_FIELDS: readonly ContestField[] = ['hackathon', 'it', 'science', 'idea', 'design', 'etc', 'event'];
export const CONTEST_FIELD_NAMES: Record<ContestField, string> = {
  hackathon: '해커톤', it: 'IT·SW', science: '과학·공학', idea: '기획·아이디어', design: '디자인·영상', etc: '기타',
  event: '이벤트·모집',
};

export const CONTEST_TARGETS: readonly ContestTarget[] = ['teen', 'university', 'adult'];
export const CONTEST_TARGET_NAMES: Record<ContestTarget, string> = { teen: '청소년', university: '대학생', adult: '일반인' };

/** The representative source first, then the sources merged into it. */
export function sourcesOf(item: Pick<Hackathon, 'source' | 'others'>): HackathonSource[] {
  return [item.source, ...item.others.map((o) => o.source)];
}

export function targetsText(targets: readonly ContestTarget[]): string {
  if (targets.length === 0) return '';
  if (CONTEST_TARGETS.every((t) => targets.includes(t))) return '누구나';
  return CONTEST_TARGETS.filter((t) => targets.includes(t)).map((t) => CONTEST_TARGET_NAMES[t]).join(' · ');
}

/** An item passes while at least one of its fields is shown: `event` while `showEvents` is on, others unless hidden. */
export function matchesFields(item: Pick<Hackathon, 'fields'>, filter: Pick<HackathonFilter, 'hiddenFields' | 'showEvents'>): boolean {
  return item.fields.some((field) => field === 'event' ? filter.showEvents : !filter.hiddenFields.includes(field));
}

/** Items per field; an item with several fields counts once in each. */
export function contestFieldCounts(items: readonly Hackathon[]): Record<ContestField, number> {
  const counts = Object.fromEntries(CONTEST_FIELDS.map((f) => [f, 0])) as Record<ContestField, number>;
  for (const item of items) for (const field of new Set(item.fields)) counts[field] += 1;
  return counts;
}

function dateMs(value: string): number {
  return Date.parse(DATE_ONLY.test(value) ? `${value}T00:00:00+09:00` : value);
}

/** Exclusive end: a date-only deadline includes the entire day in Seoul. */
export function hackathonEndMs(item: Pick<Hackathon, 'end'>): number {
  return dateMs(item.end) + (DATE_ONLY.test(item.end) ? DAY_MS : 0);
}

export function filterHackathons(items: readonly Hackathon[], filter: HackathonFilter, now: number): Hackathon[] {
  return items.filter((item) => hackathonEndMs(item) > now &&
    sourcesOf(item).some((s) => !filter.hiddenSources.includes(s)) &&
    (item.targets.length === 0 || item.targets.some((t) => !filter.hiddenTargets.includes(t))) &&
    matchesFields(item, filter) && (!filter.freeOnly || item.free !== false) && matchesPlaces(item, filter))
    .sort(byDeadline);
}

function byDeadline(a: Hackathon, b: Hackathon): number {
  return hackathonEndMs(a) - hackathonEndMs(b) || a.title.localeCompare(b.title, 'ko');
}

export type ContestSort = 'deadline' | 'prize' | 'recent';

/** Deadline order; 'prize' puts the largest estimated prize first, 'recent' the latest first sighting (0 last). */
export function sortHackathons(items: readonly Hackathon[], order: ContestSort): Hackathon[] {
  const sorted = [...items];
  if (order === 'deadline') return sorted.sort(byDeadline);
  if (order === 'prize') {
    const values = new Map(items.map((item) => [item, prizeSortValue(item.prize)]));
    return sorted.sort((a, b) => (values.get(b) ?? 0) - (values.get(a) ?? 0) || byDeadline(a, b));
  }
  return sorted.sort((a, b) => b.addedAt - a.addedAt || byDeadline(a, b));
}

/** Won per unit, fixed rates for sorting only. */
const PRIZE_RATES: Record<string, number> = {
  $: 1400, USD: 1400, US$: 1400, '€': 1500, EUR: 1500, '£': 1800, GBP: 1800, '₹': 16, INR: 16,
  CAD: 1000, C$: 1000, AUD: 900, A$: 900, SGD: 1050, S$: 1050,
};
// A foreign amount: "$1,000", "€500", "US$ 300", "C$2,000", "$CAD 9,999", "CAD 9,999", "$10K".
const FOREIGN_PRIZE = /(US\$|[CAS]\$|\$\s*(?:USD|CAD|AUD|SGD)\b|\b(?:USD|CAD|AUD|SGD|EUR|GBP|INR)\b\s*\$?|[$€£₹])\s*(\d[\d,]*(?:\.\d+)?)\s*([kKmM]\b)?/g;
// A won amount: "300만 원", "1억", "2천만원", "천만원", "5,000,000원". A unit without a number is only read for
// 천만·백만, so the 만 of 미만 is no amount.
const WON_PRIZE = /(\d[\d,.]*)\s*(억|천만|백만|만)|(?<![\d가-힣])(천만|백만)|(\d[\d,]*)\s*원/g;
const WON_UNITS: Record<string, number> = { 억: 1e8, 천만: 1e7, 백만: 1e6, 만: 1e4 };

function prizeNumber(text: string | undefined): number {
  const n = Number((text ?? '').replace(/,/g, ''));
  return Number.isFinite(n) ? n : 0;
}

function foreignRate(currency: string): number {
  const code = currency.replace(/\s+/g, '').replace(/^\$(?=[A-Z])/, '').replace(/\$$/, '').toUpperCase();
  return PRIZE_RATES[code] ?? PRIZE_RATES[currency.trim()] ?? 0;
}

/**
 * Rough won amount for sorting only (fixed exchange rates); 0 when nothing is readable. Amounts of several
 * currencies add up ("₹150,000 · $500"). A range ("3천만원 미만~1천만원 이상") counts as the middle of its
 * bounds, and a lone upper bound ("1천만원 미만") as half of it.
 */
export function prizeSortValue(prize: string): number {
  const amounts: number[] = [];
  const rest = prize.replace(FOREIGN_PRIZE, (_, currency: string, n: string, suffix: string | undefined) => {
    const scale = suffix === undefined ? 1 : /k/i.test(suffix) ? 1e3 : 1e6;
    amounts.push(prizeNumber(n) * scale * foreignRate(currency));
    return ' ';
  });
  for (const m of rest.matchAll(WON_PRIZE)) {
    if (m[2] !== undefined) amounts.push(prizeNumber(m[1]) * (WON_UNITS[m[2]] ?? 0));
    else if (m[3] !== undefined) amounts.push(WON_UNITS[m[3]] ?? 0);
    else amounts.push(prizeNumber(m[4]));
  }
  const values = amounts.filter((n) => n > 0);
  const [first] = values;
  if (first === undefined) return 0;
  if (/미만|이하|이상|초과|~/.test(prize)) {
    if (values.length >= 2) return (Math.min(...values) + Math.max(...values)) / 2;
    return /미만|이하/.test(prize) ? first / 2 : first;
  }
  return values.reduce((a, b) => a + b, 0);
}

/** The latest mark on the item or on any source merged into it. */
export function markOf(item: Pick<Hackathon, 'id' | 'others'>, marks: readonly ContestMark[]): ContestMark | null {
  const ids = new Set([item.id, ...item.others.map((o) => o.id)]);
  let found: ContestMark | null = null;
  for (const mark of marks) if (ids.has(mark.id) && (found === null || mark.updatedAt > found.updatedAt)) found = mark;
  return found;
}

export function isNewContest(item: Pick<Hackathon, 'addedAt'>, seenAt: number | null): boolean {
  return seenAt !== null && item.addedAt > seenAt;
}

const CALENDAR_TITLE_MAX = 500;
const CALENDAR_LOCATION_MAX = 1000;

function dayDate(day: number): string {
  return new Date(day * DAY_MS).toISOString().slice(0, 10);
}

/**
 * All-day event on the last Seoul day before the (exclusive) end, titled '[마감] <title>', or
 * '[마감 03:29] <title>' when the deadline has a time, so an early-morning deadline is not read as the whole day.
 */
export function contestCalendarInput(item: Hackathon): CalendarEventInput {
  const day = seoulDay(hackathonEndMs(item) - 1);
  const time = DATE_ONLY.test(item.end) ? '' : ` ${clockText(item.end)}`;
  return {
    title: [...`[마감${time}] ${item.title}`].slice(0, CALENDAR_TITLE_MAX).join(''),
    start: dayDate(day),
    end: dayDate(day + 1),
    allDay: true,
    location: [...item.url].length <= CALENDAR_LOCATION_MAX ? item.url : '',
  };
}

/** Whether an all-day calendar event is the deadline of item, also as added before deadline times were in titles. */
export function isContestCalendarEvent(event: Pick<CalendarEvent, 'allDay' | 'title' | 'start'>, item: Hackathon): boolean {
  const input = contestCalendarInput(item);
  return event.allDay && event.start === input.start &&
    (event.title === input.title || event.title === [...`[마감] ${item.title}`].slice(0, CALENDAR_TITLE_MAX).join(''));
}

/**
 * A source listed as failed with no items in `next` (the server had no fallback, e.g. after a restart) keeps
 * its still-open items from `previous`, so a partial response does not drop them.
 */
export function keepFailedSources(previous: HackathonList | null, next: HackathonList, now: number): HackathonList {
  if (previous === null || next.failed.length === 0) return next;
  const served = new Set(next.items.flatMap(sourcesOf));
  const ids = new Set(next.items.flatMap((item) => [item.id, ...item.others.map((o) => o.id)]));
  const kept = previous.items.filter((item) =>
    next.failed.includes(item.source) && !served.has(item.source) && !ids.has(item.id) && hackathonEndMs(item) > now);
  if (kept.length === 0) return next;
  const items = [...next.items, ...kept].sort(byDeadline);
  return { items, failed: next.failed };
}

/** Offline entries with no known country are kept like `free: null`: the filter cannot tell where they are. */
function matchesPlaces(item: Hackathon, { online, places }: HackathonFilter): boolean {
  return (online && item.online) || (!item.online && !item.places.some((p) => p.country !== '')) ||
    item.places.some((p) => places.includes(p.country) || (p.region !== '' && places.includes(`${p.country}:${p.region}`)));
}

function seoulDay(ms: number): number {
  return Math.floor((ms + SEOUL_OFFSET_MS) / DAY_MS);
}

const MIN_TICK_MS = 1000;
const MAX_TICK_MS = 60 * 60 * 1000;

/**
 * Delay until the next moment a listing changes on its own: the earliest future item end or event start,
 * or the next Seoul midnight (D-day labels). Clamped to 1 s – 1 h so clock drift and sleep are bounded.
 */
export function nextHackathonTickMs(items: readonly Hackathon[], now: number): number {
  let next = (seoulDay(now) + 1) * DAY_MS - SEOUL_OFFSET_MS;
  for (const item of items) {
    const end = hackathonEndMs(item);
    if (end > now && end < next) next = end;
    if (item.start !== null) {
      const start = dateMs(item.start);
      if (start > now && start < next) next = start;
    }
  }
  return Math.min(MAX_TICK_MS, Math.max(MIN_TICK_MS, next - now));
}

/** "HH:MM" in Seoul. */
function clockText(value: string): string {
  const date = new Date(dateMs(value) + SEOUL_OFFSET_MS);
  return `${String(date.getUTCHours()).padStart(2, '0')}:${String(date.getUTCMinutes()).padStart(2, '0')}`;
}

function formatDate(value: string, full: boolean, withTime = full): string {
  const date = new Date(dateMs(value) + SEOUL_OFFSET_MS);
  const day = `${date.getUTCMonth() + 1}.${date.getUTCDate()}(${WEEKDAYS[date.getUTCDay()]})`;
  const prefix = full ? `${date.getUTCFullYear()}.` : '';
  const time = withTime && !DATE_ONLY.test(value) ? ` ${clockText(value)}` : '';
  return `${prefix}${day}${time}`;
}

/** A full Seoul date, with its time when it has one ("2026.11.25(수) 18:00"). */
export function hackathonDateText(value: string): string {
  return formatDate(value, true);
}

export function hackathonDeadlineLabel(item: Hackathon, now: number): string {
  if (hackathonEndMs(item) <= now) return '마감';
  if (item.periodKind === 'event' && item.start !== null && dateMs(item.start) > now) {
    return `행사 ${formatDate(item.start, false)}`;
  }
  const days = seoulDay(dateMs(item.end)) - seoulDay(now);
  if (days === 0) {
    // MLH times are filler ("10:11:11" UTC) rather than the venue's schedule, so they are left out.
    const at = item.source !== 'mlh' && !DATE_ONLY.test(item.end) ? ` ${clockText(item.end)}` : '';
    return item.periodKind === 'event' ? `오늘${at} 종료` : `오늘${at} 마감`;
  }
  const prefix = item.periodKind === 'apply' ? '접수 마감' : item.periodKind === 'submission' ? '제출 마감' : '행사 종료';
  return `${prefix} D-${days}`;
}

/** Full dates are always Seoul-local, independent of the browser's time zone; MLH dates go without their filler times. */
export function hackathonPeriodText(item: Hackathon): string {
  const withTime = item.source !== 'mlh';
  const end = formatDate(item.end, true, withTime);
  if (item.start === null) return `~ ${end}`;
  return item.start === item.end ? end : `${formatDate(item.start, true, withTime)} ~ ${end}`;
}

/**
 * Where to take part: '온라인', the places, or '온·오프라인 병행 · <places>' for an online contest that also has a
 * venue (hybrid); '' when the source does not say.
 */
export function hackathonLocationText(item: Pick<Hackathon, 'online' | 'places'>): string {
  const places = item.places.map((p) => p.label).join(' · ');
  if (item.online) return places === '' ? '온라인' : `온·오프라인 병행 · ${places}`;
  return places;
}

// A word typed in one language finds the other too.
const SEARCH_ALIASES: Readonly<Record<string, readonly string[]>> = { 해커톤: ['hackathon'], hackathon: ['해커톤'] };

/** Whether a lower-cased query is in the title, organizer, tags or field names of item, or an alias of it is. */
export function matchesSearch(item: Pick<Hackathon, 'title' | 'host' | 'tags' | 'fields'>, query: string): boolean {
  if (query === '') return true;
  const texts = [item.title, item.host, ...item.tags, ...item.fields.map((f) => CONTEST_FIELD_NAMES[f])]
    .map((text) => text.toLocaleLowerCase('ko-KR'));
  const words = [query, ...(SEARCH_ALIASES[query] ?? [])];
  return words.some((word) => texts.some((text) => text.includes(word)));
}

/** The 17 Korean 시/도 short names in their customary order. */
export const KOREAN_REGIONS = [
  '서울', '부산', '대구', '인천', '광주', '대전', '울산', '세종', '경기', '강원', '충북', '충남', '전북', '전남', '경북', '경남', '제주',
] as const;

/** Filter entry for a place: `KR:서울`, or the bare country code when the region is unknown. */
export function placeKey(place: Pick<HackathonPlace, 'country' | 'region'>): string {
  return place.region === '' ? place.country : `${place.country}:${place.region}`;
}

let regionNames: Intl.DisplayNames | null = null;

/** Korean country name; the code itself when unknown, '기타' for an unidentified country. */
export function countryName(code: string): string {
  if (code === '') return '기타';
  try {
    regionNames ??= new Intl.DisplayNames(['ko'], { type: 'region' });
    return regionNames.of(code) ?? code;
  } catch {
    return code;
  }
}

export interface HackathonRegionCount {
  region: string;
  /** Items with a place in this region. */
  count: number;
}

export interface HackathonCountry {
  country: string;
  /** Items with a place in this country, whatever the region. */
  count: number;
  /** Known regions only; places with region '' are covered by the country itself. */
  regions: HackathonRegionCount[];
}

function regionOrder(country: string, a: HackathonRegionCount, b: HackathonRegionCount): number {
  if (country === 'KR') {
    const rank = (r: string) => {
      const i = (KOREAN_REGIONS as readonly string[]).indexOf(r);
      return i === -1 ? KOREAN_REGIONS.length : i;
    };
    const diff = rank(a.region) - rank(b.region);
    if (diff !== 0) return diff;
  }
  return b.count - a.count || a.region.localeCompare(b.region, 'ko');
}

/**
 * Countries (identified ones only) found in `items` or referenced by `picked` filter entries, with item counts
 * and their regions. Korea first, then by count and name; Korean regions in 시/도 order, others by count and name.
 */
export function hackathonCountries(items: readonly Hackathon[], picked: readonly string[]): HackathonCountry[] {
  const counts = new Map<string, { count: number; regions: Map<string, number> }>();
  const entry = (country: string) => {
    let found = counts.get(country);
    if (found === undefined) {
      found = { count: 0, regions: new Map() };
      counts.set(country, found);
    }
    return found;
  };
  for (const item of items) {
    // Each item counts once per country and once per region, however many venues it lists there.
    const keys = new Set(item.places.filter((p) => p.country !== '').flatMap((p) => [p.country, placeKey(p)]));
    for (const key of keys) {
      const colon = key.indexOf(':');
      if (colon === -1) entry(key).count += 1;
      else {
        const { regions } = entry(key.slice(0, colon));
        const region = key.slice(colon + 1);
        regions.set(region, (regions.get(region) ?? 0) + 1);
      }
    }
  }
  for (const key of picked) {
    const colon = key.indexOf(':');
    const { regions } = entry(colon === -1 ? key : key.slice(0, colon));
    if (colon !== -1 && !regions.has(key.slice(colon + 1))) regions.set(key.slice(colon + 1), 0);
  }
  return [...counts].map(([country, { count, regions }]) => ({
    country,
    count,
    regions: [...regions].map(([region, n]) => ({ region, count: n })).sort((a, b) => regionOrder(country, a, b)),
  })).sort((a, b) => Number(b.country === 'KR') - Number(a.country === 'KR') || b.count - a.count ||
    countryName(a.country).localeCompare(countryName(b.country), 'ko'));
}

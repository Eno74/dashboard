import type { ContestField, Hackathon, HackathonFilter, HackathonList, HackathonPeriodKind, HackathonPlace, HackathonSource } from './model.ts';

const DAY_MS = 86_400_000;
const SEOUL_OFFSET_MS = 9 * 60 * 60 * 1000;
const DATE_ONLY = /^\d{4}-\d{2}-\d{2}$/;
const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

export const HACKATHON_SOURCES: readonly HackathonSource[] = ['devevent', 'devpost', 'devfolio', 'unstop', 'mlh', 'contestkorea', 'linkareer'];
export const HACKATHON_SOURCE_NAMES: Record<HackathonSource, string> = {
  devevent: 'Dev-Event', devpost: 'Devpost', devfolio: 'Devfolio', unstop: 'Unstop', mlh: 'MLH', contestkorea: '콘테스트코리아', linkareer: '링커리어',
};
export const HACKATHON_PERIOD_NAMES: Record<HackathonPeriodKind, string> = { apply: '접수 기간', event: '행사 일시', submission: '제출 기간' };

export const CONTEST_FIELDS: readonly ContestField[] = ['hackathon', 'it', 'science', 'idea', 'design', 'etc'];
export const CONTEST_FIELD_NAMES: Record<ContestField, string> = {
  hackathon: '해커톤', it: 'IT·SW', science: '과학·공학', idea: '기획·아이디어', design: '디자인·영상', etc: '기타',
};

/** An item passes while at least one of its fields is shown. */
export function matchesFields(item: Pick<Hackathon, 'fields'>, hiddenFields: readonly ContestField[]): boolean {
  return item.fields.some((field) => !hiddenFields.includes(field));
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
  return items.filter((item) => hackathonEndMs(item) > now && !filter.hiddenSources.includes(item.source) &&
    matchesFields(item, filter.hiddenFields) && (!filter.freeOnly || item.free !== false) && matchesPlaces(item, filter))
    .sort((a, b) => hackathonEndMs(a) - hackathonEndMs(b) || a.title.localeCompare(b.title, 'ko'));
}

/**
 * A source listed as failed with no items in `next` (the server had no fallback, e.g. after a restart) keeps
 * its still-open items from `previous`, so a partial response does not drop them.
 */
export function keepFailedSources(previous: HackathonList | null, next: HackathonList, now: number): HackathonList {
  if (previous === null || next.failed.length === 0) return next;
  const served = new Set(next.items.map((item) => item.source));
  const kept = previous.items.filter((item) =>
    next.failed.includes(item.source) && !served.has(item.source) && hackathonEndMs(item) > now);
  if (kept.length === 0) return next;
  const items = [...next.items, ...kept]
    .sort((a, b) => hackathonEndMs(a) - hackathonEndMs(b) || a.title.localeCompare(b.title, 'ko'));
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

function formatDate(value: string, full: boolean): string {
  const date = new Date(dateMs(value) + SEOUL_OFFSET_MS);
  const day = `${date.getUTCMonth() + 1}.${date.getUTCDate()}(${WEEKDAYS[date.getUTCDay()]})`;
  const prefix = full ? `${date.getUTCFullYear()}.` : '';
  const time = full && !DATE_ONLY.test(value)
    ? ` ${String(date.getUTCHours()).padStart(2, '0')}:${String(date.getUTCMinutes()).padStart(2, '0')}` : '';
  return `${prefix}${day}${time}`;
}

export function hackathonDeadlineLabel(item: Hackathon, now: number): string {
  if (hackathonEndMs(item) <= now) return '마감';
  if (item.periodKind === 'event' && item.start !== null && dateMs(item.start) > now) {
    return `행사 ${formatDate(item.start, false)}`;
  }
  const days = seoulDay(dateMs(item.end)) - seoulDay(now);
  if (days === 0) return item.periodKind === 'event' ? '오늘 종료' : '오늘 마감';
  const prefix = item.periodKind === 'apply' ? '접수 마감' : item.periodKind === 'submission' ? '제출 마감' : '행사 종료';
  return `${prefix} D-${days}`;
}

/** Full dates are always Seoul-local, independent of the browser's time zone. */
export function hackathonPeriodText(item: Hackathon): string {
  const end = formatDate(item.end, true);
  if (item.start === null) return `~ ${end}`;
  return item.start === item.end ? end : `${formatDate(item.start, true)} ~ ${end}`;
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

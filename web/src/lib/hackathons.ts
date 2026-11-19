import type { Hackathon, HackathonFilter, HackathonPeriodKind, HackathonSource } from './model.ts';

const DAY_MS = 86_400_000;
const SEOUL_OFFSET_MS = 9 * 60 * 60 * 1000;
const DATE_ONLY = /^\d{4}-\d{2}-\d{2}$/;
const WEEKDAYS = ['일', '월', '화', '수', '목', '금', '토'];

export const HACKATHON_SOURCES: readonly HackathonSource[] = ['devevent', 'devpost', 'devfolio', 'unstop', 'mlh', 'contestkorea', 'linkareer'];
export const HACKATHON_SOURCE_NAMES: Record<HackathonSource, string> = {
  devevent: 'Dev-Event', devpost: 'Devpost', devfolio: 'Devfolio', unstop: 'Unstop', mlh: 'MLH', contestkorea: '콘테스트코리아', linkareer: '링커리어',
};
export const HACKATHON_PERIOD_NAMES: Record<HackathonPeriodKind, string> = { apply: '접수 기간', event: '행사 일시', submission: '제출 기간' };

function dateMs(value: string): number {
  return Date.parse(DATE_ONLY.test(value) ? `${value}T00:00:00+09:00` : value);
}

/** Exclusive end: a date-only deadline includes the entire day in Seoul. */
export function hackathonEndMs(item: Pick<Hackathon, 'end'>): number {
  return dateMs(item.end) + (DATE_ONLY.test(item.end) ? DAY_MS : 0);
}

export function filterHackathons(items: readonly Hackathon[], filter: HackathonFilter, now: number): Hackathon[] {
  // Offline entries without a place (bare `오프라인`) have an unknown location; keep them like `free: null`.
  return items.filter((item) => hackathonEndMs(item) > now && !filter.hiddenSources.includes(item.source) &&
    (!filter.freeOnly || item.free !== false) &&
    ((filter.online && item.online) || (!item.online && item.locations.length === 0) ||
      item.locations.some((location) => filter.regions.some((region) => location.startsWith(region)))))
    .sort((a, b) => hackathonEndMs(a) - hackathonEndMs(b) || a.title.localeCompare(b.title, 'ko'));
}

function seoulDay(ms: number): number {
  return Math.floor((ms + SEOUL_OFFSET_MS) / DAY_MS);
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

export function hackathonRegion(location: string): string {
  return location.trim().split(/\s+/)[0] ?? '';
}

export function hackathonRegions(items: readonly Hackathon[]): string[] {
  return [...new Set(items.flatMap((item) => item.locations.map(hackathonRegion)).filter(Boolean))].sort((a, b) => a.localeCompare(b, 'ko'));
}

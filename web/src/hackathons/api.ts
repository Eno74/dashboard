// Contest requests (/api/hackathons, /api/contest-marks) on the shared request helpers of lib/api.ts.
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request } from '../lib/api.ts';
import { isRecord, isStringArray } from '../lib/guards.ts';
import { CONTEST_FIELDS, CONTEST_TARGETS, HACKATHON_SOURCES } from './hackathons.ts';
import type {
  ContestField,
  ContestMark,
  ContestMarkStatus,
  ContestTarget,
  Hackathon,
  HackathonAlias,
  HackathonList,
  HackathonPlace,
  HackathonSource,
} from './model.ts';

export function isHackathonSource(value: unknown): value is HackathonSource {
  return (HACKATHON_SOURCES as readonly unknown[]).includes(value);
}

export function isContestField(value: unknown): value is ContestField {
  return (CONTEST_FIELDS as readonly unknown[]).includes(value);
}

export function isContestTarget(value: unknown): value is ContestTarget {
  return (CONTEST_TARGETS as readonly unknown[]).includes(value);
}

function isHackathonAlias(v: unknown): v is HackathonAlias {
  return isRecord(v) && typeof v.id === 'string' && isHackathonSource(v.source) &&
    typeof v.url === 'string' && v.url.startsWith('https://');
}

function isHackathonPlace(v: unknown): v is HackathonPlace {
  return isRecord(v) && typeof v.country === 'string' && (v.country === '' || /^[A-Z]{2}$/.test(v.country)) &&
    typeof v.region === 'string' && typeof v.label === 'string';
}

function isHackathon(v: unknown): v is Hackathon {
  return isRecord(v) && typeof v.id === 'string' && isHackathonSource(v.source) && typeof v.title === 'string' &&
    typeof v.url === 'string' && v.url.startsWith('https://') && typeof v.host === 'string' &&
    typeof v.online === 'boolean' && Array.isArray(v.places) && v.places.every(isHackathonPlace) &&
    (typeof v.free === 'boolean' || v.free === null) &&
    isStringArray(v.tags) && typeof v.prize === 'string' &&
    Array.isArray(v.fields) && v.fields.length > 0 && v.fields.every(isContestField) &&
    (v.periodKind === 'apply' || v.periodKind === 'event' || v.periodKind === 'submission') &&
    (typeof v.start === 'string' || v.start === null) && typeof v.end === 'string' &&
    Array.isArray(v.targets) && v.targets.every(isContestTarget) &&
    Array.isArray(v.others) && v.others.every(isHackathonAlias) &&
    typeof v.addedAt === 'number' && Number.isFinite(v.addedAt) &&
    (typeof v.previousEnd === 'string' || v.previousEnd === null);
}

/** Also guards the stored hackathons cache, which may hold an older item shape. */
export function isHackathonList(v: unknown): v is HackathonList {
  return isRecord(v) && Array.isArray(v.items) && v.items.every(isHackathon) &&
    Array.isArray(v.failed) && v.failed.every(isHackathonSource);
}

/** GET /api/hackathons: all sources merged, soonest end first; `failed` lists sources serving stale items. */
export async function getHackathons(): Promise<HackathonList> {
  const response = await request('/api/hackathons', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!isHackathonList(body)) throw new Error(BAD_SHAPE);
  return {
    items: body.items.map(({ id, source, title, url, host, online, places, free, tags, prize, periodKind, fields, start, end,
      targets, others, addedAt, previousEnd }) =>
      ({ id, source, title, url, host, online, places: places.map(({ country, region, label }) => ({ country, region, label })),
        free, tags, prize, periodKind, fields: [...fields], start, end,
        targets: [...targets], others: others.map(({ id, source, url }) => ({ id, source, url })), addedAt, previousEnd })),
    failed: body.failed,
  };
}

const CONTEST_MARK_STATUSES: readonly unknown[] = ['interested', 'applied', 'hidden'] satisfies ContestMarkStatus[];

function isContestMark(v: unknown): v is ContestMark {
  return isRecord(v) && typeof v.id === 'string' && CONTEST_MARK_STATUSES.includes(v.status) &&
    typeof v.updatedAt === 'number' && Number.isFinite(v.updatedAt) && typeof v.title === 'string' &&
    typeof v.url === 'string' && (typeof v.end === 'string' || v.end === null);
}

/** A stored list of marks; one cached before marks kept their contest is dropped and fetched again. */
export function isContestMarkList(v: unknown): v is ContestMark[] {
  return Array.isArray(v) && v.every(isContestMark);
}

/** GET /api/contest-marks: this account's marks, latest first. */
export async function getContestMarks(): Promise<ContestMark[]> {
  const response = await request('/api/contest-marks', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!isContestMarkList(body)) throw new Error(BAD_SHAPE);
  return body.map(({ id, status, updatedAt, title, url, end }) => ({
    id, status, updatedAt, title, url: url.startsWith('https://') ? url : '', end,
  }));
}

/** What a mark keeps of its contest (`ContestMark.title`, `url`, `end`). */
export type ContestMarkSnapshot = Pick<ContestMark, 'title' | 'url' | 'end'>;

/**
 * PUT /api/contest-marks sets one mark with the contest as shown; a null status removes it. The title is cut and an
 * over-long link dropped to fit the server's limits (500 characters, 1000 bytes).
 */
export async function putContestMark(id: string, status: ContestMarkStatus | null, contest: ContestMarkSnapshot): Promise<void> {
  const url = new TextEncoder().encode(contest.url).length <= 1000 ? contest.url : '';
  const body = { id, status, title: [...contest.title].slice(0, 500).join(''), url, end: contest.end };
  await request('/api/contest-marks', { method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify(body) });
}

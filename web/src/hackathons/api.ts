// Contest requests (/api/hackathons, /api/contest-marks) on the shared request helpers of lib/api.ts.
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request } from '../lib/api.ts';
import { isNum, isNumOrNull, isRecord, isStrOrNull, isStringArray } from '../lib/guards.ts';
import { CONTEST_FIELDS, CONTEST_TARGETS, HACKATHON_SOURCES } from './hackathons.ts';
import type {
  ContestControl,
  ContestField,
  ContestMark,
  ContestMarkStatus,
  ContestTarget,
  Hackathon,
  HackathonAlias,
  HackathonList,
  HackathonPlace,
  HackathonSource,
  HarnessAttention,
  HarnessAutoStart,
  HarnessEntry,
  HarnessFinalFile,
  HarnessReply,
  HarnessScore,
  HarnessSnapshot,
  HarnessStatus,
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

function isHarnessScore(v: unknown): v is HarnessScore {
  return isRecord(v) && isStrOrNull(v.stage) && isNumOrNull(v.total) && isNumOrNull(v.target) && isStrOrNull(v.verdict);
}

function isControl(v: unknown): v is ContestControl {
  return isRecord(v) && typeof v.action === 'string' && typeof v.label === 'string' &&
    (v.concept === undefined || isNum(v.concept)) && (v.expected_request === undefined || typeof v.expected_request === 'string');
}

export async function sendContestCommand(id: string, control: ContestControl, text: string, requestId: string) {
  const response = await request('/api/contest-harness/commands', { method: 'POST', signal: AbortSignal.timeout(100_000), headers: JSON_BODY_HEADERS,
    body: JSON.stringify({ id, action: control.action, text, concept: control.concept,
      expected_request: control.expected_request, request_id: requestId }) });
  const result = await readJson(response);
  if (!isRecord(result) || typeof result.message !== 'string' || typeof result.code !== 'string' ||
      result.request_id !== requestId) throw new Error(BAD_SHAPE);
  return `${result.message} (${result.code})`;
}

/** PUT /api/contest-harness/approvals/{id}: the owner marks a gate-passed contest to run (진행) or puts it on hold (보류). */
export async function putContestApproval(id: string, approved: boolean): Promise<void> {
  await request(`/api/contest-harness/approvals/${encodeURIComponent(id)}`, {
    method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify({ approved }),
  });
}

/** PUT /api/contest-harness/auto-start: the owner turns contest auto-start on or off. */
export async function putAutoStart(enabled: boolean): Promise<void> {
  await request('/api/contest-harness/auto-start', { method: 'PUT', headers: JSON_BODY_HEADERS, body: JSON.stringify({ enabled }) });
}

function isAutoStart(v: unknown): v is HarnessAutoStart {
  return isRecord(v) && typeof v.enabled === 'boolean' && isStrOrNull(v.stoppedCode) && isNumOrNull(v.stoppedAt) &&
    isStrOrNull(v.launchedId) && isNumOrNull(v.launchedAt);
}

function isHarnessReply(v: unknown): v is HarnessReply {
  return isRecord(v) && typeof v.runId === 'string' && typeof v.at === 'string' && typeof v.text === 'string' &&
    (v.answeredRequestId === undefined || typeof v.answeredRequestId === 'string');
}

const SHA256_HEX = /^[0-9a-f]{64}$/;

function isFinalFile(v: unknown): v is HarnessFinalFile {
  return isRecord(v) && typeof v.name === 'string' && typeof v.sha256 === 'string' && SHA256_HEX.test(v.sha256) &&
    isNumOrNull(v.size) && isNumOrNull(v.pages);
}

/** The largest final file the server fetches for a download (fetch_final's 15 MB). */
export const FINAL_FETCH_MAX = 15 * 1024 * 1024;

/** GET /api/contest-harness/finals/{id}/{sha256}: the owner's download of one final PDF, fetched from the harness on request. */
export function finalFileUrl(id: string, sha256: string): string {
  return `/api/contest-harness/finals/${encodeURIComponent(id)}/${encodeURIComponent(sha256)}`;
}

function isHarnessEntry(v: unknown): v is HarnessEntry {
  return isRecord(v) && typeof v.id === 'string' && typeof v.title === 'string' && typeof v.organizer === 'string' &&
    typeof v.url === 'string' && isStrOrNull(v.deadline) && typeof v.state === 'string' && isStrOrNull(v.type) &&
    isNumOrNull(v.level) && isNumOrNull(v.priority) && isStringArray(v.questions) && isStringArray(v.reasons) &&
    (v.latestScore === null || isHarnessScore(v.latestScore)) && isStrOrNull(v.updatedAt) && isNumOrNull(v.since) &&
    (v.controls === undefined || (Array.isArray(v.controls) && v.controls.every(isControl))) &&
    (v.tight === undefined || typeof v.tight === 'boolean') && (v.approved === undefined || typeof v.approved === 'boolean') &&
    (v.lastReply === undefined || isHarnessReply(v.lastReply)) &&
    (v.submitApproved === undefined || typeof v.submitApproved === 'boolean') &&
    (v.finalFiles === undefined || (Array.isArray(v.finalFiles) && v.finalFiles.every(isFinalFile)));
}

function isHarnessAttention(v: unknown): v is HarnessAttention {
  return isRecord(v) && typeof v.id === 'string' && typeof v.code === 'string' && isStrOrNull(v.next);
}

function isHarnessSnapshot(v: unknown): v is HarnessSnapshot {
  return isRecord(v) && typeof v.generatedAt === 'string' && isRecord(v.counts) && Object.values(v.counts).every(isNum) &&
    Array.isArray(v.entries) && v.entries.every(isHarnessEntry) && Array.isArray(v.attention) && v.attention.every(isHarnessAttention);
}

function isHarnessStatus(v: unknown): v is HarnessStatus {
  return isRecord(v) && (v.newWorkFrozen == null || typeof v.newWorkFrozen === 'boolean') && typeof v.enabled === 'boolean' && isNumOrNull(v.pulledAt) && isNumOrNull(v.attemptedAt) &&
    isStrOrNull(v.error) && isNumOrNull(v.failingSince) && (v.snapshot === null || isHarnessSnapshot(v.snapshot)) &&
    (v.autoStart === undefined || isAutoStart(v.autoStart));
}

/** GET /api/contest-harness: the contest harness's latest snapshot as the server pulled it. */
export async function getHarnessStatus(): Promise<HarnessStatus> {
  const response = await request('/api/contest-harness', { headers: JSON_HEADERS });
  const v = await readJson(response);
  if (!isHarnessStatus(v)) throw new Error(BAD_SHAPE);
  const snap = v.snapshot;
  return {
    newWorkFrozen: v.newWorkFrozen ?? null, canCommand: v.canCommand === true, enabled: v.enabled, pulledAt: v.pulledAt, attemptedAt: v.attemptedAt,
    error: v.error, failingSince: v.failingSince,
    autoStart: v.autoStart && {
      enabled: v.autoStart.enabled, stoppedCode: v.autoStart.stoppedCode, stoppedAt: v.autoStart.stoppedAt,
      launchedId: v.autoStart.launchedId, launchedAt: v.autoStart.launchedAt,
    },
    snapshot: snap === null ? null : {
      generatedAt: snap.generatedAt,
      counts: Object.fromEntries(Object.entries(snap.counts)),
      entries: snap.entries.map((e) => ({
        controls: e.controls, id: e.id, title: e.title, organizer: e.organizer, url: e.url, deadline: e.deadline, state: e.state, type: e.type,
        level: e.level, priority: e.priority, questions: [...e.questions], reasons: [...e.reasons], updatedAt: e.updatedAt, since: e.since,
        tight: e.tight === true, approved: e.approved === true,
        lastReply: e.lastReply && { runId: e.lastReply.runId, at: e.lastReply.at, text: e.lastReply.text, answeredRequestId: e.lastReply.answeredRequestId },
        submitApproved: e.submitApproved === true,
        finalFiles: e.finalFiles?.map(({ name, sha256, size, pages }) => ({ name, sha256, size, pages })),
        latestScore: e.latestScore === null ? null
          : { stage: e.latestScore.stage, total: e.latestScore.total, target: e.latestScore.target, verdict: e.latestScore.verdict },
      })),
      attention: snap.attention.map(({ id, code, next }) => ({ id, code, next })),
    },
  };
}

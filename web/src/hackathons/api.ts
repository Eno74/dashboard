// Contest requests (/api/hackathons, /api/contest-marks, /api/contest-briefs) on the shared request helpers of lib/api.ts.
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request } from '../lib/api.ts';
import { isNum, isNumOrNull, isRecord, isStrOrNull, isStringArray } from '../lib/guards.ts';
import { CONTEST_FIELDS, CONTEST_TARGETS, HACKATHON_SOURCES } from './hackathons.ts';
import type {
  ContestControl,
  ContestBrief,
  ContestBriefFailure,
  ContestBriefState,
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
  HarnessEntry,
  HarnessScore,
  HarnessSnapshot,
  HarnessStatus,
  RunnerFallbackReason,
  RunnerRun,
  RunnerStatus,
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

function isContestBriefFailure(v: unknown): v is ContestBriefFailure {
  return isRecord(v) && isNum(v.at) && typeof v.backend === 'string' && typeof v.model === 'string' && typeof v.error === 'string';
}

function isContestBriefState(v: unknown): v is ContestBriefState {
  return isRecord(v) && typeof v.id === 'string' && (v.status === 'requested' || v.status === 'done') &&
    typeof v.title === 'string' && typeof v.url === 'string' && isStrOrNull(v.end) &&
    typeof v.requestedAt === 'number' && Number.isFinite(v.requestedAt) && isNumOrNull(v.storedAt) &&
    isStrOrNull(v.backend) && isStrOrNull(v.model) && isNumOrNull(v.generatedAt) &&
    (v.failure === null || isContestBriefFailure(v.failure));
}

/** GET /api/contest-briefs: every contest a brief was asked for, latest request first. */
export async function getContestBriefs(): Promise<ContestBriefState[]> {
  const response = await request('/api/contest-briefs', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isContestBriefState)) throw new Error(BAD_SHAPE);
  return body.map(({ id, status, title, url, end, requestedAt, storedAt, backend, model, generatedAt, failure }) => ({
    id, status, title, url, end, requestedAt, storedAt, backend, model, generatedAt,
    failure: failure === null ? null : { at: failure.at, backend: failure.backend, model: failure.model, error: failure.error },
  }));
}

/**
 * POST /api/contest-briefs/requests asks the contest runner for a brief of the contest as shown; one already waiting
 * keeps its place. The title is cut to the server's 500 characters.
 */
export async function requestContestBrief(id: string, contest: ContestMarkSnapshot): Promise<void> {
  const body = { id, title: [...contest.title].slice(0, 500).join(''), url: contest.url, end: contest.end };
  await request('/api/contest-briefs/requests', { method: 'POST', headers: JSON_BODY_HEADERS, body: JSON.stringify(body) });
}

/** GET /api/contest-briefs/brief: the stored brief of one contest (404 before one). */
export async function getContestBrief(id: string): Promise<ContestBrief> {
  const response = await request(`/api/contest-briefs/brief?${new URLSearchParams({ id })}`, { headers: JSON_HEADERS });
  const v = await readJson(response);
  if (!isRecord(v) || typeof v.id !== 'string' || typeof v.summaryMd !== 'string' || typeof v.eligibility !== 'string' ||
    typeof v.deadline !== 'string' || !isStringArray(v.requirements) || typeof v.judging !== 'string' ||
    typeof v.draftMd !== 'string' || !isStringArray(v.sourceUrls) || typeof v.backend !== 'string' || typeof v.model !== 'string' ||
    typeof v.generatedAt !== 'number' || typeof v.storedAt !== 'number') {
    throw new Error(BAD_SHAPE);
  }
  return {
    id: v.id, summaryMd: v.summaryMd, eligibility: v.eligibility, deadline: v.deadline, requirements: [...v.requirements],
    judging: v.judging, draftMd: v.draftMd, sourceUrls: [...v.sourceUrls], backend: v.backend, model: v.model,
    generatedAt: v.generatedAt, storedAt: v.storedAt,
  };
}

const RUNNER_RESULTS: readonly unknown[] = ['ok', 'failed', 'skipped'] satisfies RunnerRun['result'][];
const RUNNER_STATES: readonly unknown[] = ['idle', 'running', 'error'] satisfies RunnerStatus['state'][];
const FALLBACK_REASONS: readonly unknown[] = ['limit-reached', 'not-signed-in', 'error', 'other'] satisfies RunnerFallbackReason[];

function isRunnerRun(v: unknown): v is RunnerRun {
  return isRecord(v) && isNum(v.at) && isStrOrNull(v.contestId) && isStrOrNull(v.contestTitle) && RUNNER_RESULTS.includes(v.result) &&
    typeof v.backend === 'string' && typeof v.model === 'string' && typeof v.error === 'string';
}

function isRunnerStatus(v: unknown): v is RunnerStatus {
  return isRecord(v) && typeof v.backend === 'string' && typeof v.model === 'string' && RUNNER_STATES.includes(v.state) &&
    isStrOrNull(v.contestId) && isStrOrNull(v.contestTitle) && typeof v.fallbackActive === 'boolean' &&
    (v.fallbackReason === null || FALLBACK_REASONS.includes(v.fallbackReason)) &&
    (typeof v.cliSignedIn === 'boolean' || v.cliSignedIn === null) && isNumOrNull(v.cliSignInExpiresAt) &&
    typeof v.lastError === 'string' && isNum(v.receivedAt) && typeof v.stale === 'boolean' &&
    Array.isArray(v.runs) && v.runs.every(isRunnerRun);
}

/** GET /api/contest-runner: the contest runner's latest report, null when it never reported. */
export async function getRunnerStatus(): Promise<RunnerStatus | null> {
  const response = await request('/api/contest-runner', { headers: JSON_HEADERS });
  const v = await readJson(response);
  if (v === null) return null;
  if (!isRunnerStatus(v)) throw new Error(BAD_SHAPE);
  return {
    backend: v.backend, model: v.model, state: v.state, contestId: v.contestId, contestTitle: v.contestTitle,
    fallbackActive: v.fallbackActive, fallbackReason: v.fallbackReason, cliSignedIn: v.cliSignedIn,
    cliSignInExpiresAt: v.cliSignInExpiresAt, lastError: v.lastError, receivedAt: v.receivedAt, stale: v.stale,
    runs: v.runs.map(({ at, contestId, contestTitle, result, backend, model, error }) => ({ at, contestId, contestTitle, result, backend, model, error })),
  };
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

function isHarnessEntry(v: unknown): v is HarnessEntry {
  return isRecord(v) && typeof v.id === 'string' && typeof v.title === 'string' && typeof v.organizer === 'string' &&
    typeof v.url === 'string' && isStrOrNull(v.deadline) && typeof v.state === 'string' && isStrOrNull(v.type) &&
    isNumOrNull(v.level) && isNumOrNull(v.priority) && isStringArray(v.questions) && isStringArray(v.reasons) &&
    (v.latestScore === null || isHarnessScore(v.latestScore)) && isStrOrNull(v.updatedAt) && isNumOrNull(v.since) &&
    (v.controls === undefined || (Array.isArray(v.controls) && v.controls.every(isControl)));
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
    isStrOrNull(v.error) && isNumOrNull(v.failingSince) && (v.snapshot === null || isHarnessSnapshot(v.snapshot));
}

/** GET /api/contest-harness: the contest harness's latest snapshot as the server pulled it. */
export async function getHarnessStatus(): Promise<HarnessStatus> {
  const response = await request('/api/contest-harness', { headers: JSON_HEADERS });
  const v = await readJson(response);
  if (!isHarnessStatus(v)) throw new Error(BAD_SHAPE);
  const snap = v.snapshot;
  return {
    canCommand: v.canCommand === true, enabled: v.enabled, pulledAt: v.pulledAt, attemptedAt: v.attemptedAt, error: v.error, failingSince: v.failingSince,
    snapshot: snap === null ? null : {
      generatedAt: snap.generatedAt,
      counts: Object.fromEntries(Object.entries(snap.counts)),
      entries: snap.entries.map((e) => ({
        controls: e.controls, id: e.id, title: e.title, organizer: e.organizer, url: e.url, deadline: e.deadline, state: e.state, type: e.type,
        level: e.level, priority: e.priority, questions: [...e.questions], reasons: [...e.reasons], updatedAt: e.updatedAt, since: e.since,
        latestScore: e.latestScore === null ? null
          : { stage: e.latestScore.stage, total: e.latestScore.total, target: e.latestScore.target, verdict: e.latestScore.verdict },
      })),
      attention: snap.attention.map(({ id, code, next }) => ({ id, code, next })),
    },
  };
}

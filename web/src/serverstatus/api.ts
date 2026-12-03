// The server's view of the machine it runs on (internal/serverstatus), for the status owner only.
// Errors carry only fixed text.
import { BAD_SHAPE, JSON_HEADERS, readJson, request, ServerError } from '../lib/api.ts';
import { isNum, isNumOrNull, isRecord } from '../lib/guards.ts';
import type {
  ReasonMetric, ServerProcess, ServerSample, ServerStatus, StatusLevel, StatusLimit, StatusReason, StatusSection,
} from './model.ts';

export const STATUS_NOT_OWNER = '서버 상태는 상태 소유자 계정에만 보입니다.';
export const STATUS_NOT_COLLECTED = '서버가 방금 시작해 아직 상태를 읽지 않았습니다. 잠시 뒤 다시 봅니다.';

const LEVELS: readonly StatusLevel[] = ['ok', 'warn', 'problem'];
const METRICS: readonly ReasonMetric[] = ['cpu', 'memory', 'disk', 'temperature', 'unit', 'unit-run', 'unit-unknown', 'report'];
const SECTIONS: readonly StatusSection[] = ['uptime', 'cpu', 'load', 'memory', 'disks', 'network', 'temperatures', 'units'];

function isLimit(v: unknown): v is StatusLimit {
  return isRecord(v) && isNum(v.warn) && isNum(v.problem);
}

function isReason(v: unknown): v is StatusReason {
  return isRecord(v) && (v.level === 'warn' || v.level === 'problem') && METRICS.includes(v.metric as ReasonMetric) &&
    typeof v.name === 'string' && isNumOrNull(v.value) && isNumOrNull(v.limit);
}

function hasString(v: unknown, key: string): boolean {
  return isRecord(v) && typeof v[key] === 'string';
}

/** Checks the shape the widget and the page read; also guards the cached copy. */
export function isServerStatus(v: unknown): v is ServerStatus {
  if (!isRecord(v) || !isNum(v.at) || !LEVELS.includes(v.level as StatusLevel) || !Array.isArray(v.reasons) ||
    !v.reasons.every(isReason) || !isNumOrNull(v.uptimeSeconds)) return false;
  const { thresholds: t, cpu, memory } = v;
  if (!isRecord(t) || !isLimit(t.cpu) || !isLimit(t.memory) || !isLimit(t.disk) || !isLimit(t.temperature)) return false;
  if (!isRecord(cpu) || !isNumOrNull(cpu.percent) || !Array.isArray(cpu.cores) || !cpu.cores.every(isNum) ||
    !(cpu.load === null || (Array.isArray(cpu.load) && cpu.load.length === 3 && cpu.load.every(isNum)))) return false;
  if (memory !== null && !(isRecord(memory) && isNum(memory.total) && isNum(memory.used) && isNum(memory.percent) &&
    isNum(memory.swapTotal) && isNum(memory.swapUsed))) return false;
  return Array.isArray(v.disks) && v.disks.every((d) => hasString(d, 'mount') && isNum(d.total) && isNum(d.used) && isNum(d.percent)) &&
    Array.isArray(v.network) && v.network.every((n) => hasString(n, 'name') && isNumOrNull(n.rxRate) && isNumOrNull(n.txRate) &&
      isNum(n.rxTotal) && isNum(n.txTotal)) &&
    Array.isArray(v.temperatures) && v.temperatures.every((s) => hasString(s, 'name') && isNum(s.celsius)) &&
    Array.isArray(v.units) && v.units.every((u) => hasString(u, 'name') && (u.up === null || typeof u.up === 'boolean') &&
      typeof u.state === 'string' && typeof u.lastRunFailed === 'boolean' && isNumOrNull(u.changedAt)) &&
    Array.isArray(v.reporters) && v.reporters.every((r) => hasString(r, 'account') && typeof r.answered === 'boolean') &&
    Array.isArray(v.unavailable) && v.unavailable.every((s) => SECTIONS.includes(s as StatusSection));
}

function isSample(v: unknown): v is ServerSample {
  return isRecord(v) && isNum(v.at) && isNumOrNull(v.cpu) && isNumOrNull(v.memory) && isNumOrNull(v.disk);
}

function isProcess(v: unknown): v is ServerProcess {
  return isRecord(v) && typeof v.user === 'string' && typeof v.command === 'string' && isNum(v.memoryBytes);
}

const STATUS_ERRORS: Readonly<Record<number, string>> = { 403: STATUS_NOT_OWNER, 503: STATUS_NOT_COLLECTED };

async function getJson(path: string): Promise<unknown> {
  let response: Response;
  try {
    response = await request(path, { headers: JSON_HEADERS });
  } catch (error) {
    const message = error instanceof ServerError ? STATUS_ERRORS[error.status] : undefined;
    throw message === undefined ? error : new Error(message);
  }
  return readJson(response);
}

export async function getServerStatus(): Promise<ServerStatus> {
  const body = await getJson('/api/server-status');
  if (!isServerStatus(body)) throw new Error(BAD_SHAPE);
  return body;
}

/** The last 24 hours, a sample a minute, oldest first. */
export async function getServerHistory(): Promise<ServerSample[]> {
  const body = await getJson('/api/server-status/history');
  if (!Array.isArray(body) || !body.every(isSample)) throw new Error(BAD_SHAPE);
  return body.map(({ at, cpu, memory, disk }) => ({ at, cpu, memory, disk }));
}

/** The processes with the most memory, largest first. */
export async function getServerProcesses(): Promise<ServerProcess[]> {
  const body = await getJson('/api/server-status/processes');
  if (!Array.isArray(body) || !body.every(isProcess)) throw new Error(BAD_SHAPE);
  return body.map(({ user, command, memoryBytes }) => ({ user, command, memoryBytes }));
}

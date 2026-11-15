// Client of the local Orca eclass bridge (scripts/orca-eclass-bridge.mjs), which runs on the
// user's own PC and drives the eclass tab that is already logged in inside Orca. This module
// never sees a password or cookie: requests carry no credentials and only course ids move.
import { isRecord } from './guards.ts';

const BRIDGE_URL = 'http://127.0.0.1:18743';
/** One user operation, including reconnect retries; the bridge has a 45 s budget. */
const TIMEOUT_MS = 60_000;
const MAX_MESSAGE_LENGTH = 200;
/** Regular eclass course ids, e.g. A2026310982911001. */
const COURSE_ID = /^A\d+$/;

export const BRIDGE_START_COMMAND = 'node scripts/orca-eclass-bridge.mjs';

const UNAVAILABLE_MESSAGE = `Orca eclass 연결 서비스에 접속하지 못했습니다. 이 PC에서 \`${BRIDGE_START_COMMAND}\`를 실행하고 Orca를 켠 뒤 다시 시도하세요.`;
const TIMEOUT_MESSAGE = 'Orca 응답이 너무 오래 걸립니다. Orca가 실행 중이고 eclass 탭이 로그인되어 있는지 확인하세요.';
const INVALID_MESSAGE = 'Orca eclass 연결 서비스의 응답 형식이 올바르지 않습니다.';
const RECONNECT_MESSAGE =
  'Orca eclass 연결이 바뀌어 이 강의실을 찾을 수 없습니다. 시간표 편집(연필)의 "Orca eclass 연결"에서 다시 연결하세요.';

export interface EclassCourse {
  id: string;
  title: string;
  /** '{year}-{term}' as on the timetable, or null when the course card did not say. */
  semester: string | null;
}

/** Course name → eclass course id for one semester. */
export type CourseIds = Readonly<Record<string, string>>;

export type OrcaFailure = 'unavailable' | 'timeout' | 'invalid' | 'unknown-course' | 'rejected';

/** A failed bridge call. The message is safe to show: control characters stripped and bounded. */
export class OrcaEclassError extends Error {
  readonly failure: OrcaFailure;

  constructor(failure: OrcaFailure, message: string) {
    super(message);
    this.name = 'OrcaEclassError';
    this.failure = failure;
  }
}

function sanitize(text: string): string {
  // biome-ignore lint/suspicious/noControlCharactersInRegex: stripping them is the point
  return text.replace(/[\u0000-\u001f\u007f-\u009f]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, MAX_MESSAGE_LENGTH);
}

interface Operation {
  signal: AbortSignal;
  check: () => void;
}

async function withBudget<T>(run: (operation: Operation) => Promise<T>): Promise<T> {
  const controller = new AbortController();
  const deadline = performance.now() + TIMEOUT_MS;
  const timer = setTimeout(() => controller.abort(), TIMEOUT_MS);
  const operation = {
    signal: controller.signal,
    check() {
      if (performance.now() >= deadline) controller.abort();
      if (controller.signal.aborted) throw new OrcaEclassError('timeout', TIMEOUT_MESSAGE);
    },
  };
  try {
    return await run(operation);
  } finally {
    clearTimeout(timer);
  }
}

async function post(path: '/courses' | '/open', body: Record<string, string>, operation: Operation): Promise<unknown> {
  operation.check();
  let response: Response;
  try {
    response = await fetch(BRIDGE_URL + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      credentials: 'omit',
      cache: 'no-store',
      mode: 'cors',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      signal: operation.signal,
    });
  } catch (err) {
    operation.check();
    if (err instanceof DOMException && (err.name === 'TimeoutError' || err.name === 'AbortError')) {
      throw new OrcaEclassError('timeout', TIMEOUT_MESSAGE);
    }
    throw new OrcaEclassError('unavailable', UNAVAILABLE_MESSAGE);
  }
  operation.check();

  let payload: unknown = null;
  try {
    payload = await response.json();
  } catch (err) {
    operation.check();
    if (err instanceof DOMException && (err.name === 'TimeoutError' || err.name === 'AbortError')) {
      throw new OrcaEclassError('timeout', TIMEOUT_MESSAGE);
    }
    // Not JSON: judged by the status below.
  }
  operation.check();

  if (!response.ok) {
    if (response.status === 408 || response.status === 504) throw new OrcaEclassError('timeout', TIMEOUT_MESSAGE);
    const detail = isRecord(payload) && typeof payload.error === 'string' ? sanitize(payload.error) : '';
    const failure: OrcaFailure = path === '/open' && response.status === 404 ? 'unknown-course' : 'rejected';
    throw new OrcaEclassError(failure, detail !== '' ? detail : `Orca eclass 연결 서비스가 오류를 반환했습니다. (HTTP ${response.status})`);
  }
  return payload;
}

function parseCourses(payload: unknown): EclassCourse[] {
  if (!isRecord(payload) || !Array.isArray(payload.courses)) throw new OrcaEclassError('invalid', INVALID_MESSAGE);
  const seen = new Set<string>();
  const courses: EclassCourse[] = [];
  for (const item of payload.courses as unknown[]) {
    if (
      !isRecord(item) ||
      typeof item.id !== 'string' ||
      !COURSE_ID.test(item.id) ||
      typeof item.title !== 'string' ||
      (item.semester !== null && typeof item.semester !== 'string')
    ) {
      throw new OrcaEclassError('invalid', INVALID_MESSAGE);
    }
    const title = sanitize(item.title);
    if (title === '' || seen.has(item.id)) continue;
    seen.add(item.id);
    courses.push({ id: item.id, title, semester: item.semester });
  }
  return courses;
}

/** Courses on the eclass main page of the tab open in Orca. */
export async function listEclassCourses(): Promise<EclassCourse[]> {
  return withBudget(async (operation) => parseCourses(await post('/courses', {}, operation)));
}

async function open(id: string, operation: Operation): Promise<void> {
  const payload = await post('/open', { id }, operation);
  if (!isRecord(payload) || payload.ok !== true) throw new OrcaEclassError('invalid', INVALID_MESSAGE);
}

/**
 * Opens the course in the existing Orca eclass tab. A restarted bridge no longer knows the id;
 * then the list is fetched again and the open retried once, only if the same id is still listed.
 * Otherwise the user is told to reconnect; it never falls back to the generic eclass page.
 */
export async function openEclassCourse(id: string): Promise<void> {
  if (!COURSE_ID.test(id)) throw new OrcaEclassError('rejected', RECONNECT_MESSAGE);
  await withBudget(async (operation) => {
    try {
      await open(id, operation);
      return;
    } catch (err) {
      if (!(err instanceof OrcaEclassError) || err.failure !== 'unknown-course') throw err;
    }
    const courses = parseCourses(await post('/courses', {}, operation));
    if (!courses.some((course) => course.id === id)) throw new OrcaEclassError('unknown-course', RECONNECT_MESSAGE);
    await open(id, operation);
  });
}

// ---- mapping stored in WidgetInstance.config.eclassCourses: { [semester]: { [courseName]: id } } ----

export function isCourseId(value: unknown): value is string {
  return typeof value === 'string' && COURSE_ID.test(value);
}

/** The id for a course name, ignoring inherited properties such as "constructor". */
export function courseIdOf(ids: CourseIds | undefined, course: string): string | null {
  if (ids === undefined || !Object.hasOwn(ids, course)) return null;
  const id = ids[course];
  return isCourseId(id) ? id : null;
}

/** Valid links of one semester; anything malformed in the stored config is ignored. */
export function readCourseIds(config: Record<string, unknown>, semester: string | null): CourseIds {
  if (semester === null) return {};
  const all = config.eclassCourses;
  if (!isRecord(all) || !Object.hasOwn(all, semester)) return {};
  const forSemester = all[semester];
  if (!isRecord(forSemester)) return {};
  return Object.fromEntries(Object.entries(forSemester).filter((entry): entry is [string, string] => isCourseId(entry[1])));
}

/**
 * Config with this semester's links replaced; every other config key and the links of other
 * semesters stay as stored. No links left for the semester removes its entry.
 */
export function withCourseIds(
  config: Record<string, unknown>,
  semester: string,
  ids: CourseIds,
): Record<string, unknown> {
  const { eclassCourses, ...rest } = config;
  const others = new Map<string, unknown>();
  if (isRecord(eclassCourses)) {
    for (const [key, value] of Object.entries(eclassCourses)) if (key !== semester) others.set(key, value);
  }
  if (Object.keys(ids).length > 0) others.set(semester, { ...ids });
  return others.size === 0 ? rest : { ...rest, eclassCourses: Object.fromEntries(others) };
}

export function normalizeCourseName(name: string): string {
  return name.normalize('NFKC').replace(/\s+/g, ' ').trim().toLowerCase();
}

/**
 * Links for courses that have none yet: exact normalized name equality only, never fuzzy.
 * A link is made only when the name is unique on the timetable, exactly one course of the same
 * semester has it (courses without a semester never match), and that course is not linked yet.
 */
export function autoMatch(
  names: readonly string[],
  courses: readonly EclassCourse[],
  semester: string,
  current: CourseIds,
): [name: string, id: string][] {
  const nameCount = new Map<string, number>();
  for (const name of names) {
    const key = normalizeCourseName(name);
    nameCount.set(key, (nameCount.get(key) ?? 0) + 1);
  }
  const byTitle = new Map<string, EclassCourse[]>();
  for (const course of courses) {
    if (course.semester !== semester) continue;
    const key = normalizeCourseName(course.title);
    byTitle.set(key, [...(byTitle.get(key) ?? []), course]);
  }
  const taken = new Set(Object.values(current));
  const added: [string, string][] = [];
  for (const name of names) {
    if (courseIdOf(current, name) !== null) continue;
    const key = normalizeCourseName(name);
    if (nameCount.get(key) !== 1) continue;
    const candidates = byTitle.get(key);
    const only = candidates?.length === 1 ? candidates[0] : undefined;
    if (only === undefined || taken.has(only.id)) continue;
    taken.add(only.id);
    added.push([name, only.id]);
  }
  return added;
}

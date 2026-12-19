// eclass course links of the timetable: ids come from the course code and section saved with the
// timetable, or are entered by hand, and a course opens in a new tab of the user's own browser,
// which already holds the eclass login. This module never sees a password or cookie; only course
// ids are stored and sent.
import { isSemester } from '../lib/api.ts';
import { isRecord } from '../lib/guards.ts';
import type { Timetable, TimetableEntry, TimetableSettings } from '../lib/model.ts';

/** Regular eclass course ids, e.g. A2026310982911001. */
const COURSE_ID = /^A\d+$/;
/** The course id inside an eclass address, e.g. `...?KJKEY=A2026310982911001&...`. */
const KJKEY = /KJKEY=(A\d+)/;

// Observed in eclass (network log of a course click): a request to SELECT_URL stores the course
// in the login session and answers JSON with the room's returnURL; the page then navigates to
// ROOM_URL, which shows whichever course the session holds. The select request also works as a
// GET, which unlike a cross-site POST or iframe request carries the eclass login cookie in
// browsers that default to SameSite=Lax (verified in Orca's browser: a POST from this page left
// the previous course selected).
const SELECT_URL = 'https://eclass.seoultech.ac.kr/ilos/cls/st/co/eclass_room2.acl';
const ROOM_URL = 'https://eclass.seoultech.ac.kr/ilos/cls/st/submain/submain_form.acl';
/**
 * The select answer takes about 15 ms of server time (log); this leaves room for the network. A
 * page of another site cannot see when that request ended, and the room page ignores a KJKEY in
 * its own address, so the room can only be opened after a wait.
 */
const SELECT_WAIT_MS = 400;

/** Course name → eclass course id for one semester. */
export type CourseIds = Readonly<Record<string, string>>;

/** A course id from a bare id or any address/text carrying `KJKEY=<id>`; null otherwise. */
export function parseCourseId(input: string): string | null {
  const text = input.trim();
  if (COURSE_ID.test(text)) return text;
  return KJKEY.exec(text)?.[1] ?? null;
}

/**
 * The digit eclass puts after the year: confirmed 1학기 = 1, 여름학기 = 2, 2학기 = 3. 겨울학기 = 4
 * is assumed (the next number) and not confirmed against eclass.
 */
const TERM_DIGIT: Readonly<Record<string, string>> = { '1': '1', summer: '2', '2': '3', winter: '4' };

/**
 * The eclass course id of a course, `A` + year + term digit + 6-digit course code + 5-digit section
 * (e.g. 2026-2, 109004, 11002 → `A2026310900411002`; matches the 7 courses of 2026-2 checked against
 * eclass, and the 1학기/여름 digits were probed there). Null for a semester whose digit is not known
 * or for malformed code/section.
 */
export function buildCourseId(semester: string, subjectCode: string, section: string): string | null {
  const [year, term] = semester.split('-');
  const digit = TERM_DIGIT[term ?? ''];
  if (digit === undefined || !/^\d{4}$/.test(year ?? '')) return null;
  if (!/^\d{6}$/.test(subjectCode) || !/^\d{5}$/.test(section)) return null;
  return `A${year}${digit}${subjectCode}${section}`;
}

/**
 * Eclass ids derived from saved timetable entries, by course name. Entries without a well-formed
 * code are ignored (classes added by hand, entries saved before the codes existed); a name whose
 * entries give two different ids (two sections under one name) is left out.
 */
export function courseIdsFromEntries(semester: string, entries: readonly TimetableEntry[]): CourseIds {
  const ids = new Map<string, string | null>();
  for (const entry of entries) {
    const id = buildCourseId(semester, entry.subjectCode, entry.section);
    if (id === null || entry.course === '') continue;
    if (!ids.has(entry.course)) ids.set(entry.course, id);
    else if (ids.get(entry.course) !== id) ids.set(entry.course, null);
  }
  return Object.fromEntries([...ids].filter((pair): pair is [string, string] => pair[1] !== null));
}

export interface LinkedCourse {
  course: string;
  /** Professor of the course's first entry; '' when unknown. */
  professor: string;
  id: string;
}

/**
 * Courses of the shown semester that open an eclass room, in timetable order. A hand-entered link
 * overrides the automatic id (the timetable widget's precedence). A timetable cached for another
 * semester gives none.
 */
export function linkedCourses(settings: TimetableSettings | null, timetable: Timetable | null): LinkedCourse[] {
  const semester = settings?.semester ?? null;
  if (semester === null || timetable === null || timetable.semester !== semester) return [];
  const ids = { ...courseIdsFromEntries(semester, timetable.entries), ...readCourseIds(settings?.eclassCourses ?? {}, semester) };
  const professors = new Map<string, string>();
  for (const entry of timetable.entries) {
    if (entry.course !== '' && !professors.has(entry.course)) professors.set(entry.course, entry.professor);
  }
  const courses: LinkedCourse[] = [];
  for (const [course, professor] of professors) {
    const id = courseIdOf(ids, course);
    if (id !== null) courses.push({ course, professor, id });
  }
  return courses;
}

/** Stored links that differ from the automatic ids; equal ones are redundant and dropped. */
export function withoutAutomatic(manual: CourseIds, automatic: CourseIds): CourseIds {
  return Object.fromEntries(Object.entries(manual).filter(([name, id]) => courseIdOf(automatic, name) !== id));
}

/**
 * Opens the course room in a new tab of this browser: the tab (opened synchronously so it is not
 * blocked as a popup) first loads the select request, then is sent on to the room. A page of
 * another site cannot see when the first load ends, so it waits SELECT_WAIT_MS. Needs the eclass
 * login in this browser. Invalid ids are ignored.
 */
export function openEclassCourse(id: string): void {
  if (!isCourseId(id)) return;
  const select = new URL(SELECT_URL);
  select.searchParams.set('KJKEY', id);
  select.searchParams.set('returnData', 'json');
  select.searchParams.set('returnURI', new URL(ROOM_URL).pathname);
  select.searchParams.set('encoding', 'utf-8');
  // Opened blank and navigated afterwards: some browsers (Orca's) drop the handle of a window
  // opened with a cross-site address, and then it could not be sent on to the room.
  const tab = window.open('about:blank', '_blank');
  if (tab === null) return;
  tab.location.href = select.href;
  window.setTimeout(() => {
    if (!tab.closed) tab.location.href = ROOM_URL;
  }, SELECT_WAIT_MS);
}

// ---- account settings: { [semester]: { [courseName]: id } } ----

export function isCourseId(value: unknown): value is string {
  return typeof value === 'string' && COURSE_ID.test(value);
}

/** The id for a course name, ignoring inherited properties such as "constructor". */
export function courseIdOf(ids: CourseIds | undefined, course: string): string | null {
  if (ids === undefined || !Object.hasOwn(ids, course)) return null;
  const id = ids[course];
  return isCourseId(id) ? id : null;
}

/** Valid links of one semester; inherited keys and malformed stored ids are ignored. */
export function readCourseIds(courses: TimetableSettings['eclassCourses'], semester: string | null): CourseIds {
  if (semester === null || !Object.hasOwn(courses, semester)) return {};
  const forSemester = courses[semester];
  if (!isRecord(forSemester)) return {};
  return Object.fromEntries(Object.entries(forSemester).filter(([name, id]) => name !== '' && isCourseId(id)));
}

/** Replaces one semester's links; an empty mapping removes only that semester. */
export function withCourseIds(
  courses: TimetableSettings['eclassCourses'],
  semester: string,
  ids: CourseIds,
): TimetableSettings['eclassCourses'] {
  const next = { ...courses };
  if (Object.keys(ids).length === 0) delete next[semester];
  else next[semester] = { ...ids };
  return next;
}

/** A fetched, non-empty account document wins over any legacy device settings. */
export function adoptDeviceTimetableConfig(
  settings: TimetableSettings | null,
  config: Record<string, unknown>,
): { upload: TimetableSettings | null; strip: boolean } {
  if (settings === null || (!Object.hasOwn(config, 'semester') && !Object.hasOwn(config, 'eclassCourses'))) {
    return { upload: null, strip: false };
  }
  if (settings.semester !== null || Object.keys(settings.eclassCourses).length > 0) {
    return { upload: null, strip: true };
  }
  const semester = typeof config.semester === 'string' && isSemester(config.semester) ? config.semester : null;
  const eclassCourses: TimetableSettings['eclassCourses'] = {};
  if (isRecord(config.eclassCourses)) {
    for (const [term, courses] of Object.entries(config.eclassCourses)) {
      if (!isSemester(term) || !isRecord(courses)) continue;
      const ids = Object.fromEntries(Object.entries(courses)
        .filter((entry): entry is [string, string] => entry[0] !== '' && isCourseId(entry[1])));
      if (Object.keys(ids).length > 0) eclassCourses[term] = ids;
    }
  }
  return {
    upload: semester !== null || Object.keys(eclassCourses).length > 0 ? { semester, eclassCourses } : null,
    strip: true,
  };
}

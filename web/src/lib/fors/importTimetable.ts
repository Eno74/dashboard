// Parses the rendered FOR-S enrollment confirmation saved with Ctrl+S.
// A tokenizer reads only semester controls and jqGrid cells; no DOM, script
// execution, resource loading, or original-file storage is involved.
import { buildCourseId } from '../eclassCourses.ts';
import type { Timetable, TimetableEntry, Weekday } from '../model.ts';

/** Bound untrusted input before tokenization. */
export const MAX_TIMETABLE_HTML_LENGTH = 2 * 1024 * 1024;
export const MAX_TIMETABLE_COURSES = 100;
export const MAX_TIMETABLE_ENTRIES = 400;

const GRID_ID = 'grd_Document01';
const CELL_PREFIX = `${GRID_ID}_`;

const DAY_COLUMNS: readonly (readonly [string, Weekday])[] = [
  ['MON', 1],
  ['TUE', 2],
  ['WED', 3],
  ['THU', 4],
  ['FRI', 5],
  ['SAT', 6],
];

const TERM_BY_OPTION: Record<string, string> = { '1': '1', '2': '2', '3': 'summer', '4': 'winter' };
const TERM_BY_TITLE: Record<string, string> = { '1학기': '1', '2학기': '2', 여름학기: 'summer', 겨울학기: 'winter' };

// From 2021-2 the page uses one 0–14 period scale, including evening classes.
// Earlier semesters use the legacy daytime scale; night periods are ambiguous.
const PERIOD_START = Array.from({ length: 15 }, (_, period) => `${String(period + 8).padStart(2, '0')}:00`);
const PERIOD_END = Array.from({ length: 15 }, (_, period) => `${String(period + 8).padStart(2, '0')}:50`);

export class TimetableImportError extends Error {
  override name = 'TimetableImportError';
}

function fail(message: string): never {
  throw new TimetableImportError(message);
}

// Minimal HTML tokenizer.

type Token =
  | { kind: 'open'; tag: string; attrs: Map<string, string> }
  | { kind: 'close'; tag: string }
  | { kind: 'text'; text: string };

const RAW_TEXT_TAGS = new Set(['script', 'style', 'textarea', 'title']);
const ATTR_RE = /\s*([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/y;
const NAMED_ENTITIES: Record<string, string> = { nbsp: '\u00a0', amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" };

function decodeEntities(text: string): string {
  return text.replace(/&(?:#(\d{1,7})|#[xX]([0-9a-fA-F]{1,6})|(\w+));/g, (whole, dec, hex, name) => {
    if (name !== undefined) return NAMED_ENTITIES[name.toLowerCase()] ?? whole;
    const code = dec !== undefined ? Number.parseInt(dec, 10) : Number.parseInt(hex, 16);
    return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : whole;
  });
}

function isLetter(ch: string | undefined): boolean {
  return ch !== undefined && /[A-Za-z]/.test(ch);
}

function tokenize(html: string): Token[] {
  const tokens: Token[] = [];
  let i = 0;
  while (i < html.length) {
    const lt = html.indexOf('<', i);
    if (lt === -1) {
      tokens.push({ kind: 'text', text: html.slice(i) });
      break;
    }
    if (lt > i) tokens.push({ kind: 'text', text: html.slice(i, lt) });
    const next = html[lt + 1];

    if (html.startsWith('<!--', lt)) {
      const end = html.indexOf('-->', lt + 4);
      i = end === -1 ? html.length : end + 3;
    } else if (next === '!' || next === '?') {
      const end = html.indexOf('>', lt);
      i = end === -1 ? html.length : end + 1;
    } else if (next === '/' && isLetter(html[lt + 2])) {
      const end = html.indexOf('>', lt);
      const stop = end === -1 ? html.length : end;
      const tag = /^[^\s/>]+/.exec(html.slice(lt + 2, stop))?.[0] ?? '';
      tokens.push({ kind: 'close', tag: tag.toLowerCase() });
      i = end === -1 ? html.length : end + 1;
    } else if (isLetter(next)) {
      const nameMatch = /^[^\s/>]+/.exec(html.slice(lt + 1, lt + 64)) ?? [''];
      const tag = nameMatch[0].toLowerCase();
      let pos = lt + 1 + nameMatch[0].length;
      const attrs = new Map<string, string>();
      while (pos < html.length) {
        while (pos < html.length && (/\s/.test(html[pos] ?? '') || html[pos] === '/')) pos++;
        if (html[pos] === '>') {
          pos++;
          break;
        }
        ATTR_RE.lastIndex = pos;
        const m = ATTR_RE.exec(html);
        if (!m || m[0].length === 0) {
          pos++;
          continue;
        }
        const name = (m[1] ?? '').toLowerCase();
        if (!attrs.has(name)) attrs.set(name, decodeEntities(m[2] ?? m[3] ?? m[4] ?? ''));
        pos = ATTR_RE.lastIndex;
      }
      tokens.push({ kind: 'open', tag, attrs });
      i = pos;
      if (RAW_TEXT_TAGS.has(tag)) {
        // Skip raw content through its closing tag.
        const closeRe = new RegExp(`</${tag}\\s*>`, 'ig');
        closeRe.lastIndex = i;
        const close = closeRe.exec(html);
        i = close ? close.index : html.length;
      }
    } else {
      tokens.push({ kind: 'text', text: '<' });
      i = lt + 1;
    }
  }
  return tokens;
}

function normalizeText(raw: string): string {
  return decodeEntities(raw).replace(/[\s\u00a0]+/g, ' ').trim();
}

// Enrollment confirmation structure.

interface Row {
  cells: Map<string, string>;
}

interface Extracted {
  formYear: string | undefined;
  formTerm: string | undefined;
  title: string | undefined;
  rows: Row[];
}

function extract(tokens: Token[]): Extracted {
  let formYear: string | undefined;
  let formTerm: string | undefined;
  let title: string | undefined;
  const rows: Row[] = [];

  let inTermSelect = false;
  let titleSpanDepth = 0;
  let titleText = '';
  let gridSeen = false;
  let tableDepth = 0; // Zero means outside the enrollment grid.
  let row: Row | undefined;
  let cellName: string | undefined;
  let cellText = '';

  const endCell = () => {
    if (row && cellName !== undefined) {
      if (row.cells.has(cellName)) fail(`확인서의 한 행에 '${cellName}' 열이 두 번 있습니다. 저장한 파일이 맞는지 확인하세요.`);
      row.cells.set(cellName, normalizeText(cellText));
    }
    cellName = undefined;
    cellText = '';
  };
  const endRow = () => {
    endCell();
    if (row) rows.push(row);
    row = undefined;
  };

  for (const t of tokens) {
    if (t.kind === 'text') {
      if (titleSpanDepth > 0) titleText += t.text;
      if (tableDepth > 0 && cellName !== undefined) cellText += t.text;
      continue;
    }

    if (t.kind === 'open') {
      const id = t.attrs.get('id');
      if (t.tag === 'input' && id === 'edt_Shyr') {
        if (formYear !== undefined) fail("년도 입력(edt_Shyr)이 두 개 이상이라 학기를 정할 수 없습니다.");
        formYear = normalizeText(t.attrs.get('value') ?? '');
      } else if (t.tag === 'select' && id === 'cbo_Smst') {
        inTermSelect = true;
      } else if (t.tag === 'option' && inTermSelect && t.attrs.has('selected')) {
        if (formTerm !== undefined) fail('학기 선택(cbo_Smst)에 선택된 항목이 두 개 이상입니다.');
        formTerm = normalizeText(t.attrs.get('value') ?? '');
      } else if (t.tag === 'span' && id === 'sta_title01') {
        titleSpanDepth = 1;
        titleText = '';
      } else if (t.tag === 'span' && titleSpanDepth > 0) {
        titleSpanDepth++;
      }

      if (t.tag === 'table') {
        if (tableDepth > 0) tableDepth++;
        else if (id === GRID_ID) {
          if (gridSeen) fail(`수강신청 확인 격자(${GRID_ID})가 두 개 이상이라 어느 것인지 알 수 없습니다.`);
          gridSeen = true;
          tableDepth = 1;
        }
      } else if (tableDepth > 0 && t.tag === 'tr') {
        endRow();
        if ((t.attrs.get('class') ?? '').split(/\s+/).includes('jqgrow')) row = { cells: new Map() };
      } else if (tableDepth > 0 && t.tag === 'td') {
        endCell();
        const described = t.attrs.get('aria-describedby');
        if (row && described?.startsWith(CELL_PREFIX)) cellName = described.slice(CELL_PREFIX.length);
      }
      continue;
    }

    // close
    if (t.tag === 'select') inTermSelect = false;
    else if (t.tag === 'span' && titleSpanDepth > 0) {
      titleSpanDepth--;
      if (titleSpanDepth === 0) title = normalizeText(titleText);
    }
    if (tableDepth > 0) {
      if (t.tag === 'td') endCell();
      else if (t.tag === 'tr') endRow();
      else if (t.tag === 'table') {
        tableDepth--;
        if (tableDepth === 0) endRow();
      }
    }
  }
  endRow();

  if (!gridSeen) {
    fail(`수강신청 확인 격자(${GRID_ID})를 찾지 못했습니다. 수강신청확인서 화면을 Ctrl+S로 저장한 HTML인지 확인하세요.`);
  }
  return { formYear, formTerm, title, rows };
}

function resolveSemester({ formYear, formTerm, title }: Extracted): string {
  let year = formYear && /^\d{4}$/.test(formYear) ? formYear : undefined;
  let term = formTerm ? TERM_BY_OPTION[formTerm] : undefined;

  const titleMatch = title ? /(\d{4})\s*\/\s*(1학기|2학기|여름학기|겨울학기)/.exec(title) : null;
  const titleYear = titleMatch?.[1];
  const titleTerm = titleMatch?.[2] ? TERM_BY_TITLE[titleMatch[2]] : undefined;

  if (year && titleYear && year !== titleYear) {
    fail(`년도가 일치하지 않습니다(입력란 ${year}, 제목 ${titleYear}). 화면을 다시 조회해 저장하세요.`);
  }
  if (term && titleTerm && term !== titleTerm) {
    fail('학기가 일치하지 않습니다(선택 항목과 제목이 다름). 화면을 다시 조회해 저장하세요.');
  }
  year ??= titleYear;
  term ??= titleTerm;
  if (!year || !term) fail('확인서에서 년도와 학기를 찾지 못했습니다.');
  return `${year}-${term}`;
}

// Period-to-clock conversion.

function parsePeriods(course: string, dayLabel: string, maxPeriod: number, text: string): number[] {
  const periods: number[] = [];
  for (const part of text.split(',')) {
    const m = /^(\d{1,2})\s*교시$/.exec(part.trim());
    if (!m) fail(`'${course}'의 ${dayLabel}요일 시간 '${text}'을(를) 해석할 수 없습니다. (지원 형식: '2교시,3교시')`);
    const period = Number.parseInt(m[1] ?? '', 10);
    if (period > maxPeriod) {
      fail(`'${course}'의 ${dayLabel}요일 ${period}교시는 지원하는 교시표에 없습니다.`);
    }
    if (periods.includes(period)) fail(`'${course}'의 ${dayLabel}요일 시간 '${text}'에 같은 교시가 두 번 있습니다.`);
    periods.push(period);
  }
  return periods.sort((a, b) => a - b);
}

function required(row: Row, column: string, course?: string): string {
  const value = row.cells.get(column);
  if (value === undefined) {
    fail(`확인서에 '${column}' 열이 없습니다${course ? ` (과목 '${course}')` : ''}. 지원하지 않는 화면이거나 일부만 저장되었습니다.`);
  }
  return value;
}

const DAY_LABEL: Record<string, string> = { MON: '월', TUE: '화', WED: '수', THU: '목', FRI: '금', SAT: '토' };

/**
 * Parses a saved confirmation, rejecting missing or unrecognized schedule data.
 * Consecutive periods merge; separate days and nonadjacent periods stay separate.
 * Room labels are preserved; results are sorted by weekday and start time.
 */
export function parseTimetableHtml(html: string): Timetable {
  if (typeof html !== 'string' || html.trim() === '') fail('HTML이 비어 있습니다.');
  if (html.length > MAX_TIMETABLE_HTML_LENGTH) {
    fail('파일이 너무 큽니다. 수강신청확인서 화면 하나를 저장한 HTML만 가져올 수 있습니다.');
  }

  const extracted = extract(tokenize(html));
  const semester = resolveSemester(extracted);
  const modernPeriods = semester > '2021-1';
  const { rows } = extracted;

  if (rows.length === 0) fail('수강신청 내역이 없습니다. 조회 결과가 표시된 상태에서 저장했는지 확인하세요.');
  if (rows.length > MAX_TIMETABLE_COURSES) fail(`과목이 ${MAX_TIMETABLE_COURSES}개를 넘어 가져올 수 없습니다.`);

  const entries: TimetableEntry[] = [];
  for (const row of rows) {
    const course = required(row, 'SUBJ_KNM');
    if (course === '') fail('과목명이 비어 있는 행이 있습니다.');
    const professor = required(row, 'PROF', course);
    const room = required(row, 'BLDG_KNM', course);

    let scheduled = false;
    for (const [column, day] of DAY_COLUMNS) {
      const text = required(row, column, course);
      if (text === '') continue;
      scheduled = true;
      const periods = parsePeriods(course, DAY_LABEL[column] ?? column, modernPeriods ? 14 : day === 6 ? 4 : 9, text);
      let first = periods[0] as number;
      let prev = first;
      for (const period of [...periods.slice(1), Number.POSITIVE_INFINITY]) {
        if (period === prev + 1) {
          prev = period;
          continue;
        }
        entries.push({
          course,
          day,
          start: PERIOD_START[first] as string,
          end: PERIOD_END[prev] as string,
          room,
          professor,
        });
        first = period;
        prev = period;
      }
    }
    if (!scheduled) fail(`'${course}'은(는) 요일·교시가 정해져 있지 않아 시간표에 넣을 수 없습니다.`);
  }

  if (entries.length > MAX_TIMETABLE_ENTRIES) fail(`시간표 항목이 ${MAX_TIMETABLE_ENTRIES}개를 넘어 가져올 수 없습니다.`);
  entries.sort((a, b) => a.day - b.day || a.start.localeCompare(b.start) || a.course.localeCompare(b.course));
  return { semester, entries };
}

/**
 * The eclass course id (KJKEY) of each course in a saved confirmation, by course name, built from
 * its 과목코드 (SUBJ_CD) and 강좌번호 (LECT_NUMB). A course without the two columns, with a name that
 * appears twice (two sections), or in a semester whose eclass digit is unknown is left out; the user
 * links those by hand. Call after parseTimetableHtml accepted the same HTML.
 */
export function parseEclassCourseIds(html: string): Record<string, string> {
  const extracted = extract(tokenize(html));
  const semester = resolveSemester(extracted);
  const counts = new Map<string, number>();
  for (const row of extracted.rows) {
    const name = row.cells.get('SUBJ_KNM') ?? '';
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  const ids: Record<string, string> = {};
  for (const row of extracted.rows) {
    const name = row.cells.get('SUBJ_KNM') ?? '';
    if (name === '' || counts.get(name) !== 1) continue;
    const id = buildCourseId(semester, row.cells.get('SUBJ_CD') ?? '', row.cells.get('LECT_NUMB') ?? '');
    if (id !== null) ids[name] = id;
  }
  return ids;
}

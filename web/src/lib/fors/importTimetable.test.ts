import { describe, expect, it } from 'vitest';
import {
  MAX_TIMETABLE_COURSES,
  MAX_TIMETABLE_HTML_LENGTH,
  parseEclassCourseIds,
  parseTimetableHtml,
} from './importTimetable.ts';

// 실제 저장본의 마크업 구조를 따르되 과목·교수·강의실은 모두 가짜 값이다.

interface Course {
  name?: string;
  prof?: string;
  room?: string;
  mon?: string;
  tue?: string;
  wed?: string;
  thu?: string;
  fri?: string;
  sat?: string;
  omit?: string[];
  /** 강좌번호; the LECT_NUMB column is left out when unset. */
  section?: string;
}

function cell(column: string, text: string, hidden = false): string {
  const style = hidden ? 'display:none;' : 'text-align:center;';
  return `<td role="gridcell" style="${style}" title="${text}" aria-describedby="grd_Document01_${column}">${text}</td>`;
}

function row(index: number, c: Course): string {
  const columns: [string, string][] = [
    ['SUBJ_CD', `10000${index}`],
    ...(c.section === undefined ? [] : [['LECT_NUMB', c.section] as [string, string]]),
    ['SUBJ_KNM', c.name ?? `가상과목${index}`],
    ['SUBJ_ENM', 'Fake Course'],
    ['PROF', c.prof ?? '홍길동'],
    ['PROF_ENM', 'Hong'],
    ['MON', c.mon ?? '&nbsp;'],
    ['TUE', c.tue ?? '&nbsp;'],
    ['WED', c.wed ?? '&nbsp;'],
    ['THU', c.thu ?? '&nbsp;'],
    ['FRI', c.fri ?? '&nbsp;'],
    ['SAT', c.sat ?? '&nbsp;'],
    ['BLDG_KNM', c.room ?? '가상관(101)'],
  ];
  const cells = columns
    .filter(([name]) => !c.omit?.includes(name))
    .map(([name, text]) => cell(name, text, name.endsWith('_ENM')))
    .join('');
  return `<tr role="row" id="${index}" tabindex="-1" class="ui-widget-content jqgrow ui-row-ltr">${cells}</tr>`;
}

interface Page {
  year?: string | null;
  term?: string | null;
  title?: string | null;
  extra?: string;
}

function page(
  courses: Course[],
  { year = '2026', term = '2', title = '2026/2학기 수강신청 확인 LIST', extra = '' }: Page = {},
): string {
  const options = ['1', '2', '3', '4']
    .map((v) => `<option value="${v}"${v === term ? ' selected="selected"' : ''}>${v}</option>`)
    .join('');
  return `<!DOCTYPE html><html><head><title>수강신청확인서</title>
<script>var s = '<table id="grd_Document01"><tr class="jqgrow"><td aria-describedby="grd_Document01_SUBJ_KNM">스크립트 안의 가짜</td></tr>';</script>
</head><body>
${year === null ? '' : `<input type="text" id="edt_Shyr" value="${year}">`}
${term === null ? '' : `<select name="cbo_Smst" id="cbo_Smst">${options}</select>`}
${title === null ? '' : `<h3><span id="sta_title01">${title}</span></h3>`}
<!-- <tr class="jqgrow"><td aria-describedby="grd_Document01_SUBJ_KNM">주석</td></tr> -->
${extra}
<table id="grd_Document01" role="presentation" class="ui-jqgrid-btable"><tbody>
<tr class="jqgfirstrow" role="row"><td role="gridcell" style="width:25px"></td></tr>
${courses.map((c, i) => row(i + 1, c)).join('\n')}
</tbody></table></body></html>`;
}

describe('parseTimetableHtml', () => {
  it('reads semester, merges consecutive periods and maps them to times', () => {
    const html = page([
      { name: '가상수학', prof: '김가상', room: '가상관(219)', tue: '3교시,4교시', thu: '3교시,4교시' },
      { name: '가상영어', mon: '3교시', thu: '1교시,2교시', room: '국제관(415)' },
      { name: '가상프로그래밍', mon: '6교시,7교시,8교시,9교시' },
    ]);
    expect(parseTimetableHtml(html)).toEqual({
      semester: '2026-2',
      entries: [
        { course: '가상영어', day: 1, start: '11:00', end: '11:50', room: '국제관(415)', professor: '홍길동' },
        { course: '가상프로그래밍', day: 1, start: '14:00', end: '17:50', room: '가상관(101)', professor: '홍길동' },
        { course: '가상수학', day: 2, start: '11:00', end: '12:50', room: '가상관(219)', professor: '김가상' },
        { course: '가상영어', day: 4, start: '09:00', end: '10:50', room: '국제관(415)', professor: '홍길동' },
        { course: '가상수학', day: 4, start: '11:00', end: '12:50', room: '가상관(219)', professor: '김가상' },
      ],
    });
  });

  it('splits non-adjacent periods, sorts unordered ones and supports 0교시 and Saturday', () => {
    const { entries } = parseTimetableHtml(page([{ wed: '9교시, 0교시,1교시', sat: '4교시' }]));
    expect(entries.map((e) => [e.day, e.start, e.end])).toEqual([
      [3, '08:00', '09:50'],
      [3, '17:00', '17:50'],
      [6, '12:00', '12:50'],
    ]);
  });

  it.each([
    ['1', '2026-1'],
    ['2', '2026-2'],
    ['3', '2026-summer'],
    ['4', '2026-winter'],
  ])('maps select value %s to %s', (term, semester) => {
    const title = `2026/${{ '1': '1학기', '2': '2학기', '3': '여름학기', '4': '겨울학기' }[term]} 수강신청 확인 LIST`;
    expect(parseTimetableHtml(page([{ mon: '1교시' }], { term, title })).semester).toBe(semester);
  });

  it('falls back to the title when the form controls are missing', () => {
    const html = page([{ mon: '1교시' }], { year: null, term: null, title: '2025/1학기 수강신청 확인 LIST' });
    expect(parseTimetableHtml(html).semester).toBe('2025-1');
  });

  it('rejects conflicting or missing semester information', () => {
    expect(() => parseTimetableHtml(page([{ mon: '1교시' }], { title: '2026/1학기 수강신청 확인 LIST' }))).toThrow(
      '학기가 일치하지',
    );
    expect(() => parseTimetableHtml(page([{ mon: '1교시' }], { title: '2025/2학기 수강신청 확인 LIST' }))).toThrow(
      '년도가 일치하지',
    );
    expect(() => parseTimetableHtml(page([{ mon: '1교시' }], { year: null, term: null, title: null }))).toThrow(
      '년도와 학기',
    );
  });

  it('decodes entities and ignores hidden English columns, scripts and comments', () => {
    const { entries } = parseTimetableHtml(
      page([{ name: 'A &amp; B &#40;가&#x29;', prof: '&nbsp;', room: '&nbsp;', mon: '1교시' }]),
    );
    expect(entries).toEqual([{ course: 'A & B (가)', day: 1, start: '09:00', end: '09:50', room: '', professor: '' }]);
  });

  it('rejects unscheduled courses, naming the course', () => {
    expect(() => parseTimetableHtml(page([{ name: '가상시간미정' }]))).toThrow("'가상시간미정'");
  });

  it.each([
    ['2교시 3교시', '해석할 수 없습니다'],
    ['월 2교시', '해석할 수 없습니다'],
    ['2~3교시', '해석할 수 없습니다'],
    ['2교시,2교시', '두 번'],
    ['15교시', '지원하는 교시표에 없습니다'],
  ])('rejects unrecognized time %j', (tue, message) => {
    expect(() => parseTimetableHtml(page([{ tue }]))).toThrow(message);
  });

  it('supports evening and Saturday periods on the unified modern scale', () => {
    const { entries } = parseTimetableHtml(page([{ thu: '10교시,11교시', sat: '14교시' }]));
    expect(entries.map((entry) => [entry.day, entry.start, entry.end])).toEqual([
      [4, '18:00', '19:50'],
      [6, '22:00', '22:50'],
    ]);
  });

  it('rejects a grid that lacks required columns', () => {
    expect(() => parseTimetableHtml(page([{ mon: '1교시', omit: ['THU'] }]))).toThrow("'THU' 열이 없습니다");
    expect(() => parseTimetableHtml(page([{ mon: '1교시', omit: ['BLDG_KNM'] }]))).toThrow("'BLDG_KNM' 열이 없습니다");
  });

  it('rejects missing grid, empty grid, duplicate grid and wrong input', () => {
    expect(() => parseTimetableHtml('<html><body><p>hello</p></body></html>')).toThrow('격자');
    expect(() => parseTimetableHtml(page([]))).toThrow('수강신청 내역이 없습니다');
    expect(() =>
      parseTimetableHtml(page([{ mon: '1교시' }], { extra: '<table id="grd_Document01"></table>' })),
    ).toThrow('두 개 이상');
    expect(() => parseTimetableHtml('  ')).toThrow('비어 있습니다');
  });

  it('enforces input and course limits', () => {
    expect(() => parseTimetableHtml(`${' '.repeat(MAX_TIMETABLE_HTML_LENGTH)}x`)).toThrow('너무 큽니다');
    const many = Array.from({ length: MAX_TIMETABLE_COURSES + 1 }, () => ({ mon: '1교시' }));
    expect(() => parseTimetableHtml(page(many))).toThrow('넘어');
  });
});

describe('parseEclassCourseIds', () => {
  it('builds the eclass course id from 과목코드 and 강좌번호 for the confirmation semester', () => {
    const html = page([
      { name: '가', mon: '1교시', section: '11002' },
      { name: '나', tue: '1교시', section: '31008' },
    ]);
    expect(parseEclassCourseIds(html)).toEqual({ 가: 'A2026310000111002', 나: 'A2026310000231008' });
  });

  it('uses the digit of each term and leaves out semesters whose digit is unknown', () => {
    const course = [{ name: '가', mon: '1교시', section: '11002' }];
    expect(parseEclassCourseIds(page(course, { term: '1', title: '2026/1학기 수강신청 확인 LIST' }))).toEqual({
      가: 'A2026110000111002',
    });
    expect(parseEclassCourseIds(page(course, { term: '3', title: '2026/여름학기 수강신청 확인 LIST' }))).toEqual({
      가: 'A2026210000111002',
    });
    expect(parseEclassCourseIds(page(course, { term: '4', title: '2026/겨울학기 수강신청 확인 LIST' }))).toEqual({});
  });

  it('skips courses without a section and course names that appear twice', () => {
    const html = page([
      { name: '가', mon: '1교시' },
      { name: '나', tue: '1교시', section: '11001' },
      { name: '나', wed: '1교시', section: '11002' },
      { name: '다', thu: '1교시', section: '11003' },
    ]);
    expect(parseEclassCourseIds(html)).toEqual({ 다: 'A2026310000411003' });
  });
});

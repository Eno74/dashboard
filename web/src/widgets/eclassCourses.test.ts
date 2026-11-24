import { describe, expect, it } from 'vitest';
import {
  adoptDeviceTimetableConfig,
  buildCourseId,
  courseIdOf,
  courseIdsFromEntries,
  parseCourseId,
  readCourseIds,
  withCourseIds,
  withoutAutomatic,
} from './eclassCourses.ts';
import type { TimetableEntry } from '../lib/model.ts';

const calculusId = 'A2026312345600001';

describe('semester-scoped course links', () => {
  it('updates one semester without losing other semesters', () => {
    const previous = { '2026-1': { Old: 'A2026112345600001' } };
    const next = withCourseIds(previous, '2026-2', { Calculus: calculusId });
    expect(readCourseIds(next, '2026-1')).toEqual({ Old: 'A2026112345600001' });
    expect(readCourseIds(next, '2026-2')).toEqual({ Calculus: calculusId });
    expect(withCourseIds(next, '2026-2', {})).toEqual(previous);
  });

  it('ignores malformed stored ids and inherited course names', () => {
    expect(readCourseIds({ '2026-2': { Good: calculusId, Bad: 'javascript:alert(1)' } }, '2026-2'))
      .toEqual({ Good: calculusId });
    expect(courseIdOf({}, 'constructor')).toBeNull();
    expect(courseIdOf(Object.create({ Calculus: calculusId }), 'Calculus')).toBeNull();
  });
});

describe('adoptDeviceTimetableConfig', () => {
  const empty = { semester: null, eclassCourses: {} };
  const legacy = { semester: '2026-2', eclassCourses: { '2026-2': { Calculus: calculusId } }, custom: true };

  it('waits for fetched settings and ignores already migrated config', () => {
    expect(adoptDeviceTimetableConfig(null, legacy)).toEqual({ upload: null, strip: false });
    expect(adoptDeviceTimetableConfig(empty, { custom: true })).toEqual({ upload: null, strip: false });
  });

  it('uploads valid legacy selection and links only to an empty account', () => {
    expect(adoptDeviceTimetableConfig(empty, legacy)).toEqual({
      upload: { semester: legacy.semester, eclassCourses: legacy.eclassCourses }, strip: true,
    });
    expect(adoptDeviceTimetableConfig(empty, { semester: '2026-1' })).toEqual({
      upload: { semester: '2026-1', eclassCourses: {} }, strip: true,
    });
  });

  it('lets either existing account selection or links win', () => {
    expect(adoptDeviceTimetableConfig({ semester: '2027-1', eclassCourses: {} }, legacy))
      .toEqual({ upload: null, strip: true });
    expect(adoptDeviceTimetableConfig({ semester: null, eclassCourses: legacy.eclassCourses }, legacy))
      .toEqual({ upload: null, strip: true });
  });

  it('filters malformed legacy data but preserves valid links without a selection', () => {
    expect(adoptDeviceTimetableConfig(empty, {
      semester: 'bad',
      eclassCourses: { 'bad': { Calculus: calculusId }, '2026-2': { Calculus: calculusId, Bad: 'B1', '': 'A1' } },
    })).toEqual({
      upload: { semester: null, eclassCourses: { '2026-2': { Calculus: calculusId } } }, strip: true,
    });
    expect(adoptDeviceTimetableConfig(empty, { semester: 3, eclassCourses: null }))
      .toEqual({ upload: null, strip: true });
  });
});

describe('parseCourseId', () => {
  it('accepts a bare course id', () => {
    expect(parseCourseId(calculusId)).toBe(calculusId);
  });

  it('takes the KJKEY value from an eclass address with other parameters', () => {
    expect(
      parseCourseId(
        `https://eclass.seoultech.ac.kr/ilos/st/course/submain_form.acl?menu=1&KJKEY=${calculusId}&returnURI=%2Filos`,
      ),
    ).toBe(calculusId);
  });

  it('rejects text without a course id', () => {
    expect(parseCourseId('')).toBeNull();
    expect(parseCourseId('Calculus')).toBeNull();
    expect(parseCourseId('https://eclass.seoultech.ac.kr/ilos/main/main_form.acl')).toBeNull();
    expect(parseCourseId('KJKEY=B123')).toBeNull();
  });

  it('trims surrounding whitespace', () => {
    expect(parseCourseId(`  ${calculusId}\n`)).toBe(calculusId);
  });
});

describe('buildCourseId', () => {
  it('joins year, term digit, course code and section', () => {
    expect(buildCourseId('2026-2', '109004', '11002')).toBe('A2026310900411002');
    expect(buildCourseId('2026-1', '100165', '11012')).toBe('A2026110016511012');
    expect(buildCourseId('2026-summer', '100166', '11002')).toBe('A2026210016611002');
  });

  it('assumes 4 for the winter term', () => {
    expect(buildCourseId('2026-winter', '100166', '11002')).toBe('A2026410016611002');
  });

  it('refuses an unknown term or malformed code and section', () => {
    expect(buildCourseId('2026-spring', '100166', '11002')).toBeNull();
    expect(buildCourseId('2026-2', '10900', '11002')).toBeNull();
    expect(buildCourseId('2026-2', '109004', '1100x')).toBeNull();
    expect(buildCourseId('bad', '109004', '11002')).toBeNull();
  });
});

function entry(course: string, subjectCode: string, section: string): TimetableEntry {
  return { course, day: 1, start: '09:00', end: '09:50', room: '', professor: '', subjectCode, section };
}

describe('courseIdsFromEntries', () => {
  it('builds ids from saved codes, skipping uncoded entries and names with two sections', () => {
    expect(courseIdsFromEntries('2026-2', [
      entry('A', '109004', '11002'), entry('A', '109004', '11002'), entry('B', '', ''),
      entry('C', '100100', '11001'), entry('C', '100100', '11002'),
      entry('D', '109482', '21002'), entry('D', '', ''),
    ])).toEqual({ A: 'A2026310900411002', D: 'A2026310948221002' });
  });

  it('ignores cached entries saved before the codes existed', () => {
    const old = { course: 'E', day: 1, start: '09:00', end: '09:50', room: '', professor: '' } as unknown as TimetableEntry;
    expect(courseIdsFromEntries('2026-2', [old])).toEqual({});
  });
});

describe('withoutAutomatic', () => {
  it('drops links equal to the automatic id', () => {
    expect(withoutAutomatic(
      { A: 'A2026310900411002', B: 'A2026399999911001', C: 'A2026310000011001' },
      { A: 'A2026310900411002', B: 'A2026310948221002' },
    )).toEqual({ B: 'A2026399999911001', C: 'A2026310000011001' });
  });
});

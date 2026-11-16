import { describe, expect, it } from 'vitest';
import { buildCourseId, courseIdOf, parseCourseId, readCourseIds, withCourseIds } from './eclassCourses.ts';

const calculusId = 'A2026312345600001';

describe('semester-scoped course links', () => {
  it('updates one semester without losing other semesters or widget settings', () => {
    const previous = { semester: '2026-2', custom: true, eclassCourses: { '2026-1': { Old: 'A2026112345600001' } } };
    const next = withCourseIds(previous, '2026-2', { Calculus: calculusId });
    expect(readCourseIds(next, '2026-1')).toEqual({ Old: 'A2026112345600001' });
    expect(readCourseIds(next, '2026-2')).toEqual({ Calculus: calculusId });
    expect(withCourseIds(next, '2026-2', {})).toEqual(previous);
  });

  it('ignores malformed stored ids and inherited course names', () => {
    expect(readCourseIds({ eclassCourses: { '2026-2': { Good: calculusId, Bad: 'javascript:alert(1)' } } }, '2026-2'))
      .toEqual({ Good: calculusId });
    expect(courseIdOf({}, 'constructor')).toBeNull();
    expect(courseIdOf(Object.create({ Calculus: calculusId }), 'Calculus')).toBeNull();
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

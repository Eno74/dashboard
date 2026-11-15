import { afterEach, describe, expect, it, vi } from 'vitest';
import { autoMatch, courseIdOf, openEclassCourse, readCourseIds, withCourseIds } from './orcaEclass.ts';

const calculus = { id: 'A2026312345600001', title: 'Calculus', semester: '2026-2' };

afterEach(() => vi.unstubAllGlobals());

describe('semester-scoped course links', () => {
  it('updates one semester without losing other semesters or widget settings', () => {
    const previous = { semester: '2026-2', custom: true, eclassCourses: { '2026-1': { Old: 'A2026112345600001' } } };
    const next = withCourseIds(previous, '2026-2', { Calculus: calculus.id });
    expect(readCourseIds(next, '2026-1')).toEqual({ Old: 'A2026112345600001' });
    expect(readCourseIds(next, '2026-2')).toEqual({ Calculus: calculus.id });
    expect(withCourseIds(next, '2026-2', {})).toEqual(previous);
  });

  it('ignores malformed stored ids and inherited course names', () => {
    expect(readCourseIds({ eclassCourses: { '2026-2': { Good: calculus.id, Bad: 'javascript:alert(1)' } } }, '2026-2'))
      .toEqual({ Good: calculus.id });
    expect(courseIdOf({}, 'constructor')).toBeNull();
    expect(courseIdOf(Object.create({ Calculus: calculus.id }), 'Calculus')).toBeNull();
  });

  it('matches normalized exact names only in the selected semester', () => {
    expect(autoMatch(['  CALCULUS ', 'Calculus II'], [calculus], '2026-2', {})).toEqual([['  CALCULUS ', calculus.id]]);
    expect(autoMatch(['Calculus'], [calculus], '2026-1', {})).toEqual([]);
    expect(autoMatch(['Calculus'], [{ ...calculus, semester: null }], '2026-2', {})).toEqual([]);
  });

  it('does not guess between sections or normalized duplicate timetable names', () => {
    expect(autoMatch(['Calculus'], [calculus, { ...calculus, id: 'A2026312345600002' }], '2026-2', {})).toEqual([]);
    expect(autoMatch(['Calculus', 'CALCULUS'], [calculus], '2026-2', {})).toEqual([]);
    expect(autoMatch(['Calculus'], [calculus], '2026-2', { Existing: calculus.id })).toEqual([]);
  });
});

describe('reconnecting after a bridge restart', () => {
  it('retries the same id only after the refreshed course list confirms it still exists', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(Response.json({ error: 'unknown course' }, { status: 404 }))
      .mockResolvedValueOnce(Response.json({ courses: [calculus] }))
      .mockResolvedValueOnce(Response.json({ ok: true }));
    vi.stubGlobal('fetch', fetcher);
    await openEclassCourse(calculus.id);
    expect(fetcher.mock.calls.map(([url, options]) => [new URL(url).pathname, JSON.parse(options.body)]))
      .toEqual([['/open', { id: calculus.id }], ['/courses', {}], ['/open', { id: calculus.id }]]);
  });

  it('never substitutes another course when the saved id has disappeared', async () => {
    const fetcher = vi.fn()
      .mockResolvedValueOnce(Response.json({ error: 'unknown course' }, { status: 404 }))
      .mockResolvedValueOnce(Response.json({ courses: [{ ...calculus, id: 'A2026312345600002' }] }));
    vi.stubGlobal('fetch', fetcher);
    await expect(openEclassCourse(calculus.id)).rejects.toMatchObject({ failure: 'unknown-course' });
    expect(fetcher.mock.calls.map(([url]) => new URL(url).pathname)).toEqual(['/open', '/courses']);
  });
});

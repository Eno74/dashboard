import { afterEach, describe, expect, it, vi } from 'vitest';
import { autoMatch, courseIdOf, listEclassCourses, openEclassCourse, readCourseIds, withCourseIds } from './orcaEclass.ts';

const calculus = { id: 'A2026312345600001', title: 'Calculus', semester: '2026-2' };

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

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
    const signals = fetcher.mock.calls.map(([, options]) => options.signal);
    expect(new Set(signals).size).toBe(1);
    expect(signals[0].aborted).toBe(false);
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

describe('one frontend operation budget', () => {
  it('does not restart the deadline while refreshing courses for an open retry', async () => {
    vi.useFakeTimers();
    const { promise: started, resolve: coursesStarted } = Promise.withResolvers<void>();
    const fetcher = vi.fn()
      .mockImplementationOnce(() => {
        vi.advanceTimersByTime(40_000);
        return Promise.resolve(Response.json({ error: 'unknown course' }, { status: 404 }));
      })
      .mockImplementationOnce((_url: string, options: RequestInit) => {
        const { promise, reject } = Promise.withResolvers<Response>();
        options.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')), { once: true });
        coursesStarted();
        return promise;
      });
    vi.stubGlobal('fetch', fetcher);
    const pending = expect(openEclassCourse(calculus.id)).rejects.toMatchObject({ failure: 'timeout' });
    await started;
    const signal = fetcher.mock.calls[0]?.[1].signal;
    expect(fetcher.mock.calls[1]?.[1].signal).toBe(signal);
    await vi.advanceTimersByTimeAsync(19_999);
    expect(signal.aborted).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    await pending;
    expect(signal.aborted).toBe(true);
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('never retries open when the refreshed list finishes at the total deadline', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn()
      .mockImplementationOnce(() => {
        vi.advanceTimersByTime(30_000);
        return Promise.resolve(Response.json({ error: 'unknown course' }, { status: 404 }));
      })
      .mockImplementationOnce(() => {
        vi.advanceTimersByTime(30_000);
        return Promise.resolve(Response.json({ courses: [calculus] }));
      });
    vi.stubGlobal('fetch', fetcher);
    await expect(openEclassCourse(calculus.id)).rejects.toMatchObject({ failure: 'timeout' });
    expect(fetcher.mock.calls.map(([url]) => new URL(url).pathname)).toEqual(['/open', '/courses']);
    expect(fetcher.mock.calls[0]?.[1].signal.aborted).toBe(true);
  });

  it('includes response body consumption in the list deadline', async () => {
    vi.useFakeTimers();
    const fetcher = vi.fn().mockResolvedValue({
      ok: true,
      json: async () => {
        vi.advanceTimersByTime(60_000);
        return { courses: [calculus] };
      },
    });
    vi.stubGlobal('fetch', fetcher);
    await expect(listEclassCourses()).rejects.toMatchObject({ failure: 'timeout' });
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls[0]?.[1].signal.aborted).toBe(true);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('maps bridge deadline statuses to a fixed timeout message', async () => {
    const fetcher = vi.fn().mockResolvedValue(Response.json({ error: 'sensitive detail' }, { status: 504 }));
    vi.stubGlobal('fetch', fetcher);
    await expect(listEclassCourses()).rejects.toMatchObject({ failure: 'timeout' });
  });
});

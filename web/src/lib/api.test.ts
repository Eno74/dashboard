import { afterEach, describe, expect, it, vi } from 'vitest';
import { getTimetable, getTimetableSemesters } from './api.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('saved timetable catalog', () => {
  it('lists saved semesters and opens the selected semester using GET only', async () => {
    const semesters = ['2026-winter', '2026-2', '2026-summer', '2026-1'];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) =>
      Response.json(String(input) === '/api/timetable' ? semesters : []),
    );
    vi.stubGlobal('fetch', fetchMock);

    expect(await getTimetableSemesters()).toEqual(semesters);
    expect(await getTimetable('2026-summer')).toEqual([]);
    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual([
      '/api/timetable', '/api/timetable/2026-summer',
    ]);
    for (const [, init] of fetchMock.mock.calls) {
      expect(init?.method ?? 'GET').toBe('GET');
      expect(init?.body).toBeUndefined();
    }
  });

  it('accepts an empty catalog', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json([])));
    expect(await getTimetableSemesters()).toEqual([]);
  });

  it.each([null, {}, ['2026-3'], [2026], ['2026-1', null]].map((body) => ({ body })))(
    'rejects malformed catalogs: $body',
    async ({ body }) => {
      vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
      await expect(getTimetableSemesters()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
    },
  );

  it('does not expose a failing catalog response body', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private upstream body', { status: 500 })));
    await expect(getTimetableSemesters()).rejects.toThrow('서버가 오류를 반환했습니다. (HTTP 500)');
  });
});

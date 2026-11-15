import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { caches } from '../../lib/cache.ts';
import { memoryStorage } from '../../test/memoryStorage.ts';
import {
  refreshCalendar,
  refreshLayout,
  refreshLinks,
  refreshMemo,
  refreshServer,
  refreshTimetable,
} from './index.ts';

const links = [{ title: 'eclass', url: 'https://eclass.seoultech.ac.kr/' }];

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('refreshLinks', () => {
  it('caches the links returned by the same-origin server API', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json(links));
    vi.stubGlobal('fetch', fetchMock);

    expect(await refreshLinks()).toBe(true);

    expect(caches.links.get().data).toEqual(links);
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/links');
  });

  it('keeps the cached links and records a fixed message when the server fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(links)));
    await refreshLinks();
    vi.stubGlobal('fetch', vi.fn(async () => new Response('secret upstream body', { status: 502 })));

    expect(await refreshLinks()).toBe(false);

    const cached = caches.links.get();
    expect(cached.data).toEqual(links);
    expect(cached.error?.message).toBe('서버가 오류를 반환했습니다. (HTTP 502)');
  });

  it('keeps the cached links when the server cannot be reached', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(links)));
    await refreshLinks();
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))));

    await refreshLinks();

    const cached = caches.links.get();
    expect(cached.data).toEqual(links);
    expect(cached.error?.message).toBe('서버에 연결할 수 없습니다. (TypeError)');
  });
});

describe('server resources are refreshed independently', () => {
  it('treats a layout that was never saved (404) as a successful refresh without a document', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('layout not saved', { status: 404 })));

    expect(await refreshLayout()).toBe(true);

    expect(caches.layout.get()).toEqual({ data: null, fetchedAt: expect.any(Number), error: null });
  });

  it('caches the memo sections in the order the server sent', async () => {
    const sections = [
      { id: 2, name: 'b', body: '', position: 0, updatedAt: '2026-01-01T00:00:00Z' },
      { id: 1, name: 'a', body: 'x', position: 1, updatedAt: '2026-01-01T00:00:00Z' },
    ];
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(sections)));

    await refreshMemo();

    expect(caches.memo.get().data).toEqual(sections);
  });

  it('caches one semester together with its name', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json([]));
    vi.stubGlobal('fetch', fetchMock);

    await refreshTimetable('2026-2');

    expect(caches.timetable.get().data).toEqual({ semester: '2026-2', entries: [] });
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/timetable/2026-2');
  });

  it('a failing memo does not stop the other resources', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) =>
        String(input).includes('/api/memo/') ? new Response('', { status: 500 }) : Response.json([]),
      ),
    );

    await refreshServer();

    expect(caches.memo.get().error).not.toBeNull();
    expect(caches.links.get().data).toEqual([]);
  });
});

describe('refreshCalendar', () => {
  const events = [
    { id: 'a', title: '수업', start: '2026-11-15T09:00:00+09:00', end: '2026-11-15T10:00:00+09:00', allDay: false },
    { id: 'b', title: '휴일', start: '2026-11-16', end: '2026-11-17', allDay: true, location: '집' },
  ];

  it('caches the events returned by the calendar endpoint', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json(events));
    vi.stubGlobal('fetch', fetchMock);

    expect(await refreshCalendar()).toBe(true);

    expect(caches.calendar.get().data).toEqual(events);
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/calendar/events?days=14');
  });

  it('keeps the cached events and records an error when the server fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(events)));
    await refreshCalendar();
    vi.stubGlobal('fetch', vi.fn(async () => new Response('secret', { status: 503 })));

    expect(await refreshCalendar()).toBe(false);

    const cached = caches.calendar.get();
    expect(cached.data).toEqual(events);
    expect(cached.error?.message).toBe('서버가 오류를 반환했습니다. (HTTP 503)');
  });
});

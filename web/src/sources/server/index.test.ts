import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { caches, getMailCache, getMealsCache, getTimetableCache, layoutStoreFor } from '../../lib/cache.ts';
import { MAIL_PASSWORD_MISSING, mailAccountsStoreFor } from '../../mail/mailAccounts.ts';
import type { MailAccount } from '../../mail/model.ts';
import { memoryStorage } from '../../test/memoryStorage.ts';
import { trackRefreshTarget } from '../../lib/refresh.ts';
import { checkSession } from '../../lib/session.ts';
import {
  refreshCalendar,
  refreshContestMarks,
  refreshHackathons,
  refreshLinks,
  refreshMail,
  refreshMeals,
  refreshMemo,
  refreshServer,
  refreshStocksMarket,
  refreshStocksWidget,
  refreshTimetable,
  refreshTimetableSettings,
} from './index.ts';

const links = [{ title: 'eclass', url: 'https://eclass.seoultech.ac.kr/' }];

beforeEach(async () => {
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('fetch', vi.fn(async () => Response.json({ id: 1, email: 'a@example.com' })));
  await checkSession();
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

    expect(getTimetableCache('2026-2').get().data).toEqual({ semester: '2026-2', entries: [] });
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/timetable/2026-2');
  });

  it('caches the account settings independently of timetable entries', async () => {
    const settings = { semester: '2026-2', eclassCourses: { '2026-2': { Course: 'A123' } } };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(settings)));
    expect(await refreshTimetableSettings()).toBe(true);
    expect(caches.timetableSettings.get().data).toEqual(settings);
  });

  it('keeps explicit mounted semesters while settings fail to refresh', async () => {
    caches.timetableSettings.set({ data: { semester: '2026-1', eclassCourses: {} }, fetchedAt: 1, error: null });
    const stop = trackRefreshTarget('timetable', { semester: '2026-2' });
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => String(input) === '/api/timetable-settings'
      ? new Response(null, { status: 500 }) : Response.json([]));
    vi.stubGlobal('fetch', fetchMock);
    try {
      await refreshServer();
      const paths = fetchMock.mock.calls.map(([input]) => String(input));
      expect(paths).toEqual(expect.arrayContaining(['/api/timetable/2026-1', '/api/timetable/2026-2']));
      expect(caches.timetableSettings.get().error).not.toBeNull();
    } finally {
      stop();
    }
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

  it('refreshes the account selection instead of legacy widget config, deduplicating explicit targets', async () => {
    layoutStoreFor(1).set({
      version: 1,
      widgets: [
        { id: 't1', type: 'timetable', config: { semester: '2026-1' } },
        { id: 't2', type: 'timetable', config: { semester: '2026-2' } },
        { id: 't3', type: 'timetable', config: { semester: '2026-1' } },
        { id: 'm1', type: 'meals', config: { dorm: 'surim' } },
        { id: 'm2', type: 'meals', config: {} },
        { id: 'm3', type: 'meals', config: { dorm: 'surim' } },
      ],
      layouts: {},
    });
    let semester = '2026-2';
    const stop = trackRefreshTarget('timetable', { semester });
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 500 })));
    await Promise.all([refreshTimetable('2026-2'), refreshMeals('surim'), refreshMeals('kb')]);
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === '/api/timetable-settings') return Response.json({ semester, eclassCourses: {} });
      if (url.startsWith('/api/meals')) {
        const dorm = new URL(url, 'https://dashboard.test').searchParams.get('dorm');
        return Response.json({
          dorm,
          week: '2026-11-09',
          days: Array.from({ length: 7 }, (_, day) => ({
            date: `2026-11-${String(9 + day).padStart(2, '0')}`, breakfast: [], lunch: [], dinner: [],
          })),
        });
      }
      return Response.json([]);
    });
    vi.stubGlobal('fetch', fetchMock);
    try {
      await refreshServer();
    } finally {
      stop();
    }
    const paths = fetchMock.mock.calls.map(([input]) => String(input));
    for (const path of ['/api/timetable-settings', '/api/timetable/2026-2', '/api/meals?dorm=surim', '/api/meals?dorm=kb']) {
      expect(paths.filter((value) => value === path)).toHaveLength(1);
    }
    expect(paths).not.toContain('/api/timetable/2026-1');
    expect(getTimetableCache('2026-2').get()).toMatchObject({ data: { semester: '2026-2' }, error: null });
    expect(getMealsCache('surim').get()).toMatchObject({ data: { dorm: 'surim' }, error: null });
    expect(getMealsCache('kb').get()).toMatchObject({ data: { dorm: 'kb' }, error: null });

    // Read the fresh account setting each tick, not an old cache or the layout's semester.
    semester = '2027-1';
    layoutStoreFor(1).set({ version: 1, widgets: [{ id: 't4', type: 'timetable', config: { semester: '2028-1' } }], layouts: {} });
    fetchMock.mockClear();
    await refreshServer();
    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual(expect.arrayContaining(['/api/timetable/2027-1']));
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes('/api/meals'))).toBe(false);
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes('/api/timetable/2026'))).toBe(false);
    expect(fetchMock.mock.calls.some(([input]) => String(input) === '/api/timetable/2028-1')).toBe(false);
  });

  it('retries mounted default widgets even before a layout has been saved', async () => {
    layoutStoreFor(1).set(null);
    getMealsCache('sunglim').set({ data: null, fetchedAt: null, error: null });
    const stopFirst = trackRefreshTarget('meals', { dorm: 'sunglim' });
    const stopSecond = trackRefreshTarget('meals', { dorm: 'sunglim' });
    try {
      vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 500 })));
      await refreshServer();
      expect(getMealsCache('sunglim').get().error).not.toBeNull();
      const fetchMock = vi.fn(async (input: RequestInfo | URL) => String(input).startsWith('/api/meals')
        ? Response.json({
          dorm: 'sunglim', week: '2026-11-09',
          days: Array.from({ length: 7 }, (_, day) => ({
            date: `2026-11-${String(9 + day).padStart(2, '0')}`, breakfast: [], lunch: [], dinner: [],
          })),
        })
        : Response.json([]));
      vi.stubGlobal('fetch', fetchMock);
      await refreshServer();
      expect(getMealsCache('sunglim').get()).toMatchObject({ data: { dorm: 'sunglim' }, error: null });
      expect(fetchMock.mock.calls.filter(([input]) => String(input).startsWith('/api/meals'))).toHaveLength(1);
      stopFirst();
      stopSecond();
      fetchMock.mockClear();
      await refreshServer();
      expect(fetchMock.mock.calls.some(([input]) => String(input).startsWith('/api/meals'))).toBe(false);
    } finally {
      stopFirst();
      stopSecond();
    }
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
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/calendar/events?days=60');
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

describe('refreshStocksMarket', () => {
  it('requests quotes for the watchlist symbols', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === '/api/stocks/watchlist') return Response.json(['005930']);
      return Response.json([]);
    });
    vi.stubGlobal('fetch', fetchMock);

    await refreshStocksMarket();

    const urls = fetchMock.mock.calls.map(([input]) => String(input));
    expect(urls.some((url) => url.startsWith('/api/stocks/quotes?') && url.includes('symbols=005930'))).toBe(true);
  });

  it('stores empty quotes without a request for an empty watchlist', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json([]));
    vi.stubGlobal('fetch', fetchMock);

    await refreshStocksMarket();

    const urls = fetchMock.mock.calls.map(([input]) => String(input));
    expect(urls.some((url) => url.startsWith('/api/stocks/quotes'))).toBe(false);
    expect(caches.stocksQuotes.get().data).toEqual([]);
  });
});

describe('refreshStocksWidget', () => {
  const summary = { asOf: '2026-11-27T06:30:00Z', weather: null, items: [] };

  function serve(url: string | null) {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path === '/api/stocks-link') return Response.json({ url });
      if (path === '/api/stocks-summary') return Response.json(summary);
      return Response.json([]);
    });
    vi.stubGlobal('fetch', fetchMock);
    return () => fetchMock.mock.calls.map(([input]) => String(input));
  }

  it('reads the summary through this server, and nothing of its own stocks, once the service took over', async () => {
    const urls = serve('https://stocks.example.com');
    expect(await refreshStocksWidget()).toBe(true);
    expect(urls()).toEqual(['/api/stocks-link', '/api/stocks-summary']);
    expect(caches.stocksSummary.get().data).toEqual(summary);
  });

  it('keeps its own watchlist and quotes while the switch is off', async () => {
    const urls = serve(null);
    expect(await refreshStocksWidget()).toBe(true);
    expect(urls()).toContain('/api/stocks/watchlist');
    expect(urls()).not.toContain('/api/stocks-summary');
  });
});

describe('refreshHackathons', () => {
  const contest = {
    id: 'devpost:1', source: 'devpost', title: '공모전', url: 'https://example.org/1', host: '', online: true, places: [],
    free: null, tags: [], prize: '', periodKind: 'apply', fields: ['it'], start: null, end: '2099-01-01',
    targets: [], others: [], addedAt: 0, previousEnd: null,
  } as const;
  const mlh = { ...contest, id: 'mlh:1', source: 'mlh', fields: ['hackathon'], end: '2098-01-01' } as const;
  const endedMlh = { ...mlh, id: 'mlh:2', end: '2000-01-01' } as const;

  it('keeps the open cached items of a failed source the server returned nothing for', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ items: [mlh, endedMlh, contest], failed: [] })));
    expect(await refreshHackathons()).toBe(true);
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ items: [contest], failed: ['mlh'] })));

    expect(await refreshHackathons()).toBe(true);

    expect(caches.hackathons.get().data).toEqual({ items: [mlh, contest], failed: ['mlh'] });
  });

  it('replaces a failed source with what the server still serves for it', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ items: [mlh], failed: [] })));
    await refreshHackathons();
    const stale = { ...mlh, id: 'mlh:3' };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ items: [stale], failed: ['mlh'] })));

    await refreshHackathons();

    expect(caches.hackathons.get().data).toEqual({ items: [stale], failed: ['mlh'] });
  });
});

describe('refreshContestMarks', () => {
  it('caches the marks returned by the server', async () => {
    const marks = [{ id: 'devpost:1', status: 'interested', updatedAt: 5, title: '해커톤', url: 'https://devpost.com/1', end: '2026-12-01' }];
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json(marks));
    vi.stubGlobal('fetch', fetchMock);

    expect(await refreshContestMarks()).toBe(true);

    expect(caches.contestMarks.get().data).toEqual(marks);
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/contest-marks');
  });
});

describe('refreshMail', () => {
  const gmail: MailAccount = {
    id: '11111111-1111-4111-8111-111111111111', provider: 'gmail', label: 'Gmail', host: '', username: '1234567890',
  };
  const imap: MailAccount = {
    id: '22222222-2222-4222-8222-222222222222', provider: 'imap', label: 'work', host: 'imap.example.com', username: 'me',
  };
  const box = {
    unread: 1,
    messages: [{
      id: 'm1', from: 'Sender', fromAddress: 'sender@example.com', subject: 'hi', preview: 'Hello there',
      date: '2026-11-20T00:00:00Z', unread: true, url: 'https://mail.google.com/x',
    }],
  };

  it('refreshes each mail account on its own and fails an account without a stored password', async () => {
    mailAccountsStoreFor(1).set([gmail, imap]);
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json(box));
    vi.stubGlobal('fetch', fetchMock);

    expect(await refreshMail()).toBe(false);

    expect(getMailCache(gmail.id).get().data).toEqual(box);
    expect(getMailCache(imap.id).get().error?.message).toBe(MAIL_PASSWORD_MISSING);
    expect(fetchMock.mock.calls.map(([input]) => String(input))).toEqual(['/api/mail/gmail/1234567890/inbox']);
  });

  it('refreshes only the requested mail account', async () => {
    mailAccountsStoreFor(1).set([gmail, imap]);
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) => Response.json(box));
    vi.stubGlobal('fetch', fetchMock);

    expect(await refreshMail({ mailAccountId: gmail.id })).toBe(true);

    expect(getMailCache(imap.id).get().error).toBeNull();
    expect(fetchMock).toHaveBeenCalledOnce();
  });

  it.each([403, 404])('maps a %i to the reconnect message', async (status) => {
    mailAccountsStoreFor(1).set([gmail]);
    vi.stubGlobal('fetch', vi.fn(async () => new Response('upstream detail', { status })));

    expect(await refreshMail()).toBe(false);

    expect(getMailCache(gmail.id).get().error?.message).toBe('메일 계정이 연결되지 않았습니다. 다시 연결하세요.');
  });
});

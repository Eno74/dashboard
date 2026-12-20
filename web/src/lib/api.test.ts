import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  CALENDAR_NOT_CONNECTED,
  createTodo,
  deleteTodo,
  getAccount,
  getCalendarEvents,
  getTimetable,
  getTimetableSemesters,
  getTimetableSettings,
  getTodos,
  isTimetableSettings,
  putTimetableSettings,
  ServerError,
  updateTodo,
} from './api.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('account API', () => {
  it('reads the account and keeps only known fields', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      Response.json({ id: 1, email: 'a@example.com', extra: 'ignored' }));
    vi.stubGlobal('fetch', fetchMock);
    expect(await getAccount()).toEqual({ id: 1, email: 'a@example.com' });
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/api/auth/me');
    expect(fetchMock.mock.calls[0]?.[1]?.credentials).toBe('same-origin');
  });

  it('returns null when the server refuses the tailnet login (403)', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private', { status: 403 })));
    expect(await getAccount()).toBeNull();
  });

  it('throws on a server failure without exposing its body', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private', { status: 500 })));
    await expect(getAccount()).rejects.toMatchObject({ status: 500, message: '서버가 오류를 반환했습니다. (HTTP 500)' });
  });

  it.each([null, {}, { id: 0, email: 'a' }, { id: 1.5, email: 'a' }, { id: '1', email: 'a' }, { id: 1, email: null }])(
    'rejects a malformed account %j', async (body) => {
      vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
      await expect(getAccount()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
    },
  );

  it('maps calendar 403 to the reconnect message', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private', { status: 403 })));
    await expect(getCalendarEvents(60, 40)).rejects.toThrow(CALENDAR_NOT_CONNECTED);
  });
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

  it('fills codes an older server omits and keeps sent ones, dropping unknown fields', async () => {
    const entry = { course: 'A', day: 1, start: '09:00', end: '09:50', room: '', professor: '' };
    vi.stubGlobal('fetch', vi.fn(async () => Response.json([entry])));
    expect(await getTimetable('2026-2')).toEqual([{ ...entry, subjectCode: '', section: '' }]);
    vi.stubGlobal('fetch', vi.fn(async () => Response.json([{ ...entry, subjectCode: '109004', section: '11002', extra: 'x' }])));
    expect(await getTimetable('2026-2')).toEqual([{ ...entry, subjectCode: '109004', section: '11002' }]);
    vi.stubGlobal('fetch', vi.fn(async () => Response.json([{ ...entry, subjectCode: 109004 }])));
    await expect(getTimetable('2026-2')).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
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

describe('account timetable settings', () => {
  const settings = { semester: '2026-2', eclassCourses: { '2026-2': { Calculus: 'A2026312345600001' } } };

  it.each([{ semester: null, eclassCourses: {} }, settings])('reads valid settings %j', async (body) => {
    const fetchMock = vi.fn(async () => Response.json({ ...body, extra: true }));
    vi.stubGlobal('fetch', fetchMock);
    expect(isTimetableSettings(body)).toBe(true);
    expect(await getTimetableSettings()).toEqual(body);
    expect(fetchMock.mock.calls[0]).toEqual([
      '/api/timetable-settings', expect.objectContaining({ credentials: 'same-origin' }),
    ]);
  });

  it.each([
    null, {}, { semester: null }, { semester: null, eclassCourses: null },
    { semester: '2026-3', eclassCourses: {} }, { semester: 2026, eclassCourses: {} },
    { semester: null, eclassCourses: [] }, { semester: null, eclassCourses: { bad: {} } },
    { semester: null, eclassCourses: { '2026-1': null } },
    { semester: null, eclassCourses: { '2026-1': { '': 'A1' } } },
    { semester: null, eclassCourses: { '2026-1': { Course: 'B1' } } },
    { semester: null, eclassCourses: { '2026-1': { Course: 1 } } },
  ])('rejects malformed settings %j', async (body) => {
    expect(isTimetableSettings(body)).toBe(false);
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
    await expect(getTimetableSettings()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it('replaces the whole document and requires 204', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);
    await expect(putTimetableSettings(settings)).resolves.toBeUndefined();
    expect(fetchMock.mock.calls[0]).toEqual([
      '/api/timetable-settings',
      expect.objectContaining({
        method: 'PUT', body: JSON.stringify(settings),
        headers: expect.objectContaining({ 'Content-Type': 'application/json' }),
      }),
    ]);
    fetchMock.mockImplementation(async () => new Response(null, { status: 200 }));
    await expect(putTimetableSettings(settings)).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
    fetchMock.mockImplementation(async () => new Response('private', { status: 400 }));
    await expect(putTimetableSettings(settings)).rejects.toMatchObject({ status: 400 });
  });
});

describe('todos', () => {
  it('lists todos and keeps only the known fields', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, _init?: RequestInit) =>
      Response.json([
        { id: 1, title: '과제', done: false, extra: 'x' },
        { id: 2, title: '장보기', done: true },
      ]),
    );
    vi.stubGlobal('fetch', fetchMock);

    expect(await getTodos()).toEqual([
      { id: 1, title: '과제', done: false },
      { id: 2, title: '장보기', done: true },
    ]);
    expect(String(fetchMock.mock.calls[0]?.[0])).toBe('/api/todos');
    expect(fetchMock.mock.calls[0]?.[1]?.method ?? 'GET').toBe('GET');
  });

  it('creates, updates and deletes with the matching method, path and body', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'POST') return Response.json({ id: 3, title: '운동', done: false }, { status: 201 });
      if (init?.method === 'PATCH') return Response.json({ id: 3, title: '운동', done: true });
      return new Response(null, { status: 204 });
    });
    vi.stubGlobal('fetch', fetchMock);

    expect(await createTodo({ title: '운동' })).toEqual({ id: 3, title: '운동', done: false });
    expect(await updateTodo(3, { done: true })).toEqual({ id: 3, title: '운동', done: true });
    await deleteTodo(3);

    expect(fetchMock.mock.calls.map(([input, init]) => [String(input), init?.method, init?.body])).toEqual([
      ['/api/todos', 'POST', JSON.stringify({ title: '운동' })],
      ['/api/todos/3', 'PATCH', JSON.stringify({ done: true })],
      ['/api/todos/3', 'DELETE', undefined],
    ]);
  });

  it.each([null, {}, [{ id: '1', title: 'a', done: false }], [{ id: 1, title: 'a' }], [{ id: 1, done: true }]].map(
    (body) => ({ body }),
  ))('rejects malformed lists: $body', async ({ body }) => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json(body)));
    await expect(getTodos()).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it('rejects a malformed saved todo', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ id: 1, title: 'a', done: 'yes' }, { status: 201 })));
    await expect(createTodo({ title: 'a' })).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
    await expect(updateTodo(1, { done: true })).rejects.toThrow('서버 응답의 형식이 올바르지 않습니다.');
  });

  it('reports the HTTP status without the response body', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private upstream body', { status: 404 })));
    const failure = deleteTodo(9);
    await expect(failure).rejects.toBeInstanceOf(ServerError);
    await expect(failure).rejects.toMatchObject({ status: 404, message: '서버가 오류를 반환했습니다. (HTTP 404)' });
    await expect(createTodo({ title: '' })).rejects.toMatchObject({ status: 404 });
  });
});

describe('reads that get no answer', () => {
  it('repeats a failed burst one request at a time, so a browser that drops parallel requests recovers', async () => {
    // Like Firefox failing every request it sends alongside another one: alone, a request goes through.
    let inFlight = 0;
    let sent = 0;
    vi.stubGlobal('fetch', vi.fn(async () => {
      sent++;
      inFlight++;
      await Promise.resolve();
      const crowded = inFlight > 1;
      await new Promise((resolve) => setTimeout(resolve, 5));
      inFlight--;
      if (crowded) throw new TypeError('NetworkError when attempting to fetch resource.');
      return Response.json([]);
    }));
    const burst = await Promise.allSettled(Array.from({ length: 8 }, () => getTodos()));
    expect(burst.every((result) => result.status === 'fulfilled')).toBe(true);
    // Eight first tries and one repeat each, not a new burst per round.
    expect(sent).toBe(16);
  });

  it('repeats a read whose connection drops in the middle of the body instead of calling it unparsable', async () => {
    // Firefox's NS_ERROR_NET_UNCLEAN_SHUTDOWN: the headers arrive, then the body stream fails.
    let sent = 0;
    vi.stubGlobal('fetch', vi.fn(async () => {
      sent++;
      if (sent > 1) return Response.json([{ id: 1, title: 'a', done: false, createdAt: '2026-12-20T00:00:00Z' }]);
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new TextEncoder().encode('[{"id":1,"ti'));
          controller.error(new TypeError('NetworkError when attempting to fetch resource.'));
        },
      });
      return new Response(body, { headers: { 'Content-Type': 'application/json' } });
    }));
    expect(await getTodos()).toHaveLength(1);
    expect(sent).toBe(2);
  });

  it('still calls a complete body that is not JSON unparsable', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>', { headers: { 'Content-Type': 'text/html' } })));
    await expect(getTodos()).rejects.toThrow('서버 응답을 해석할 수 없습니다.');
  });

  it('never repeats a write', async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL): Promise<Response> => {
      throw new TypeError('Failed to fetch');
    });
    vi.stubGlobal('fetch', fetchMock);
    await expect(deleteTodo(1)).rejects.toThrow('서버에 연결할 수 없습니다. (TypeError)');
    // The other call is the reach probe of /api/auth/me.
    expect(fetchMock.mock.calls.filter(([input]) => String(input) === '/api/todos/1')).toHaveLength(1);
  });
});

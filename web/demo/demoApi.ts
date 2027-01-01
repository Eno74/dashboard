// Answers /api/* with example data inside the Vite dev server (`npm run demo`), so the pages can be
// tried without the Go server, a tailnet or any account. Never part of a build: `apply: 'serve'`.
// Changes are kept in memory and gone on restart; everything not listed answers 404.
import type { Plugin } from 'vite';
import type { CalendarEvent, MemoSection, Todo } from '../src/lib/model.ts';
import * as data from './data.ts';

type Answer = { status: number; body?: unknown };
type Handler = (input: { path: string[]; query: URLSearchParams; body: unknown }) => Answer;

const ok = (body: unknown): Answer => ({ status: 200, body });
const NO_CONTENT: Answer = { status: 204 };
const NOT_FOUND: Answer = { status: 404 };

/** GET, POST, PATCH and DELETE of an in-memory list. */
function collection<T extends { id: string | number }>(path: string, items: T[], create: (body: Partial<T>, id: number) => T): Record<string, Handler> {
  let nextId = 1000;
  const indexOf = (id: string | undefined) => items.findIndex((item) => String(item.id) === id);
  return {
    [`GET ${path}`]: () => ok(items),
    [`POST ${path}`]: ({ body }) => {
      const item = create(body as Partial<T>, nextId++);
      items.push(item);
      return { status: 201, body: item };
    },
    [`PATCH ${path}/*`]: ({ path: [id], body }) => {
      const index = indexOf(id);
      const item = items[index];
      if (item === undefined) return NOT_FOUND;
      const changed = { ...item, ...(body as Partial<T>) };
      items[index] = changed;
      return ok(changed);
    },
    [`DELETE ${path}/*`]: ({ path: [id] }) => {
      const index = indexOf(id);
      if (index < 0) return NOT_FOUND;
      items.splice(index, 1);
      return NO_CONTENT;
    },
  };
}

/** GET and PUT of one in-memory document. */
function document(path: string, value: unknown): Record<string, Handler> {
  return {
    [`GET ${path}`]: () => ok(value),
    [`PUT ${path}`]: ({ body }) => {
      value = body;
      return NO_CONTENT;
    },
  };
}

/** Keys are `METHOD path`; one trailing `*` takes the rest of the path. */
const routes: Record<string, Handler> = {
  'GET auth/me': () => ok(data.account),
  'GET quota': () => {
    const observedAt = Date.now() - 36_000;
    const reading = (windowMinutes: number, usedPercent: number, remaining: number) =>
      ({ observedAt, usedPercent, windowMinutes, resetsAt: observedAt + windowMinutes * 60_000 * remaining });
    return ok({ codex: reading(10080, 24.5, 0.5), claude5h: reading(300, 38, 0.55), claude7d: reading(10080, 96, 0.25) });
  },
  ...document('links', data.links),
  'GET links/status': () => ok(data.linkStatus),
  ...document('theme', null),
  ...document('timetable-settings', data.timetableSettings),
  ...document(`timetable/${data.semester}`, data.timetable),
  'GET timetable': () => ok([data.semester]),
  ...collection<Todo>('todos', data.todos, ({ title = '', done = false }, id) => ({ id, title, done })),
  ...collection<MemoSection>('memo/sections', data.memos, ({ name = '' }, id) =>
    ({ id, name, body: '', position: data.memos.length, updatedAt: new Date().toISOString() })),
  ...collection<CalendarEvent>('calendar/events', data.calendar, (body, id) => ({ ...(body as CalendarEvent), id: String(id) })),
  'GET meals': ({ query }) => {
    const dorm = query.get('dorm');
    return dorm === 'kb' || dorm === 'sunglim' || dorm === 'surim' ? ok(data.meals(dorm)) : { status: 400 };
  },
  'GET search/suggest': () => ok([]),
  'GET stocks-link': () => ok(data.stocksLink),
  'GET stocks-summary': () => ok(data.stocksSummary),
  'GET crypto/tickers': ({ query }) => ok(data.crypto((query.get('markets') ?? '').split(','))),
  'GET economy/indicators': () => ok(data.economy),
  'GET hackathons': () => ok({ items: data.contests, failed: [] }),
  'GET contest-marks': () => ok([]),
  'GET contest-harness': () => ok(data.harness),
  'GET custom-apis': () => ok([]),
  'GET mail/gmail': () => ok(data.gmailAccounts),
  'GET mail/gmail/*': ({ path: [, kind, id = ''] }) => {
    const body = kind === 'inbox' ? data.inbox : data.mailBody(id);
    return body === null ? NOT_FOUND : ok(body);
  },
  'GET server-status': () => ok(data.serverStatus()),
  'GET server-status/history': () => ok(data.serverHistory()),
  'GET server-status/processes': () => ok(data.processes),
  'GET server-status/vm': () => ok(data.vm),
  'GET server-status/vm/history': () => ok([]),
};

function answer(method: string, url: string, body: unknown): Answer {
  const { pathname, searchParams: query } = new URL(url, 'http://localhost');
  const path = pathname.replace(/^\//, '').split('/').map(decodeURIComponent);
  const exact = routes[`${method} ${path.join('/')}`];
  if (exact !== undefined) return exact({ path: [], query, body });
  for (let length = path.length - 1; length > 0; length--) {
    const handler = routes[`${method} ${path.slice(0, length).join('/')}/*`];
    if (handler !== undefined) return handler({ path: path.slice(length), query, body });
  }
  return NOT_FOUND;
}

export function demoApi(): Plugin {
  return {
    name: 'demo-api',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use('/api', async (req, res) => {
        // The project has no Node types; these are the parts of http.IncomingMessage used here.
        const request = req as unknown as AsyncIterable<Uint8Array<ArrayBuffer>> & { method: string; url: string };
        const chunks: Uint8Array<ArrayBuffer>[] = [];
        for await (const chunk of request) chunks.push(chunk);
        const text = await new Blob(chunks).text();
        const { status, body } = answer(request.method, request.url, text === '' ? undefined : JSON.parse(text));
        res.statusCode = status;
        res.setHeader('Content-Type', 'application/json');
        res.end(body === undefined ? undefined : JSON.stringify(body));
      });
    },
  };
}

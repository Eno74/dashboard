import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CALENDAR_NOT_CONNECTED, getLinks } from './api.ts';
import { coveredByOutage, getServerReach, probeServer, subscribeServerReach } from './serverReach.ts';

type Answer = number | 'no answer';

/** Answers /api/auth/me (the probe) and every other path separately. */
function serve(api: Answer, probe: Answer) {
  vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
    const answer = String(input) === '/api/auth/me' ? probe : api;
    if (answer === 'no answer') throw new TypeError('Failed to fetch');
    return answer === 200 ? Response.json([]) : new Response('private body', { status: answer });
  });
}

/** Waits for the probe a failed request started, without starting one. */
async function settled(): Promise<void> {
  await vi.waitFor(() => expect(getServerReach().probingSince).toBeNull());
}

async function failedMessage(): Promise<string> {
  try {
    await getLinks();
  } catch (err) {
    return (err as Error).message;
  }
  throw new Error('request succeeded');
}

beforeEach(async () => {
  // Every test starts with a server that answers.
  serve(200, 200);
  await getLinks();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('server reach', () => {
  it('keeps a source failure its own when the server itself answers', async () => {
    serve(502, 401);
    const message = await failedMessage();
    await settled();
    const reach = getServerReach();
    expect(reach.downSince).toBeNull();
    expect(coveredByOutage({ message, at: Date.now() + 1 }, reach)).toBe(false);
  });

  it('holds a failure back while the probe runs instead of flashing it', async () => {
    const probe = Promise.withResolvers<Response>();
    vi.stubGlobal('fetch', (input: RequestInfo | URL) =>
      String(input) === '/api/auth/me' ? probe.promise : Promise.resolve(new Response(null, { status: 502 })));
    const message = await failedMessage();
    const failure = { message, at: Date.now() };
    expect(coveredByOutage(failure, getServerReach())).toBe(true);
    probe.resolve(new Response(null, { status: 200 }));
    await settled();
    expect(coveredByOutage(failure, getServerReach())).toBe(false);
  });

  it('reports the server down when the probe gets no answer either', async () => {
    serve('no answer', 'no answer');
    const before = Date.now();
    const unreachable = await failedMessage();
    await settled();
    const reach = getServerReach();
    expect(reach.downSince).toBeGreaterThanOrEqual(before);
    expect(coveredByOutage({ message: unreachable, at: Date.now() }, reach)).toBe(true);
    // A source that words the gateway error its own way (e.g. the stocks summary) is covered too.
    expect(coveredByOutage({ message: '주식 요약을 가져오지 못했습니다.', at: Date.now() }, reach)).toBe(true);
    // Before the outage, only failures to reach the server are covered; the rest stay with their widget.
    expect(coveredByOutage({ message: '서버가 오류를 반환했습니다. (HTTP 502)', at: 1 }, reach)).toBe(true);
    expect(coveredByOutage({ message: CALENDAR_NOT_CONNECTED, at: 1 }, reach)).toBe(false);
    expect(coveredByOutage({ message: '서버가 오류를 반환했습니다. (HTTP 500)', at: 1 }, reach)).toBe(false);
  });

  it('treats a gateway error from a proxy in front of a stopped server as an outage', async () => {
    serve(502, 502);
    await failedMessage();
    await settled();
    expect(getServerReach().downSince).not.toBeNull();
  });

  it('shares one probe between the failures of a whole refresh', async () => {
    const probe = Promise.withResolvers<Response>();
    const fetchMock = vi.fn((input: RequestInfo | URL) =>
      String(input) === '/api/auth/me' ? probe.promise : Promise.resolve(new Response(null, { status: 502 })));
    vi.stubGlobal('fetch', fetchMock);
    await Promise.all([failedMessage(), failedMessage(), failedMessage()]);
    expect(getServerReach().probingSince).not.toBeNull();
    probe.resolve(new Response(null, { status: 502 }));
    await settled();
    expect(fetchMock.mock.calls.filter(([input]) => String(input) === '/api/auth/me')).toHaveLength(1);
    expect(getServerReach().downSince).not.toBeNull();
  });

  it('ends the outage on the next answer and keeps errors from the outage quiet', async () => {
    serve(503, 503);
    const message = await failedMessage();
    await settled();
    const during = { message, at: Date.now() };
    const changes = vi.fn();
    const unsubscribe = subscribeServerReach(changes);
    serve(200, 200);
    await getLinks();
    unsubscribe();
    const reach = getServerReach();
    expect(reach.downSince).toBeNull();
    expect(changes).toHaveBeenCalled();
    expect(coveredByOutage(during, reach)).toBe(true);
    // The same failure after the server came back is the source's own again.
    expect(coveredByOutage({ message, at: (reach.lastOutage?.until ?? 0) + 1 }, reach)).toBe(false);
  });

  it('retry: a probe that gets an answer ends the outage', async () => {
    serve('no answer', 'no answer');
    await failedMessage();
    await settled();
    serve(200, 401);
    expect(await probeServer()).toBe(true);
    expect(getServerReach().downSince).toBeNull();
  });
});

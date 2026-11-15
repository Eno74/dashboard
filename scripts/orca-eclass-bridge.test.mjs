// node --test scripts/orca-eclass-bridge.test.mjs
// The orca CLI is replaced by a fake; nothing here touches Orca or the network
// beyond a loopback listener on an ephemeral port.
import assert from 'node:assert/strict';
import http from 'node:http';
import { afterEach, describe, it } from 'node:test';
import { createBridge } from './orca-eclass-bridge.mjs';

const ORIGIN = 'http://localhost:5173';
const PAGE = 'a6ade093-792f-4e46-9644-3c6aa2aaec41';
const MAIN = 'https://eclass.seoultech.ac.kr/ilos/main/main_form.acl';
const SUBMAIN = 'https://eclass.seoultech.ac.kr/ilos/cls/st/submain/submain_form.acl';
const LOGIN = 'https://eclass.seoultech.ac.kr/ilos/lo/login_form.acl';
const LINEAR = 'A2026310982911001';
const PHYSICS = 'A2026110086431003';

const ok = (result) => JSON.stringify({ ok: true, result });
const fail = (code) => JSON.stringify({ ok: false, error: { code, message: 'secret detail' } });

function cards() {
  return [
    { id: LINEAR, year: '2026', term: '3', title: 'Linear Algebra 강의실 들어가기' },
    { id: PHYSICS, year: '2026', term: '1', title: 'General  Physics 강의실 들어가기' },
    { id: LINEAR, year: '2026', term: '3', title: 'Linear Algebra 강의실 들어가기' },
    { id: 'not-a-course', year: '2026', term: '3', title: 'Bad' },
    { id: 'A2026410000000000', year: '20x6', term: '9', title: 'Odd Term' },
  ];
}

// Scripted stand-in for the orca CLI. `state` is mutable per test.
function makeFake(overrides = {}) {
  const state = {
    tabs: [{ browserPageId: PAGE, url: MAIN }],
    loggedOut: false,
    kjKey: null,
    wrongRoom: false,
    gate: null,
    calls: [],
    ...overrides,
  };
  const fake = async (args) => {
    state.calls.push(args);
    assert.ok(Array.isArray(args), 'args must be an array');
    const [cmd, sub] = args;
    const flag = (name) => args[args.indexOf(name) + 1];
    if (cmd === 'tab' && sub === 'list') {
      if (state.gate) await state.gate;
      return ok({ tabs: state.tabs });
    }
    const tab = state.tabs[0];
    if (cmd === 'goto') {
      if (tab) tab.url = state.loggedOut ? LOGIN : MAIN;
      return ok({});
    }
    if (cmd === 'wait') {
      if (args.includes('--selector')) return tab?.url === MAIN ? ok({}) : fail('browser_wait_timeout');
      if (args.includes('--url')) return tab?.url === SUBMAIN ? ok({}) : fail('browser_wait_timeout');
      return state.kjKey && tab?.url === SUBMAIN ? ok({}) : fail('browser_wait_timeout');
    }
    if (cmd === 'eval') {
      const expression = flag('--expression');
      if (flag('--expect-url') !== tab?.url) return fail('browser_expected_url_mismatch');
      if (expression.includes('querySelectorAll(\'a[kj]\')')) return ok({ result: JSON.stringify(cards()) });
      if (expression.includes('eclassRoom')) {
        const id = /eclassRoom\("(A\d+)"\)/.exec(expression)?.[1];
        tab.url = SUBMAIN;
        state.kjKey = state.wrongRoom ? PHYSICS : id;
        return ok({ result: JSON.stringify({ started: true }) });
      }
      if (expression.includes('KJ_KEY')) {
        const id = /=== "(A\d+)"/.exec(expression)?.[1];
        return ok({ result: JSON.stringify(state.kjKey === id) });
      }
    }
    return fail('unexpected');
  };
  return { fake, state };
}

const servers = [];
afterEach(async () => {
  while (servers.length) await new Promise((resolve) => servers.pop().close(resolve));
});

async function start(fake) {
  const server = createBridge({ runOrca: fake, allowedOrigins: [ORIGIN], log: () => {} });
  servers.push(server);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  return server.address().port;
}

function request(port, { method = 'POST', path = '/courses', headers = {}, body = '{}' } = {}) {
  return new Promise((resolve, reject) => {
    const payload = body === undefined ? undefined : Buffer.from(body);
    const req = http.request(
      {
        host: '127.0.0.1',
        port,
        method,
        path,
        agent: false,
        headers: Object.fromEntries(
          Object.entries({
            Host: `127.0.0.1:${port}`,
            Origin: ORIGIN,
            'Content-Type': 'application/json',
            ...(payload ? { 'Content-Length': payload.length } : {}),
            ...headers,
          }).filter(([, value]) => value !== undefined),
        ),
      },
      (res) => {
        const chunks = [];
        res.on('data', (c) => chunks.push(c));
        res.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8');
          resolve({ status: res.statusCode, headers: res.headers, text, json: text ? JSON.parse(text) : null });
        });
      },
    );
    req.on('error', reject);
    if (payload) req.write(payload);
    req.end();
  });
}

describe('request guards (no CLI call)', () => {
  it('rejects foreign Host, foreign/missing Origin, wrong content type, bad bodies', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    const cases = [
      [{ headers: { Host: 'evil.example:18743' } }, 403],
      [{ headers: { Host: `localhost:${port}` } }, 403],
      [{ headers: { Origin: 'https://evil.example' } }, 403],
      [{ headers: { Origin: 'http://localhost:5174' } }, 403],
      [{ headers: { Origin: 'null' } }, 403],
      [{ headers: { Origin: undefined } }, 403],
      [{ headers: { 'Content-Type': 'text/plain' } }, 415],
      [{ headers: { 'Content-Type': 'application/x-www-form-urlencoded' } }, 415],
      [{ body: 'not json' }, 400],
      [{ body: '[]' }, 400],
      [{ body: JSON.stringify({ pad: 'x'.repeat(5000) }) }, 413],
      [{ method: 'GET', path: '/courses' }, 405],
      [{ path: '/nope' }, 404],
      [{ path: '/open', body: '{}' }, 400],
      [{ path: '/open', body: JSON.stringify({ id: 'A1; rm -rf /' }) }, 400],
      [{ path: '/open', body: JSON.stringify({ id: 12 }) }, 400],
    ];
    for (const [options, status] of cases) {
      const res = await request(port, options);
      assert.equal(res.status, status, JSON.stringify(options));
      assert.equal(typeof res.json.error, 'string');
    }
    assert.equal(state.calls.length, 0);
  });

  it('answers /open for an id never synced with 404 and no CLI call', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    const res = await request(port, { path: '/open', body: JSON.stringify({ id: LINEAR }) });
    assert.equal(res.status, 404);
    assert.equal(typeof res.json.error, 'string');
    assert.equal(state.calls.length, 0);
  });

  it('handles preflight with exact-origin CORS and private network opt-in', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    const pre = await request(port, {
      method: 'OPTIONS',
      path: '/open',
      body: undefined,
      headers: {
        'Access-Control-Request-Method': 'POST',
        'Access-Control-Request-Headers': 'content-type',
        'Access-Control-Request-Private-Network': 'true',
      },
    });
    assert.equal(pre.status, 204);
    assert.equal(pre.headers['access-control-allow-origin'], ORIGIN);
    assert.equal(pre.headers['access-control-allow-private-network'], 'true');
    assert.match(pre.headers['access-control-allow-methods'], /POST/);
    assert.equal(pre.headers.vary, 'Origin');

    const bad = await request(port, {
      method: 'OPTIONS',
      path: '/open',
      body: undefined,
      headers: { Origin: 'https://evil.example', 'Access-Control-Request-Method': 'POST' },
    });
    assert.equal(bad.status, 403);
    assert.equal(bad.headers['access-control-allow-origin'], undefined);
    assert.equal(state.calls.length, 0);
  });

  it('serves /health without touching the CLI', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    const res = await request(port, { method: 'GET', path: '/health', body: undefined, headers: { Origin: ORIGIN } });
    assert.equal(res.status, 200);
    assert.deepEqual(res.json, { ok: true });
    assert.equal(state.calls.length, 0);
  });
});

describe('course sync and open', () => {
  it('syncs courses then opens one, verifying the landed course', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);

    const list = await request(port);
    assert.equal(list.status, 200);
    assert.equal(list.headers['access-control-allow-origin'], ORIGIN);
    assert.deepEqual(list.json.courses, [
      { id: LINEAR, title: 'Linear Algebra', semester: '2026-2' },
      { id: PHYSICS, title: 'General Physics', semester: '2026-1' },
      { id: 'A2026410000000000', title: 'Odd Term', semester: null },
    ]);
    const syncCalls = state.calls.map((a) => a.slice(0, 2).join(' '));
    assert.deepEqual(syncCalls.slice(0, 2), ['tab list', 'goto --page']);
    assert.ok(state.calls.every((a) => a.includes('--worktree') && a[a.indexOf('--worktree') + 1] === 'current'));

    state.calls.length = 0;
    state.tabs[0].url = 'https://eclass.seoultech.ac.kr/ilos/main/main_form.acl'; // already on main
    const open = await request(port, { path: '/open', body: JSON.stringify({ id: LINEAR }) });
    assert.equal(open.status, 200);
    assert.deepEqual(open.json, { ok: true });
    assert.equal(state.kjKey, LINEAR);
    assert.ok(!state.calls.some((a) => a[0] === 'goto'), 'no navigation needed when already on main');
    const evalCall = state.calls.find((a) => a.join(' ').includes('eclassRoom'));
    assert.ok(evalCall.includes('--expect-url') && evalCall.includes('--page') && evalCall.includes(PAGE));
  });

  it('navigates to main first when the tab sits elsewhere in eclass', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    await request(port);
    state.tabs[0].url = SUBMAIN;
    state.calls.length = 0;
    const open = await request(port, { path: '/open', body: JSON.stringify({ id: PHYSICS }) });
    assert.equal(open.status, 200);
    assert.equal(state.calls.find((a) => a[0] === 'goto')?.[state.calls.find((a) => a[0] === 'goto').indexOf('--url') + 1], MAIN);
  });

  it('reports a mismatch instead of ok when another course opened', async () => {
    const { fake, state } = makeFake();
    const port = await start(fake);
    await request(port);
    state.wrongRoom = true;
    const open = await request(port, { path: '/open', body: JSON.stringify({ id: LINEAR }) });
    assert.equal(open.status, 502);
    assert.equal(typeof open.json.error, 'string');
  });

  it('rejects an overlapping operation with 409', async () => {
    let release;
    const { fake, state } = makeFake({ gate: new Promise((resolve) => (release = resolve)) });
    const port = await start(fake);
    const first = request(port);
    while (state.calls.length === 0) await new Promise((resolve) => setTimeout(resolve, 5));
    const second = await request(port);
    assert.equal(second.status, 409);
    release();
    assert.equal((await first).status, 200);
    assert.equal((await request(port)).status, 200);
  });
});

describe('browser failures', () => {
  it('fails clearly when there is no eclass tab', async () => {
    const { fake } = makeFake({ tabs: [{ browserPageId: PAGE, url: 'https://example.com/' }] });
    const port = await start(fake);
    const res = await request(port);
    assert.equal(res.status, 503);
    assert.match(res.json.error, /eclass 탭/);
  });

  it('fails instead of guessing when several eclass tabs match', async () => {
    const { fake, state } = makeFake({
      tabs: [
        { browserPageId: PAGE, url: MAIN },
        { browserPageId: 'b6ade093-792f-4e46-9644-3c6aa2aaec42', url: MAIN },
      ],
    });
    const port = await start(fake);
    const res = await request(port);
    assert.equal(res.status, 503);
    assert.ok(!state.calls.some((a) => a[0] === 'goto' || a[0] === 'eval'));
  });

  it('ignores look-alike origins when picking a tab', async () => {
    const { fake } = makeFake({
      tabs: [
        { browserPageId: PAGE, url: 'http://eclass.seoultech.ac.kr/ilos/main/main_form.acl' },
        { browserPageId: 'b6ade093-792f-4e46-9644-3c6aa2aaec42', url: 'https://eclass.seoultech.ac.kr.evil.test/ilos/main/main_form.acl' },
      ],
    });
    const port = await start(fake);
    assert.equal((await request(port)).status, 503);
  });

  it('reports an expired login without logging in', async () => {
    const { fake, state } = makeFake({ loggedOut: true });
    const port = await start(fake);
    const res = await request(port);
    assert.equal(res.status, 401);
    assert.match(res.json.error, /로그인/);
    assert.ok(!state.calls.some((a) => a[0] === 'eval'));
  });

  it('does not leak raw CLI output in errors', async () => {
    const port = await start(async () => fail('boom'));
    const res = await request(port);
    assert.equal(res.status, 502);
    assert.doesNotMatch(res.text, /secret detail|boom/);
  });

  it('maps a missing CLI executable to 503', async () => {
    const port = await start(async () => {
      throw Object.assign(new Error('x'), { kind: 'missing' });
    });
    assert.equal((await request(port)).status, 503);
  });
});

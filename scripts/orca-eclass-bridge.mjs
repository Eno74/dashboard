// Temporary local bridge: lets the dashboard timetable open a course in the
// eclass tab that is already logged in inside Orca. It never sees a password or
// cookie; it only drives the existing Orca browser tab through the `orca` CLI
// and reads a few attributes (course id, year, term, title) off the main page.
//
//   node scripts/orca-eclass-bridge.mjs
//
// Listens on http://127.0.0.1:18743 only.
//   GET  /health                       -> {ok:true}                    (no side effects)
//   POST /courses  {}                  -> {courses:[{id,title,semester}]}
//   POST /open     {"id":"A2026..."}   -> {ok:true}   (id must come from the last /courses)
// Errors are {error:string} with a non-2xx status. 404 on /open means the id is
// not known to this process (call /courses first); every other failure uses a
// different status (409 busy, 401 login needed, 503 tab/CLI missing, 502/504 CLI).
//
// ORCA_CLI_COMMAND overrides the executable name/path (default `orca`).
import { execFile } from 'node:child_process';
import http from 'node:http';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

export const DEFAULT_PORT = 18743;
export const DEFAULT_HOST = '127.0.0.1';
export const DEFAULT_ALLOWED_ORIGINS = [
  'http://localhost:5173',
  'http://127.0.0.1:5173',
  'http://localhost:4173',
  'http://127.0.0.1:4173',
  'https://ser8.tail2ba958.ts.net',
];

const ECLASS_ORIGIN = 'https://eclass.seoultech.ac.kr';
const MAIN_PATH = '/ilos/main/main_form.acl';
const MAIN_URL = `${ECLASS_ORIGIN}${MAIN_PATH}`;
const SUBMAIN_URL = `${ECLASS_ORIGIN}/ilos/cls/st/submain/submain_form.acl`;
const SUBMAIN_MARK = 'submain_form.acl';

const MAX_BODY_BYTES = 4096;
const CLI_MAX_BUFFER = 1024 * 1024;
const OPERATION_TIMEOUT_MS = 45_000;
const WAIT_MS = 15_000;
const MAX_COURSES = 300;
const COURSE_ID = /^A\d{1,40}$/;
const PAGE_ID = /^[A-Za-z0-9-]{8,64}$/;
const TERM_BY_ECLASS = { 1: '1', 2: 'summer', 3: '2', 4: 'winter' };
const TITLE_SUFFIX = /\s*강의실\s*들어가기\s*$/;

class BridgeError extends Error {
  constructor(status, message, code) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

const MSG = {
  busy: '다른 eclass 작업이 진행 중입니다. 잠시 후 다시 시도하세요.',
  noTab: 'Orca에 열린 eclass 탭이 없습니다. Orca에서 eclass에 로그인한 탭을 열어 두세요.',
  manyTabs: 'eclass 탭이 둘 이상 열려 있습니다. 하나만 남기고 다시 시도하세요.',
  login: 'eclass 로그인이 만료되었습니다. Orca의 eclass 탭에서 다시 로그인한 뒤 시도하세요.',
  noCards: 'eclass 메인에서 과목 목록을 찾지 못했습니다.',
  unknownId: '알 수 없는 과목입니다. 과목 목록을 먼저 불러오세요.',
  noRoomFn: 'eclass 강의실 이동 기능을 찾지 못했습니다. 로그인 상태를 확인하세요.',
  mismatch: '이동한 강의실이 요청한 과목과 일치하지 않습니다.',
  cliMissing: 'Orca CLI를 실행할 수 없습니다. Orca가 설치되어 있는지 확인하세요.',
  cliTimeout: 'Orca 응답 시간이 초과되었습니다.',
  requestTimeout: '요청 수신 시간이 초과되었습니다.',
  cancelled: '요청이 취소되었습니다.',
  cliFailed: 'Orca 명령이 실패했습니다. Orca가 실행 중인지 확인하세요.',
  cliBadOutput: 'Orca 응답을 해석하지 못했습니다.',
  internal: '브리지 내부 오류입니다.',
};

// ---------------------------------------------------------------- CLI runner

function cliError(kind) {
  const err = new Error(`orca cli ${kind}`);
  err.kind = kind;
  return err;
}

export function resolveCliCommand(value) {
  const command = value === undefined || value === '' ? 'orca' : value;
  // A fixed executable name or path only; execFile never uses a shell.
  if (!/^[^\0-\x1f"'`;&|<>$*?]+$/.test(command)) {
    throw new Error('ORCA_CLI_COMMAND must be a plain executable name or path');
  }
  return command;
}

// Resolves with stdout (orca prints a JSON error envelope on stdout for most
// failures, even with a non-zero exit). Rejects only when nothing usable ran.
export function createCliRunner({ command = resolveCliCommand(process.env.ORCA_CLI_COMMAND), cwd, exec = execFile } = {}) {
  return (args, { timeoutMs = OPERATION_TIMEOUT_MS, signal } = {}) => {
    if (signal?.aborted) return Promise.reject(cliError('cancelled'));
    const { promise, resolve, reject } = Promise.withResolvers();
    let outcome;
    const child = exec(
      command,
      args,
      { cwd, timeout: timeoutMs, signal, killSignal: 'SIGKILL', maxBuffer: CLI_MAX_BUFFER, windowsHide: true, shell: false, encoding: 'utf8' },
      (err, stdout) => {
        outcome = { err, stdout };
      },
    );
    // AbortSignal can invoke execFile's callback before the process exits.
    // Keep the bridge lock until close confirms the command has really stopped.
    child.once('close', () => {
      if (signal?.aborted) return reject(cliError('cancelled'));
      const { err, stdout } = outcome ?? {};
      if (!err && outcome) return resolve(stdout);
      if (err?.code === 'ENOENT') return reject(cliError('missing'));
      if (err?.code === 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER') return reject(cliError('output'));
      if (err?.killed || err?.signal) return reject(cliError('timeout'));
      if (typeof stdout === 'string' && stdout.trim()) return resolve(stdout);
      return reject(cliError('failed'));
    });
    return promise;
  };
}

// ------------------------------------------------------------------- helpers

function normalizeText(value) {
  return String(value).replace(/\s+/g, ' ').trim();
}

function isEclassUrl(value) {
  if (typeof value !== 'string') return false;
  try {
    return new URL(value).origin === ECLASS_ORIGIN;
  } catch {
    return false;
  }
}

function isMainUrl(value) {
  try {
    const u = new URL(value);
    return u.origin === ECLASS_ORIGIN && u.pathname === MAIN_PATH;
  } catch {
    return false;
  }
}

// Course titles come from the page; keep them short and printable.
function cleanTitle(raw) {
  if (typeof raw !== 'string') return null;
  // eslint-disable-next-line no-control-regex
  const title = normalizeText(raw.replace(/[\u0000-\u001f\u007f]/g, ' ').replace(TITLE_SUFFIX, '')).slice(0, 120);
  return title === '' ? null : title;
}

function semesterOf(year, term) {
  if (typeof year !== 'string' || !/^\d{4}$/.test(year)) return null;
  const mapped = typeof term === 'string' ? TERM_BY_ECLASS[term] : undefined;
  return mapped === undefined ? null : `${year}-${mapped}`;
}

function parseJson(text) {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

// ------------------------------------------------------------------- bridge

export function createBridge({
  runOrca = createCliRunner({ cwd: path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..') }),
  allowedOrigins = DEFAULT_ALLOWED_ORIGINS,
  log = (line) => console.error(line),
  now = () => performance.now(),
  setTimer = setTimeout,
  clearTimer = clearTimeout,
} = {}) {
  const origins = new Set(allowedOrigins);
  /** @type {Map<string, {title: string, semester: string | null}>} */
  let known = new Map();
  let busy = false;

  function operation(req, res) {
    const controller = new AbortController();
    const deadline = now() + OPERATION_TIMEOUT_MS;
    let running = false;
    const expire = () => controller.abort(new BridgeError(
      running ? 504 : 408,
      running ? MSG.cliTimeout : MSG.requestTimeout,
      running ? 'operation-timeout' : 'request-timeout',
    ));
    const disconnect = () => controller.abort(new BridgeError(499, MSG.cancelled, 'cancelled'));
    const responseClosed = () => {
      if (!res.writableEnded) disconnect();
    };
    req.once('aborted', disconnect);
    res.once('close', responseClosed);
    const timer = setTimer(expire, OPERATION_TIMEOUT_MS);
    if (req.aborted || res.destroyed) disconnect();
    return {
      signal: controller.signal,
      expire,
      remaining() {
        if (req.aborted || res.destroyed) disconnect();
        const remaining = Math.ceil(deadline - now());
        if (remaining <= 0 && !controller.signal.aborted) expire();
        if (controller.signal.aborted) throw controller.signal.reason;
        return remaining;
      },
      start() {
        this.remaining();
        running = true;
      },
      dispose() {
        clearTimer(timer);
        req.off('aborted', disconnect);
        res.off('close', responseClosed);
      },
    };
  }

  // One orca invocation; returns the success envelope's `result`.
  async function cli(op, args) {
    let out;
    try {
      out = await runOrca(args, { timeoutMs: op.remaining(), signal: op.signal });
      op.remaining();
    } catch (err) {
      op.remaining();
      const kind = err && typeof err === 'object' ? err.kind : undefined;
      if (kind === 'missing') throw new BridgeError(503, MSG.cliMissing, 'cli-missing');
      if (kind === 'timeout') {
        op.expire();
        op.remaining();
      }
      throw new BridgeError(502, MSG.cliFailed, `cli-${typeof kind === 'string' ? kind : 'failed'}`);
    }
    const env = typeof out === 'string' ? parseJson(out) : out;
    if (!env || typeof env !== 'object') throw new BridgeError(502, MSG.cliBadOutput, 'cli-bad-output');
    if (env.ok !== true) {
      const code = env.error && typeof env.error.code === 'string' ? env.error.code : 'unknown';
      throw new BridgeError(502, MSG.cliFailed, `cli-error:${code.slice(0, 60)}`);
    }
    return env.result ?? {};
  }

  // eval payloads arrive as result.result, usually a JSON string.
  async function evalPage(op, page, expectUrl, expression) {
    const result = await cli(op, [
      'eval', '--page', page, '--expect-url', expectUrl, '--worktree', 'current', '--expression', expression, '--json',
    ]);
    const raw = result.result;
    return typeof raw === 'string' ? parseJson(raw) : raw;
  }

  async function listEclassTabs(op) {
    const result = await cli(op, ['tab', 'list', '--worktree', 'current', '--json']);
    const tabs = Array.isArray(result.tabs) ? result.tabs : [];
    return tabs.filter((t) => t && typeof t === 'object' && PAGE_ID.test(String(t.browserPageId)) && isEclassUrl(t.url));
  }

  async function pinTab(op) {
    const tabs = await listEclassTabs(op);
    if (tabs.length === 0) throw new BridgeError(503, MSG.noTab, 'no-tab');
    if (tabs.length > 1) throw new BridgeError(503, MSG.manyTabs, 'many-tabs');
    return { page: String(tabs[0].browserPageId), url: String(tabs[0].url) };
  }

  async function currentUrl(op, page) {
    const tab = (await listEclassTabs(op)).find((t) => t.browserPageId === page);
    return tab ? String(tab.url) : null;
  }

  // Loads the main page and waits for course cards; a non-main landing page
  // after navigation means the session is gone (we never log in ourselves).
  async function loadMain(op, page, { navigate }) {
    if (navigate) await cli(op, ['goto', '--page', page, '--url', MAIN_URL, '--worktree', 'current', '--json']);
    try {
      await cli(op,
        ['wait', '--page', page, '--selector', 'a[kj]', '--timeout', String(Math.min(WAIT_MS, op.remaining())), '--worktree', 'current', '--json'],
      );
    } catch (err) {
      op.remaining();
      const url = await currentUrl(op, page).catch(() => null);
      op.remaining();
      if (url !== null && !isMainUrl(url)) throw new BridgeError(401, MSG.login, 'login-required');
      throw err;
    }
  }

  async function syncCourses(op) {
    const { page } = await pinTab(op);
    await loadMain(op, page, { navigate: true });
    const payload = await evalPage(
      op,
      page,
      MAIN_URL,
      `JSON.stringify(Array.from(document.querySelectorAll('a[kj]')).slice(0, ${MAX_COURSES}).map(a => ({ id: a.getAttribute('kj'), year: a.getAttribute('kj_year'), term: a.getAttribute('kj_term'), title: a.getAttribute('title') })))`,
    );
    if (!Array.isArray(payload)) throw new BridgeError(502, MSG.cliBadOutput, 'bad-courses');
    const next = new Map();
    for (const item of payload) {
      if (!item || typeof item !== 'object') continue;
      const { id } = item;
      if (typeof id !== 'string' || !COURSE_ID.test(id) || next.has(id)) continue;
      const title = cleanTitle(item.title);
      if (title === null) continue;
      next.set(id, { title, semester: semesterOf(item.year, item.term) });
    }
    if (next.size === 0) throw new BridgeError(502, MSG.noCards, 'no-cards');
    known = next;
    return { courses: Array.from(next, ([id, c]) => ({ id, title: c.title, semester: c.semester })) };
  }

  async function openCourse(op, id) {
    const { page, url } = await pinTab(op);
    if (!isEclassUrl(url)) throw new BridgeError(503, MSG.noTab, 'no-tab');
    await loadMain(op, page, { navigate: url !== MAIN_URL });
    const started = await evalPage(
      op,
      page,
      MAIN_URL,
      `(() => { if (typeof window.eclassRoom !== 'function') return JSON.stringify({ started: false }); window.eclassRoom(${JSON.stringify(id)}); return JSON.stringify({ started: true }); })()`,
    );
    if (!started || started.started !== true) throw new BridgeError(502, MSG.noRoomFn, 'no-room-fn');

    await cli(op,
      ['wait', '--page', page, '--url', SUBMAIN_MARK, '--timeout', String(Math.min(WAIT_MS, op.remaining())), '--worktree', 'current', '--json'],
    );
    const check = `Array.from(document.querySelectorAll('input[name="KJ_KEY"]')).some(i => i.value === ${JSON.stringify(id)})`;
    try {
      await cli(op,
        ['wait', '--page', page, '--fn', check, '--timeout', String(Math.min(WAIT_MS, op.remaining())), '--worktree', 'current', '--json'],
      );
    } catch (err) {
      if (err instanceof BridgeError && err.code.startsWith('cli-error')) throw new BridgeError(502, MSG.mismatch, 'mismatch');
      throw err;
    }
    const matched = await evalPage(op, page, SUBMAIN_URL, `JSON.stringify(${check})`);
    if (matched !== true) throw new BridgeError(502, MSG.mismatch, 'mismatch');
    return { ok: true };
  }

  // ------------------------------------------------------------ HTTP layer

  function send(res, status, body, extra = {}) {
    if (res.destroyed || res.writableEnded) return;
    const text = JSON.stringify(body);
    res.writeHead(status, {
      'Content-Type': 'application/json; charset=utf-8',
      'Content-Length': Buffer.byteLength(text),
      'Cache-Control': 'no-store',
      'X-Content-Type-Options': 'nosniff',
      ...extra,
    });
    res.end(text);
  }

  function readBody(req, signal) {
    let abort;
    return new Promise((resolve, reject) => {
      abort = () => reject(signal.reason);
      if (signal.aborted) return abort();
      signal.addEventListener('abort', abort, { once: true });
      const declared = req.headers['content-length'];
      if (declared !== undefined && Number(declared) > MAX_BODY_BYTES) {
        req.resume();
        reject(new BridgeError(413, '요청 본문이 너무 큽니다.', 'too-large'));
        return;
      }
      const chunks = [];
      let size = 0;
      let failed = false;
      req.on('data', (chunk) => {
        if (failed) return;
        size += chunk.length;
        if (size > MAX_BODY_BYTES) {
          failed = true;
          chunks.length = 0;
          reject(new BridgeError(413, '요청 본문이 너무 큽니다.', 'too-large'));
          return;
        }
        chunks.push(chunk);
      });
      req.on('end', () => {
        if (!failed) resolve(Buffer.concat(chunks).toString('utf8'));
      });
      req.on('error', () => {
        if (!failed) reject(new BridgeError(400, '요청을 읽지 못했습니다.', 'read-error'));
      });
    }).finally(() => {
      signal.removeEventListener('abort', abort);
    });
  }

  async function handle(req, res) {
    const port = req.socket.localPort;
    const method = req.method ?? '';
    const origin = req.headers.origin;
    let corsHeaders = {};
    let op;

    try {
      if (req.headers.host !== `${DEFAULT_HOST}:${port}`) throw new BridgeError(403, '허용되지 않은 호스트입니다.', 'bad-host');
      if (origin !== undefined) {
        if (typeof origin !== 'string' || !origins.has(origin)) throw new BridgeError(403, '허용되지 않은 출처입니다.', 'bad-origin');
        corsHeaders = { 'Access-Control-Allow-Origin': origin, Vary: 'Origin' };
      }

      const route = new URL(req.url ?? '/', `http://${DEFAULT_HOST}:${port}`).pathname;
      const isPost = route === '/courses' || route === '/open';
      if (!isPost && route !== '/health') throw new BridgeError(404, '없는 경로입니다.', 'not-found');

      if (method === 'OPTIONS') {
        if (origin === undefined) throw new BridgeError(403, '허용되지 않은 출처입니다.', 'bad-origin');
        const wanted = route === '/health' ? 'GET' : 'POST';
        if (req.headers['access-control-request-method'] !== wanted) {
          throw new BridgeError(405, '허용되지 않은 메서드입니다.', 'bad-method');
        }
        const headers = {
          ...corsHeaders,
          'Access-Control-Allow-Methods': `${wanted}, OPTIONS`,
          'Access-Control-Allow-Headers': 'Content-Type',
          'Access-Control-Max-Age': '600',
          'Cache-Control': 'no-store',
        };
        if (req.headers['access-control-request-private-network'] === 'true') {
          headers['Access-Control-Allow-Private-Network'] = 'true';
        }
        res.writeHead(204, headers);
        res.end();
        return;
      }

      if (route === '/health') {
        if (method !== 'GET') throw new BridgeError(405, '허용되지 않은 메서드입니다.', 'bad-method');
        send(res, 200, { ok: true }, corsHeaders);
        return;
      }

      if (method !== 'POST') throw new BridgeError(405, '허용되지 않은 메서드입니다.', 'bad-method');
      if (origin === undefined) throw new BridgeError(403, '허용되지 않은 출처입니다.', 'bad-origin');
      const contentType = String(req.headers['content-type'] ?? '').split(';')[0].trim().toLowerCase();
      if (contentType !== 'application/json') throw new BridgeError(415, 'Content-Type은 application/json이어야 합니다.', 'bad-type');

      op = operation(req, res);
      const text = await readBody(req, op.signal);
      op.remaining();
      const body = parseJson(text);
      if (!body || typeof body !== 'object' || Array.isArray(body)) throw new BridgeError(400, '본문은 JSON 객체여야 합니다.', 'bad-json');

      let id;
      if (route === '/open') {
        id = body.id;
        if (typeof id !== 'string' || !COURSE_ID.test(id)) throw new BridgeError(400, '과목 id가 올바르지 않습니다.', 'bad-id');
        if (!known.has(id)) throw new BridgeError(404, MSG.unknownId, 'unknown-id');
      }

      if (busy) throw new BridgeError(409, MSG.busy, 'busy');
      op.start();
      busy = true;
      try {
        const result = route === '/courses' ? await syncCourses(op) : await openCourse(op, id);
        op.remaining();
        send(res, 200, result, corsHeaders);
      } finally {
        busy = false;
      }
    } catch (err) {
      const e = err instanceof BridgeError ? err : new BridgeError(500, MSG.internal, 'internal');
      log(`[orca-eclass-bridge] ${method} ${req.url?.split('?')[0] ?? ''} -> ${e.status} ${e.code ?? ''}`);
      const extra = { ...corsHeaders };
      if (e.status === 413 || e.status === 408) extra.Connection = 'close';
      send(res, e.status, { error: e.message }, extra);
    } finally {
      op?.dispose();
    }
  }

  const server = http.createServer((req, res) => {
    void handle(req, res);
  });
  server.requestTimeout = 10_000;
  server.headersTimeout = 5_000;
  server.keepAliveTimeout = 2_000;
  return server;
}

// ------------------------------------------------------------------- entry

const isEntry = process.argv[1] !== undefined && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href;
if (isEntry) {
  const server = createBridge();
  server.on('error', (err) => {
    console.error(`[orca-eclass-bridge] listen failed: ${err && err.code ? err.code : 'error'}`);
    process.exitCode = 1;
  });
  server.listen(DEFAULT_PORT, DEFAULT_HOST, () => {
    console.error(`[orca-eclass-bridge] listening on http://${DEFAULT_HOST}:${DEFAULT_PORT}`);
  });
}

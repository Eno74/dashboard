// Whether this page's server answers at all. When it does not, one banner
// explains it and widgets stay quiet instead of each showing the same error.
//
// A failed request alone does not mean the server is down: the server answers
// 502 itself when an upstream API (Google, Upbit, ...) fails. Such a failure
// only starts a probe of /api/auth/me, which the server answers from its own
// database without any upstream; the server is down when that probe fails too.
import { useSyncExternalStore } from 'react';

const PROBE_PATH = '/api/auth/me';
const PROBE_TIMEOUT_MS = 10_000;
/** What a proxy in front of the server answers while the server itself is not running. */
const GATEWAY_STATUSES: ReadonlySet<number> = new Set([502, 503, 504]);
const UNREACHABLE = '서버에 연결할 수 없습니다.';

export interface ServerReach {
  /** Epoch milliseconds of the failure that started the current outage; null while the server answers. */
  downSince: number | null;
  /** Epoch milliseconds of the failure that started the running probe; null when no probe runs. */
  probingSince: number | null;
  /** The last outage that has ended, in epoch milliseconds. */
  lastOutage: { since: number; until: number } | null;
}

let state: ServerReach = { downSince: null, probingSince: null, lastOutage: null };
let probe: Promise<boolean> | null = null;
const listeners = new Set<() => void>();

function update(next: Partial<ServerReach>): void {
  state = { ...state, ...next };
  for (const listener of listeners) listener();
}

export function getServerReach(): ServerReach {
  return state;
}

export function subscribeServerReach(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function useServerReach(): ServerReach {
  return useSyncExternalStore(subscribeServerReach, getServerReach);
}

/** The message of a request that got no answer; `kind` is the error name (TimeoutError, TypeError, ...). */
export function unreachableMessage(kind: string): string {
  return `${UNREACHABLE} (${kind})`;
}

export function serverErrorMessage(status: number): string {
  return `서버가 오류를 반환했습니다. (HTTP ${status})`;
}

/** Messages a stopped server leaves behind; sources may also turn its gateway errors into their own text. */
function isOutageMessage(message: string): boolean {
  if (message.startsWith(UNREACHABLE)) return true;
  for (const status of GATEWAY_STATUSES) if (message === serverErrorMessage(status)) return true;
  return false;
}

/**
 * True when the shared banner explains this error, so the widget shows a quiet note instead.
 * Any failure recorded since the outage (or the probe that may confirm it) began is covered,
 * including sources' own wording of a gateway error; an older one only when it is about reaching the server.
 * Failures from an outage that has ended stay quiet until their source refreshes.
 */
export function coveredByOutage(error: { message: string; at: number }, reach: ServerReach): boolean {
  const since = reach.downSince ?? reach.probingSince;
  if (since !== null) return error.at >= since || isOutageMessage(error.message);
  const last = reach.lastOutage;
  return last !== null && error.at >= last.since && error.at <= last.until;
}

function markUp(): void {
  if (state.downSince !== null) update({ downSince: null, lastOutage: { since: state.downSince, until: Date.now() } });
}

/** Asks the server whether it answers. Concurrent calls share one probe. Never rejects. */
export function probeServer(): Promise<boolean> {
  if (probe !== null) return probe;
  const startedAt = Date.now();
  update({ probingSince: startedAt });
  probe = (async () => {
    let up: boolean;
    try {
      const response = await fetch(PROBE_PATH, {
        headers: { Accept: 'application/json' },
        credentials: 'same-origin',
        signal: AbortSignal.timeout(PROBE_TIMEOUT_MS),
      });
      // A refused tailnet login (403) is an answer too.
      up = response.status < 500;
    } catch {
      up = false;
    }
    probe = null;
    if (up) {
      update({ probingSince: null });
      markUp();
    } else {
      update({ probingSince: null, downSince: state.downSince ?? startedAt });
    }
    return up;
  })();
  return probe;
}

/** request() reports every answer: a real answer proves the server up, a gateway error needs a probe. */
export function noteServerAnswer(status: number): void {
  if (GATEWAY_STATUSES.has(status)) void probeServer();
  else markUp();
}

/** request() reports a request that got no answer at all. */
export function noteNoAnswer(): void {
  void probeServer();
}

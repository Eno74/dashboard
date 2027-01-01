import { useSyncExternalStore } from 'react';
import { ServerError } from '../lib/api.ts';
import { accountStore, checkSession, getSession, subscribeSession } from '../lib/session.ts';
import { getQuota } from './api.ts';
import type { Snapshot } from './model.ts';

type State = { data: Snapshot; now: number; message: string };
const loading = '한도를 확인하고 있습니다.';
const denied = '승인된 계정과 기기에서만 볼 수 있습니다.';
const offline = '한도를 확인할 수 없습니다.';
const listeners = new Set<() => void>();
let state: State = { data: {}, now: 0, message: loading };
let stop: (() => void) | undefined;

function publish(message: string, data: Snapshot = {}) {
  state = { message, data, now: Date.now() };
  for (const notify of listeners) notify();
}

// One poller across visible instances, including group tabs. Never write readings
// to the ordinary persistent widget cache, even while the device is offline.
function start() {
  let pending: AbortController | null = null;
  let hidden = document.hidden;
  let account: number | null = null;

  function clear(message: string) {
    pending?.abort();
    pending = null;
    account = null;
    publish(message);
  }

  async function refresh() {
    if (hidden || account === null || pending) return;
    const current = new AbortController();
    pending = current;
    try {
      const data = await getQuota(AbortSignal.any([current.signal, AbortSignal.timeout(8000)]));
      if (pending === current) publish('', data);
    } catch (err) {
      if (pending === current) publish(err instanceof ServerError && [403, 404].includes(err.status) ? denied : offline);
    } finally {
      if (pending === current) pending = null;
    }
  }

  function sessionChanged() {
    if (hidden) return;
    const session = getSession();
    if (session.kind !== 'allowed' || accountStore.get()?.id !== session.account.id) {
      clear(session.kind === 'denied' ? denied : session.kind === 'offline' ? offline : loading);
    } else if (account !== session.account.id) {
      clear(loading);
      account = session.account.id;
      void refresh();
    }
  }
  function hide() {
    hidden = true;
    clear(loading);
  }
  function resume() {
    if (document.hidden) hide();
    else if (hidden) {
      hidden = false;
      void checkSession();
    }
  }
  const unsubscribe = subscribeSession(sessionChanged);
  const unwatch = accountStore.subscribe(sessionChanged);
  window.addEventListener('pagehide', hide);
  window.addEventListener('pageshow', resume);
  document.addEventListener('visibilitychange', resume);
  const poll = window.setInterval(refresh, 30_000);
  const clock = window.setInterval(() => {
    if (!hidden && !state.message) publish('', state.data);
  }, 1000);
  sessionChanged();
  return () => {
    unsubscribe();
    unwatch();
    window.removeEventListener('pagehide', hide);
    window.removeEventListener('pageshow', resume);
    document.removeEventListener('visibilitychange', resume);
    window.clearInterval(poll);
    window.clearInterval(clock);
    hide();
  };
}

function subscribe(notify: () => void) {
  listeners.add(notify);
  if (listeners.size === 1) stop = start();
  return () => {
    listeners.delete(notify);
    if (listeners.size === 0) {
      stop?.();
      stop = undefined;
    }
  };
}

export function useQuota() {
  return useSyncExternalStore(subscribe, () => state);
}

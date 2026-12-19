// Which account this browser is. There is no login: the server names the account from the tailnet
// identity of the device (GET /api/auth/me), or refuses a tailnet login it does not allow.
import { useSyncExternalStore } from 'react';
import { getAccount, isAccount } from './api.ts';
import { adoptDeviceLayout, clearAccountCaches } from './cache.ts';
import type { Account } from './model.ts';
import { defineStore, type Store } from './store.ts';
import { useStore } from './useCached.ts';

export type Session =
  | { kind: 'checking' }
  | { kind: 'allowed'; account: Account }
  /** The server does not allow this device's tailnet login. */
  | { kind: 'denied' }
  | { kind: 'offline'; message: string };

export const accountStore: Store<Account | null> = defineStore<Account | null>('dashboard:account', null, (raw) =>
  isAccount(raw) ? { id: raw.id, email: raw.email } : undefined);

let session: Session = { kind: 'checking' };
let checking: Promise<Session> | null = null;
const listeners = new Set<() => void>();

export function getSession(): Session {
  return session;
}

export function subscribeSession(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

function setSession(next: Session): void {
  session = next;
  for (const listener of listeners) listener();
}

export function activeAccount(): Account | null {
  if (session.kind === 'allowed') return session.account;
  if (session.kind === 'denied') return null;
  return accountStore.get();
}

export function canRefresh(): boolean {
  return session.kind === 'allowed' || (session.kind === 'offline' && accountStore.get() !== null);
}

export function checkSession(): Promise<Session> {
  if (checking !== null) return checking;
  checking = (async () => {
    let account: Account | null;
    try {
      account = await getAccount();
    } catch {
      setSession({ kind: 'offline', message: '서버에서 접속 계정을 확인하지 못했습니다. 연결되면 다시 확인합니다.' });
      return session;
    }
    if (account === null) {
      clearAccountCaches();
      accountStore.set(null);
      setSession({ kind: 'denied' });
    } else {
      if (accountStore.get()?.id !== account.id ||
        (session.kind === 'allowed' && session.account.id !== account.id)) clearAccountCaches();
      accountStore.set(account);
      adoptDeviceLayout(account.id);
      setSession({ kind: 'allowed', account });
    }
    return session;
  })().finally(() => {
    checking = null;
  });
  return checking;
}

/** Checks again when another tab stored a different account. */
export function watchSession(): () => void {
  const onStorage = (event: StorageEvent) => {
    if (event.key === accountStore.key || event.key === null) void checkSession();
  };
  const attached = typeof addEventListener === 'function';
  if (attached) addEventListener('storage', onStorage);
  return () => {
    if (attached) removeEventListener('storage', onStorage);
  };
}

export function useActiveAccount(): { session: Session; account: Account | null } {
  const current = useSyncExternalStore(subscribeSession, getSession);
  const stored = useStore(accountStore);
  const account = current.kind === 'allowed' ? current.account : current.kind === 'denied' ? null : stored;
  return { session: current, account };
}

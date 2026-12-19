// Mail accounts listed on this device and the encrypted IMAP app passwords.
// The list lives in localStorage (`dashboard:mailAccounts:<accountId>`) and
// never holds a password. Naver and IMAP app passwords are encrypted with a
// non-extractable AES-GCM key and kept in IndexedDB `dashboard-mail`; the
// plaintext exists only right before `POST /api/mail/imap` (or `.../messages/{uid}`).
// Neither the list nor the passwords are removed when the account changes (docs/data-model.md).
import { getGmailMessage, getMicrosoftMessage, GMAIL_ID_PATTERN, postImapMessage } from './api.ts';
import { removeMailCache } from '../lib/cache.ts';
import { isRecord } from '../lib/guards.ts';
import type { GmailAccount, MailAccount, MailBody, MailBox, MailMessage, MailProvider } from './model.ts';
import { defineStore, type Store } from '../lib/store.ts';

export const MAIL_PROVIDER_NAMES: Record<MailProvider, string> = {
  gmail: 'Gmail',
  microsoft: 'Microsoft',
  naver: '네이버',
  imap: '기타 IMAP',
};

export const NAVER_IMAP_HOST = 'imap.naver.com';

export const MAIL_WEBMAIL_URLS: Record<MailProvider, string | null> = {
  gmail: 'https://mail.google.com/',
  microsoft: 'https://outlook.live.com/mail/',
  naver: 'https://mail.naver.com/',
  imap: null,
};

export const MAIL_PASSWORD_MISSING = '저장된 앱 비밀번호를 읽을 수 없습니다. 메일 화면에서 다시 입력하세요.';

const MAIL_PROVIDERS: readonly unknown[] = ['gmail', 'microsoft', 'naver', 'imap'] satisfies MailProvider[];
const LABEL_MAX = 40;
/** naver and imap together; microsoft is one (one server token per account). */
const IMAP_ACCOUNT_MAX = 10;
/** One entry per connected Gmail; the server keeps at most this many too. */
const GMAIL_ACCOUNT_MAX = 5;
const USERNAME_MAX_BYTES = 320;
const PASSWORD_MAX_BYTES = 1024;
/** Lowercase DNS name with at least two labels; the last label starts with a letter, so IP literals never match. */
const HOST_PATTERN = /^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const CONTROL_PATTERN = /[\r\n\0]/;

const LABEL_INVALID = `이름은 1~${LABEL_MAX}자로 입력하세요.`;
const IMAP_LIMIT = `네이버·IMAP 메일 계정은 합쳐서 ${IMAP_ACCOUNT_MAX}개까지 추가할 수 있습니다.`;
const GMAIL_LIMIT = `Gmail 계정은 ${GMAIL_ACCOUNT_MAX}개까지 추가할 수 있습니다.`;
const GMAIL_DUPLICATE = '이 Gmail 계정은 이미 목록에 있습니다.';
const GMAIL_ID_INVALID = 'Gmail 계정 정보가 올바르지 않습니다.';
const HOST_INVALID = 'IMAP 서버 주소는 imap.example.com 같은 도메인 이름으로 입력하세요.';
const USERNAME_INVALID = '아이디를 입력하세요. 줄바꿈이나 NUL 문자는 넣을 수 없습니다.';
const PASSWORD_INVALID = '앱 비밀번호를 입력하세요. 줄바꿈이나 NUL 문자는 넣을 수 없습니다.';
const PASSWORD_TOO_LONG = '앱 비밀번호가 너무 깁니다.';
const PROVIDER_INVALID = '메일 종류가 올바르지 않습니다.';
const SECRET_UNAVAILABLE = '이 브라우저에 앱 비밀번호를 저장할 수 없습니다.';
const SECRET_NOT_DELETED = '저장된 앱 비밀번호를 지우지 못했습니다.';
const LIST_NOT_SAVED = '브라우저 저장소에 메일 계정을 저장하지 못했습니다.';

function isMailProvider(value: unknown): value is MailProvider {
  return MAIL_PROVIDERS.includes(value);
}

function isLabel(value: string): boolean {
  const length = [...value].length;
  return length >= 1 && length <= LABEL_MAX && value.trim() === value;
}

function isUsername(value: string): boolean {
  return value !== '' && value.trim() === value && new TextEncoder().encode(value).length <= USERNAME_MAX_BYTES &&
    !CONTROL_PATTERN.test(value);
}

function isImapProvider(provider: MailProvider): boolean {
  return provider === 'naver' || provider === 'imap';
}

function isMailAccount(value: unknown): value is MailAccount {
  if (!isRecord(value)) return false;
  const { id, provider, label, host, username } = value;
  if (typeof id !== 'string' || id === '' || !isMailProvider(provider) || typeof label !== 'string' || !isLabel(label) ||
    typeof host !== 'string' || typeof username !== 'string') return false;
  if (provider === 'gmail') return host === '' && GMAIL_ID_PATTERN.test(username);
  if (provider === 'microsoft') return host === '' && username === '';
  if (provider === 'naver' && host !== NAVER_IMAP_HOST) return false;
  return HOST_PATTERN.test(host) && isUsername(username);
}

/** Keeps the valid entries in order; repeated ids, a repeated or sixth gmail and a second microsoft are dropped. */
function parseMailAccounts(raw: unknown): MailAccount[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const ids = new Set<string>();
  const gmailIds = new Set<string>();
  let hasMicrosoft = false;
  let imapCount = 0;
  const accounts: MailAccount[] = [];
  for (const value of raw) {
    if (!isMailAccount(value) || ids.has(value.id)) continue;
    if (isImapProvider(value.provider)) {
      if (imapCount >= IMAP_ACCOUNT_MAX) continue;
      imapCount += 1;
    } else if (value.provider === 'gmail') {
      if (gmailIds.size >= GMAIL_ACCOUNT_MAX || gmailIds.has(value.username)) continue;
      gmailIds.add(value.username);
    } else {
      if (hasMicrosoft) continue;
      hasMicrosoft = true;
    }
    ids.add(value.id);
    const { id, provider, host, username } = value;
    // IMAP entries saved with a typed name now show their address too.
    const label = isImapProvider(provider) ? imapLabel(host, username) : value.label;
    accounts.push({ id, provider, label, host, username });
  }
  return accounts;
}

const NO_MAIL_ACCOUNTS: MailAccount[] = [];
const mailAccountStores = new Map<number, Store<MailAccount[]>>();

export function mailAccountsStoreFor(accountId: number): Store<MailAccount[]> {
  let item = mailAccountStores.get(accountId);
  if (item === undefined) {
    item = defineStore<MailAccount[]>(`dashboard:mailAccounts:${accountId}`, NO_MAIL_ACCOUNTS, parseMailAccounts);
    mailAccountStores.set(accountId, item);
  }
  return item;
}

export interface MailAccountDraft {
  provider: MailProvider;
  /** gmail: its address (trimmed, cut to 40 characters). Ignored for naver and imap, which show their address. */
  label: string;
  host?: string;
  /** IMAP login name; for gmail the connected `GmailAccount.id`. */
  username?: string;
  password?: string;
}

function checkPassword(password: string): void {
  if (password === '' || CONTROL_PATTERN.test(password)) throw new Error(PASSWORD_INVALID);
  if (new TextEncoder().encode(password).length > PASSWORD_MAX_BYTES) throw new Error(PASSWORD_TOO_LONG);
}

/** Throws the Korean reason when the list cannot take this account. */
function checkRoom(accounts: readonly MailAccount[], provider: MailProvider, username: string): void {
  if (isImapProvider(provider)) {
    if (accounts.filter((account) => isImapProvider(account.provider)).length >= IMAP_ACCOUNT_MAX) throw new Error(IMAP_LIMIT);
  } else if (provider === 'gmail') {
    const gmail = accounts.filter((account) => account.provider === 'gmail');
    if (gmail.some((account) => account.username === username)) throw new Error(GMAIL_DUPLICATE);
    if (gmail.length >= GMAIL_ACCOUNT_MAX) throw new Error(GMAIL_LIMIT);
  } else if (accounts.some((account) => account.provider === provider)) {
    throw new Error(`${MAIL_PROVIDER_NAMES[provider]} 계정은 하나만 추가할 수 있습니다.`);
  }
}

/** A label from a mail address: trimmed and cut to the label limit. */
function addressLabel(email: string): string {
  return [...email.trim()].slice(0, LABEL_MAX).join('').trim();
}

/**
 * The address an IMAP login stands for: the login itself when it has an `@`, else login@domain,
 * where the domain is the host without a leading `imap.` or `mail.` (`imap.naver.com` → `naver.com`).
 */
export function imapAddress(host: string, username: string): string {
  return username.includes('@') ? username : `${username}@${host.replace(/^(?:imap|mail)\./, '')}`;
}

function imapLabel(host: string, username: string): string {
  return addressLabel(imapAddress(host, username)) || MAIL_PROVIDER_NAMES.imap;
}

function newId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = ((bytes[6] ?? 0) & 0x0f) | 0x40;
  bytes[8] = ((bytes[8] ?? 0) & 0x3f) | 0x80;
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

/**
 * Validates the draft, stores an IMAP password encrypted first, then appends the account.
 * Throws an Error with a Korean message; on failure nothing stays saved.
 */
export async function addMailAccount(accountId: number, draft: MailAccountDraft): Promise<MailAccount> {
  const { provider } = draft;
  if (!isMailProvider(provider)) throw new Error(PROVIDER_INVALID);
  const label = provider === 'gmail' ? addressLabel(draft.label) : draft.label.trim();
  if (!isImapProvider(provider) && !isLabel(label)) throw new Error(LABEL_INVALID);
  let host = '';
  let username = '';
  const password = draft.password ?? '';
  if (isImapProvider(provider)) {
    host = provider === 'naver' ? NAVER_IMAP_HOST : (draft.host ?? '').trim().toLowerCase();
    if (!HOST_PATTERN.test(host)) throw new Error(HOST_INVALID);
    username = (draft.username ?? '').trim();
    if (!isUsername(username)) throw new Error(USERNAME_INVALID);
    checkPassword(password);
  }
  if (provider === 'gmail') {
    username = draft.username ?? '';
    if (!GMAIL_ID_PATTERN.test(username)) throw new Error(GMAIL_ID_INVALID);
  }
  const store = mailAccountsStoreFor(accountId);
  checkRoom(store.get(), provider, username);
  const account: MailAccount = {
    id: newId(), provider, label: isImapProvider(provider) ? imapLabel(host, username) : label, host, username,
  };
  if (isImapProvider(provider)) await savePassword(account.id, password);
  // Another add may have finished while the password was being stored.
  const accounts = store.get();
  try {
    checkRoom(accounts, provider, username);
    if (!store.set([...accounts, account])) {
      store.set(accounts);
      throw new Error(LIST_NOT_SAVED);
    }
  } catch (error) {
    if (isImapProvider(provider)) await deleteSecret(account.id).catch(() => undefined);
    throw error;
  }
  return account;
}

/** Replaces the stored app password of a naver or imap account. */
export async function updateMailPassword(id: string, password: string): Promise<void> {
  checkPassword(password);
  await savePassword(id, password);
}

/** Removes the account from the list, then its cached summary and stored password. */
export async function removeMailAccount(accountId: number, id: string): Promise<void> {
  const store = mailAccountsStoreFor(accountId);
  store.set(store.get().filter((account) => account.id !== id));
  removeMailCache(id);
  await deleteSecret(id);
}

/**
 * Appends a gmail entry (label = its address) for every connected Gmail the list lacks and returns the added ones.
 * Entries the server no longer has stay, so their section shows the reconnect state.
 */
export function syncGmailAccounts(accountId: number, connected: readonly GmailAccount[]): MailAccount[] {
  const store = mailAccountsStoreFor(accountId);
  const accounts = store.get();
  const gmailIds = new Set(accounts.filter((account) => account.provider === 'gmail').map((account) => account.username));
  const added: MailAccount[] = [];
  for (const { id, email } of connected) {
    if (gmailIds.size >= GMAIL_ACCOUNT_MAX) break;
    if (!GMAIL_ID_PATTERN.test(id) || gmailIds.has(id)) continue;
    const label = addressLabel(email);
    gmailIds.add(id);
    added.push({ id: newId(), provider: 'gmail', label: isLabel(label) ? label : MAIL_PROVIDER_NAMES.gmail, host: '', username: id });
  }
  if (added.length === 0) return added;
  if (!store.set([...accounts, ...added])) {
    store.set(accounts);
    throw new Error(LIST_NOT_SAVED);
  }
  return added;
}

/** The decrypted app password; null when none is stored, the key is gone or decryption fails. */
export async function readMailPassword(id: string): Promise<string | null> {
  try {
    const db = await openDb();
    try {
      const key = await readKey(db);
      if (key === null) return null;
      const record: unknown = await requestResult(db.transaction(SECRETS, 'readonly').objectStore(SECRETS).get(id));
      if (!isRecord(record) || !(record.iv instanceof Uint8Array) || record.iv.length !== IV_BYTES ||
        !(record.data instanceof ArrayBuffer)) return null;
      const plain = await crypto.subtle.decrypt(
        { name: 'AES-GCM', iv: new Uint8Array(record.iv), additionalData: secretAad(id) }, key, record.data);
      return new TextDecoder('utf-8', { fatal: true }).decode(plain);
    } finally {
      db.close();
    }
  } catch {
    return null;
  }
}

/** The full body of one message of this mail account, from the provider that listed it. */
export async function fetchMailBody(account: MailAccount, messageId: string): Promise<MailBody> {
  if (account.provider === 'gmail') return getGmailMessage(account.username, messageId);
  if (account.provider === 'microsoft') return getMicrosoftMessage(messageId);
  const password = await readMailPassword(account.id);
  if (password === null) throw new Error(MAIL_PASSWORD_MISSING);
  return postImapMessage({ host: account.host, username: account.username, password }, messageId);
}

// ---- IndexedDB secrets ----

const DB_NAME = 'dashboard-mail';
const KEYS = 'keys';
const SECRETS = 'secrets';
const MAIN_KEY = 'main';
const IV_BYTES = 12;

/** Binds a ciphertext to its account, so ciphertexts cannot be swapped between accounts. */
function secretAad(id: string) {
  return new TextEncoder().encode(`dashboard-mail:${id}`);
}

function requestResult<T>(request: IDBRequest<T>): Promise<T> {
  const { promise, resolve, reject } = Promise.withResolvers<T>();
  request.onsuccess = () => resolve(request.result);
  request.onerror = () => reject(request.error);
  return promise;
}

function transactionDone(transaction: IDBTransaction): Promise<void> {
  const { promise, resolve, reject } = Promise.withResolvers<void>();
  transaction.oncomplete = () => resolve();
  transaction.onerror = () => reject(transaction.error);
  transaction.onabort = () => reject(transaction.error);
  return promise;
}

function openDb(): Promise<IDBDatabase> {
  const factory = globalThis.indexedDB;
  if (factory === undefined) return Promise.reject(new Error(SECRET_UNAVAILABLE));
  const { promise, resolve, reject } = Promise.withResolvers<IDBDatabase>();
  const request = factory.open(DB_NAME, 1);
  request.onupgradeneeded = () => {
    const db = request.result;
    if (!db.objectStoreNames.contains(KEYS)) db.createObjectStore(KEYS);
    if (!db.objectStoreNames.contains(SECRETS)) db.createObjectStore(SECRETS);
  };
  request.onsuccess = () => {
    const db = request.result;
    // A newer version opened in another tab must not stay blocked by this connection.
    db.onversionchange = () => db.close();
    resolve(db);
  };
  request.onerror = () => reject(request.error);
  return promise;
}

async function readKey(db: IDBDatabase): Promise<CryptoKey | null> {
  const key: unknown = await requestResult(db.transaction(KEYS, 'readonly').objectStore(KEYS).get(MAIN_KEY));
  return key instanceof CryptoKey ? key : null;
}

/** The main key, created on first use. Two tabs creating it at once both end up with the one stored first. */
async function mainKey(db: IDBDatabase): Promise<CryptoKey> {
  const existing = await readKey(db);
  if (existing !== null) return existing;
  const fresh = await crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt']);
  const transaction = db.transaction(KEYS, 'readwrite');
  const keys = transaction.objectStore(KEYS);
  let chosen: CryptoKey = fresh;
  const current = keys.get(MAIN_KEY);
  current.onsuccess = () => {
    if (current.result instanceof CryptoKey) chosen = current.result;
    else keys.put(fresh, MAIN_KEY);
  };
  await transactionDone(transaction);
  return chosen;
}

async function savePassword(id: string, password: string): Promise<void> {
  let db: IDBDatabase;
  try {
    db = await openDb();
  } catch {
    throw new Error(SECRET_UNAVAILABLE);
  }
  try {
    const key = await mainKey(db);
    const iv = crypto.getRandomValues(new Uint8Array(IV_BYTES));
    const plain = new TextEncoder().encode(password);
    let data: ArrayBuffer;
    try {
      data = await crypto.subtle.encrypt({ name: 'AES-GCM', iv, additionalData: secretAad(id) }, key, plain);
    } finally {
      plain.fill(0);
    }
    const transaction = db.transaction(SECRETS, 'readwrite');
    transaction.objectStore(SECRETS).put({ iv, data }, id);
    await transactionDone(transaction);
  } catch {
    throw new Error(SECRET_UNAVAILABLE);
  } finally {
    db.close();
  }
}

/** Nothing to delete when this browser has no IndexedDB: no password could have been stored. */
async function deleteSecret(id: string): Promise<void> {
  if (globalThis.indexedDB === undefined) return;
  try {
    const db = await openDb();
    try {
      const transaction = db.transaction(SECRETS, 'readwrite');
      transaction.objectStore(SECRETS).delete(id);
      await transactionDone(transaction);
    } finally {
      db.close();
    }
  } catch {
    throw new Error(SECRET_NOT_DELETED);
  }
}

// ---- reading ----

function receivedAt(message: MailMessage): number {
  const time = message.date === null ? Number.NaN : Date.parse(message.date);
  return Number.isNaN(time) ? Number.NEGATIVE_INFINITY : time;
}

/** Messages of all accounts merged, newest first (unknown dates last, ties in account order), at most `limit`. */
export function sortedRecentMail(
  accounts: MailAccount[],
  boxes: Map<string, MailBox | null>,
  limit: number,
): { account: MailAccount; message: MailMessage }[] {
  const merged: { account: MailAccount; message: MailMessage; at: number }[] = [];
  for (const account of accounts) {
    for (const message of boxes.get(account.id)?.messages ?? []) merged.push({ account, message, at: receivedAt(message) });
  }
  merged.sort((a, b) => (a.at === b.at ? 0 : a.at > b.at ? -1 : 1));
  return merged.slice(0, Math.max(0, limit)).map(({ account, message }) => ({ account, message }));
}

export type MailDateGroup = '오늘' | '어제' | '이번 주' | '이전' | '날짜 없음';

/** Local midnight `days` days after the day of `at`. */
function localDayStart(at: Date, days = 0): number {
  return new Date(at.getFullYear(), at.getMonth(), at.getDate() + days).getTime();
}

/** Inbox heading of a receive time in browser local time. Weeks start on Monday; a time after now counts as today. */
export function mailDateGroup(date: string | null, now: Date): MailDateGroup {
  const at = date === null ? Number.NaN : Date.parse(date);
  if (Number.isNaN(at)) return '날짜 없음';
  if (at >= localDayStart(now)) return '오늘';
  if (at >= localDayStart(now, -1)) return '어제';
  if (at >= localDayStart(now, -((now.getDay() + 6) % 7))) return '이번 주';
  return '이전';
}

/** Runs of entries under one heading; `entries` come newest first, as from sortedRecentMail. */
export function groupMailByDate<T extends { message: MailMessage }>(
  entries: readonly T[],
  now: Date,
): { group: MailDateGroup; entries: T[] }[] {
  const groups: { group: MailDateGroup; entries: T[] }[] = [];
  for (const entry of entries) {
    const group = mailDateGroup(entry.message.date, now);
    const last = groups.at(-1);
    if (last?.group === group) last.entries.push(entry);
    else groups.push({ group, entries: [entry] });
  }
  return groups;
}

/** Message list time: HH:MM today, M/D this year, yyyy.M.D before; '' without a date. */
export function listMailTime(date: string | null, now: Date): string {
  const at = date === null ? null : new Date(date);
  if (at === null || Number.isNaN(at.getTime())) return '';
  if (mailDateGroup(date, now) === '오늘') {
    return `${String(at.getHours()).padStart(2, '0')}:${String(at.getMinutes()).padStart(2, '0')}`;
  }
  const day = `${at.getMonth() + 1}/${at.getDate()}`;
  return at.getFullYear() === now.getFullYear() ? day : `${at.getFullYear()}.${at.getMonth() + 1}.${at.getDate()}`;
}

export interface MailConnectResult {
  result: 'ok' | 'denied' | 'failed';
  provider: 'gmail' | 'microsoft';
}

/** Reads and strips the `mail` and `provider` query parameters the Gmail and Microsoft callbacks add. */
export function consumeMailConnectResult(): MailConnectResult | null {
  const params = new URLSearchParams(location.search);
  const result = params.get('mail');
  if (result === null) return null;
  const provider = params.get('provider');
  params.delete('mail');
  params.delete('provider');
  const search = params.toString();
  history.replaceState(history.state, '', location.pathname + (search ? `?${search}` : '') + location.hash);
  if (result !== 'ok' && result !== 'denied' && result !== 'failed') return null;
  return provider === 'gmail' || provider === 'microsoft' ? { result, provider } : null;
}

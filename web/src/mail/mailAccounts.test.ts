import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import { getMailCache } from '../lib/cache.ts';
import {
  addMailAccount,
  consumeMailConnectResult,
  groupMailByDate,
  listMailTime,
  mailAccountsStoreFor,
  mailDateGroup,
  NAVER_IMAP_HOST,
  readMailPassword,
  removeMailAccount,
  sortedRecentMail,
  syncGmailAccounts,
  updateMailPassword,
} from './mailAccounts.ts';
import type { MailAccount, MailBox, MailMessage } from './model.ts';

const ACCOUNT_ID = 3;
const gmail: MailAccount = {
  id: '11111111-1111-4111-8111-111111111111', provider: 'gmail', label: 'Gmail', host: '', username: '1234567890',
};
const naver: MailAccount = {
  id: '22222222-2222-4222-8222-222222222222', provider: 'naver', label: 'someone@naver.com', host: NAVER_IMAP_HOST, username: 'someone',
};

function message(id: string, date: string | null): MailMessage {
  return { id, from: 'Sender', fromAddress: 'sender@example.com', subject: `subject ${id}`, preview: '', date, unread: true, url: '' };
}

beforeEach(() => {
  vi.stubGlobal('localStorage', memoryStorage());
  vi.stubGlobal('location', { pathname: '/', search: '', hash: '#/mail' });
  vi.stubGlobal('history', { state: { page: 1 }, replaceState: vi.fn() });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('addMailAccount validation', () => {
  it('stores a trimmed gmail account with its Google id and no host or password', async () => {
    const added = await addMailAccount(ACCOUNT_ID, {
      provider: 'gmail', label: '  school@example.com  ', username: '1234567890', password: 'ignored',
    });
    expect(added).toMatchObject({ provider: 'gmail', label: 'school@example.com', host: '', username: '1234567890' });
    expect(added.id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([added]);
    expect(localStorage.getItem(`dashboard:mailAccounts:${ACCOUNT_ID}`)).not.toContain('ignored');
  });

  it('cuts a long gmail address label to 40 characters', async () => {
    const added = await addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: `${'a'.repeat(45)}@example.com`, username: '1' });
    expect(added.label).toBe('a'.repeat(40));
  });

  it.each([undefined, '', 'abc', '12 34', '1'.repeat(65)])('rejects the gmail id %j', async (username) => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: 'x', username }))
      .rejects.toThrow('Gmail 계정 정보가 올바르지 않습니다.');
  });

  it.each(['', '   ', 'a'.repeat(41)])('rejects the label %j', async (label) => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'microsoft', label })).rejects.toThrow('이름은 1~40자로 입력하세요.');
  });

  it('accepts a 40-character label counted by characters', async () => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'microsoft', label: '메'.repeat(40) })).resolves.toMatchObject({
      provider: 'microsoft',
    });
  });

  it('takes several gmail accounts but rejects a repeated one and a sixth', async () => {
    for (const username of ['1', '2', '3', '4', '5']) await addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: username, username });
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: 'again', username: '3' }))
      .rejects.toThrow('이미 목록에 있습니다');
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: 'six', username: '6' })).rejects.toThrow('5개까지');
    expect(mailAccountsStoreFor(ACCOUNT_ID).get().map((mail) => mail.username)).toEqual(['1', '2', '3', '4', '5']);
  });

  it.each(['localhost', '192.168.0.10', '[::1]', 'imap.example.com:993', 'imap_mail.example.com', 'imap.-bad.com', ''])(
    'rejects the IMAP host %j', async (host) => {
      await expect(addMailAccount(ACCOUNT_ID, { provider: 'imap', label: 'x', host, username: 'me', password: 'pw' }))
        .rejects.toThrow('도메인 이름');
    });

  it.each(['pw\r\nA1 LOGOUT', 'pw\n', 'pw\0', ''])('rejects the password %j', async (password) => {
    await expect(addMailAccount(ACCOUNT_ID, {
      provider: 'imap', label: 'x', host: 'imap.example.com', username: 'me', password,
    })).rejects.toThrow('앱 비밀번호를 입력하세요.');
  });

  it('rejects a username with a line break', async () => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'naver', label: 'x', username: 'a\nb', password: 'pw' }))
      .rejects.toThrow('아이디를 입력하세요.');
  });

  it('saves nothing when the password cannot be stored in this browser', async () => {
    await expect(addMailAccount(ACCOUNT_ID, {
      provider: 'imap', label: '회사', host: 'IMAP.Example.COM', username: 'me', password: 'pw',
    })).rejects.toThrow('이 브라우저에 앱 비밀번호를 저장할 수 없습니다.');
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([]);
  });

  it('rejects an invalid replacement password before touching storage', async () => {
    await expect(updateMailPassword(naver.id, 'a\r\nb')).rejects.toThrow('앱 비밀번호를 입력하세요.');
  });
});

describe('stored mail account list', () => {
  it('drops malformed entries and keeps the order of the rest', () => {
    const imap: MailAccount = {
      id: '33333333-3333-4333-8333-333333333333', provider: 'imap', label: 'work', host: 'imap.example.com', username: 'me',
    };
    localStorage.setItem(`dashboard:mailAccounts:${ACCOUNT_ID}`, JSON.stringify([
      naver,
      { ...gmail, password: 'leaked' },
      { id: 'x', provider: 'yahoo', label: 'y', host: '', username: '' },
      { ...imap, host: '10.0.0.1' },
      { ...naver, id: '44444444-4444-4444-8444-444444444444', host: 'imap.example.com' },
      { ...gmail, id: '55555555-5555-4555-8555-555555555555' },
      { ...gmail, label: '' },
      imap,
      naver,
      { ...gmail, id: '66666666-6666-4666-8666-666666666666', username: '' },
      'junk',
    ]));
    // A typed IMAP name from before is replaced by the address.
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([naver, gmail, { ...imap, label: 'me@example.com' }]);
  });

  it('labels IMAP entries by address: the login when it has @, else login@domain without imap./mail.', () => {
    const entry = (host: string, username: string) => ({ ...naver, provider: 'imap', host, username, label: 'old' });
    localStorage.setItem(`dashboard:mailAccounts:${ACCOUNT_ID}`, JSON.stringify([
      { ...naver, label: '네이버' },
      { ...entry('mail.example.org', 'me@corp.example'), id: '77777777-7777-4777-8777-777777777777' },
      { ...entry('mail.example.org', 'me'), id: '88888888-8888-4888-8888-888888888888' },
    ]));
    expect(mailAccountsStoreFor(ACCOUNT_ID).get().map((account) => account.label))
      .toEqual(['someone@naver.com', 'me@corp.example', 'me@example.org']);
  });

  it('falls back to an empty list when the stored value is not a list', () => {
    localStorage.setItem(`dashboard:mailAccounts:${ACCOUNT_ID}`, JSON.stringify({ accounts: [gmail] }));
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([]);
  });

  it('keeps at most five gmail accounts', () => {
    const stored = ['1', '2', '3', '4', '5', '6'].map((username, index) => ({
      ...gmail, id: `0000000${index}-0000-4000-8000-000000000000`, username,
    }));
    localStorage.setItem(`dashboard:mailAccounts:${ACCOUNT_ID}`, JSON.stringify(stored));
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual(stored.slice(0, 5));
  });

  it('removes an account together with its cached summary', async () => {
    mailAccountsStoreFor(ACCOUNT_ID).set([gmail, naver]);
    getMailCache(naver.id).set({ data: { unread: 1, messages: [] }, fetchedAt: 1, error: null });

    await removeMailAccount(ACCOUNT_ID, naver.id);

    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([gmail]);
    expect(localStorage.getItem(`dashboard:cache:mail:${naver.id}`)).toBeNull();
    expect(getMailCache(naver.id).get().data).toBeNull();
  });

  it('reads no password when this browser has no IndexedDB', async () => {
    await expect(readMailPassword(naver.id)).resolves.toBeNull();
  });
});

describe('syncGmailAccounts', () => {
  it('adds only the connected Gmail the list lacks, labelled by address, and keeps the rest', () => {
    const stale: MailAccount = { ...gmail, id: '77777777-7777-4777-8777-777777777777', username: '999' };
    mailAccountsStoreFor(ACCOUNT_ID).set([gmail, naver, stale]);

    const added = syncGmailAccounts(ACCOUNT_ID, [
      { id: gmail.username, email: 'old@example.com' },
      { id: '42', email: ' new@example.com ' },
    ]);

    expect(added).toEqual([expect.objectContaining({ provider: 'gmail', label: 'new@example.com', host: '', username: '42' })]);
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([gmail, naver, stale, ...added]);
    expect(syncGmailAccounts(ACCOUNT_ID, [{ id: '42', email: 'new@example.com' }])).toEqual([]);
  });

  it('stops at five gmail accounts', () => {
    const connected = ['1', '2', '3', '4', '5', '6'].map((id) => ({ id, email: `${id}@example.com` }));
    expect(syncGmailAccounts(ACCOUNT_ID, connected).map((mail) => mail.username)).toEqual(['1', '2', '3', '4', '5']);
  });
});

describe('sortedRecentMail', () => {
  it('merges all accounts newest first, unknown dates last, up to the limit', () => {
    const boxes = new Map<string, MailBox | null>([
      [gmail.id, { unread: 2, messages: [message('g1', '2026-11-20T09:00:00Z'), message('g2', null)] }],
      [naver.id, { unread: null, messages: [message('n1', '2026-11-20T18:30:00+09:00'), message('n2', '2026-11-19T00:00:00Z')] }],
    ]);

    const all = sortedRecentMail([gmail, naver], boxes, 10);
    expect(all.map(({ account, message: m }) => `${account.id === gmail.id ? 'g' : 'n'}:${m.id}`))
      .toEqual(['n:n1', 'g:g1', 'n:n2', 'g:g2']);
    expect(sortedRecentMail([gmail, naver], boxes, 2).map(({ message: m }) => m.id)).toEqual(['n1', 'g1']);
    expect(sortedRecentMail([gmail, naver], boxes, 0)).toEqual([]);
  });

  it('skips accounts without a box and boxes of unlisted accounts', () => {
    const boxes = new Map<string, MailBox | null>([
      [gmail.id, null],
      ['unlisted', { unread: 1, messages: [message('u1', '2026-11-20T00:00:00Z')] }],
    ]);
    expect(sortedRecentMail([gmail, naver], boxes, 2)).toEqual([]);
  });
});

describe('mail date groups', () => {
  // Wednesday 2026-11-18 10:00 local time; that week starts on Monday 11-16.
  const now = new Date(2026, 10, 18, 10, 0);
  const local = (year: number, month: number, day: number, hour = 0, minute = 0) =>
    new Date(year, month, day, hour, minute).toISOString();

  it('names local days, the Monday week, older mail and missing dates', () => {
    expect(mailDateGroup(local(2026, 10, 18), now)).toBe('오늘');
    expect(mailDateGroup(local(2026, 10, 18, 23), now)).toBe('오늘');
    expect(mailDateGroup(local(2026, 10, 17, 23, 59), now)).toBe('어제');
    expect(mailDateGroup(local(2026, 10, 17), now)).toBe('어제');
    expect(mailDateGroup(local(2026, 10, 16), now)).toBe('이번 주');
    expect(mailDateGroup(local(2026, 10, 15, 23, 59), now)).toBe('이전');
    expect(mailDateGroup(null, now)).toBe('날짜 없음');
    expect(mailDateGroup('not a date', now)).toBe('날짜 없음');
  });

  it('puts Sunday under yesterday on a Monday', () => {
    const monday = new Date(2026, 10, 16, 9, 0);
    expect(mailDateGroup(local(2026, 10, 15, 12), monday)).toBe('어제');
    expect(mailDateGroup(local(2026, 10, 14, 12), monday)).toBe('이전');
  });

  it('groups runs of newest-first entries in order', () => {
    const entries = [
      message('a', local(2026, 10, 18, 9)), message('b', local(2026, 10, 18, 8)), message('c', local(2026, 10, 16, 8)),
      message('d', local(2025, 0, 1)), message('e', null),
    ].map((m) => ({ account: gmail, message: m }));
    expect(groupMailByDate(entries, now).map(({ group, entries: run }) => [group, run.map(({ message: m }) => m.id)]))
      .toEqual([['오늘', ['a', 'b']], ['이번 주', ['c']], ['이전', ['d']], ['날짜 없음', ['e']]]);
    expect(groupMailByDate([], now)).toEqual([]);
  });

  it('shows the time today, month and day this year and the full date before', () => {
    expect(listMailTime(local(2026, 10, 18, 9, 5), now)).toBe('09:05');
    expect(listMailTime(local(2026, 10, 17, 21), now)).toBe('11/17');
    expect(listMailTime(local(2025, 2, 4, 12), now)).toBe('2025.3.4');
    expect(listMailTime(null, now)).toBe('');
    expect(listMailTime('not a date', now)).toBe('');
  });
});

describe('consumeMailConnectResult', () => {
  it.each(['ok', 'denied', 'failed'] as const)('returns %s with its provider once and keeps the rest of the URL', (result) => {
    vi.stubGlobal('location', { pathname: '/', search: `?mail=${result}&provider=gmail&keep=1`, hash: '#/mail' });
    expect(consumeMailConnectResult()).toEqual({ result, provider: 'gmail' });
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/?keep=1#/mail');
  });

  it('reads a Microsoft result', () => {
    vi.stubGlobal('location', { pathname: '/', search: '?mail=ok&provider=microsoft', hash: '#/mail' });
    expect(consumeMailConnectResult()).toEqual({ result: 'ok', provider: 'microsoft' });
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/#/mail');
  });

  it.each(['?mail=weird&provider=gmail', '?mail=ok', '?mail=ok&provider=yahoo'])('strips %s and returns null', (search) => {
    vi.stubGlobal('location', { pathname: '/', search, hash: '#/mail' });
    expect(consumeMailConnectResult()).toBeNull();
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/#/mail');
  });

  it('leaves the URL alone without a result', () => {
    expect(consumeMailConnectResult()).toBeNull();
    expect(history.replaceState).not.toHaveBeenCalled();
  });
});

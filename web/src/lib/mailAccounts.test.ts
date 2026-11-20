import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import { getMailCache } from './cache.ts';
import {
  addMailAccount,
  consumeMailConnectResult,
  mailAccountsStoreFor,
  NAVER_IMAP_HOST,
  readMailPassword,
  removeMailAccount,
  sortedRecentMail,
  updateMailPassword,
} from './mailAccounts.ts';
import type { MailAccount, MailBox, MailMessage } from './model.ts';

const ACCOUNT_ID = 3;
const gmail: MailAccount = { id: '11111111-1111-4111-8111-111111111111', provider: 'gmail', label: 'Gmail', host: '', username: '' };
const naver: MailAccount = {
  id: '22222222-2222-4222-8222-222222222222', provider: 'naver', label: '네이버', host: NAVER_IMAP_HOST, username: 'someone',
};

function message(id: string, date: string | null): MailMessage {
  return { id, from: 'Sender', subject: `subject ${id}`, date, unread: true, url: '' };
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
  it('stores a trimmed gmail account without host, username or password', async () => {
    const added = await addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: '  학교 메일  ', password: 'ignored' });
    expect(added).toMatchObject({ provider: 'gmail', label: '학교 메일', host: '', username: '' });
    expect(added.id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([added]);
    expect(localStorage.getItem(`dashboard:mailAccounts:${ACCOUNT_ID}`)).not.toContain('ignored');
  });

  it.each(['', '   ', 'a'.repeat(41)])('rejects the label %j', async (label) => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'gmail', label })).rejects.toThrow('이름은 1~40자로 입력하세요.');
  });

  it('accepts a 40-character label counted by characters', async () => {
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'microsoft', label: '메'.repeat(40) })).resolves.toMatchObject({
      provider: 'microsoft',
    });
  });

  it('rejects a second gmail account', async () => {
    await addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: 'one' });
    await expect(addMailAccount(ACCOUNT_ID, { provider: 'gmail', label: 'two' })).rejects.toThrow('Gmail 계정은 하나만');
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toHaveLength(1);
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
      'junk',
    ]));
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([naver, gmail, imap]);
  });

  it('falls back to an empty list when the stored value is not a list', () => {
    localStorage.setItem(`dashboard:mailAccounts:${ACCOUNT_ID}`, JSON.stringify({ accounts: [gmail] }));
    expect(mailAccountsStoreFor(ACCOUNT_ID).get()).toEqual([]);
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

describe('consumeMailConnectResult', () => {
  it.each(['ok', 'denied', 'failed'] as const)('returns %s once and keeps the rest of the URL', (result) => {
    vi.stubGlobal('location', { pathname: '/', search: `?mail=${result}&keep=1`, hash: '#/mail' });
    expect(consumeMailConnectResult()).toBe(result);
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/?keep=1#/mail');
  });

  it('strips an unknown value and returns null', () => {
    vi.stubGlobal('location', { pathname: '/', search: '?mail=weird', hash: '#/mail' });
    expect(consumeMailConnectResult()).toBeNull();
    expect(history.replaceState).toHaveBeenCalledWith({ page: 1 }, '', '/#/mail');
  });

  it('leaves the URL alone without a result', () => {
    expect(consumeMailConnectResult()).toBeNull();
    expect(history.replaceState).not.toHaveBeenCalled();
  });
});

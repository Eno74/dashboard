import { type FormEvent, type MouseEvent, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import {
  disconnectGmail, disconnectMicrosoftMail, GMAIL_CONNECT_URL, getGmailAccounts, MAIL_LOGIN_FAILED, MAIL_NOT_CONNECTED,
  MICROSOFT_MAIL_CONNECT_URL,
} from '../lib/api.ts';
import { getMailCache } from '../lib/cache.ts';
import {
  addMailAccount, consumeMailConnectResult, MAIL_PASSWORD_MISSING, MAIL_PROVIDER_NAMES, MAIL_WEBMAIL_URLS,
  type MailAccountDraft, mailAccountsStoreFor, NAVER_IMAP_HOST, removeMailAccount, syncGmailAccounts, updateMailPassword,
} from '../lib/mailAccounts.ts';
import type { MailAccount, MailMessage, MailProvider } from '../lib/model.ts';
import { surfaceToDashboard, useDiveArrival } from '../lib/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';

const PANELS = '.mail-page-panel';
const PROVIDERS: readonly MailProvider[] = ['gmail', 'microsoft', 'naver', 'imap'];
const GMAIL_ACCOUNT_MAX = 5;
const CONNECT_MESSAGES = {
  gmail: {
    ok: 'Gmail 계정을 연결했습니다.',
    denied: '연결을 취소했습니다.',
    failed: `Gmail 연결에 실패했습니다. (최대 ${GMAIL_ACCOUNT_MAX}개)`,
  },
  microsoft: {
    ok: 'Microsoft 계정을 연결했습니다.',
    denied: '연결을 취소했습니다.',
    failed: 'Microsoft 연결에 실패했습니다.',
  },
} as const;

export function MailPage() {
  const { session, account } = useActiveAccount();
  const root = useRef<HTMLElement>(null);

  // Restore the top before the arrival measures this page's panels.
  useLayoutEffect(() => { window.scrollTo(0, 0); }, []);
  useDiveArrival(root, PANELS);
  const leaving = useRef<AbortController | null>(null);
  useEffect(() => () => leaving.current?.abort(), []);

  function back() {
    if (leaving.current || !root.current) return;
    const controller = new AbortController();
    leaving.current = controller;
    void surfaceToDashboard(root.current, PANELS, controller.signal).finally(() => {
      if (leaving.current === controller) leaving.current = null;
    });
  }

  function onBarDoubleClick(event: MouseEvent<HTMLElement>) {
    if (event.target instanceof Element && event.target.closest('button, a, input, select, textarea, label')) return;
    back();
  }

  return (
    <main className="mail-page" ref={root}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the back button */}
      <header className="mail-page-bar mail-page-panel" onDoubleClick={onBarDoubleClick}>
        <h1>메일</h1>
        <button type="button" className="pill pill-quiet mail-page-bar-exit" aria-label="대시보드로 돌아가기"
          title="대시보드로 돌아가기" onClick={back}>
          <svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor"
            strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
            <path d="m21 3-7 7m0-7v7h7M3 21l7-7m-7 0h7v7" />
          </svg>
        </button>
      </header>
      {account === null
        ? <div className="mail-page-panel mail-page-login"><LoginPanel session={session} /></div>
        : <MailAccounts key={account.id} accountId={account.id} />}
    </main>
  );
}

function MailAccounts({ accountId }: { accountId: number }) {
  const store = mailAccountsStoreFor(accountId);
  const accounts = useStore(store);
  const [notice, setNotice] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);

  useEffect(() => {
    const stop = trackRefreshTarget('mail', {});
    void requestRefresh('mail');
    return stop;
  }, []);

  // Every Gmail connected on the server gets an entry here; entries the server lost stay to show the reconnect state.
  useEffect(() => {
    void (async () => {
      let added: MailAccount[];
      try {
        added = syncGmailAccounts(accountId, await getGmailAccounts());
      } catch (err) {
        setNotice(`연결된 Gmail 목록을 읽지 못했습니다. ${errorMessage(err)}`);
        return;
      }
      if (added.length > 0) void requestRefresh('mail');
    })();
  }, [accountId]);

  // The Gmail and Microsoft consents return here with ?mail=ok|denied|failed&provider=...; a Gmail entry comes from
  // the sync above, a Microsoft entry is made here on success.
  useEffect(() => {
    const connect = consumeMailConnectResult();
    if (connect === null) return;
    setNotice(CONNECT_MESSAGES[connect.provider][connect.result]);
    if (connect.provider !== 'microsoft' || connect.result !== 'ok') return;
    void (async () => {
      if (!mailAccountsStoreFor(accountId).get().some((mail) => mail.provider === 'microsoft')) {
        try {
          await addMailAccount(accountId, { provider: 'microsoft', label: MAIL_PROVIDER_NAMES.microsoft });
        } catch (err) {
          setNotice(`Microsoft 계정을 목록에 추가하지 못했습니다. ${errorMessage(err)}`);
          return;
        }
      }
      void requestRefresh('mail');
    })();
  }, [accountId]);

  return (
    <>
      <section className="mail-page-panel mail-page-status" aria-label="메일 계정">
        <div className="mail-page-status-row">
          <strong>계정 {accounts.length}개</strong>
          <span className="mail-page-sub">받은편지함 최근 메일만 읽어 옵니다. 메일을 보내거나 지우지 않습니다.</span>
          <div className="mail-page-status-actions">
            {!adding && <button type="button" className="pill pill-primary" onClick={() => setAdding(true)}>계정 추가</button>}
            <RefreshButton onRefresh={() => requestRefresh('mail')} />
          </div>
        </div>
        {notice !== null && <p className="mail-page-notice" role="status">{notice}</p>}
        {accounts.length === 0 && !adding && <p>아직 추가한 메일 계정이 없습니다. '계정 추가'로 시작하세요.</p>}
        {adding && <MailAddForm accountId={accountId} accounts={accounts} onClose={() => setAdding(false)} />}
      </section>
      <div className="mail-page-accounts">
        {accounts.map((mail) => <MailAccountSection key={mail.id} accountId={accountId} mail={mail} />)}
      </div>
    </>
  );
}

function fullMailTime(date: string | null): string {
  if (date === null) return '';
  const at = new Date(date);
  if (Number.isNaN(at.getTime())) return '';
  return at.toLocaleString('ko-KR', { year: 'numeric', month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function MailRow({ message }: { message: MailMessage }) {
  const subject = message.subject === '' ? '(제목 없음)' : message.subject;
  const content = (
    <>
      <span className={`mail-page-dot${message.unread ? ' mail-page-dot-unread' : ''}`}>
        {message.unread && <span className="sr-only">안 읽음</span>}
      </span>
      <span className="mail-page-from">{message.from}</span>
      <span className="mail-page-subject">{subject}</span>
      <time className="mail-page-date" dateTime={message.date ?? undefined}>{fullMailTime(message.date)}</time>
    </>
  );
  return (
    <li className={message.unread ? 'mail-page-unread' : undefined}>
      {message.url !== ''
        ? <a className="mail-page-row" href={message.url} target="_blank" rel="noopener noreferrer" title={subject}>{content}</a>
        : <div className="mail-page-row" title={subject}>{content}</div>}
    </li>
  );
}

function MailAccountSection({ accountId, mail }: { accountId: number; mail: MailAccount }) {
  const cached = useCached(getMailCache(mail.id));
  const [confirming, setConfirming] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [removeError, setRemoveError] = useState<string | null>(null);
  const webmail = MAIL_WEBMAIL_URLS[mail.provider];
  const error = cached.error?.message ?? null;
  const usesPassword = mail.provider === 'naver' || mail.provider === 'imap';

  async function remove() {
    setRemoving(true);
    setRemoveError(null);
    try {
      // Drop the server-held token first, so a failure leaves the entry to retry from.
      if (mail.provider === 'gmail') await disconnectGmail(mail.username);
      if (mail.provider === 'microsoft') await disconnectMicrosoftMail();
      await removeMailAccount(accountId, mail.id);
    } catch (err) {
      setRemoveError(`삭제하지 못했습니다. ${errorMessage(err)}`);
      setRemoving(false);
    }
  }

  return (
    <section className="mail-page-panel mail-page-account" aria-label={`${mail.label} 메일`}>
      <header className="mail-page-account-head">
        <div className="mail-page-account-title">
          <span className="mail-page-provider">{MAIL_PROVIDER_NAMES[mail.provider]}</span>
          <h2>{mail.label}</h2>
          {usesPassword && <span className="mail-page-sub">{mail.username} · {mail.host}</span>}
        </div>
        {cached.data?.unread != null && <span className="mail-page-badge">안 읽음 {cached.data.unread}</span>}
        <div className="mail-page-account-actions">
          {webmail !== null && <a className="pill pill-quiet" href={webmail} target="_blank" rel="noopener noreferrer">웹메일 열기</a>}
          {!confirming && <button type="button" className="pill pill-danger" onClick={() => setConfirming(true)}>삭제</button>}
        </div>
      </header>
      {confirming && (
        <fieldset className="mail-page-confirm">
          <legend className="sr-only">계정 삭제 확인</legend>
          <span>
            이 브라우저에서 '{mail.label}' 계정을 지울까요?
            {mail.provider === 'gmail' && ' 서버에 저장된 이 Gmail 연결도 끊습니다.'}
            {mail.provider === 'microsoft' && ' 서버에 저장된 Microsoft 연결도 끊습니다.'}
            {usesPassword && ' 저장된 앱 비밀번호도 지웁니다.'}
          </span>
          <button type="button" className="pill pill-danger" disabled={removing} onClick={() => void remove()}>
            {removing ? '삭제하는 중…' : '삭제'}
          </button>
          <button type="button" className="pill pill-quiet" disabled={removing} onClick={() => setConfirming(false)}>취소</button>
        </fieldset>
      )}
      {removeError !== null && <p className="cache-error" role="status">{removeError}</p>}
      <CacheStatus cached={cached} label={mail.label} />
      {mail.provider === 'gmail' && error === MAIL_NOT_CONNECTED && (
        <p className="mail-page-fix">
          Google 화면에서 '{mail.label}' 계정을 다시 고르세요.{' '}
          <button type="button" className="pill pill-primary" onClick={() => location.assign(GMAIL_CONNECT_URL)}>Gmail 다시 연결</button>
        </p>
      )}
      {mail.provider === 'microsoft' && error === MAIL_NOT_CONNECTED && (
        <p className="mail-page-fix">
          <button type="button" className="pill pill-primary" onClick={() => location.assign(MICROSOFT_MAIL_CONNECT_URL)}>Microsoft 다시 연결</button>
        </p>
      )}
      {usesPassword && (error === MAIL_PASSWORD_MISSING || error === MAIL_LOGIN_FAILED) && <MailPasswordForm mail={mail} />}
      {cached.fetchedAt !== null && <p className="mail-page-sub">마지막 갱신 {formatTime(cached.fetchedAt)}</p>}
      {cached.data === null && cached.error === null && <p>아직 자료를 가져오지 않았습니다.</p>}
      {cached.data !== null && cached.data.messages.length === 0 && <p>받은편지함이 비어 있습니다.</p>}
      {cached.data !== null && cached.data.messages.length > 0 && (
        <ul className="mail-page-list">
          {cached.data.messages.map((message) => <MailRow key={message.id} message={message} />)}
        </ul>
      )}
    </section>
  );
}

function MailPasswordForm({ mail }: { mail: MailAccount }) {
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const entered = password;
    setPassword('');
    setBusy(true);
    setFailure(null);
    try {
      await updateMailPassword(mail.id, entered);
    } catch (err) {
      setFailure(errorMessage(err));
      setBusy(false);
      return;
    }
    await requestRefresh('mail', { mailAccountId: mail.id });
    setBusy(false);
  }

  return (
    <form className="mail-page-form mail-page-password" onSubmit={(event) => void submit(event)}>
      <label>
        앱 비밀번호 다시 입력
        <input type="password" autoComplete="off" value={password} required
          onChange={(event) => setPassword(event.target.value)} />
      </label>
      <div className="actions">
        <button type="submit" className="pill pill-primary" disabled={busy || password === ''}>
          {busy ? '확인하는 중…' : '저장하고 다시 가져오기'}
        </button>
      </div>
      {failure !== null && <p className="cache-error" role="status">{failure}</p>}
    </form>
  );
}

function MailAddForm({ accountId, accounts, onClose }: { accountId: number; accounts: readonly MailAccount[]; onClose: () => void }) {
  const [provider, setProvider] = useState<MailProvider>('gmail');
  const [label, setLabel] = useState<string>(MAIL_PROVIDER_NAMES.gmail);
  const [labelEdited, setLabelEdited] = useState(false);
  const [host, setHost] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  function pick(next: MailProvider) {
    setProvider(next);
    setFailure(null);
    if (!labelEdited) setLabel(MAIL_PROVIDER_NAMES[next]);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFailure(null);
    if (provider === 'gmail') {
      if (accounts.filter((mail) => mail.provider === 'gmail').length >= GMAIL_ACCOUNT_MAX) {
        setFailure(`Gmail 계정은 ${GMAIL_ACCOUNT_MAX}개까지 추가할 수 있습니다. 쓰지 않는 Gmail을 먼저 삭제하세요.`);
        return;
      }
      // The entry is added from GET /api/mail/gmail when the consent comes back with ?mail=ok.
      location.assign(GMAIL_CONNECT_URL);
      return;
    }
    if (provider === 'microsoft') {
      if (accounts.some((mail) => mail.provider === 'microsoft')) {
        setFailure('Microsoft 계정은 하나만 추가할 수 있습니다. 연결이 끊겼으면 그 계정의 \'Microsoft 다시 연결\'을 누르세요.');
        return;
      }
      // The entry is added when the sign-in comes back with ?mail=ok.
      location.assign(MICROSOFT_MAIL_CONNECT_URL);
      return;
    }
    const draft: MailAccountDraft = {
      provider, label, host: provider === 'naver' ? NAVER_IMAP_HOST : host.trim(), username: username.trim(), password,
    };
    setPassword('');
    setBusy(true);
    let created: MailAccount;
    try {
      created = await addMailAccount(accountId, draft);
    } catch (err) {
      setFailure(errorMessage(err));
      setBusy(false);
      return;
    }
    setBusy(false);
    onClose();
    void requestRefresh('mail', { mailAccountId: created.id });
  }

  return (
    <form className="mail-page-form mail-page-add" onSubmit={(event) => void submit(event)}>
      <fieldset className="mail-page-providers">
        <legend>메일 종류</legend>
        {PROVIDERS.map((key) => (
          <label key={key} className="mail-page-provider-option">
            <input type="radio" name="mail-provider" value={key} checked={provider === key} onChange={() => pick(key)} />
            {MAIL_PROVIDER_NAMES[key]}
          </label>
        ))}
      </fieldset>
      {(provider === 'naver' || provider === 'imap') && (
        <label>
          표시 이름
          <input type="text" value={label} maxLength={40} required
            onChange={(event) => { setLabel(event.target.value); setLabelEdited(true); }} />
        </label>
      )}
      {provider === 'gmail' && (
        <p className="mail-page-sub">로그인한 계정과 다른 Google 계정도 연결할 수 있습니다. Google 화면에서 연결할 계정을 고르세요.</p>
      )}
      {provider === 'microsoft' && (
        <p className="mail-page-sub">Microsoft 로그인 화면으로 이동합니다. 연결이 끝나면 이 화면으로 돌아옵니다.</p>
      )}
      {provider === 'imap' && (
        <label>
          IMAP 서버
          <input type="text" value={host} placeholder="imap.example.com" autoComplete="off" spellCheck={false} required
            onChange={(event) => setHost(event.target.value)} />
        </label>
      )}
      {(provider === 'naver' || provider === 'imap') && (
        <>
          <label>
            아이디
            <input type="text" value={username} autoComplete="off" spellCheck={false} required
              onChange={(event) => setUsername(event.target.value)} />
          </label>
          {provider === 'naver' && <p className="mail-page-sub">아이디만 넣어도, 전체 메일 주소를 넣어도 됩니다.</p>}
          <label>
            앱 비밀번호
            <input type="password" value={password} autoComplete="off" required
              onChange={(event) => setPassword(event.target.value)} />
          </label>
          {provider === 'naver' && (
            <p className="mail-page-sub">
              네이버 메일 환경설정 → POP3/IMAP 설정에서 IMAP을 켜고, 2단계 인증을 쓰면 애플리케이션 비밀번호를 만들어 넣으세요. 비밀번호는 이 브라우저에만 암호화해 저장됩니다.
            </p>
          )}
          {provider === 'imap' && (
            <p className="mail-page-sub">IMAP over TLS(993)만 지원합니다. 비밀번호는 이 브라우저에만 암호화해 저장됩니다.</p>
          )}
        </>
      )}
      {failure !== null && <p className="cache-error" role="status">{failure}</p>}
      <div className="actions">
        <button type="submit" className="pill pill-primary" disabled={busy}>
          {busy ? '추가하는 중…' : provider === 'gmail' ? 'Google로 연결' : provider === 'microsoft' ? 'Microsoft로 연결' : '추가'}
        </button>
        <button type="button" className="pill pill-quiet" disabled={busy} onClick={onClose}>취소</button>
      </div>
    </form>
  );
}

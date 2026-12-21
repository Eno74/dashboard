import {
  type FormEvent, type KeyboardEvent, type SyntheticEvent, useEffect, useLayoutEffect, useMemo, useRef, useState,
} from 'react';
import { AccessPanel } from '../dashboard/AccessPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { PageLayout } from '../layout/PageLayout.tsx';
import {
  disconnectGmail,
  disconnectMicrosoftMail,
  getGmailAccounts,
  GMAIL_CONNECT_URL,
  MAIL_BODY_NEEDS_RECONNECT,
  MAIL_LOGIN_FAILED,
  MAIL_NOT_CONNECTED,
  MICROSOFT_MAIL_CONNECT_URL,
} from './api.ts';
import type { Cached } from '../lib/cache.ts';
import {
  addMailAccount, consumeMailConnectResult, fetchMailBody, groupMailByDate, listMailTime, MAIL_PASSWORD_MISSING,
  MAIL_PROVIDER_NAMES, MAIL_WEBMAIL_URLS, type MailAccountDraft, mailAccountsStoreFor, NAVER_IMAP_HOST, removeMailAccount,
  sortedRecentMail, syncGmailAccounts, updateMailPassword,
} from './mailAccounts.ts';
import { fillMailFrame, mailFrameShell } from './mailHtml.ts';
import type { MailAccount, MailBody, MailBox, MailMessage, MailProvider } from './model.ts';
import { BREAKPOINTS } from '../lib/layout.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { type MailLink, mailHash, mailLinkOf, replaceHash, useShownHash } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useStore } from '../lib/useCached.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { CardState } from '../widgets/Card.tsx';
import { useMailCaches } from '../widgets/MailWidget.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';

const NAVER_HELP_2FA = 'https://help.naver.com/service/5640/contents/19238?lang=ko';
const NAVER_HELP_APP_PASSWORD = 'https://help.naver.com/service/5640/contents/8584?lang=ko';
const NAVER_HELP_IMAP = 'https://help.naver.com/service/30029/contents/21344?lang=ko';
const PROVIDERS: readonly MailProvider[] = ['gmail', 'microsoft', 'naver', 'imap'];
const GMAIL_ACCOUNT_MAX = 5;
// Arrow keys run through the list; only a message that stays selected this long is fetched.
const BODY_DELAY_MS = 250;
// Opened bodies kept in memory while the mail page is open, so going back to one does not fetch it again.
const BODY_CACHE_MAX = 30;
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

type MailEntry = { account: MailAccount; message: MailMessage };

function entryKey({ account, message }: MailEntry): string {
  return linkKey({ accountId: account.id, messageId: message.id });
}

function linkKey({ accountId, messageId }: MailLink): string {
  return `${accountId}:${messageId}`;
}

/** Stands in for a linked message the inbox list no longer holds; only its body can be fetched. */
function unlistedMessage(id: string): MailMessage {
  return { id, from: '', fromAddress: '', subject: '', preview: '', date: null, unread: false, url: '' };
}

const LINK_MISSING = '링크한 메일을 찾지 못해 받은편지함을 보여 줍니다.';

export function MailPage() {
  const { session, account } = useActiveAccount();
  return (
    <DivePage className="mail-page" bar={<h1>메일</h1>}>
      {account === null ? <AccessPanel session={session} /> : <MailAccounts key={account.id} accountId={account.id} />}
    </DivePage>
  );
}

/** The three mail panes; placement in layoutConfig.ts. */
function MailAccounts({ accountId }: { accountId: number }) {
  const store = mailAccountsStoreFor(accountId);
  const accounts = useStore(store);
  const [notice, setNotice] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const caches = useMailCaches(accounts);
  const [folder, setFolder] = useState('all');
  const [messageKey, setMessageKey] = useState<string | null>(null);
  const [reading, setReading] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const readerBack = useRef<HTMLButtonElement>(null);
  const addButton = useRef<HTMLButtonElement>(null);
  const [bodies] = useState(() => new Map<string, MailBody>());
  // '#/mail/<account>/<message>' (the mail widget's rows) opens that message; read again whenever the shown hash changes.
  const shownHash = useShownHash();
  const [readHash, setReadHash] = useState<string | null>(null);
  const [linked, setLinked] = useState<MailLink | null>(null);
  const hashChanged = shownHash !== readHash;
  if (hashChanged) {
    setReadHash(shownHash);
    const link = mailLinkOf(shownHash);
    if (link !== null) {
      setLinked(link);
      setMessageKey(linkKey(link));
      setFolder((current) => (current === link.accountId ? current : 'all'));
      setReading(true);
      setAdding(false);
    }
  }
  const linkedAccount = linked === null ? undefined : accounts.find((mail) => mail.id === linked.accountId);
  const selectedAccount = accounts.find((mail) => mail.id === folder);
  const selectedCache = selectedAccount && caches.get(selectedAccount.id);
  const boxes = useMemo(() => new Map(accounts.map((mail) => [mail.id, caches.get(mail.id)?.data ?? null])), [accounts, caches]);
  const entries = useMemo(() => sortedRecentMail(selectedAccount ? [selectedAccount] : accounts, boxes, Infinity),
    [accounts, boxes, selectedAccount]);
  const listed = entries.find((entry) => entryKey(entry) === messageKey);
  // An older linked message is no longer in the list: open it by its body alone.
  const unlisted = !listed && linked !== null && linkedAccount !== undefined && messageKey === linkKey(linked)
    ? { account: linkedAccount, message: unlistedMessage(linked.messageId) } : undefined;
  const selected = listed ?? unlisted ?? entries[0];
  const selectedId = selected && entryKey(selected);
  // Keep the first automatic selection stable when a newer message arrives. Not while a new link is applied:
  // this render still has the old selection and would overwrite the linked one.
  if (!hashChanged && (selectedId ?? null) !== messageKey) setMessageKey(selectedId ?? null);
  const failed = accounts.filter((mail) => caches.get(mail.id)?.error != null);
  const counts = accounts.flatMap((mail) => boxes.get(mail.id)?.unread ?? []);
  const total = counts.length > 0 ? counts.reduce((sum, count) => sum + count, 0) : null;
  const now = new Date();

  function chooseFolder(id: string) {
    setFolder(id);
    setMessageKey(null);
    setReading(false);
    setAdding(false);
    replaceHash(mailHash(null));
  }

  /** Selects a message and keeps the address on it, without a history entry, so back still leaves the page. */
  function pick(entry: MailEntry) {
    setMessageKey(entryKey(entry));
    setAdding(false);
    replaceHash(mailHash({ accountId: entry.account.id, messageId: entry.message.id }));
  }

  /** The linked message cannot be opened: the page's default state with a short notice. */
  function dropLink(reason: string) {
    setLinked(null);
    setMessageKey(null);
    setReading(false);
    setNotice(reason);
    replaceHash(mailHash(null));
  }

  // A link to a mailbox this browser does not list (removed, or another device's) opens the default state.
  useEffect(() => {
    if (linked !== null && !accounts.some((mail) => mail.id === linked.accountId)) dropLink(LINK_MISSING);
  });

  // Bring a linked message in the list into view; the list card is its own scroll container.
  useEffect(() => {
    if (linked === null) return;
    const item = list.current?.querySelector<HTMLElement>(`[data-key="${CSS.escape(linkKey(linked))}"]`);
    const box = item?.closest<HTMLElement>('.mail-page-messages');
    if (!item || !box || box.clientHeight === 0) return;
    const at = item.getBoundingClientRect();
    box.scrollTop += at.top - box.getBoundingClientRect().top - (box.clientHeight - at.height) / 2;
  }, [linked]);

  function showReader() {
    setReading(true);
    // One column: the reader replaces the list, so move focus to its back button.
    const width = readerBack.current?.closest('.layout')?.clientWidth ?? Number.POSITIVE_INFINITY;
    if (width < BREAKPOINTS.lg) requestAnimationFrame(() => readerBack.current?.focus());
  }

  function closeReader() {
    setReading(false);
    setAdding(false);
    requestAnimationFrame(() => {
      const target = adding ? addButton.current : list.current?.querySelector<HTMLButtonElement>('[aria-selected="true"]');
      target?.focus();
    });
  }

  function move(event: KeyboardEvent<HTMLButtonElement>, key: string) {
    const step = event.key === 'ArrowDown' ? 1 : event.key === 'ArrowUp' ? -1 : 0;
    if (!step) return;
    event.preventDefault();
    const next = entries[entries.findIndex((entry) => entryKey(entry) === key) + step];
    if (!next) return;
    pick(next);
    list.current?.querySelector<HTMLButtonElement>(`[data-key="${CSS.escape(entryKey(next))}"]`)?.focus();
  }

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
    <div className="mail-page-inbox" data-reading={reading}>
      <PageLayout
        page="mail"
        cards={{
          folders: (
            <nav className="card mail-page-folders" aria-label="메일함">
              <div className="mail-page-folder-list">
                <button type="button" className="mail-page-folder" aria-current={!selectedAccount} onClick={() => chooseFolder('all')}>
                  <strong>모든 받은편지함</strong>
                  {total !== null && <span className="mail-page-badge"><span className="sr-only">안 읽음 </span>{total}</span>}
                </button>
                {accounts.map((mail) => {
                  const unread = boxes.get(mail.id)?.unread;
                  return (
                    <button key={mail.id} type="button" className="mail-page-folder" aria-current={selectedAccount === mail}
                      title={mail.label} onClick={() => chooseFolder(mail.id)}>
                      <span className="mail-page-folder-name">
                        <span className="mail-page-provider">{MAIL_PROVIDER_NAMES[mail.provider]}</span>
                        <span className="mail-page-ellipsis">{mail.label}</span>
                      </span>
                      {caches.get(mail.id)?.error && <span className="mail-page-error-dot"><span className="sr-only">갱신 실패</span></span>}
                      {unread != null && <span className="mail-page-badge"><span className="sr-only">안 읽음 </span>{unread}</span>}
                    </button>
                  );
                })}
              </div>
              <select className="mail-page-select" aria-label="메일함" value={selectedAccount?.id ?? 'all'}
                onChange={(event) => chooseFolder(event.target.value)}>
                <option value="all">모든 받은편지함{total !== null ? ` (${total})` : ''}</option>
                {accounts.map((mail) => {
                  const unread = boxes.get(mail.id)?.unread;
                  return <option key={mail.id} value={mail.id}>{mail.label}{unread != null ? ` (${unread})` : ''}</option>;
                })}
              </select>
              <div className="mail-page-folder-actions">
                <button ref={addButton} type="button" className="pill pill-primary" onClick={() => { setAdding(true); showReader(); }}>계정 추가</button>
                <RefreshButton onRefresh={() => requestRefresh('mail')} />
              </div>
            </nav>
          ),
          messages: (
            <section className="card mail-page-messages" aria-label="메일 목록">
              {notice !== null && <p className="mail-page-notice" role="status">{notice}</p>}
              {selectedAccount && selectedCache
                ? <MailAccountSection key={selectedAccount.id} accountId={accountId} mail={selectedAccount} cached={selectedCache} />
                : (
                  <header className="mail-page-account">
                    <h2>모든 받은편지함</h2>
                    <p className="mail-page-sub">받은편지함 최근 메일만 읽어 옵니다. 메일을 보내거나 지우지 않습니다.</p>
                    {failed.length > 0 && (
                      <div className="mail-page-fix" role="status">갱신하지 못한 계정:
                        {failed.map((mail) => <button key={mail.id} type="button" className="pill pill-quiet"
                          onClick={() => chooseFolder(mail.id)}>{mail.label}</button>)}
                      </div>
                    )}
                    {accounts.length === 0 && <p>아직 추가한 메일 계정이 없습니다. '계정 추가'로 시작하세요.</p>}
                    {accounts.length > 0 && failed.length === 0 && accounts.every((mail) => !boxes.get(mail.id)) &&
                      <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>}
                    {accounts.some((mail) => boxes.get(mail.id)) && entries.length === 0 && <CardState kind="empty">받은편지함이 비어 있습니다.</CardState>}
                  </header>
                )}
              {entries.length > 0 && (
                <div className="mail-page-list" ref={list} role="tablist" aria-label="메일" aria-orientation="vertical">
                  {groupMailByDate(entries, now).map(({ group, entries: run }) => (
                    <div key={group} className="mail-page-group">
                      <h3>{group}</h3>
                      {run.map((entry) => {
                        const key = entryKey(entry);
                        const { account, message } = entry;
                        return (
                          <button key={key} type="button" className="mail-page-item" role="tab" data-key={key} data-unread={message.unread}
                            aria-selected={selectedId === key} aria-controls="mail-page-content" tabIndex={selectedId === key ? 0 : -1}
                            onClick={() => { pick(entry); showReader(); }} onKeyDown={(event) => move(event, key)}>
                            <span className="mail-page-item-head">
                              <span className="mail-page-from mail-page-ellipsis">{message.from}</span>
                              {!selectedAccount && <small className="mail-page-origin mail-page-ellipsis">{account.label}</small>}
                              <time dateTime={message.date ?? undefined}>{listMailTime(message.date, now)}</time>
                            </span>
                            <span className="mail-page-subject mail-page-ellipsis">
                              {message.unread && <span className="sr-only">안 읽음 </span>}{message.subject || '(제목 없음)'}
                            </span>
                            {message.preview && <span className="mail-page-preview mail-page-ellipsis">{message.preview}</span>}
                          </button>
                        );
                      })}
                    </div>
                  ))}
                </div>
              )}
            </section>
          ),
          reader: (
            <section className="card mail-page-reader" role="tabpanel" id="mail-page-content" aria-label="메일 내용">
              <button ref={readerBack} type="button" className="pill pill-quiet mail-page-reader-back" onClick={closeReader}>← 목록</button>
              {adding ? <><h2>계정 추가</h2><MailAddForm accountId={accountId} accounts={accounts} onClose={closeReader} /></>
                : selected ? <MailReader key={selectedId} entry={selected} bodies={bodies}
                  onMissing={selected === unlisted ? () => dropLink(LINK_MISSING) : undefined} />
                  : <p className="mail-page-sub">메일을 선택하세요.</p>}
            </section>
          ),
        }}
      />
    </div>
  );
}

interface MailReaderProps {
  entry: MailEntry;
  bodies: Map<string, MailBody>;
  /** Set for a linked message outside the list: called instead of showing the error when its body cannot be fetched. */
  onMissing?: (() => void) | undefined;
}

function MailReader({ entry, bodies, onMissing }: MailReaderProps) {
  const { account, message } = entry;
  const [attempt, setAttempt] = useState(0);
  const article = useRef<HTMLElement>(null);
  const at = message.date && new Date(message.date);
  const url = message.url || MAIL_WEBMAIL_URLS[account.provider];
  // Each message (this reader is keyed by it) starts at the top of the reader pane.
  useLayoutEffect(() => {
    article.current?.parentElement?.scrollTo(0, 0);
  }, []);
  return (
    <article ref={article} className="mail-page-reader-body">
      {onMissing ? <h2>목록에 없는 이전 메일</h2> : <>
        <h2>{message.subject || '(제목 없음)'}</h2>
        <p><strong>{message.from}</strong> {message.fromAddress && message.fromAddress !== message.from &&
          <span className="mail-page-sub">&lt;{message.fromAddress}&gt;</span>}</p>
      </>}
      <p className="mail-page-reader-meta">
        <span>{account.label}</span>
        {at && !Number.isNaN(at.getTime()) && <time dateTime={message.date ?? undefined}>
          {at.toLocaleString('ko-KR', { dateStyle: 'long', timeStyle: 'short' })}
        </time>}
      </p>
      {url && <a className="pill pill-primary" href={url} target="_blank" rel="noopener noreferrer">
        {MAIL_PROVIDER_NAMES[account.provider]}{message.url ? '에서 열기' : ' 열기'}
      </a>}
      <MailBodyView key={attempt} entry={entry} bodies={bodies} onRetry={() => setAttempt((n) => n + 1)} onMissing={onMissing} />
    </article>
  );
}

type BodyState = { body: MailBody } | { error: string } | null;

/** Fetches the opened message's body once it stays selected; the preview stands in until it arrives. */
function MailBodyView({ entry, bodies, onRetry, onMissing }: {
  entry: MailEntry; bodies: Map<string, MailBody>; onRetry: () => void; onMissing: MailReaderProps['onMissing'];
}) {
  const { account, message } = entry;
  const key = entryKey(entry);
  const [state, setState] = useState<BodyState>(() => {
    const body = bodies.get(key);
    return body ? { body } : null;
  });
  const loaded = state !== null && 'body' in state;
  const failure = state !== null && 'error' in state ? state.error : null;

  useEffect(() => {
    if (failure !== null) onMissing?.();
  }, [failure, onMissing]);

  useEffect(() => {
    if (loaded) return;
    let live = true;
    const timer = setTimeout(() => {
      fetchMailBody(account, message.id).then((body) => {
        bodies.delete(key);
        bodies.set(key, body);
        for (const old of bodies.keys()) {
          if (bodies.size <= BODY_CACHE_MAX) break;
          bodies.delete(old);
        }
        if (live) setState({ body });
      }, (err: unknown) => {
        if (live) setState({ error: errorMessage(err) });
      });
    }, BODY_DELAY_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [loaded, account, message.id, key, bodies]);

  if (state !== null && 'body' in state) {
    const { body } = state;
    if (body.contentType === 'html') return <MailHtml body={body} />;
    return <div className="mail-page-reader-text">{body.content || '본문이 없습니다.'}</div>;
  }
  return (
    <div className="mail-page-reader-pending">
      {message.preview && <p className="mail-page-reader-preview">{message.preview}</p>}
      {state === null
        ? <p className="mail-page-sub" role="status">본문을 불러오는 중…</p>
        : <p className="mail-page-notice" role="alert">본문을 불러오지 못했습니다. {state.error}
          {' '}{account.provider === 'gmail' && state.error === MAIL_BODY_NEEDS_RECONNECT
            ? <a className="pill pill-primary" href={GMAIL_CONNECT_URL}>Gmail 다시 연결</a>
            : <button type="button" className="pill pill-quiet" onClick={onRetry}>다시 시도</button>}</p>}
    </div>
  );
}

/** An HTML body on the dashboard surface (its own backgrounds removed), or as sent on white. */
function MailHtml({ body }: { body: MailBody }) {
  const [original, setOriginal] = useState(false);
  return (
    <>
      <button type="button" className="pill pill-quiet mail-page-reader-original" aria-pressed={original}
        onClick={() => setOriginal((value) => !value)}>
        {original ? '대시보드 배경으로 보기' : '원래 배경으로 보기'}
      </button>
      <MailHtmlFrame key={String(original)} body={body} original={original} />
    </>
  );
}

/**
 * An HTML body in a sandboxed frame without scripts, forms or top navigation (see mailHtml.ts).
 * allow-same-origin only lets this page fill and measure the frame; links open as new, unsandboxed tabs.
 */
function MailHtmlFrame({ body, original }: { body: MailBody; original: boolean }) {
  const observer = useRef<ResizeObserver | null>(null);
  const shell = useMemo(() => mailFrameShell(original), [original]);
  useEffect(() => () => observer.current?.disconnect(), []);

  // Each load is a fresh shell: fill it, then let the frame grow to its content, so the reader pane is the one scroll container.
  function fill(event: SyntheticEvent<HTMLIFrameElement>) {
    const frame = event.currentTarget;
    const doc = frame.contentDocument;
    if (!doc) return;
    fillMailFrame(doc, body, original);
    const resize = () => {
      // A body with height: 100% keeps the root at the frame height; its scrollHeight still grows with the content.
      const height = Math.max(doc.documentElement.getBoundingClientRect().height, doc.body?.scrollHeight ?? 0);
      frame.style.height = `${Math.ceil(height)}px`;
    };
    observer.current?.disconnect();
    observer.current = new ResizeObserver(resize);
    observer.current.observe(doc.documentElement);
    if (doc.body) observer.current.observe(doc.body);
    resize();
  }

  return (
    <iframe className="mail-page-reader-frame" data-original={original} title="메일 본문"
      sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox" referrerPolicy="no-referrer" srcDoc={shell} onLoad={fill} />
  );
}

function MailAccountSection({ accountId, mail, cached }: { accountId: number; mail: MailAccount; cached: Cached<MailBox> }) {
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
    <section className="mail-page-account" aria-label={`${mail.label} 메일`}>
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
      {mail.provider === 'naver' && error === MAIL_LOGIN_FAILED && (
        <p className="mail-page-sub">
          네이버는 평소 로그인 비밀번호를 받지 않습니다. 네이버 ID → 보안설정 → 2단계 인증 → 애플리케이션 비밀번호 관리에서 만든 12자리를 넣고,
          네이버 메일 → 환경설정 → POP3/IMAP 설정에서 IMAP/SMTP 사용이 '사용함'인지 확인하세요.
        </p>
      )}
      {usesPassword && (error === MAIL_PASSWORD_MISSING || error === MAIL_LOGIN_FAILED) && <MailPasswordForm mail={mail} />}
      {cached.fetchedAt !== null && <p className="mail-page-sub">마지막 갱신 {formatTime(cached.fetchedAt)}</p>}
      {cached.data === null && cached.error === null && <p>아직 자료를 가져오지 않았습니다.</p>}
      {cached.data !== null && cached.data.messages.length === 0 && <p>받은편지함이 비어 있습니다.</p>}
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
        <input className="field" type="password" autoComplete="off" value={password} required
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
  const [host, setHost] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  function pick(next: MailProvider) {
    setProvider(next);
    setFailure(null);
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
      provider, label: '', host: provider === 'naver' ? NAVER_IMAP_HOST : host.trim(), username: username.trim(), password,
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
      {provider === 'gmail' && (
        <p className="mail-page-sub">로그인한 계정과 다른 Google 계정도 연결할 수 있습니다. Google 화면에서 연결할 계정을 고르세요.</p>
      )}
      {provider === 'microsoft' && (
        <p className="mail-page-sub">Microsoft 로그인 화면으로 이동합니다. 연결이 끝나면 이 화면으로 돌아옵니다.</p>
      )}
      {provider === 'imap' && (
        <label>
          IMAP 서버
          <input className="field" type="text" value={host} placeholder="imap.example.com" autoComplete="off" spellCheck={false} required
            onChange={(event) => setHost(event.target.value)} />
        </label>
      )}
      {(provider === 'naver' || provider === 'imap') && (
        <>
          <label>
            아이디
            <input className="field" type="text" value={username} autoComplete="off" spellCheck={false} required
              onChange={(event) => setUsername(event.target.value)} />
          </label>
          {provider === 'naver' && <p className="mail-page-sub">아이디만 넣어도, 전체 메일 주소를 넣어도 됩니다. 목록에는 메일 주소로 보입니다.</p>}
          <label>
            앱 비밀번호
            <input className="field" type="password" value={password} autoComplete="off" required
              onChange={(event) => setPassword(event.target.value)} />
          </label>
          {provider === 'naver' && (
            <details className="mail-page-guide" open>
              <summary>네이버 연결 방법 (처음 한 번)</summary>
              <ol>
                <li>
                  네이버 ID → 보안설정 → 2단계 인증 켜기{' '}
                  (<a href={NAVER_HELP_2FA} target="_blank" rel="noopener noreferrer">도움말</a>)
                </li>
                <li>
                  같은 화면의 애플리케이션 비밀번호 관리 → 비밀번호 생성 (12자리, 바로 복사){' '}
                  (<a href={NAVER_HELP_APP_PASSWORD} target="_blank" rel="noopener noreferrer">도움말</a>)
                </li>
                <li>
                  네이버 메일 → 환경설정 → POP3/IMAP 설정 → IMAP/SMTP 사용 '사용함' → 저장 (확인 창이 떠야 저장된 것){' '}
                  (<a href={NAVER_HELP_IMAP} target="_blank" rel="noopener noreferrer">도움말</a>)
                </li>
                <li>위 앱 비밀번호 칸에 네이버 로그인 비밀번호가 아니라 2번에서 만든 앱 비밀번호를 넣기</li>
              </ol>
              <p className="mail-page-sub">비밀번호는 이 브라우저에만 암호화해 저장됩니다.</p>
            </details>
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

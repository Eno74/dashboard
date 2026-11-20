import { type MouseEvent, useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import { type Cached, getMailCache } from '../lib/cache.ts';
import { mailAccountsStoreFor, MAIL_PROVIDER_NAMES, sortedRecentMail } from '../lib/mailAccounts.ts';
import type { MailAccount, MailBox } from '../lib/model.ts';
import { diveIntoWidget } from '../lib/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { MAIL_HASH } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useStore } from '../lib/useCached.ts';
import type { WidgetProps } from './types.ts';

const INTERACTIVE = 'button, a, input, select, textarea, label';
const NO_CACHES: ReadonlyMap<string, Cached<MailBox>> = new Map();

/**
 * The caches of every listed mailbox, keyed by mail account id. The map keeps its
 * identity until one of them changes, as useSyncExternalStore requires.
 */
export function useMailCaches(accounts: readonly MailAccount[]): ReadonlyMap<string, Cached<MailBox>> {
  const last = useRef<{ accounts: readonly MailAccount[]; values: Cached<MailBox>[]; map: ReadonlyMap<string, Cached<MailBox>> } | null>(null);
  const subscribe = useCallback((listener: () => void) => {
    const stops = accounts.map((account) => getMailCache(account.id).subscribe(listener));
    return () => { for (const stop of stops) stop(); };
  }, [accounts]);
  const getSnapshot = useCallback(() => {
    if (accounts.length === 0) return NO_CACHES;
    const values = accounts.map((account) => getMailCache(account.id).get());
    const previous = last.current;
    if (previous !== null && previous.accounts === accounts && previous.values.every((value, i) => value === values[i])) {
      return previous.map;
    }
    const map = new Map(accounts.map((account, i) => [account.id, values[i] as Cached<MailBox>]));
    last.current = { accounts, values, map };
    return map;
  }, [accounts]);
  return useSyncExternalStore(subscribe, getSnapshot);
}

/** Messages the widget shows: the newest of the chosen folder. */
const WIDGET_MESSAGES = 2;
/** One color per account, by list position, like the account dots of phone mail widgets. */
const ACCOUNT_COLORS = ['#5b8cff', '#8bc34a', '#3fd8c4', '#e8a0a0', '#f2b84b', '#b38cff'];

/** '오후 8:03' for today's mail, month and day before that. */
function shortMailTime(date: string | null, now: Date): string {
  if (date === null) return '';
  const at = new Date(date);
  if (Number.isNaN(at.getTime())) return '';
  if (at.toDateString() === now.toDateString()) {
    return at.toLocaleTimeString('ko-KR', { hour: 'numeric', minute: '2-digit' });
  }
  return at.toLocaleDateString('ko-KR', { month: 'numeric', day: 'numeric' });
}

export function MailWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const { account } = useActiveAccount();
  const diving = useRef<AbortController | null>(null);
  useEffect(() => () => diving.current?.abort(), []);

  function open(event: MouseEvent<HTMLElement>, fromButton = false) {
    if (!fromButton && event.target instanceof Element && event.target.closest(INTERACTIVE)) return;
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || diving.current) return;
    const controller = new AbortController();
    diving.current = controller;
    void diveIntoWidget(frame, MAIL_HASH, controller.signal).finally(() => {
      if (diving.current === controller) diving.current = null;
    });
  }

  const openButton = (
    <button type="button" className="mail-widget-open" aria-label="메일 화면 열기"
      title="메일 화면 열기 (위젯 더블클릭)" onClick={(event) => open(event, true)}>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </button>
  );

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="mail-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
      {account === null
        ? <p className="mail-widget-note">로그인하면 이 브라우저에 추가한 메일 계정을 볼 수 있습니다.</p>
        : <MailSummary accountId={account.id} folder={typeof instance.config.folder === 'string' ? instance.config.folder : 'all'}
          onFolder={(folder) => onConfigChange({ ...instance.config, folder })} onOpen={(event) => open(event, true)} />}
    </div>
  );
}

interface MailSummaryProps {
  accountId: number;
  /** 'all' or a mail account id (`instance.config.folder`, kept per widget on this device). */
  folder: string;
  onFolder: (folder: string) => void;
  onOpen: (event: MouseEvent<HTMLElement>) => void;
}

function MailSummary({ accountId, folder, onFolder, onOpen }: MailSummaryProps) {
  const accounts = useStore(mailAccountsStoreFor(accountId));
  const caches = useMailCaches(accounts);

  useEffect(() => {
    const stop = trackRefreshTarget('mail', {});
    void requestRefresh('mail');
    return stop;
  }, []);

  // A deleted account falls back to all accounts.
  const selectedIndex = accounts.findIndex((mail) => mail.id === folder);
  const shown = useMemo(() => (selectedIndex < 0 ? accounts : [accounts[selectedIndex] as MailAccount]), [accounts, selectedIndex]);
  const boxes = useMemo(() => new Map(shown.map((mail) => [mail.id, caches.get(mail.id)?.data ?? null])), [shown, caches]);
  const recent = useMemo(() => sortedRecentMail(shown, boxes, WIDGET_MESSAGES), [shown, boxes]);

  if (accounts.length === 0) {
    return (
      <div className="mail-widget-empty">
        <p className="mail-widget-note">메일 화면에서 계정을 추가하세요.</p>
        <button type="button" className="pill pill-quiet" onClick={onOpen}>메일 화면 열기</button>
      </div>
    );
  }

  // Arrows step through 모든 계정 → each account → 모든 계정.
  function step(by: number) {
    const next = (selectedIndex + 1 + by + accounts.length + 1) % (accounts.length + 1) - 1;
    onFolder(next < 0 ? 'all' : (accounts[next] as MailAccount).id);
  }

  const selected = selectedIndex < 0 ? null : (accounts[selectedIndex] as MailAccount);
  const folderName = selected === null ? '모든 계정' : selected.label;
  const fetched = shown.filter((mail) => boxes.get(mail.id) != null);
  const unread = fetched.reduce((sum, mail) => sum + (boxes.get(mail.id)?.unread ?? 0), 0);
  const reportsUnread = fetched.some((mail) => boxes.get(mail.id)?.unread != null);
  const failed = shown.find((mail) => caches.get(mail.id)?.error != null);
  const failedError = failed === undefined ? null : caches.get(failed.id)?.error ?? null;
  const untouched = shown.every((mail) => {
    const cached = caches.get(mail.id);
    return cached === undefined || (cached.data === null && cached.error === null);
  });
  const now = new Date();

  return (
    <>
      <div className="mail-widget-bar">
        <button type="button" className="mail-widget-step" aria-label="이전 계정" onClick={() => step(-1)}>
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M15 5l-7 7 7 7" /></svg>
        </button>
        <span className="mail-widget-folder" title={selected === null ? undefined : `${MAIL_PROVIDER_NAMES[selected.provider]} · ${selected.label}`}>
          {folderName}
        </span>
        <button type="button" className="mail-widget-step" aria-label="다음 계정" onClick={() => step(1)}>
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true"><path d="M9 5l7 7-7 7" /></svg>
        </button>
        {reportsUnread && unread > 0 && (
          <span className="mail-widget-unread-count" title="안 읽은 메일"><span className="sr-only">안 읽은 메일 </span>{unread}</span>
        )}
        <button type="button" className="mail-widget-step mail-widget-refresh" aria-label="새로 고침"
          onClick={() => void requestRefresh('mail', selected === null ? {} : { mailAccountId: selected.id })}>
          <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden="true">
            <path d="M20 12a8 8 0 1 1-2.34-5.66M20 4v5h-5" />
          </svg>
        </button>
      </div>
      {failed !== undefined && failedError !== null && (
        <p className="cache-error" role="status">{failed.label}: {failedError.message}</p>
      )}
      {untouched && <p className="mail-widget-note">아직 자료를 가져오지 않았습니다.</p>}
      {!untouched && fetched.length > 0 && recent.length === 0 && <p className="mail-widget-note">받은 메일이 없습니다.</p>}
      <ul className="mail-widget-list">
        {recent.map(({ account: mail, message }) => {
          const subject = message.subject === '' ? '(제목 없음)' : message.subject;
          const color = ACCOUNT_COLORS[accounts.indexOf(mail) % ACCOUNT_COLORS.length];
          const content = (
            <>
              <span className="mail-widget-dot" style={{ background: color }} title={mail.label}>
                <span className="sr-only">{mail.label}</span>
              </span>
              <span className="mail-widget-from">{message.from}</span>
              <span className="mail-widget-time">{shortMailTime(message.date, now)}</span>
              <span className="mail-widget-subject">{message.unread && <span className="sr-only">안 읽음 </span>}{subject}</span>
              {message.preview !== '' && <span className="mail-widget-preview">{message.preview}</span>}
            </>
          );
          const className = `mail-widget-row${message.unread ? ' mail-widget-row-unread' : ''}`;
          return (
            <li key={`${mail.id}:${message.id}`}>
              {message.url !== ''
                ? <a className={className} href={message.url} target="_blank" rel="noopener noreferrer" title={subject}>{content}</a>
                : <div className={className} title={subject}>{content}</div>}
            </li>
          );
        })}
      </ul>
    </>
  );
}

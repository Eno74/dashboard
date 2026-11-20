import { type MouseEvent, useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react';
import { createPortal } from 'react-dom';
import { type Cached, getMailCache } from '../lib/cache.ts';
import { mailAccountsStoreFor, sortedRecentMail } from '../lib/mailAccounts.ts';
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

/** Time of day for today's mail, month and day before that. */
function shortMailTime(date: string | null, now: Date): string {
  if (date === null) return '';
  const at = new Date(date);
  if (Number.isNaN(at.getTime())) return '';
  if (at.toDateString() === now.toDateString()) {
    return at.toLocaleTimeString('ko-KR', { hour: '2-digit', minute: '2-digit' });
  }
  return at.toLocaleDateString('ko-KR', { month: 'numeric', day: 'numeric' });
}

export function MailWidget({ headerActionsTarget }: WidgetProps) {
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
        : <MailSummary accountId={account.id} onOpen={(event) => open(event, true)} />}
    </div>
  );
}

function MailSummary({ accountId, onOpen }: { accountId: number; onOpen: (event: MouseEvent<HTMLElement>) => void }) {
  const accounts = useStore(mailAccountsStoreFor(accountId));
  const caches = useMailCaches(accounts);

  useEffect(() => {
    const stop = trackRefreshTarget('mail', {});
    void requestRefresh('mail');
    return stop;
  }, []);

  const boxes = useMemo(() => new Map(accounts.map((mail) => [mail.id, caches.get(mail.id)?.data ?? null])), [accounts, caches]);
  const recent = useMemo(() => sortedRecentMail(accounts, boxes, 2), [accounts, boxes]);

  if (accounts.length === 0) {
    return (
      <div className="mail-widget-empty">
        <p className="mail-widget-note">메일 화면에서 계정을 추가하세요.</p>
        <button type="button" className="pill pill-quiet" onClick={onOpen}>메일 화면 열기</button>
      </div>
    );
  }

  const fetched = accounts.filter((mail) => boxes.get(mail.id) != null);
  const unread = fetched.reduce((sum, mail) => sum + (boxes.get(mail.id)?.unread ?? 0), 0);
  const reportsUnread = fetched.some((mail) => boxes.get(mail.id)?.unread != null);
  const failed = accounts.find((mail) => caches.get(mail.id)?.error != null);
  const failedError = failed === undefined ? null : caches.get(failed.id)?.error ?? null;
  const untouched = accounts.every((mail) => {
    const cached = caches.get(mail.id);
    return cached === undefined || (cached.data === null && cached.error === null);
  });
  const now = new Date();

  return (
    <>
      {reportsUnread && (
        <p className="mail-widget-unread">
          <span className="mail-widget-unread-count">{unread}</span> 안 읽은 메일
        </p>
      )}
      {failed !== undefined && failedError !== null && (
        <p className="cache-error" role="status">
          일부 계정을 가져오지 못했습니다. {failed.label}: {failedError.message}
        </p>
      )}
      {untouched && <p>아직 자료를 가져오지 않았습니다.</p>}
      {!untouched && fetched.length > 0 && recent.length === 0 && <p className="mail-widget-note">받은 메일이 없습니다.</p>}
      <ul className="mail-widget-list">
        {recent.map(({ account: mail, message }) => {
          const subject = message.subject === '' ? '(제목 없음)' : message.subject;
          const content = (
            <>
              <span className={`mail-widget-dot${message.unread ? ' mail-widget-dot-unread' : ''}`}>
                {message.unread && <span className="sr-only">안 읽음</span>}
              </span>
              <span className="mail-widget-from">{message.from}</span>
              <span className="mail-widget-time">{shortMailTime(message.date, now)}</span>
              <span className="mail-widget-subject">{subject}</span>
              <span className="mail-widget-account">{mail.label}</span>
            </>
          );
          return (
            <li key={`${mail.id}:${message.id}`}>
              {message.url !== ''
                ? <a className="mail-widget-row" href={message.url} target="_blank" rel="noopener noreferrer" title={subject}>{content}</a>
                : <div className="mail-widget-row" title={subject}>{content}</div>}
            </li>
          );
        })}
      </ul>
    </>
  );
}

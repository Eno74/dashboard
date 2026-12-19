import { type MouseEvent, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { caches, contestsSeenAt, settings } from '../lib/cache.ts';
import { countryName, filterHackathons, HACKATHON_SOURCE_NAMES, hackathonDeadlineLabel, isNewContest, markOf } from '../hackathons/hackathons.ts';
import { attentionSummary, harnessDday, harnessStateName } from '../hackathons/harness.ts';
import type { ContestMark, Hackathon } from '../hackathons/model.ts';
import { diveIntoWidget } from '../space/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { HACKATHONS_HASH, hackathonsHash } from '../lib/route.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { useNow } from '../hackathons/useNow.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { setShowsAll, ShowMore, showsAll } from './ShowMore.tsx';
import type { WidgetProps } from './types.ts';

const INTERACTIVE = 'button, a, input, select, textarea, label';
const NO_ITEMS: Hackathon[] = [];
const NO_MARKS: ContestMark[] = [];
/** Harness contests the widget lists ahead of the contest list until opened with "show more". */
const ATTENTION_ROWS = 3;
/** Contests listed until opened with "show more". */
const CONTEST_ROWS = 5;
const ATTENTION_HASH = hackathonsHash('attention');

/** Korean places by 시/도, elsewhere by country. */
function placeBadge(item: Hackathon): string {
  if (item.online) return '온라인';
  const place = item.places[0];
  if (place === undefined) return '장소 미정';
  return place.country === 'KR' && place.region !== '' ? place.region : countryName(place.country);
}

export function HackathonsWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const cached = useCached(caches.hackathons);
  const marks = useCached(caches.contestMarks);
  const harness = useCached(caches.contestHarness);
  const seenAt = useStore(contestsSeenAt);
  const { hackathonFilter } = useStore(settings);
  const now = useNow(cached.data?.items ?? NO_ITEMS);
  useEffect(() => {
    const stopContests = trackRefreshTarget('hackathons', {});
    const stopMarks = trackRefreshTarget('contestMarks', {});
    const stopHarness = trackRefreshTarget('contestHarness', {});
    void requestRefresh('hackathons');
    void requestRefresh('contestMarks');
    void requestRefresh('contestHarness');
    return () => {
      stopContests();
      stopMarks();
      stopHarness();
    };
  }, []);

  const diving = useRef<AbortController | null>(null);
  useEffect(() => () => diving.current?.abort(), []);

  function open(event: MouseEvent<HTMLElement>, fromButton = false, hash = HACKATHONS_HASH) {
    if (!fromButton && event.target instanceof Element && event.target.closest(INTERACTIVE)) return;
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || diving.current) return;
    const controller = new AbortController();
    diving.current = controller;
    void diveIntoWidget(frame, hash, controller.signal).finally(() => {
      if (diving.current === controller) diving.current = null;
    });
  }

  const openButton = (
    <button type="button" className="hackathons-widget-open" aria-label="공모전 화면 열기"
      title="공모전 화면 열기 (위젯 더블클릭)" onClick={(event) => open(event, true)}>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </button>
  );
  // Hidden contests drop out; interested ones come first, each group by deadline.
  const interested = new Set<string>();
  const shown = filterHackathons(cached.data?.items ?? [], hackathonFilter, now).filter((item) => {
    const status = markOf(item, marks.data ?? NO_MARKS)?.status ?? null;
    if (status === 'interested') interested.add(item.id);
    return status !== 'hidden';
  });
  const allContests = showsAll(instance.config, 'contests');
  const allAttention = showsAll(instance.config, 'attention');
  const ordered = [...shown.filter((item) => interested.has(item.id)), ...shown.filter((item) => !interested.has(item.id))];
  const items = allContests ? ordered : ordered.slice(0, CONTEST_ROWS);
  const newCount = shown.filter((item) => isNewContest(item, seenAt)).length;
  const snap = harness.data?.snapshot ?? null;
  const attention = snap === null ? null : attentionSummary(snap, allAttention ? Number.POSITIVE_INFINITY : ATTENTION_ROWS);
  const toggleList = (list: string, all: boolean) => onConfigChange(setShowsAll(instance.config, list, !all));
  // Plain links still work without the dive (new tab, keyboard); a plain click plays it.
  const openAttention = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    open(event, true, ATTENTION_HASH);
  };

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="hackathons-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
      {attention !== null && attention.total > 0 && (
        <section className="hackathons-widget-attention" aria-label="공모전 하네스 확인 필요">
          <a className="hackathons-widget-attention-head" href={ATTENTION_HASH} onClick={openAttention}>
            {attention.approvals > 0 && <strong>제출 승인 대기 {attention.approvals}개</strong>}
            <span>확인 필요 {attention.total}개</span>
            <span aria-hidden="true">→</span>
          </a>
          <ul className="hackathons-widget-attention-list">
            {attention.top.map(({ id, entry }) => (
              <li key={id} className="hackathons-widget-row">
                <a className="hackathons-widget-title" href={ATTENTION_HASH} onClick={openAttention} title={entry?.title ?? id}>
                  {entry?.title ?? id}
                </a>
                <span className="hackathons-widget-deadline">{entry === null ? '' : harnessDday(entry.deadline, now)}</span>
                <span className="hackathons-widget-badge" data-harness-state={entry?.state}>
                  {entry === null ? '확인 코드' : harnessStateName(entry.state)}
                </span>
              </li>
            ))}
          </ul>
          <ShowMore total={attention.total} limit={ATTENTION_ROWS} expanded={allAttention}
            onToggle={() => toggleList('attention', allAttention)} />
        </section>
      )}
      <CacheStatus cached={cached} label="공모전" />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>}
      {cached.data !== null && items.length === 0 && <CardState kind="empty">필터에 맞는 공모전이 없습니다</CardState>}
      {newCount > 0 && <p className="hackathons-widget-note">새 공고 {newCount}개</p>}
      <ul className="hackathons-widget-list">
        {items.map((item) => (
          <li key={item.id} className="hackathons-widget-row">
            <a className="hackathons-widget-title" href={item.url} target="_blank" rel="noopener noreferrer" title={item.title}>
              {interested.has(item.id) ? `★ ${item.title}` : item.title}
            </a>
            <span className="hackathons-widget-deadline">{hackathonDeadlineLabel(item, now)}</span>
            <span className="hackathons-widget-badge">{placeBadge(item)}</span>
          </li>
        ))}
      </ul>
      <ShowMore total={ordered.length} limit={CONTEST_ROWS} expanded={allContests}
        onToggle={() => toggleList('contests', allContests)} />
      {(cached.data?.failed.length ?? 0) > 0 && (
        <p className="hackathons-widget-note hackathons-widget-failed" role="status">
          {cached.data?.failed.map((source) => HACKATHON_SOURCE_NAMES[source]).join(' · ')} 갱신 실패
        </p>
      )}
    </div>
  );
}

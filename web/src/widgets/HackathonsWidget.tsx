import { type MouseEvent, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { caches, settings } from '../lib/cache.ts';
import { countryName, filterHackathons, HACKATHON_SOURCE_NAMES, hackathonDeadlineLabel } from '../lib/hackathons.ts';
import type { Hackathon } from '../lib/model.ts';
import { diveIntoWidget } from '../lib/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { HACKATHONS_HASH } from '../lib/route.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import type { WidgetProps } from './types.ts';

const INTERACTIVE = 'button, a, input, select, textarea, label';

/** Korean places by 시/도, elsewhere by country. */
function placeBadge(item: Hackathon): string {
  if (item.online) return '온라인';
  const place = item.places[0];
  if (place === undefined) return '장소 미정';
  return place.country === 'KR' && place.region !== '' ? place.region : countryName(place.country);
}

export function HackathonsWidget({ headerActionsTarget }: WidgetProps) {
  const cached = useCached(caches.hackathons);
  const { hackathonFilter } = useStore(settings);
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const stop = trackRefreshTarget('hackathons', {});
    void requestRefresh('hackathons');
    const timer = setInterval(() => setNow(Date.now()), 60_000);
    return () => { stop(); clearInterval(timer); };
  }, []);

  const diving = useRef<AbortController | null>(null);
  useEffect(() => () => diving.current?.abort(), []);

  function open(event: MouseEvent<HTMLElement>, fromButton = false) {
    if (!fromButton && event.target instanceof Element && event.target.closest(INTERACTIVE)) return;
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || diving.current) return;
    const controller = new AbortController();
    diving.current = controller;
    void diveIntoWidget(frame, HACKATHONS_HASH, controller.signal).finally(() => {
      if (diving.current === controller) diving.current = null;
    });
  }

  const openButton = (
    <button type="button" className="hackathons-widget-open" aria-label="해커톤 화면 열기"
      title="해커톤 화면 열기 (위젯 더블클릭)" onClick={(event) => open(event, true)}>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </button>
  );
  const items = filterHackathons(cached.data?.items ?? [], hackathonFilter, now).slice(0, 5);

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="hackathons-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
      <CacheStatus cached={cached} label="해커톤" />
      {cached.data === null && cached.error === null && <p>아직 자료를 가져오지 않았습니다.</p>}
      {cached.data !== null && items.length === 0 && <p className="hackathons-widget-note">필터에 맞는 해커톤이 없습니다</p>}
      {(cached.data?.failed.length ?? 0) > 0 && (
        <p className="hackathons-widget-note" role="status">{cached.data?.failed.map((source) => HACKATHON_SOURCE_NAMES[source]).join(' · ')} 갱신 실패</p>
      )}
      <ul className="hackathons-widget-list">
        {items.map((item) => (
          <li key={item.id} className="hackathons-widget-row">
            <a className="hackathons-widget-title" href={item.url} target="_blank" rel="noopener noreferrer" title={item.title}>{item.title}</a>
            <span className="hackathons-widget-deadline">{hackathonDeadlineLabel(item, now)}</span>
            <span className="hackathons-widget-badge">{placeBadge(item)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

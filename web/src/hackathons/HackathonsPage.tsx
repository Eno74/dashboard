import { type MouseEvent, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import { caches, settings, updateSettings } from '../lib/cache.ts';
import {
  CONTEST_FIELD_NAMES, CONTEST_FIELDS, contestFieldCounts, countryName, filterHackathons, HACKATHON_PERIOD_NAMES,
  HACKATHON_SOURCE_NAMES, HACKATHON_SOURCES, hackathonCountries, hackathonDeadlineLabel, hackathonEndMs,
  hackathonPeriodText, matchesFields,
} from '../lib/hackathons.ts';
import type { Hackathon, HackathonFilter } from '../lib/model.ts';
import { surfaceToDashboard, useDiveArrival } from '../lib/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { useNow } from '../lib/useNow.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';

const PANELS = '.hackathons-panel';
const NO_ITEMS: Hackathon[] = [];
const CARDS_PER_PAGE = 48;

export function HackathonsPage() {
  const { session, account } = useActiveAccount();
  const root = useRef<HTMLElement>(null);
  const cached = useCached(caches.hackathons);
  const { hackathonFilter: filter } = useStore(settings);
  const [search, setSearch] = useState('');
  const [saveFailed, setSaveFailed] = useState(false);
  const now = useNow(cached.data?.items ?? NO_ITEMS);
  const [expanded, setExpanded] = useState<string | null>('KR');
  // Page through the cards: hundreds of panels made the page take seconds to mount and animate.
  const listKey = JSON.stringify([filter, search]);
  const [more, setMore] = useState({ key: listKey, limit: CARDS_PER_PAGE });
  const limit = more.key === listKey ? more.limit : CARDS_PER_PAGE;

  useEffect(() => {
    const stop = trackRefreshTarget('hackathons', {});
    void requestRefresh('hackathons');
    return stop;
  }, []);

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

  function changeFilter(change: Partial<HackathonFilter>) {
    setSaveFailed(!updateSettings({ hackathonFilter: { ...filter, ...change } }));
  }

  function toggleCountry(country: string) {
    changeFilter({ places: filter.places.includes(country) ? filter.places.filter((p) => p !== country)
      : [...filter.places.filter((p) => !p.startsWith(`${country}:`)), country] });
  }

  // Picking one region of a wholly picked country narrows the pick to that region.
  function toggleRegion(country: string, region: string) {
    const key = `${country}:${region}`;
    changeFilter({ places: filter.places.includes(key) ? filter.places.filter((p) => p !== key)
      : [...filter.places.filter((p) => p !== country), key] });
  }

  // Counts follow the other filters, not the pick they count for.
  const live = (cached.data?.items ?? []).filter((item) => hackathonEndMs(item) > now &&
    !filter.hiddenSources.includes(item.source) && (!filter.freeOnly || item.free !== false));
  const fieldCounts = contestFieldCounts(live);
  const countries = hackathonCountries(live.filter((item) => matchesFields(item, filter.hiddenFields)), filter.places);
  const open = countries.find((c) => c.country === expanded);
  const query = search.trim().toLocaleLowerCase('ko-KR');
  const items = filterHackathons(cached.data?.items ?? [], filter, now).filter((item) =>
    !query || [item.title, item.host, ...item.tags].some((text) => text.toLocaleLowerCase('ko-KR').includes(query)));

  return (
    <main className="hackathons" ref={root}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the back button */}
      <header className="hackathons-bar hackathons-panel" onDoubleClick={onBarDoubleClick}>
        <h1>공모전</h1>
        <span className="hackathons-sub">해커톤 포함</span>
        <button type="button" className="pill pill-quiet hackathons-bar-exit" aria-label="대시보드로 돌아가기"
          title="대시보드로 돌아가기" onClick={back}>
          <svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor"
            strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round">
            <path d="m21 3-7 7m0-7v7h7M3 21l7-7m-7 0h7v7" />
          </svg>
        </button>
      </header>
      {account === null ? (
        <div className="hackathons-panel hackathons-login"><LoginPanel session={session} /></div>
      ) : (
        <>
          <section className="hackathons-panel hackathons-filters" aria-label="공모전 필터">
            <fieldset>
              <legend>분야</legend>
              <div className="hackathons-chips">
                {CONTEST_FIELDS.map((field) => (
                  <button key={field} type="button" className="hackathons-chip" aria-pressed={!filter.hiddenFields.includes(field)}
                    onClick={() => changeFilter({ hiddenFields: filter.hiddenFields.includes(field) ? filter.hiddenFields.filter((f) => f !== field) : [...filter.hiddenFields, field] })}>
                    {CONTEST_FIELD_NAMES[field]}<span className="hackathons-chip-count">{fieldCounts[field]}</span>
                  </button>
                ))}
              </div>
            </fieldset>
            <fieldset>
              <legend>출처</legend>
              <div className="hackathons-chips">
                {HACKATHON_SOURCES.map((source) => (
                  <button key={source} type="button" className="hackathons-chip" aria-pressed={!filter.hiddenSources.includes(source)}
                    onClick={() => changeFilter({ hiddenSources: filter.hiddenSources.includes(source) ? filter.hiddenSources.filter((s) => s !== source) : [...filter.hiddenSources, source] })}>
                    {HACKATHON_SOURCE_NAMES[source]}
                  </button>
                ))}
              </div>
            </fieldset>
            <fieldset>
              <legend>참가 장소</legend>
              <div className="hackathons-chips">
                <button type="button" className="hackathons-chip" aria-pressed={filter.online} onClick={() => changeFilter({ online: !filter.online })}>온라인</button>
                {countries.map(({ country, count }) => {
                  const whole = filter.places.includes(country);
                  const some = !whole && filter.places.some((p) => p.startsWith(`${country}:`));
                  return (
                    <button key={country} type="button" className="hackathons-chip" aria-pressed={whole ? true : some ? 'mixed' : false}
                      aria-expanded={expanded === country} aria-controls={expanded === country ? `hackathons-regions-${country}` : undefined}
                      onClick={() => setExpanded(expanded === country ? null : country)}>
                      {countryName(country)}<span className="hackathons-chip-count">{count}</span>
                    </button>
                  );
                })}
              </div>
              {open !== undefined && (
                <fieldset className="hackathons-chips hackathons-regions" id={`hackathons-regions-${open.country}`}>
                  <legend className="hackathons-visually-hidden">{countryName(open.country)} 지역</legend>
                  <button type="button" className="hackathons-chip" aria-pressed={filter.places.includes(open.country)}
                    onClick={() => toggleCountry(open.country)}>
                    전체<span className="hackathons-chip-count">{open.count}</span>
                  </button>
                  {open.regions.map(({ region, count }) => (
                    <button key={region} type="button" className="hackathons-chip" aria-pressed={filter.places.includes(`${open.country}:${region}`)}
                      onClick={() => toggleRegion(open.country, region)}>
                      {region}<span className="hackathons-chip-count">{count}</span>
                    </button>
                  ))}
                </fieldset>
              )}
            </fieldset>
            <div className="hackathons-filter-bottom">
              <button type="button" className="hackathons-chip" aria-pressed={filter.freeOnly} onClick={() => changeFilter({ freeOnly: !filter.freeOnly })}>무료만</button>
              <span className="hackathons-sub">참가비 미확인 대회 포함</span>
              <label className="hackathons-search">검색
                <input type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="제목 · 주최 · 태그" />
              </label>
            </div>
            {saveFailed && <p className="cache-error" role="status">이 브라우저에 필터를 저장하지 못했습니다. 현재 화면에는 적용되었습니다.</p>}
          </section>
          <section className="hackathons-panel hackathons-status" aria-label="조회 상태">
            <div className="hackathons-status-row">
              <strong>{items.length}개</strong>
              {cached.fetchedAt !== null && <span className="hackathons-sub">마지막 갱신 {formatTime(cached.fetchedAt)}</span>}
              <RefreshButton onRefresh={() => requestRefresh('hackathons')} />
            </div>
            <CacheStatus cached={cached} label="공모전" />
            {(cached.data?.failed.length ?? 0) > 0 && (
              <p className="hackathons-notice" role="status">{cached.data?.failed.map((source) => HACKATHON_SOURCE_NAMES[source]).join(' · ')} 갱신 실패 — 이전에 가져온 자료가 있으면 표시합니다.</p>
            )}
            <p className="hackathons-sub">참가 자격과 정확한 마감 시각은 주최 측 안내를 확인하세요. 시각이 없는 날짜는 서울 기준입니다.</p>
            {cached.data === null && cached.error === null && <p>아직 자료를 가져오지 않았습니다.</p>}
            {cached.data !== null && items.length === 0 && <p>필터에 맞는 공모전이 없습니다</p>}
          </section>
          <div className="hackathons-cards">
            {items.slice(0, limit).map((item) => (
              <article className="hackathons-panel hackathons-card" key={item.id}>
                <div className="hackathons-card-top">
                  <span className="hackathons-source">{HACKATHON_SOURCE_NAMES[item.source]}
                    <span className="hackathons-fields"> · {item.fields.map((f) => CONTEST_FIELD_NAMES[f]).join(' · ')}</span></span>
                  <span className="hackathons-deadline">{hackathonDeadlineLabel(item, now)}</span>
                </div>
                <h2><a href={item.url} target="_blank" rel="noopener noreferrer">{item.title}</a></h2>
                {item.host && <p className="hackathons-host">주최 {item.host}</p>}
                <p className="hackathons-location">{[...(item.online ? ['온라인'] : []), ...item.places.map((p) => p.label)].join(' · ') || '장소 미정'}</p>
                <p className="hackathons-sub">{item.free === true ? '무료' : item.free === false ? '유료' : '참가비 미확인'}</p>
                {item.tags.length > 0 && <ul className="hackathons-tags">{[...new Set(item.tags)].map((tag) => <li key={tag}>{tag}</li>)}</ul>}
                {item.prize && <p className="hackathons-prize">상금 · 혜택 {item.prize}</p>}
                <p className="hackathons-period"><span>{HACKATHON_PERIOD_NAMES[item.periodKind]}</span> {hackathonPeriodText(item)}</p>
              </article>
            ))}
          </div>
          {items.length > limit && (
            <button type="button" className="pill pill-quiet hackathons-more"
              onClick={() => setMore({ key: listKey, limit: limit + CARDS_PER_PAGE })}>
              더 보기 ({items.length - limit}개 남음)
            </button>
          )}
        </>
      )}
    </main>
  );
}

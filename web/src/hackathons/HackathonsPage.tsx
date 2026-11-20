import { Fragment, type MouseEvent, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import { CALENDAR_NOT_CONNECTED, createCalendarEvent, LOGIN_PATH, putContestMark } from '../lib/api.ts';
import { caches, contestsSeenAt, settings, updateSettings } from '../lib/cache.ts';
import {
  CONTEST_FIELD_NAMES, CONTEST_FIELDS, CONTEST_TARGET_NAMES, CONTEST_TARGETS, contestCalendarInput, contestFieldCounts,
  type ContestSort, countryName, filterHackathons, HACKATHON_PERIOD_NAMES, HACKATHON_SOURCE_NAMES, HACKATHON_SOURCES,
  hackathonCountries, hackathonDeadlineLabel, hackathonEndMs, hackathonPeriodText, isNewContest, markOf, matchesFields,
  sortHackathons, sourcesOf, targetsText,
} from '../lib/hackathons.ts';
import type { ContestMark, ContestMarkStatus, Hackathon, HackathonFilter } from '../lib/model.ts';
import { surfaceToDashboard, useDiveArrival } from '../lib/portalTransition.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { useNow } from '../lib/useNow.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';

const PANELS = '.hackathons-panel';
const NO_ITEMS: Hackathon[] = [];
const NO_MARKS: ContestMark[] = [];
const CARDS_PER_PAGE = 48;

type ContestView = 'all' | 'new' | ContestMarkStatus;

const MARK_NAMES: readonly (readonly [ContestMarkStatus, string])[] = [['interested', '관심'], ['applied', '지원함'], ['hidden', '숨김']];
const SORT_NAMES: readonly (readonly [ContestSort, string])[] = [['deadline', '마감순'], ['prize', '상금순'], ['recent', '최신순']];
const VIEW_NAMES: readonly (readonly [ContestView, string])[] = [['all', '전체'], ['new', '새 공고'], ...MARK_NAMES];

export function HackathonsPage() {
  const { session, account } = useActiveAccount();
  const root = useRef<HTMLElement>(null);
  const cached = useCached(caches.hackathons);
  const { hackathonFilter: filter } = useStore(settings);
  const [search, setSearch] = useState('');
  const [saveFailed, setSaveFailed] = useState(false);
  const now = useNow(cached.data?.items ?? NO_ITEMS);
  const [expanded, setExpanded] = useState<string | null>('KR');
  const [view, setView] = useState<ContestView>('all');
  const [sort, setSort] = useState<ContestSort>('deadline');
  // Page through the cards: hundreds of panels made the page take seconds to mount and animate.
  const listKey = JSON.stringify([filter, search, view, sort]);
  const [more, setMore] = useState({ key: listKey, limit: CARDS_PER_PAGE });
  const limit = more.key === listKey ? more.limit : CARDS_PER_PAGE;
  const marks = useCached(caches.contestMarks);
  const calendar = useCached(caches.calendar);
  // "New" means first seen by the server after the previous visit on this device.
  const [seenAt] = useState(() => contestsSeenAt.get());
  // Keyed by the mark id being written; null is a pending removal.
  const [pending, setPending] = useState<Record<string, ContestMarkStatus | null>>({});
  const [markError, setMarkError] = useState<string | null>(null);
  // 'adding', 'added', or an error message, per contest id.
  const [calendarState, setCalendarState] = useState<Record<string, string>>({});

  useEffect(() => {
    const stop = trackRefreshTarget('hackathons', {});
    void requestRefresh('hackathons');
    return stop;
  }, []);

  useEffect(() => {
    const stop = trackRefreshTarget('contestMarks', {});
    void requestRefresh('contestMarks');
    return stop;
  }, []);

  useEffect(() => {
    contestsSeenAt.set(Date.now());
    return () => { contestsSeenAt.set(Date.now()); };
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

  const markList = marks.data ?? NO_MARKS;

  function markStatus(item: Hackathon): ContestMarkStatus | null {
    const mark = markOf(item, markList);
    const waiting = pending[mark?.id ?? item.id];
    return waiting !== undefined ? waiting : mark?.status ?? null;
  }

  // Shown at once, written to the server, rolled back when the write fails.
  async function setMark(item: Hackathon, status: ContestMarkStatus | null) {
    const id = markOf(item, markList)?.id ?? item.id;
    const settle = () => setPending((current) => Object.fromEntries(Object.entries(current).filter(([key]) => key !== id)));
    setPending((current) => ({ ...current, [id]: status }));
    setMarkError(null);
    try {
      await putContestMark(id, status);
    } catch (err) {
      settle();
      setMarkError(errorMessage(err));
      return;
    }
    // Saved on the server either way; a failed refresh is corrected by the next one.
    await requestRefresh('contestMarks');
    settle();
  }

  async function addToCalendar(item: Hackathon) {
    setCalendarState((current) => ({ ...current, [item.id]: 'adding' }));
    try {
      await createCalendarEvent(contestCalendarInput(item));
    } catch (err) {
      setCalendarState((current) => ({ ...current, [item.id]: errorMessage(err) }));
      return;
    }
    setCalendarState((current) => ({ ...current, [item.id]: 'added' }));
    void requestRefresh('calendar');
  }

  // Counts follow the other filters, not the pick they count for.
  const live = (cached.data?.items ?? []).filter((item) => hackathonEndMs(item) > now &&
    sourcesOf(item).some((s) => !filter.hiddenSources.includes(s)) &&
    (item.targets.length === 0 || item.targets.some((t) => !filter.hiddenTargets.includes(t))) &&
    (!filter.freeOnly || item.free !== false));
  const fieldCounts = contestFieldCounts(live);
  const countries = hackathonCountries(live.filter((item) => matchesFields(item, filter.hiddenFields)), filter.places);
  const open = countries.find((c) => c.country === expanded);
  const query = search.trim().toLocaleLowerCase('ko-KR');
  const matched = filterHackathons(cached.data?.items ?? [], filter, now).filter((item) =>
    !query || [item.title, item.host, ...item.tags].some((text) => text.toLocaleLowerCase('ko-KR').includes(query)));
  const statuses = new Map(matched.map((item) => [item.id, markStatus(item)]));
  const fresh = new Set(matched.filter((item) => isNewContest(item, seenAt)).map((item) => item.id));
  const viewCounts: Record<ContestView, number> = { all: 0, new: 0, interested: 0, applied: 0, hidden: 0 };
  for (const item of matched) {
    const status = statuses.get(item.id) ?? null;
    if (status !== 'hidden') viewCounts.all++;
    if (status !== 'hidden' && fresh.has(item.id)) viewCounts.new++;
    if (status !== null) viewCounts[status]++;
  }
  const items = sortHackathons(matched.filter((item) => {
    const status = statuses.get(item.id) ?? null;
    if (view === 'all') return status !== 'hidden';
    if (view === 'new') return status !== 'hidden' && fresh.has(item.id);
    return status === view;
  }), sort);

  return (
    <main className="hackathons" ref={root}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the back button */}
      <header className="hackathons-bar hackathons-panel" onDoubleClick={onBarDoubleClick}>
        <h1>공모전</h1>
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
              <legend>대상</legend>
              <div className="hackathons-chips">
                {CONTEST_TARGETS.map((target) => (
                  <button key={target} type="button" className="hackathons-chip" aria-pressed={!filter.hiddenTargets.includes(target)}
                    onClick={() => changeFilter({ hiddenTargets: filter.hiddenTargets.includes(target) ? filter.hiddenTargets.filter((t) => t !== target) : [...filter.hiddenTargets, target] })}>
                    {CONTEST_TARGET_NAMES[target]}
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
              <fieldset className="hackathons-chips hackathons-view">
                <legend className="hackathons-visually-hidden">보기</legend>
                {VIEW_NAMES.map(([key, name]) => (
                  <button key={key} type="button" className="hackathons-chip" aria-pressed={view === key} onClick={() => setView(key)}>
                    {name}{key !== 'all' && <span className="hackathons-chip-count">{viewCounts[key]}</span>}
                  </button>
                ))}
              </fieldset>
              <label className="hackathons-sort">정렬
                <select value={sort} onChange={(event) => {
                  const picked = SORT_NAMES.find(([key]) => key === event.target.value);
                  if (picked) setSort(picked[0]);
                }}>
                  {SORT_NAMES.map(([key, name]) => <option key={key} value={key}>{name}</option>)}
                </select>
              </label>
              {cached.fetchedAt !== null && <span className="hackathons-sub">마지막 갱신 {formatTime(cached.fetchedAt)}</span>}
              <RefreshButton onRefresh={() => requestRefresh('hackathons')} />
            </div>
            {markError !== null && <p className="cache-error" role="status">표시를 저장하지 못했습니다. {markError}</p>}
            <CacheStatus cached={cached} label="공모전" />
            {(cached.data?.failed.length ?? 0) > 0 && (
              <p className="hackathons-notice" role="status">{cached.data?.failed.map((source) => HACKATHON_SOURCE_NAMES[source]).join(' · ')} 갱신 실패 — 이전에 가져온 자료가 있으면 표시합니다.</p>
            )}
            <p className="hackathons-sub">참가 자격과 정확한 마감 시각은 주최 측 안내를 확인하세요. 시각이 없는 날짜는 서울 기준입니다.</p>
            {cached.data === null && cached.error === null && <p>아직 자료를 가져오지 않았습니다.</p>}
            {cached.data !== null && items.length === 0 && <p>필터에 맞는 공모전이 없습니다</p>}
          </section>
          <div className="hackathons-cards">
            {items.slice(0, limit).map((item) => {
              const status = statuses.get(item.id) ?? null;
              const targets = targetsText(item.targets);
              const input = contestCalendarInput(item);
              const inCalendar = calendar.data?.some((event) => event.allDay && event.title === input.title && event.start === input.start) ?? false;
              const adding = calendarState[item.id];
              const calendarError = adding !== undefined && adding !== 'adding' && adding !== 'added' ? adding : null;
              return (
                <article className="hackathons-panel hackathons-card" key={item.id}>
                  <div className="hackathons-card-top">
                    <span className="hackathons-source">{HACKATHON_SOURCE_NAMES[item.source]}
                      {item.others.map((other) => (
                        <Fragment key={other.id}>
                          {' · '}<a href={other.url} target="_blank" rel="noopener noreferrer">{HACKATHON_SOURCE_NAMES[other.source]}</a>
                        </Fragment>
                      ))}
                      <span className="hackathons-fields"> · {item.fields.map((f) => CONTEST_FIELD_NAMES[f]).join(' · ')}</span></span>
                    {fresh.has(item.id) && <span className="hackathons-badge">새 공고</span>}
                    {item.previousEnd !== null && <span className="hackathons-badge">마감 변경</span>}
                    <span className="hackathons-deadline">{hackathonDeadlineLabel(item, now)}</span>
                  </div>
                  <h2><a href={item.url} target="_blank" rel="noopener noreferrer">{item.title}</a></h2>
                  {item.host && <p className="hackathons-host">주최 {item.host}</p>}
                  {targets && <p className="hackathons-sub">대상 {targets}</p>}
                  <p className="hackathons-location">{[...(item.online ? ['온라인'] : []), ...item.places.map((p) => p.label)].join(' · ') || '장소 미정'}</p>
                  <p className="hackathons-sub">{item.free === true ? '무료' : item.free === false ? '유료' : '참가비 미확인'}</p>
                  {item.tags.length > 0 && <ul className="hackathons-tags">{[...new Set(item.tags)].map((tag) => <li key={tag}>{tag}</li>)}</ul>}
                  {item.prize && <p className="hackathons-prize">상금 · 혜택 {item.prize}</p>}
                  <p className="hackathons-period"><span>{HACKATHON_PERIOD_NAMES[item.periodKind]}</span> {hackathonPeriodText(item)}</p>
                  {/* A one-day period prints just that date, in the same format. */}
                  {item.previousEnd !== null && (
                    <p className="hackathons-sub">이전 마감 {hackathonPeriodText({ ...item, start: item.previousEnd, end: item.previousEnd })}</p>
                  )}
                  <div className="hackathons-card-actions">
                    {MARK_NAMES.map(([key, name]) => (
                      <button key={key} type="button" className="hackathons-chip" aria-pressed={status === key}
                        onClick={() => void setMark(item, status === key ? null : key)}>
                        {name}
                      </button>
                    ))}
                    <button type="button" className="pill pill-quiet" disabled={inCalendar || adding === 'adding' || adding === 'added'}
                      onClick={() => void addToCalendar(item)}>
                      {adding === 'adding' ? '추가하는 중…' : inCalendar || adding === 'added' ? '캘린더에 있음' : '캘린더에 추가'}
                    </button>
                  </div>
                  {calendarError !== null && (
                    <p className="cache-error" role="status">{calendarError}
                      {calendarError === CALENDAR_NOT_CONNECTED && <> <a href={LOGIN_PATH}>Google 캘린더 연결</a></>}
                    </p>
                  )}
                </article>
              );
            })}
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

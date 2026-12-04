import { Fragment, useEffect, useState } from 'react';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { PageLayout } from '../layout/PageLayout.tsx';
import { type PageTab, PageTabPanel, PageTabs } from '../layout/PageTabs.tsx';
import { CALENDAR_NOT_CONNECTED, createCalendarEvent, LOGIN_PATH, ServerError } from '../lib/api.ts';
import { type ContestMarkSnapshot, putContestMark, requestContestBrief } from './api.ts';
import { BriefPanel } from './BriefPanel.tsx';
import { BriefsLayout } from './BriefsTab.tsx';
import { HarnessAttentionLayout, HarnessProgressLayout } from './HarnessTab.tsx';
import { RunnerLayout } from './RunnerTab.tsx';
import { backendName } from './runnerStatus.ts';
import { useContestBriefs } from './useContestBriefs.ts';
import { caches, contestsSeenAt, settings, updateSettings } from '../lib/cache.ts';
import {
  CONTEST_FIELD_NAMES, CONTEST_FIELDS, CONTEST_TARGET_NAMES, CONTEST_TARGETS, contestCalendarInput, contestFieldCounts,
  type ContestSort, countryName, filterHackathons, HACKATHON_PERIOD_NAMES, HACKATHON_SOURCE_NAMES, HACKATHON_SOURCES,
  hackathonCountries, hackathonDateText, hackathonDeadlineLabel, hackathonEndMs, hackathonLocationText, hackathonPeriodText, isContestCalendarEvent,
  isNewContest, markOf, matchesFields, matchesSearch, sortHackathons, sourcesOf, targetsText,
} from './hackathons.ts';
import type { ContestMark, ContestMarkStatus, Hackathon, HackathonFilter } from './model.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { type HackathonsTab, hackathonsHash, hackathonsTabOf, useShownHash } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached, useStore } from '../lib/useCached.ts';
import { useNow } from './useNow.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';

const NO_ITEMS: Hackathon[] = [];
const NO_MARKS: ContestMark[] = [];
const CARDS_PER_PAGE = 48;

const TABS: readonly PageTab<HackathonsTab>[] = [
  { id: 'apply', label: '신청', hash: hackathonsHash('apply') },
  { id: 'progress', label: '진행', hash: hackathonsHash('progress') },
  { id: 'attention', label: '확인 필요', hash: hackathonsHash('attention') },
  { id: 'runner', label: '러너', hash: hackathonsHash('runner') },
  { id: 'briefs', label: '현황', hash: hackathonsHash('briefs') },
];

type ContestView = 'all' | 'new' | ContestMarkStatus;

const MARK_NAMES: readonly (readonly [ContestMarkStatus, string])[] = [['interested', '관심'], ['applied', '지원함'], ['hidden', '숨김']];
const SORT_NAMES: readonly (readonly [ContestSort, string])[] = [['deadline', '마감순'], ['prize', '상금순'], ['recent', '최신순']];
const VIEW_NAMES: readonly (readonly [ContestView, string])[] = [['all', '전체'], ['new', '새 공고'], ...MARK_NAMES];

/**
 * Contests page (#/hackathons): the list to apply from, the contest harness's contests in progress and those needing
 * the owner, the contest runner and the requested briefs.
 * Each tab is its own hash (lib/route.ts hackathonsHash), so back walks the tabs before it leaves.
 */
export function HackathonsPage() {
  const { session, account } = useActiveAccount();
  const tab = hackathonsTabOf(useShownHash());

  return (
    <DivePage className="hackathons" bar={account === null ? <h1>공모전</h1>
      : <PageTabs name="hackathons" label="공모전 화면" tabs={TABS} current={tab} />}>
      {account === null ? <LoginPanel session={session} /> : (
        <PageTabPanel name="hackathons" current={tab}>
          {tab === 'apply' && <HackathonsBoard />}
          {tab === 'progress' && <HarnessProgressLayout />}
          {tab === 'attention' && <HarnessAttentionLayout />}
          {tab === 'runner' && <RunnerLayout />}
          {tab === 'briefs' && <BriefsLayout />}
        </PageTabPanel>
      )}
    </DivePage>
  );
}

/** Filters, status and contest cards; placement in layoutConfig.ts. */
export function HackathonsBoard() {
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
  // "New" means made new by the server (addedAt) after the list last shown on this device.
  const [seenAt] = useState(() => contestsSeenAt.get());
  const shownAt = cached.fetchedAt;
  // Keyed by the mark id being written; null is a pending removal.
  const [pending, setPending] = useState<Record<string, ContestMarkStatus | null>>({});
  const [markError, setMarkError] = useState<string | null>(null);
  // 'adding', 'added', or an error message, per contest id.
  const [calendarState, setCalendarState] = useState<Record<string, string>>({});
  // The first refresh of this visit; the card says so instead of showing an empty list.
  const [loading, setLoading] = useState(true);
  // Phones fold the filter fieldsets away so the list starts on the first screen (CSS shows them on wide screens).
  const [filtersOpen, setFiltersOpen] = useState(false);
  const { briefs, error: briefsError, reload: loadBriefs } = useContestBriefs();
  // 'asking' or an error message, per contest id.
  const [briefAsking, setBriefAsking] = useState<Record<string, string>>({});
  const [openBriefs, setOpenBriefs] = useState<ReadonlySet<string>>(() => new Set());

  useEffect(() => {
    const stop = trackRefreshTarget('hackathons', {});
    void requestRefresh('hackathons').finally(() => setLoading(false));
    return stop;
  }, []);

  // Only what was actually shown counts as seen: a stale or failed refresh leaves the newer
  // contests new for the next visit.
  useEffect(() => {
    if (shownAt !== null) contestsSeenAt.set(Math.max(contestsSeenAt.get() ?? 0, shownAt));
  }, [shownAt]);

  useEffect(() => {
    const stop = trackRefreshTarget('contestMarks', {});
    void requestRefresh('contestMarks');
    return stop;
  }, []);

  // Only the owner's click asks: nothing requests a brief on its own.
  async function askBrief(id: string, contest: ContestMarkSnapshot) {
    setBriefAsking((current) => ({ ...current, [id]: 'asking' }));
    try {
      await requestContestBrief(id, contest);
    } catch (err) {
      const message = err instanceof ServerError && err.status === 400
        ? '요청하지 못했습니다. 기다리는 요청이 20개를 넘었거나 공모전 정보가 올바르지 않습니다.' : errorMessage(err);
      setBriefAsking((current) => ({ ...current, [id]: message }));
      return;
    }
    await loadBriefs();
    setBriefAsking((current) => Object.fromEntries(Object.entries(current).filter(([key]) => key !== id)));
  }

  function toggleBrief(id: string) {
    setOpenBriefs((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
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

  // Shown at once, written to the server with the contest as shown, rolled back when the write fails.
  async function setMark(id: string, contest: ContestMarkSnapshot, status: ContestMarkStatus | null) {
    const settle = () => setPending((current) => Object.fromEntries(Object.entries(current).filter(([key]) => key !== id)));
    setPending((current) => ({ ...current, [id]: status }));
    setMarkError(null);
    try {
      await putContestMark(id, status, contest);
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
  const countries = hackathonCountries(live.filter((item) => matchesFields(item, filter)), filter.places);
  const open = countries.find((c) => c.country === expanded);
  const query = search.trim().toLocaleLowerCase('ko-KR');
  const listed = (cached.data?.items ?? []).filter((item) => hackathonEndMs(item) > now);
  const listedIds = new Set(listed.flatMap((item) => [item.id, ...item.others.map((o) => o.id)]));
  const searched = listed.filter((item) => matchesSearch(item, query));
  const statuses = new Map(searched.map((item) => [item.id, markStatus(item)]));
  const matched = filterHackathons(searched, filter, now);
  const fresh = new Set(matched.filter((item) => isNewContest(item, seenAt)).map((item) => item.id));
  // Interested and applied contests that left the list (ended or taken down) stay in their views, shown from what
  // the mark saved.
  const kept = markList.flatMap((mark) => {
    const status = pending[mark.id] !== undefined ? pending[mark.id] : mark.status;
    if (listedIds.has(mark.id) || (status !== 'interested' && status !== 'applied')) return [];
    return query === '' || mark.title.toLocaleLowerCase('ko-KR').includes(query) ? [{ ...mark, status }] : [];
  });
  const viewCounts: Record<ContestView, number> = { all: 0, new: 0, interested: 0, applied: 0, hidden: 0 };
  for (const item of matched) {
    const status = statuses.get(item.id) ?? null;
    if (status !== 'hidden') viewCounts.all++;
    if (status !== 'hidden' && fresh.has(item.id)) viewCounts.new++;
  }
  // Marked views ignore the filters: a pick of places or fields must not hide what was marked.
  for (const item of searched) {
    const status = statuses.get(item.id) ?? null;
    if (status !== null) viewCounts[status]++;
  }
  for (const mark of kept) viewCounts[mark.status]++;
  const sorted = sortHackathons(view === 'all' || view === 'new'
    ? matched.filter((item) => statuses.get(item.id) !== 'hidden' && (view === 'all' || fresh.has(item.id)))
    : searched.filter((item) => statuses.get(item.id) === view), sort);
  // Interested contests lead the list, in the chosen order, like on the widget.
  const items = [...sorted.filter((item) => statuses.get(item.id) === 'interested'),
    ...sorted.filter((item) => statuses.get(item.id) !== 'interested')];
  const keptShown = kept.filter((mark) => mark.status === view);
  const picks = filter.places.length + (filter.online ? 1 : 0) + filter.hiddenSources.length + filter.hiddenFields.length +
    filter.hiddenTargets.length + (filter.freeOnly ? 1 : 0) + (filter.showEvents ? 1 : 0);

  return (
    <PageLayout
      page="hackathons"
      cards={{
        filters: (
          <Card className="hackathons-filters" aria-label="공모전 필터" data-open={filtersOpen}>
            <button type="button" className="hackathons-chip hackathons-filter-toggle" aria-expanded={filtersOpen}
              onClick={() => setFiltersOpen(!filtersOpen)}>
              {filtersOpen ? '필터 접기' : '필터 펼치기'}<span className="hackathons-chip-count">{picks}개 선택</span>
            </button>
            <fieldset>
              <legend>분야</legend>
              <div className="hackathons-chips">
                {CONTEST_FIELDS.map((field) => {
                  const shown = field === 'event' ? filter.showEvents : !filter.hiddenFields.includes(field);
                  return (
                    <button key={field} type="button" className="hackathons-chip" aria-pressed={shown}
                      onClick={() => changeFilter(field === 'event' ? { showEvents: !shown }
                        : { hiddenFields: shown ? [...filter.hiddenFields, field] : filter.hiddenFields.filter((f) => f !== field) })}>
                      {CONTEST_FIELD_NAMES[field]}<span className="hackathons-chip-count">{fieldCounts[field]}</span>
                    </button>
                  );
                })}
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
                <input type="search" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="제목 · 주최 · 태그 · 분야" />
              </label>
            </div>
            {saveFailed && <p className="cache-error" role="status">이 브라우저에 필터를 저장하지 못했습니다. 현재 화면에는 적용되었습니다.</p>}
          </Card>
        ),
        status: (
          <Card aria-label="조회 상태">
            <div className="hackathons-status-row">
              <strong>{items.length + keptShown.length}개</strong>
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
            {briefsError !== null && <p className="cache-error" role="status">브리프 상태를 불러오지 못했습니다. {briefsError}</p>}
            <CacheStatus cached={cached} label="공모전" />
            {(cached.data?.failed.length ?? 0) > 0 && (
              <p className="hackathons-notice" role="status">{cached.data?.failed.map((source) => HACKATHON_SOURCE_NAMES[source]).join(' · ')} 갱신 실패 — 이전에 가져온 자료가 있으면 표시합니다.</p>
            )}
            <p className="hackathons-sub">참가 자격과 정확한 마감 시각은 주최 측 안내를 확인하세요. 시각이 없는 날짜는 서울 기준입니다.</p>
            {cached.data === null && cached.error === null && (
              <CardState kind="empty">{loading ? '공모전 목록을 불러오는 중… 처음에는 몇 초 걸립니다.' : '아직 자료를 가져오지 않았습니다.'}</CardState>
            )}
            {cached.data !== null && loading && <p className="hackathons-sub" role="status">새 목록을 받는 중…</p>}
            {cached.data !== null && items.length === 0 && keptShown.length === 0 && <CardState kind="empty">필터에 맞는 공모전이 없습니다</CardState>}
          </Card>
        ),
        contests: (
          <>
            <div className="hackathons-cards">
              {items.slice(0, limit).map((item) => {
                const status = statuses.get(item.id) ?? null;
                const targets = targetsText(item.targets);
                const location = hackathonLocationText(item);
                const inCalendar = calendar.data?.some((event) => isContestCalendarEvent(event, item)) ?? false;
                const adding = calendarState[item.id];
                const calendarError = adding !== undefined && adding !== 'adding' && adding !== 'added' ? adding : null;
                const ids = [item.id, ...item.others.map((other) => other.id)];
                const brief = briefs?.find((b) => ids.includes(b.id)) ?? null;
                const briefId = brief?.id ?? item.id;
                const asking = briefAsking[briefId];
                const briefOpen = brief?.storedAt != null && openBriefs.has(briefId);
                return (
                  <article className="card hackathons-card" key={item.id} data-brief-open={briefOpen}>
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
                    {location && <p className="hackathons-location">{location}</p>}
                    {item.free !== null && <p className="hackathons-sub">{item.free ? '무료' : '유료'}</p>}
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
                          onClick={() => void setMark(markOf(item, markList)?.id ?? item.id, { title: item.title, url: item.url, end: item.end },
                            status === key ? null : key)}>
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
                    <div className="hackathons-brief-row">
                      <button type="button" className="pill pill-quiet" disabled={briefs === null || brief?.status === 'requested' || asking === 'asking'}
                        onClick={() => void askBrief(briefId, { title: item.title, url: item.url, end: item.end })}>
                        {asking === 'asking' ? '요청하는 중…' : brief?.status === 'requested' ? '브리프 요청함'
                          : brief !== null ? '브리프 다시 요청' : '브리프 요청'}
                      </button>
                      {brief?.status === 'requested' && <span className="hackathons-sub">{formatTime(brief.requestedAt)} 요청 · 아직 받지 못함</span>}
                      {brief?.storedAt != null && (
                        <>
                          <span className="hackathons-sub">{formatTime(brief.storedAt)} 받음 · {backendName(brief.backend ?? '')} · {brief.model}</span>
                          <button type="button" className="hackathons-chip" aria-expanded={briefOpen} onClick={() => toggleBrief(briefId)}>
                            {briefOpen ? '브리프 접기' : '브리프 보기'}
                          </button>
                        </>
                      )}
                    </div>
                    {asking !== undefined && asking !== 'asking' && <p className="cache-error" role="status">{asking}</p>}
                    {briefOpen && brief?.storedAt != null && <BriefPanel id={briefId} storedAt={brief.storedAt} />}
                  </article>
                );
              })}
              {keptShown.map((mark) => {
                const source = HACKATHON_SOURCES.find((s) => mark.id.startsWith(`${s}:`));
                const ended = mark.end !== null && hackathonEndMs({ end: mark.end }) <= now;
                const title = mark.title || '제목을 저장하기 전에 표시한 공모전';
                return (
                  <article className="card hackathons-card" key={mark.id}>
                    <div className="hackathons-card-top">
                      <span className="hackathons-source">{source ? HACKATHON_SOURCE_NAMES[source] : mark.id}</span>
                      <span className="hackathons-deadline">{ended ? '마감' : '목록에 없음'}</span>
                    </div>
                    <h2>{mark.url ? <a href={mark.url} target="_blank" rel="noopener noreferrer">{title}</a> : title}</h2>
                    <p className="hackathons-sub">
                      {ended ? '마감이 지나 목록에서 빠졌습니다.' : '출처 목록에서 내려갔습니다.'} 표시한 때의 정보입니다.
                    </p>
                    {mark.end !== null && <p className="hackathons-period"><span>마감</span> {hackathonDateText(mark.end)}</p>}
                    <div className="hackathons-card-actions">
                      {MARK_NAMES.map(([key, name]) => (
                        <button key={key} type="button" className="hackathons-chip" aria-pressed={mark.status === key}
                          onClick={() => void setMark(mark.id, { title: mark.title, url: mark.url, end: mark.end }, mark.status === key ? null : key)}>
                          {name}
                        </button>
                      ))}
                    </div>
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
        ),
      }}
    />
  );
}

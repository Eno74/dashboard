import { useEffect, useState } from 'react';
import { caches, getTimetableCache } from '../lib/cache.ts';
import { isWebUrl } from '../lib/links.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { linkedCourses, openEclassCourse } from '../widgets/eclassCourses.ts';
import { LinkIcon } from '../widgets/LinkIcon.tsx';
import { linkDot } from '../widgets/linkStatus.ts';

/**
 * The dashboard's links-only view: every link (with its server check dot when checking is on) and
 * the eclass rooms of the shown semester, as large tiles. Links are changed in the links widget.
 */
export function LinksView() {
  const links = useCached(caches.links);
  const statuses = useCached(caches.linkStatus);
  const timetableSettings = useCached(caches.timetableSettings);
  const semester = timetableSettings.data?.semester ?? null;
  const timetable = useCached(semester === null ? null : getTimetableCache(semester));
  const [opened, setOpened] = useState<string | null>(null);

  useEffect(() => {
    void requestRefresh('links');
    void requestRefresh('timetableSettings');
    const stop = trackRefreshTarget('linkStatus', {});
    void requestRefresh('linkStatus');
    return stop;
  }, []);
  useEffect(() => {
    if (semester === null) return;
    const stop = trackRefreshTarget('timetable', { semester });
    void requestRefresh('timetable', { semester });
    return stop;
  }, [semester]);

  const shown = (links.data ?? []).filter((link) => isWebUrl(link.url));
  const statusByUrl = new Map((statuses.data ?? []).map((status) => [status.url, status]));
  const now = Date.now();
  const courses = linkedCourses(timetableSettings.data, timetable.data);

  return (
    <div className="links-view">
      <Card title="링크">
        {shown.length > 0 ? (
          <ul className="links-view-list">
            {shown.map((link, index) => {
              const dot = link.monitor === false ? null : linkDot(true, statusByUrl.get(link.url), now);
              return (
                // biome-ignore lint/suspicious/noArrayIndexKey: the list is replaced as a whole and has no id
                <li key={`${index}:${link.url}`}>
                  <a className="links-view-tile" href={link.url} target="_blank" rel="noopener noreferrer">
                    <LinkIcon key={`${link.url} ${link.icon ?? ''}`} url={link.url} title={link.title} icon={link.icon} />
                    <span className="links-view-title">{link.title}</span>
                    {dot !== null && (
                      <span className="links-widget-status" data-state={dot.kind} role="img" aria-label={dot.label} title={dot.label} />
                    )}
                  </a>
                </li>
              );
            })}
          </ul>
        ) : links.data === null ? (
          links.error === null && <CardState kind="loading">링크를 불러오는 중입니다…</CardState>
        ) : (
          <CardState kind="empty">링크가 없습니다. 위젯 보기의 링크 위젯에서 추가하세요.</CardState>
        )}
        <CacheStatus cached={links} />
      </Card>
      {courses.length > 0 && (
        <Card title="eclass 강의실">
          <ul className="links-view-list">
            {courses.map(({ course, professor, id }) => (
              <li key={course}>
                <button
                  type="button"
                  className="links-view-tile"
                  title={professor === '' ? undefined : professor}
                  onClick={() => {
                    openEclassCourse(id);
                    setOpened(course);
                  }}
                >
                  <span className="links-view-title">{course}</span>
                </button>
              </li>
            ))}
          </ul>
          {opened !== null && (
            <p className="card-note" role="status">
              새 탭에서 '{opened}' 강의실을 열었습니다. 열리지 않으면 eclass에 로그인했는지 확인하세요.
            </p>
          )}
          <CacheStatus cached={timetable} />
        </Card>
      )}
    </div>
  );
}

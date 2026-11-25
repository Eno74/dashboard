import { useState } from 'react';
import { PageLayout } from '../layout/PageLayout.tsx';
import { hackathonsHash, pushHash } from '../lib/route.ts';
import { formatTime } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { BriefPanel } from './BriefPanel.tsx';
import { HACKATHON_SOURCE_NAMES, HACKATHON_SOURCES, hackathonDateText, hackathonEndMs } from './hackathons.ts';
import type { ContestBriefState } from './model.ts';
import { aiName } from './runnerStatus.ts';
import { useContestBriefs } from './useContestBriefs.ts';

type BriefProgress = 'requested' | 'done' | 'failed';

const PROGRESS_NAMES: Record<BriefProgress, string> = { requested: '요청됨', done: '완료', failed: '실패' };

/** Failed while the runner's last try at the request failed; it stays in the runner's queue. */
function progressOf(brief: ContestBriefState): BriefProgress {
  return brief.failure !== null ? 'failed' : brief.status;
}

/**
 * Brief status tab (#/hackathons/briefs): every contest a brief was asked for, latest request
 * first, with where it stands and the stored brief.
 */
export function BriefsLayout() {
  const { briefs, error } = useContestBriefs();
  const [openBriefs, setOpenBriefs] = useState<ReadonlySet<string>>(() => new Set());
  const [now] = useState(Date.now);
  const list = briefs ?? [];
  const counts: Record<BriefProgress, number> = { requested: 0, done: 0, failed: 0 };
  for (const brief of list) counts[progressOf(brief)]++;

  function toggle(id: string) {
    setOpenBriefs((current) => {
      const next = new Set(current);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }

  return (
    <PageLayout
      page="hackathonsBriefs"
      cards={{
        summary: (
          <Card title="브리프 현황" meta={briefs !== null && <span className="hackathons-sub">{list.length}개</span>}>
            {briefs !== null && list.length > 0 && (
              <p className="hackathons-briefs-counts">
                {(Object.keys(PROGRESS_NAMES) as BriefProgress[]).map((key) => (
                  <span key={key} className="hackathons-badge" data-progress={key}>{PROGRESS_NAMES[key]} {counts[key]}</span>
                ))}
              </p>
            )}
            {error !== null && <p className="cache-error" role="status">브리프 상태를 불러오지 못했습니다. {error}</p>}
            {briefs === null && error === null && <CardState kind="loading">브리프 상태를 불러오는 중…</CardState>}
            {briefs !== null && list.length === 0 && (
              <CardState kind="empty">
                아직 요청한 브리프가 없습니다. <button type="button" className="hackathons-chip" onClick={() => pushHash(hackathonsHash('apply'))}>신청</button> 탭의 카드에서 요청하세요.
              </CardState>
            )}
            <p className="hackathons-sub">모든 계정이 같은 목록을 봅니다. 다시 요청한 공모전은 새 브리프가 올 때까지 이전 브리프를 보입니다.</p>
          </Card>
        ),
        briefs: (
          <div className="hackathons-cards">
            {list.map((brief) => {
              const progress = progressOf(brief);
              const source = HACKATHON_SOURCES.find((s) => brief.id.startsWith(`${s}:`));
              const ended = brief.end !== null && hackathonEndMs({ end: brief.end }) <= now;
              const open = brief.storedAt !== null && openBriefs.has(brief.id);
              return (
                <article className="card hackathons-card" key={brief.id} data-brief-open={open}>
                  <div className="hackathons-card-top">
                    <span className="hackathons-source">{source ? HACKATHON_SOURCE_NAMES[source] : brief.id}{' '}
                      <span className="hackathons-badge" data-progress={progress}>{PROGRESS_NAMES[progress]}</span></span>
                    <span className="hackathons-deadline">
                      {brief.end === null ? '마감 모름' : `${ended ? '마감됨 · ' : '마감 '}${hackathonDateText(brief.end)}`}
                    </span>
                  </div>
                  <h2><a href={brief.url} target="_blank" rel="noopener noreferrer">{brief.title}</a></h2>
                  <dl className="hackathons-brief-facts">
                    <dt>요청</dt><dd>{formatTime(brief.requestedAt)}</dd>
                    {brief.failure !== null && (
                      <>
                        <dt>실패</dt>
                        <dd>
                          {formatTime(brief.failure.at)} · {aiName(brief.failure.backend, brief.failure.model)}
                          {brief.failure.error && <span className="hackathons-runner-error"> — {brief.failure.error}</span>}
                        </dd>
                      </>
                    )}
                    {brief.storedAt !== null && (
                      <>
                        <dt>{brief.status === 'done' ? '완료' : '이전 브리프'}</dt>
                        <dd>{formatTime(brief.storedAt)} · {aiName(brief.backend ?? '', brief.model ?? '')}</dd>
                      </>
                    )}
                  </dl>
                  {brief.storedAt !== null && (
                    <div className="hackathons-brief-row">
                      <button type="button" className="hackathons-chip" aria-expanded={open} onClick={() => toggle(brief.id)}>
                        {open ? '브리프 접기' : '브리프 보기'}
                      </button>
                    </div>
                  )}
                  {open && brief.storedAt !== null && <BriefPanel id={brief.id} storedAt={brief.storedAt} />}
                </article>
              );
            })}
          </div>
        ),
      }}
    />
  );
}

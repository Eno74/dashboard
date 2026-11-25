import { Children, useEffect, useState } from 'react';
import { formatTime } from '../widgets/CacheStatus.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { getContestBrief } from './api.ts';
import { BriefText } from './BriefText.tsx';
import { webUrl } from './briefText.ts';
import type { ContestBrief } from './model.ts';
import { backendName } from './runnerStatus.ts';

/** The stored brief of one contest, fetched when opened and again when a newer one is stored; kept in memory only. */
export function BriefPanel({ id, storedAt }: { id: string; storedAt: number }) {
  const [loaded, setLoaded] = useState<{ key: string; brief: ContestBrief | null; error: string | null } | null>(null);
  const key = `${id}\n${storedAt}`;

  useEffect(() => {
    let live = true;
    getContestBrief(id).then(
      (brief) => { if (live) setLoaded({ key, brief, error: null }); },
      (err: unknown) => { if (live) setLoaded({ key, brief: null, error: errorMessage(err) }); },
    );
    return () => { live = false; };
  }, [id, key]);

  const current = loaded?.key === key ? loaded : null;
  if (current === null) return <p className="hackathons-sub" role="status">브리프를 불러오는 중…</p>;
  if (current.brief === null) return <p className="cache-error" role="status">브리프를 불러오지 못했습니다. {current.error}</p>;
  const brief = current.brief;
  return (
    <section className="hackathons-brief" aria-label="브리프">
      <p className="hackathons-sub">
        {backendName(brief.backend)} · {brief.model} · {formatTime(brief.generatedAt)} 작성 · 모델이 공고를 읽고 쓴 글이라 틀릴 수 있습니다. 주최 측 안내를 확인하세요.
      </p>
      <BriefText text={brief.summaryMd} />
      {(brief.eligibility || brief.deadline || brief.judging) && (
        <dl className="hackathons-brief-facts">
          {brief.eligibility && <><dt>참가 자격</dt><dd>{brief.eligibility}</dd></>}
          {brief.deadline && <><dt>마감 (공고 기준)</dt><dd>{brief.deadline}</dd></>}
          {brief.judging && <><dt>심사 기준</dt><dd>{brief.judging}</dd></>}
        </dl>
      )}
      {brief.requirements.length > 0 && (
        <>
          <h3>제출물 · 요건</h3>
          {/* biome-ignore lint/correctness/useJsxKeyInIterable: Children.toArray keys the items by position */}
          <ul>{Children.toArray(brief.requirements.map((item) => <li>{item}</li>))}</ul>
        </>
      )}
      {brief.draftMd && (
        <details className="hackathons-brief-draft">
          <summary>초안</summary>
          <BriefText text={brief.draftMd} />
        </details>
      )}
      {brief.sourceUrls.length > 0 && (
        <>
          <h3>읽은 페이지</h3>
          <ul className="hackathons-brief-sources">
            {Children.toArray(brief.sourceUrls.map((raw) => {
              const href = webUrl(raw);
              // biome-ignore lint/correctness/useJsxKeyInIterable: Children.toArray keys the items by position
              return <li>{href === null ? raw : <a href={href} target="_blank" rel="noopener noreferrer nofollow">{raw}</a>}</li>;
            }))}
          </ul>
        </>
      )}
    </section>
  );
}

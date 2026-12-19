import { type FormEvent, useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import type { GithubRepoReport } from '../github/model.ts';
import { caches } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, formatTime } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { formatAgo, githubReposOf, parseGithubRepos } from './githubRepos.ts';
import { setShowsAll, ShowMore, showsAll } from './ShowMore.tsx';
import type { WidgetProps } from './types.ts';

const COMMIT_ROWS = 3;

const REPORT_ERRORS: Readonly<Record<Exclude<GithubRepoReport['error'], ''>, string>> = {
  not_found: '저장소를 찾을 수 없습니다. 이름이 맞는지, 공개 저장소인지 확인하세요.',
  rate_limited: 'GitHub 요청 한도에 걸렸습니다. 한도가 풀리면 다시 받습니다.',
  upstream: 'GitHub에서 받지 못했습니다.',
};

/** Latest release, open pull request and issue counts and recent commits of the repositories in config.repos. */
export function GithubWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const repos = githubReposOf(instance.config);
  const reposKey = repos.join(',');
  const cached = useCached(caches.githubRepos);
  const [draft, setDraft] = useState<string | null>(null);
  const [draftError, setDraftError] = useState<string | null>(null);

  // One options object per repository list, so the tracker sees exactly this widget's repositories.
  const options = useMemo(() => ({ githubRepos: reposKey === '' ? [] : reposKey.split(',') }), [reposKey]);
  useEffect(() => {
    if (options.githubRepos.length === 0) return undefined;
    const stop = trackRefreshTarget('githubRepos', options);
    void requestRefresh('githubRepos', options);
    return stop;
  }, [options]);

  function save(event: FormEvent) {
    event.preventDefault();
    const parsed = parseGithubRepos(draft ?? '');
    if ('error' in parsed) {
      setDraftError(parsed.error);
      return;
    }
    onConfigChange({ ...instance.config, repos: parsed.repos });
    setDraft(null);
    setDraftError(null);
  }

  const editButton = (
    <button
      type="button"
      className="pill pill-quiet"
      onClick={() => {
        setDraft(draft === null ? repos.join('\n') : null);
        setDraftError(null);
      }}
    >
      {draft === null ? '편집' : '닫기'}
    </button>
  );

  const reportOf = new Map((cached.data ?? []).map((report) => [report.repo.toLowerCase(), report]));
  const now = Date.now();
  const toggleCommits = (repo: string, all: boolean) => onConfigChange(setShowsAll(instance.config, `commits:${repo}`, !all));

  return (
    <div className="github-widget">
      {headerActionsTarget ? createPortal(editButton, headerActionsTarget) : editButton}
      {draft !== null && (
        <form className="github-widget-form" onSubmit={save}>
          <label>
            저장소 (한 줄에 하나, owner/name 또는 GitHub 주소, 10개까지)
            <textarea value={draft} rows={4} onChange={(e) => setDraft(e.target.value)} placeholder={'owner/name\nhttps://github.com/owner/name'} />
          </label>
          {draftError !== null && <p className="cache-error" role="alert">{draftError}</p>}
          <div className="actions">
            <button type="submit" className="pill pill-primary">저장</button>
          </div>
        </form>
      )}
      {repos.length === 0 ? (
        draft === null && <CardState kind="empty">고른 저장소가 없습니다. 편집에서 저장소를 추가하세요.</CardState>
      ) : (
        <>
          <CacheStatus cached={cached} label="GitHub 저장소" />
          <ul className="github-widget-list">
            {repos.map((repo) => {
              const report = reportOf.get(repo.toLowerCase());
              const summary = report?.summary ?? null;
              const allCommits = showsAll(instance.config, `commits:${repo}`);
              return (
                <li key={repo} className="github-widget-repo">
                  <div className="github-widget-head">
                    {summary !== null && summary.url !== '' ? (
                      <a className="github-widget-name" href={summary.url} target="_blank" rel="noopener noreferrer" title={summary.description || summary.name}>
                        {summary.name}
                      </a>
                    ) : (
                      <span className="github-widget-name">{repo}</span>
                    )}
                    {summary !== null && (
                      <span className="github-widget-counts">
                        <span title="열린 풀 리퀘스트">PR {summary.openPulls}</span>
                        <span title="열린 이슈">이슈 {summary.openIssues}</span>
                      </span>
                    )}
                  </div>
                  {report === undefined && (
                    cached.error === null ? <CardState kind="loading">불러오는 중…</CardState> : null
                  )}
                  {report !== undefined && report.error !== '' && (
                    <p className="github-widget-error" role="status">
                      {REPORT_ERRORS[report.error]}
                      {summary !== null && ` 표시 중인 자료는 ${formatTime(report.fetchedAt)}에 가져온 것입니다.`}
                    </p>
                  )}
                  {summary !== null && (
                    <>
                      <p className="github-widget-release">
                        {summary.release === null ? (
                          <span className="github-widget-muted">릴리스 없음</span>
                        ) : (
                          <>
                            {summary.release.url === '' ? (
                              <span className="github-widget-tag">{summary.release.tag}</span>
                            ) : (
                              <a className="github-widget-tag" href={summary.release.url} target="_blank" rel="noopener noreferrer"
                                title={summary.release.name || summary.release.tag}>
                                {summary.release.tag}
                              </a>
                            )}
                            <span className="github-widget-muted">{formatAgo(summary.release.publishedAt, now)}</span>
                          </>
                        )}
                      </p>
                      {summary.commits.length === 0 ? (
                        <p className="github-widget-muted">커밋 없음</p>
                      ) : (
                        <ol className="github-widget-commits">
                          {(allCommits ? summary.commits : summary.commits.slice(0, COMMIT_ROWS)).map((commit) => (
                            <li key={commit.sha} className="github-widget-commit">
                              {commit.url === '' ? (
                                <span className="github-widget-message">{commit.message}</span>
                              ) : (
                                <a className="github-widget-message" href={commit.url} target="_blank" rel="noopener noreferrer" title={commit.message}>
                                  {commit.message}
                                </a>
                              )}
                              <span className="github-widget-muted">{commit.author} · {formatAgo(commit.at, now)}</span>
                            </li>
                          ))}
                        </ol>
                      )}
                      <ShowMore total={summary.commits.length} limit={COMMIT_ROWS} expanded={allCommits}
                        onToggle={() => toggleCommits(repo, allCommits)} />
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        </>
      )}
    </div>
  );
}

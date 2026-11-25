import { type ReactNode, useEffect, useState } from 'react';
import { formatTime } from '../widgets/CacheStatus.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { getRunnerStatus } from './api.ts';
import type { RunnerRun, RunnerStatus } from './model.ts';
import { backendName, FALLBACK_REASON_NAMES, isRunnerStale, type RunnerWarning, runnerWarnings } from './runnerStatus.ts';

const REFRESH_MS = 60_000;
const SHOWN_RUNS = 5;
const STATE_NAMES: Record<RunnerStatus['state'], string> = { idle: '대기 중', running: '처리 중', error: '오류' };
const RESULT_NAMES: Record<RunnerRun['result'], string> = { ok: '완료', failed: '실패', skipped: '건너뜀' };

function warningText(warning: RunnerWarning): string {
  switch (warning.kind) {
    case 'fallback':
      return `대체 AI 사용 중${warning.reason === null ? '' : ` — ${FALLBACK_REASON_NAMES[warning.reason]}`}`;
    case 'signed-out': return 'Claude Code CLI에 로그인되어 있지 않습니다';
    case 'sign-in-ended': return `Claude Code CLI 로그인이 ${formatTime(warning.at)}에 만료되었습니다`;
    case 'sign-in-ending': return `Claude Code CLI 로그인이 ${formatTime(warning.at)}에 만료됩니다`;
  }
}

/** Which AI the contest runner uses and what it does, refreshed every minute while the page is open. */
export function RunnerStatusPanel() {
  // undefined: not loaded yet; null: the runner never reported.
  const [status, setStatus] = useState<RunnerStatus | null | undefined>(undefined);
  const [error, setError] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    let live = true;
    const load = () => {
      getRunnerStatus().then(
        (next) => { if (live) { setStatus(next); setError(null); setNow(Date.now()); } },
        (err: unknown) => { if (live) { setError(errorMessage(err)); setNow(Date.now()); } },
      );
    };
    load();
    const timer = setInterval(load, REFRESH_MS);
    return () => { live = false; clearInterval(timer); };
  }, []);

  let body: ReactNode;
  if (status === undefined) {
    body = <p className="hackathons-sub" role="status">{error === null ? '러너 상태를 불러오는 중…' : ''}</p>;
  } else if (status === null) {
    body = <p className="hackathons-sub">아직 설정되지 않았습니다. 공모전 러너가 상태를 한 번도 보고하지 않았습니다.</p>;
  } else {
    const stale = isRunnerStale(status, now);
    const ai = `${backendName(status.backend)}${status.model ? ` · ${status.model}` : ''}`;
    const warnings = stale ? [] : runnerWarnings(status, now);
    const runs = status.runs.slice(0, SHOWN_RUNS);
    body = (
      <>
        {stale ? (
          <p className="hackathons-notice" role="status">
            {formatTime(status.receivedAt)} 이후 보고 없음 <span className="hackathons-sub">(마지막 보고: {ai}, {STATE_NAMES[status.state]})</span>
          </p>
        ) : (
          <p className="hackathons-runner-now">
            <span className="hackathons-runner-ai">{ai}</span>
            <span className="hackathons-badge" data-state={status.state}>{STATE_NAMES[status.state]}</span>
            {status.state === 'running' && <span>{status.contestTitle ?? status.contestId}</span>}
            <span className="hackathons-sub">{formatTime(status.receivedAt)} 보고</span>
          </p>
        )}
        {warnings.map((warning) => <p key={warning.kind} className="hackathons-runner-warning" role="alert">{warningText(warning)}</p>)}
        {!stale && status.lastError && <p className="hackathons-runner-error">마지막 오류: {status.lastError}</p>}
        {runs.length > 0 && (
          <ul className="hackathons-runner-runs" aria-label="최근 실행">
            {runs.map((run) => (
              <li key={run.at} data-result={run.result}>
                <span>{formatTime(run.at)}</span> <strong>{RESULT_NAMES[run.result]}</strong>{' '}
                <span className="hackathons-sub">{backendName(run.backend)}{run.model && ` · ${run.model}`}</span>
                {(run.contestTitle ?? run.contestId) && <> · {run.contestTitle ?? run.contestId}</>}
                {run.error && <span className="hackathons-runner-error"> — {run.error}</span>}
              </li>
            ))}
          </ul>
        )}
      </>
    );
  }

  return (
    <section className="hackathons-runner" aria-label="공모전 러너 상태">
      <h2 className="hackathons-runner-title">공모전 러너</h2>
      {body}
      {error !== null && <p className="cache-error" role="status">러너 상태를 불러오지 못했습니다. {error}</p>}
    </section>
  );
}

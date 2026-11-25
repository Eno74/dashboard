import { useEffect, useState } from 'react';
import { PageLayout } from '../layout/PageLayout.tsx';
import { formatTime } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { getRunnerStatus } from './api.ts';
import type { RunnerRun, RunnerStatus } from './model.ts';
import { aiName, FALLBACK_REASON_NAMES, isRunnerStale, type RunnerWarning, runnerWarnings } from './runnerStatus.ts';

const REFRESH_MS = 60_000;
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

/** One run: when it ended, its result, the AI it used, its contest and error. */
function RunLine({ run }: { run: RunnerRun }) {
  return (
    <>
      <span>{formatTime(run.at)}</span> <strong>{RESULT_NAMES[run.result]}</strong>{' '}
      <span className="hackathons-sub">{aiName(run.backend, run.model)}</span>
      {(run.contestTitle ?? run.contestId) && <> · {run.contestTitle ?? run.contestId}</>}
      {run.error && <span className="hackathons-runner-error"> — {run.error}</span>}
    </>
  );
}

/** The runner's latest report: AI in use, state, warnings, last error and last run. */
function StatusBody({ status, now }: { status: RunnerStatus | null; now: number }) {
  if (status === null) return <CardState kind="empty">아직 설정되지 않았습니다. 공모전 러너가 상태를 한 번도 보고하지 않았습니다.</CardState>;
  const stale = isRunnerStale(status, now);
  const ai = aiName(status.backend, status.model);
  const warnings = stale ? [] : runnerWarnings(status, now);
  const last = status.runs[0];
  return (
    <div className="hackathons-runner">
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
      <p className="hackathons-runner-last" data-result={last?.result}>
        <span className="hackathons-sub">마지막 실행</span> {last === undefined ? <span className="hackathons-sub">없음</span> : <RunLine run={last} />}
      </p>
    </div>
  );
}

/**
 * Runner tab (#/hackathons/runner): which AI the contest runner uses and what it does, and its
 * recent runs, refreshed every minute while open.
 */
export function RunnerLayout() {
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

  const failed = error !== null && <p className="cache-error" role="status">러너 상태를 불러오지 못했습니다. {error}</p>;
  const runs = status?.runs ?? [];
  return (
    <PageLayout
      page="hackathonsRunner"
      cards={{
        status: (
          <Card title="공모전 러너">
            {status === undefined
              ? error === null && <CardState kind="loading">러너 상태를 불러오는 중…</CardState>
              : <StatusBody status={status} now={now} />}
            {failed}
          </Card>
        ),
        runs: (
          <Card title="최근 실행" meta={runs.length > 0 && <span className="hackathons-sub">최근 {runs.length}개</span>}>
            {status !== undefined && runs.length === 0 && <CardState kind="empty">아직 실행 기록이 없습니다.</CardState>}
            {runs.length > 0 && (
              <ul className="hackathons-runner-runs" aria-label="최근 실행">
                {runs.map((run) => <li key={run.at} data-result={run.result}><RunLine run={run} /></li>)}
              </ul>
            )}
          </Card>
        ),
      }}
    />
  );
}

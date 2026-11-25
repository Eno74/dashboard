// How the contests page reads the contest runner's latest report (GET /api/contest-runner).
import type { RunnerFallbackReason, RunnerStatus } from './model.ts';

/** The runner reports at least every 10 minutes (docs/contest-runner-api.md); the server uses the same window. */
export const RUNNER_STALE_MS = 30 * 60 * 1000;
/** A CLI sign-in ending within this long is warned about ahead. */
export const SIGN_IN_WARN_MS = 3 * 24 * 60 * 60 * 1000;

const BACKEND_NAMES: Record<string, string> = { 'claude-code': 'Claude Code', deepseek: 'DeepSeek' };

/** Display name of a backend the runner reports; an unknown one shows as sent. */
export function backendName(backend: string): string {
  return BACKEND_NAMES[backend] ?? backend;
}

/** "Claude Code · claude-sonnet-4-5", the backend alone when the model is unknown (''). */
export function aiName(backend: string, model: string): string {
  return `${backendName(backend)}${model ? ` · ${model}` : ''}`;
}

export const FALLBACK_REASON_NAMES: Record<RunnerFallbackReason, string> = {
  'limit-reached': 'Claude 사용량 한도에 닿음',
  'not-signed-in': 'Claude Code CLI 로그인 안 됨',
  error: 'Claude Code 오류',
  other: '기타 이유',
};

/** Stale when the server said so or, on a page left open, the report has aged past the window since. */
export function isRunnerStale(status: RunnerStatus, now: number): boolean {
  return status.stale || now - status.receivedAt > RUNNER_STALE_MS;
}

export type RunnerWarning =
  | { kind: 'fallback'; reason: RunnerFallbackReason | null }
  | { kind: 'signed-out' }
  | { kind: 'sign-in-ending'; at: number }
  | { kind: 'sign-in-ended'; at: number };

/** What the owner must notice: a fallback backend in use, or the CLI signed out or about to be. */
export function runnerWarnings(status: RunnerStatus, now: number): RunnerWarning[] {
  const out: RunnerWarning[] = [];
  if (status.fallbackActive) out.push({ kind: 'fallback', reason: status.fallbackReason });
  const expires = status.cliSignInExpiresAt;
  if (status.cliSignedIn === false) out.push({ kind: 'signed-out' });
  else if (expires !== null && expires <= now) out.push({ kind: 'sign-in-ended', at: expires });
  else if (expires !== null && expires - now <= SIGN_IN_WARN_MS) out.push({ kind: 'sign-in-ending', at: expires });
  return out;
}

import { describe, expect, it } from 'vitest';
import type { RunnerStatus } from './model.ts';
import { backendName, isRunnerStale, RUNNER_STALE_MS, runnerWarnings, SIGN_IN_WARN_MS } from './runnerStatus.ts';

const NOW = 1_764_000_000_000;

function status(change: Partial<RunnerStatus> = {}): RunnerStatus {
  return {
    backend: 'claude-code', model: 'claude-sonnet-4-5', state: 'idle', contestId: null, contestTitle: null,
    fallbackActive: false, fallbackReason: null, cliSignedIn: true, cliSignInExpiresAt: null, lastError: '',
    receivedAt: NOW - 60_000, stale: false, runs: [], ...change,
  };
}

describe('isRunnerStale', () => {
  it('trusts the server and also ages a report on a page left open', () => {
    expect(isRunnerStale(status(), NOW)).toBe(false);
    expect(isRunnerStale(status({ stale: true }), NOW)).toBe(true);
    expect(isRunnerStale(status({ receivedAt: NOW - RUNNER_STALE_MS - 1 }), NOW)).toBe(true);
  });
});

describe('runnerWarnings', () => {
  it('is quiet on the main backend while signed in', () => {
    expect(runnerWarnings(status(), NOW)).toEqual([]);
    expect(runnerWarnings(status({ cliSignInExpiresAt: NOW + SIGN_IN_WARN_MS + 1 }), NOW)).toEqual([]);
  });

  it('warns about the fallback, a signed-out CLI and a sign-in ending or ended', () => {
    expect(runnerWarnings(status({ fallbackActive: true, fallbackReason: 'limit-reached' }), NOW))
      .toEqual([{ kind: 'fallback', reason: 'limit-reached' }]);
    expect(runnerWarnings(status({ fallbackActive: true, fallbackReason: 'not-signed-in', cliSignedIn: false, cliSignInExpiresAt: NOW - 1 }), NOW))
      .toEqual([{ kind: 'fallback', reason: 'not-signed-in' }, { kind: 'signed-out' }]);
    expect(runnerWarnings(status({ cliSignInExpiresAt: NOW - 1 }), NOW)).toEqual([{ kind: 'sign-in-ended', at: NOW - 1 }]);
    expect(runnerWarnings(status({ cliSignInExpiresAt: NOW + 1000 }), NOW)).toEqual([{ kind: 'sign-in-ending', at: NOW + 1000 }]);
  });
});

describe('backendName', () => {
  it('names the known backends and shows others as sent', () => {
    expect(backendName('claude-code')).toBe('Claude Code');
    expect(backendName('deepseek')).toBe('DeepSeek');
    expect(backendName('local-llm')).toBe('local-llm');
  });
});

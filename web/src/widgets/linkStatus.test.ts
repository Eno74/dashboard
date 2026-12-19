import { describe, expect, it } from 'vitest';
import type { LinkStatus } from '../lib/model.ts';
import { linkDot, STALE_MS } from './linkStatus.ts';

const now = 10 * 60 * 60_000;
const status = (over: Partial<LinkStatus>): LinkStatus => ({
  url: 'https://a.example/', up: true, code: 200, error: '', ms: 120, checkedAt: now - 3 * 60_000, ...over,
});

describe('linkDot', () => {
  it('is grey when checking is off, even with an old result', () => {
    expect(linkDot(false, status({}), now)).toEqual({ kind: 'unknown', label: '상태 확인 꺼짐' });
  });

  it('is grey before the first check', () => {
    expect(linkDot(true, undefined, now).kind).toBe('unknown');
  });

  it('is green with the response time for an answer', () => {
    expect(linkDot(true, status({}), now)).toEqual({ kind: 'up', label: '정상 · 120ms · HTTP 200 · 3분 전 확인' });
  });

  it('is red with the status code or the kind of failure', () => {
    expect(linkDot(true, status({ up: false, code: 404 }), now).label).toBe('오류 · HTTP 404 · 120ms · 3분 전 확인');
    expect(linkDot(true, status({ up: false, code: 0, error: 'timeout', ms: 10_000 }), now))
      .toEqual({ kind: 'down', label: '응답 없음 · 시간 초과 · 10000ms · 3분 전 확인' });
  });

  it('turns grey once the result is stale', () => {
    const dot = linkDot(true, status({ up: false, code: 502, checkedAt: now - STALE_MS - 60 * 60_000 }), now);
    expect(dot).toEqual({ kind: 'unknown', label: '최근 확인 결과 없음 · 마지막 1시간 전 확인' });
  });
});

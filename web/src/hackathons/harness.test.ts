import { describe, expect, it } from 'vitest';
import {
  attentionItems, blockerCodes, finalFileFacts, finalFileFetchable, gatePassEntries, harnessAgeText, harnessDday, harnessScoreText,
  nextStep, progressEntries,
} from './harness.ts';
import type { HarnessEntry, HarnessSnapshot } from './model.ts';

// 2026-12-04 09:00 in Seoul.
const NOW = Date.UTC(2026, 11, 4, 0, 0);

function entry(id: string, state: string, change: Partial<HarnessEntry> = {}): HarnessEntry {
  return {
    id, title: id, organizer: '', url: '', deadline: null, state, type: null, level: null, priority: null,
    questions: [], reasons: [], latestScore: null, updatedAt: null, since: null, ...change,
  };
}

function snapshot(entries: HarnessEntry[], attention: HarnessSnapshot['attention'] = []): HarnessSnapshot {
  return { generatedAt: '2026-12-04T09:00:00+09:00', counts: {}, entries, attention };
}

describe('progressEntries', () => {
  it('lists the routed, running and owner-review states by deadline, none last, then priority; gate passes apart', () => {
    const snap = snapshot([
      entry('no-deadline', 'running'),
      entry('hold', 'hold', { deadline: '2026-12-05' }),
      entry('late', 'gate_pass', { deadline: '2026-12-30' }),
      entry('soon-low', 'awaiting_approval', { deadline: '2026-12-10', priority: 1 }),
      entry('soon-high', 'plan_review', { deadline: '2026-12-10', priority: 9 }),
      entry('routed', 'routed', { deadline: '2026-12-20T18:00+09:00' }),
      entry('discovered', 'discovered', { deadline: '2026-12-06' }),
      entry('open', 'gate_pass'),
      entry('soon', 'gate_pass', { deadline: '2026-12-08' }),
    ]);
    expect(progressEntries(snap).map((e) => e.id)).toEqual(['soon-high', 'soon-low', 'routed', 'no-deadline']);
    expect(gatePassEntries(snap).map((e) => e.id)).toEqual(['soon', 'late', 'open']);
  });
});

describe('attentionItems', () => {
  it('puts approvals, plan reviews and holds first, then contests only attention names', () => {
    const snap = snapshot([
      entry('held', 'hold', { questions: ['Q?'] }),
      entry('approve', 'awaiting_approval'),
      entry('quiet', 'running'),
      entry('flagged', 'running'),
      entry('review', 'plan_review'),
    ], [
      { id: 'flagged', code: 'deadline_soon', next: 'read' },
      { id: 'gone', code: 'missing', next: null },
      { id: 'approve', code: 'approval_needed', next: 'ach approve approve' },
    ]);
    const items = attentionItems(snap);
    expect(items.map((item) => item.id)).toEqual(['approve', 'review', 'held', 'flagged', 'gone']);
    expect(items[0]?.attention.map((a) => a.code)).toEqual(['approval_needed']);
    expect(items[4]?.entry).toBeNull();
  });
});

describe('attention codes', () => {
  it('splits the blocker codes, names the next step and reads none as no code', () => {
    const snap = snapshot([entry('a', 'awaiting_approval')], [
      { id: 'a', code: 'readiness_missing, runtime:missing', next: 'user_submit_approval' },
      { id: 'b', code: 'none', next: 'not_a_known_step' },
    ]);
    expect(snap.attention.map(blockerCodes)).toEqual([['readiness_missing', 'runtime:missing'], []]);
    expect(nextStep(snap, 'a')).toBe('제출 승인');
    expect(nextStep(snap, 'b')).toBe('not_a_known_step');
    expect(nextStep(snap, 'c')).toBeNull();
  });
});

describe('harness text', () => {
  it('counts days to the deadline as written, in Seoul', () => {
    expect(harnessDday('2026-12-07', NOW)).toBe('D-3');
    expect(harnessDday('2026-12-04T23:59+09:00', NOW)).toBe('D-day');
    expect(harnessDday('2026-12-01', NOW)).toBe('D+3');
    expect(harnessDday(null, NOW)).toBe('마감 없음');
  });

  it('writes scores and ages', () => {
    expect(harnessScoreText({ stage: 'final', total: 88.5, target: 90, verdict: 'ready' })).toBe('final 88.5/90 · ready');
    expect(harnessScoreText({ stage: null, total: null, target: 90, verdict: null })).toBe('-/90');
    expect(harnessScoreText(null)).toBe('');
    expect(harnessAgeText(NOW - 30_000, NOW)).toBe('방금');
    expect(harnessAgeText(NOW - 7 * 60_000, NOW)).toBe('7분 전');
    expect(harnessAgeText(NOW - 3 * 3_600_000, NOW)).toBe('3시간 전');
  });
});

describe('final files', () => {
  const sha = 'a'.repeat(64);
  it('downloads only a file that still matches its record and fits 15 MiB', () => {
    expect(finalFileFetchable({ name: 'a.pdf', sha256: sha, size: 15 * 1024 * 1024, pages: 1 })).toBe(true);
    expect(finalFileFetchable({ name: 'a.pdf', sha256: sha, size: 15 * 1024 * 1024 + 1, pages: null })).toBe(false);
    expect(finalFileFetchable({ name: 'a.pdf', sha256: sha, size: null, pages: 2 })).toBe(false);
  });
  it('writes pages and size as known', () => {
    expect(finalFileFacts({ name: 'a.pdf', sha256: sha, size: 21, pages: 3 })).toBe('3쪽 · 1KB');
    expect(finalFileFacts({ name: 'a.pdf', sha256: sha, size: 12_000_000, pages: null })).toBe('12.0MB');
    expect(finalFileFacts({ name: 'a.pdf', sha256: sha, size: null, pages: null })).toBe('');
  });
});

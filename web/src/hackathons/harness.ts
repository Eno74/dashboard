// How the contests page reads the contest harness snapshot (GET /api/contest-harness): which contests are in progress,
// which need the owner, and their deadlines and scores as text.
import type { HarnessAttention, HarnessEntry, HarnessFinalFile, HarnessScore, HarnessSnapshot } from './model.ts';

const DAY_MS = 86_400_000;
const SEOUL_OFFSET_MS = 9 * 60 * 60 * 1000;

/** The harness board's names for its states; an unknown state shows as sent. */
export const HARNESS_STATE_NAMES: Record<string, string> = {
  discovered: '새로 발견',
  gate_pass: '게이트 통과',
  hold: '보류',
  routed: '배정됨',
  running: '진행 중',
  plan_review: '계획 검수 대기',
  awaiting_approval: '제출 승인 대기',
  submitted: '제출 완료',
  followup_pending: '후속 일정 대기',
  closed: '종료',
  rejected: '게이트 탈락',
  skipped: '하지 않기로 함',
  duplicate: '중복',
};

export function harnessStateName(state: string): string {
  return HARNESS_STATE_NAMES[state] ?? state;
}

/** States the progress tab's main list shows, in the order of the harness pipeline; gate_pass has a section of its own. */
export const PROGRESS_STATES: readonly string[] = ['routed', 'running', 'plan_review', 'awaiting_approval'];

/** States that wait for the owner, most urgent first. */
const OWNER_STATES: readonly string[] = ['awaiting_approval', 'plan_review', 'hold'];

/** Soonest deadline first (none last), then higher priority, then title. */
function byDeadline(a: HarnessEntry, b: HarnessEntry): number {
  if (a.deadline !== b.deadline) {
    if (a.deadline === null) return 1;
    if (b.deadline === null) return -1;
    return a.deadline < b.deadline ? -1 : 1;
  }
  return (b.priority ?? -Infinity) - (a.priority ?? -Infinity) || a.title.localeCompare(b.title, 'ko');
}

/** The contests the progress tab lists: routed, running or waiting on review or approval, by deadline. */
export function progressEntries(snapshot: HarnessSnapshot): HarnessEntry[] {
  return snapshot.entries.filter((e) => PROGRESS_STATES.includes(e.state)).sort(byDeadline);
}

/** The gate-passed contests the progress tab's 게이트 통과 section lists, by deadline as auto-start takes them. */
export function gatePassEntries(snapshot: HarnessSnapshot): HarnessEntry[] {
  return snapshot.entries.filter((e) => e.state === 'gate_pass').sort(byDeadline);
}

/** The next step the harness gives for a contest: its first attention item's, by name. */
export function nextStep(snapshot: HarnessSnapshot, id: string): string | null {
  const next = snapshot.attention.find((a) => a.id === id && a.next !== null)?.next;
  return next == null ? null : harnessNextName(next);
}

/** Names of the next-step codes the harness board uses; an unknown code shows as sent. */
const NEXT_NAMES: Record<string, string> = {
  user_submit_approval: '제출 승인',
  user_plan_review: '계획 검수',
  user_input: '입력 필요',
  inspect_runtime: '실행 상태 확인',
};

export function harnessNextName(code: string): string {
  return NEXT_NAMES[code] ?? code;
}

/** The blocker codes of an attention item: 'readiness_missing, needs_user_input' → two codes, 'none' → none. */
export function blockerCodes(attention: HarnessAttention): string[] {
  return attention.code === 'none' ? [] : attention.code.split(', ');
}

/** One contest that needs the owner: its entry (null when only attention names it) and the attention items on it. */
export interface AttentionItem {
  id: string;
  entry: HarnessEntry | null;
  attention: HarnessAttention[];
}

/**
 * What the attention tab lists: contests awaiting approval, in plan review or on hold, then those only attention codes
 * name; each with every attention item on it, by deadline within each group.
 */
export function attentionItems(snapshot: HarnessSnapshot): AttentionItem[] {
  const byId = new Map<string, HarnessAttention[]>();
  for (const a of snapshot.attention) byId.set(a.id, [...byId.get(a.id) ?? [], a]);
  const rank = (e: HarnessEntry | null) => {
    const i = e === null ? -1 : OWNER_STATES.indexOf(e.state);
    return i < 0 ? OWNER_STATES.length : i;
  };
  const items: AttentionItem[] = snapshot.entries
    .filter((e) => OWNER_STATES.includes(e.state) || byId.has(e.id) || e.controls?.some((c) => c.action === 'launch'))
    .map((e) => ({ id: e.id, entry: e, attention: byId.get(e.id) ?? [] }));
  const listed = new Set(items.map((item) => item.id));
  for (const [id, attention] of byId) if (!listed.has(id)) items.push({ id, entry: null, attention });
  return items.sort((a, b) => rank(a.entry) - rank(b.entry) ||
    (a.entry !== null && b.entry !== null ? byDeadline(a.entry, b.entry) : a.entry === null ? 1 : -1));
}

/** What the dashboard widget leads with: submissions awaiting approval, everything the attention tab lists, and its first few. */
export interface AttentionSummary {
  approvals: number;
  total: number;
  top: AttentionItem[];
}

export function attentionSummary(snapshot: HarnessSnapshot, limit: number): AttentionSummary {
  const items = attentionItems(snapshot);
  return {
    approvals: items.filter((item) => item.entry?.state === 'awaiting_approval').length,
    total: items.length,
    top: items.slice(0, limit),
  };
}

/** D-3, D-day or D+2 from today in Seoul to the deadline's date as written; '마감 없음' without one. */
export function harnessDday(deadline: string | null, now: number): string {
  if (deadline === null) return '마감 없음';
  const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(deadline);
  if (match === null) return deadline;
  const days = Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3])) / DAY_MS -
    Math.floor((now + SEOUL_OFFSET_MS) / DAY_MS);
  return days > 0 ? `D-${days}` : days === 0 ? 'D-day' : `D+${-days}`;
}

/** 'final 88/90 · ready'; '' without a score. */
export function harnessScoreText(score: HarnessScore | null): string {
  if (score === null) return '';
  const num = (v: number | null) => (v === null ? '-' : String(v));
  const points = `${num(score.total)}/${num(score.target)}`;
  return [score.stage === null ? points : `${score.stage} ${points}`, score.verdict].filter((part) => part !== null).join(' · ');
}

/** 'L2 · 우선순위 5', with '-' for what the harness has not set. */
export function harnessRankText(entry: HarnessEntry): string {
  return `L${entry.level ?? '-'} · 우선순위 ${entry.priority ?? '-'}`;
}

/** How long ago the snapshot was pulled: '방금', '3분 전', '2시간 전', '4일 전'. */
export function harnessAgeText(pulledAt: number, now: number): string {
  const minutes = Math.floor((now - pulledAt) / 60_000);
  if (minutes < 1) return '방금';
  if (minutes < 60) return `${minutes}분 전`;
  const hours = Math.floor(minutes / 60);
  return hours < 48 ? `${hours}시간 전` : `${Math.floor(hours / 24)}일 전`;
}

/** The export is pulled every 5 minutes; one older than this means pulls have been failing for a while. */
export const HARNESS_STALE_MS = 30 * 60 * 1000;

/** The largest final file the harness hands out (15 MiB); the server's limit too. */
const MAX_FINAL_FILE = 15 * 1024 * 1024;

/** Whether the owner can download a final file: it still matches the record and is at most 15 MiB. */
export function finalFileFetchable(file: HarnessFinalFile): boolean {
  return file.size !== null && file.size <= MAX_FINAL_FILE;
}

/** "3쪽 · 1.2MB" (pages and size as known), as the Discord thread writes them. */
export function finalFileFacts(file: HarnessFinalFile): string {
  const facts: string[] = [];
  if (file.pages !== null) facts.push(`${file.pages}쪽`);
  if (file.size !== null) facts.push(file.size < 1_000_000 ? `${Math.ceil(file.size / 1000)}KB` : `${(file.size / 1e6).toFixed(1)}MB`);
  return facts.join(' · ');
}

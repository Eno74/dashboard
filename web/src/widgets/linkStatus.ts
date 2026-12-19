import type { LinkStatus, LinkStatusError } from '../lib/model.ts';

/** A result older than this is shown grey: the server has not been able to check lately. */
export const STALE_MS = 15 * 60_000;

export interface LinkDot {
  kind: 'up' | 'down' | 'unknown';
  /** Hover text and accessible name. */
  label: string;
}

const ERRORS: Record<LinkStatusError, string> = {
  timeout: '시간 초과',
  dns: '주소를 찾을 수 없음',
  refused: '연결 거부',
  tls: '인증서 오류',
  network: '연결 실패',
};

function ago(ms: number): string {
  const minutes = Math.floor(Math.max(0, ms) / 60_000);
  if (minutes < 1) return '방금';
  if (minutes < 60) return `${minutes}분 전`;
  return `${Math.floor(minutes / 60)}시간 전`;
}

/** The dot of one link: checking off, not checked yet or stale are grey. */
export function linkDot(monitor: boolean, status: LinkStatus | undefined, now: number): LinkDot {
  if (!monitor) return { kind: 'unknown', label: '상태 확인 꺼짐' };
  if (status === undefined) return { kind: 'unknown', label: '아직 확인하지 않음' };
  const checked = `${ago(now - status.checkedAt)} 확인`;
  if (now - status.checkedAt > STALE_MS) return { kind: 'unknown', label: `최근 확인 결과 없음 · 마지막 ${checked}` };
  if (status.up) return { kind: 'up', label: `정상 · ${status.ms}ms · HTTP ${status.code} · ${checked}` };
  if (status.code !== 0) return { kind: 'down', label: `오류 · HTTP ${status.code} · ${status.ms}ms · ${checked}` };
  return { kind: 'down', label: `응답 없음 · ${ERRORS[status.error === '' ? 'network' : status.error]} · ${status.ms}ms · ${checked}` };
}

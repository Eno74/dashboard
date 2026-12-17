import { useState } from 'react';
import type { CacheError, Cached } from '../lib/cache.ts';
import { coveredByOutage, useServerReach } from '../lib/serverReach.ts';
import { CardState } from './Card.tsx';

export function formatTime(epochMs: number): string {
  return new Date(epochMs).toLocaleString('ko-KR', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

/** True when the server banner already explains this error (lib/serverReach.ts). */
export function useCoveredByOutage(error: CacheError | null): boolean {
  const reach = useServerReach();
  return error !== null && coveredByOutage(error, reach);
}

/** Quiet note in place of an error the server banner explains: only the age of the data on screen. */
function OutageNote({ fetchedAt }: { fetchedAt: number | null }) {
  return (
    <CardState kind="empty">
      {fetchedAt === null ? '서버에 연결되면 불러옵니다.' : `${formatTime(fetchedAt)}에 가져온 자료입니다.`}
    </CardState>
  );
}

/** A failure shown instead of any data: red for the source's own failure, quiet during a server outage. */
export function ErrorState({ error }: { error: CacheError }) {
  if (useCoveredByOutage(error)) return <OutageNote fetchedAt={null} />;
  return <CardState kind="error">{error.message}</CardState>;
}

/**
 * Shows a failed refresh together with the age of the data still on screen.
 * Renders nothing when the last refresh succeeded. label names the data source.
 */
export function CacheStatus({ cached, label = '서버 자료' }: { cached: Cached<unknown>; label?: string }) {
  const covered = useCoveredByOutage(cached.error);
  if (cached.error === null) return null;
  if (covered) return <OutageNote fetchedAt={cached.fetchedAt} />;
  const age =
    cached.fetchedAt === null
      ? '저장된 자료가 없습니다.'
      : `표시 중인 자료는 ${formatTime(cached.fetchedAt)}에 가져온 것입니다.`;
  return (
    <p className="cache-error" role="status">
      {label}를 갱신하지 못했습니다: {cached.error.message} {age}
    </p>
  );
}

/** Asks for a refresh. The outcome shows up through CacheStatus, so a failure is not reported twice. */
export function RefreshButton({ onRefresh }: { onRefresh: () => Promise<boolean> }) {
  const [busy, setBusy] = useState(false);
  return (
    <button
      type="button"
      className="pill pill-quiet"
      disabled={busy}
      onClick={() => {
        setBusy(true);
        onRefresh().finally(() => setBusy(false));
      }}
    >
      {busy ? '갱신 중…' : '새로 고침'}
    </button>
  );
}

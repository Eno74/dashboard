import { useState } from 'react';
import { probeServer, useServerReach } from '../lib/serverReach.ts';
import { formatTime } from '../widgets/CacheStatus.tsx';

/**
 * One notice for a server that does not answer, in place of an error in every widget.
 * Retrying asks the server; once it answers, every source fetches again (bootstrap.ts).
 */
export function ServerBanner() {
  const { downSince } = useServerReach();
  const [busy, setBusy] = useState(false);
  if (downSince === null) return null;
  return (
    <section className="server-banner" role="status" aria-label="서버 연결 상태">
      <p className="server-banner-text">
        <strong>대시보드 서버에 연결할 수 없습니다.</strong>{' '}
        <span>{formatTime(downSince)}부터 응답이 없어 마지막으로 받은 자료를 보여 줍니다.</span>
      </p>
      <button
        type="button"
        className="pill pill-primary"
        disabled={busy}
        onClick={() => {
          setBusy(true);
          void probeServer().finally(() => setBusy(false));
        }}
      >
        {busy ? '확인 중…' : '다시 시도'}
      </button>
    </section>
  );
}

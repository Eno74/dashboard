import { type MouseEvent, useEffect, useRef } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { SERVER_STATUS_HASH } from '../lib/route.ts';
import { useCached } from '../lib/useCached.ts';
import { STATUS_NOT_OWNER } from '../serverstatus/api.ts';
import { formatDuration, fullestDisk, reasonText } from '../serverstatus/serverStatus.ts';
import { diveIntoWidget } from '../space/portalTransition.ts';
import { CacheStatus, ErrorState, formatTime } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { StatusLevelBadge, StatusMeter } from './StatusMeter.tsx';
import type { WidgetProps } from './types.ts';

const INTERACTIVE = 'button, a, input, select, textarea, label';

/**
 * The server's machine at a glance: the verdict and its first reason, CPU, memory, the graphics
 * card and the fullest disk, and the watched services that are down. The header button (or a double-click) opens #/server.
 */
export function ServerStatusWidget({ headerActionsTarget }: WidgetProps) {
  const cached = useCached(caches.serverStatus);

  useEffect(() => {
    const stop = trackRefreshTarget('serverStatus', {});
    void requestRefresh('serverStatus');
    return stop;
  }, []);

  const diving = useRef<AbortController | null>(null);
  useEffect(() => () => diving.current?.abort(), []);

  function open(event: MouseEvent<HTMLElement>, fromButton = false) {
    if (!fromButton && event.target instanceof Element && event.target.closest(INTERACTIVE)) return;
    const frame = event.currentTarget.closest<HTMLElement>('.widget-frame');
    if (!frame || diving.current) return;
    const controller = new AbortController();
    diving.current = controller;
    void diveIntoWidget(frame, SERVER_STATUS_HASH, controller.signal).finally(() => {
      if (diving.current === controller) diving.current = null;
    });
  }

  const openButton = (
    <button type="button" className="server-status-widget-open" aria-label="서버 상태 자세히 보기"
      title="서버 상태 자세히 보기 (위젯 더블클릭)" onClick={(event) => open(event, true)}>
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="M14 4h6v6M20 4l-7 7M10 20H4v-6M4 20l7-7" />
      </svg>
    </button>
  );
  const notOwner = cached.error?.message === STATUS_NOT_OWNER;
  // A refused account shows no figures, not even ones cached before the refusal.
  const data = notOwner ? null : cached.data;
  const disk = data === null ? null : fullestDisk(data.disks);
  const down = data?.units.filter((unit) => unit.up === false) ?? [];
  const [first, ...more] = data?.reasons ?? [];

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the header open button
    <div className="server-status-widget" onDoubleClick={(event) => open(event)}>
      {headerActionsTarget ? createPortal(openButton, headerActionsTarget) : openButton}
      {notOwner && <CardState kind="empty">{STATUS_NOT_OWNER}</CardState>}
      {!notOwner && data === null && cached.error !== null && <ErrorState error={cached.error} />}
      {!notOwner && data === null && cached.error === null && <CardState kind="loading">서버 상태를 불러오는 중입니다.</CardState>}
      {data !== null && (
        <>
          <CacheStatus cached={cached} label="서버 상태" />
          <p className="server-status-widget-verdict">
            <StatusLevelBadge level={data.level} />
            <span className="server-status-widget-reason">
              {first === undefined ? '모든 항목이 기준 안에 있습니다' : reasonText(first)}
              {more.length > 0 && ` 외 ${more.length}건`}
            </span>
          </p>
          <StatusMeter label="CPU" value={data.cpu.percent} limit={data.thresholds.cpu} />
          <StatusMeter label="메모리" value={data.memory?.percent ?? null} limit={data.thresholds.memory} />
          {data.gpu !== null && data.gpu.percent !== null && <StatusMeter label="그래픽" value={data.gpu.percent} />}
          <StatusMeter label="디스크" value={disk?.percent ?? null} limit={data.thresholds.disk}
            detail={disk === null || disk.mount === '/' ? undefined : disk.mount} />
          {down.length > 0 && (
            <p className="server-status-widget-down" role="status">꺼짐: {down.map((unit) => unit.name).join(', ')}</p>
          )}
          <p className="server-status-widget-source">
            {data.uptimeSeconds !== null && `켜진 지 ${formatDuration(data.uptimeSeconds)} · `}{formatTime(data.at)} 기준
          </p>
        </>
      )}
    </div>
  );
}

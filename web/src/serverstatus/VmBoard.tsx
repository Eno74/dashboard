import { PageLayout } from '../layout/PageLayout.tsx';
import { formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { StatusLevelBadge, StatusMeter } from '../widgets/StatusMeter.tsx';
import { getServerVm, getServerVmHistory } from './api.ts';
import type { VmStatus } from './model.ts';
import { agoText, formatBytes, formatDuration, VM_GAP_MS } from './serverStatus.ts';
import { HistoryCard, type Polled, Reasons, usePolled } from './StatusParts.tsx';

const VM_TITLE = '공모전 VM';

/** The contest VM's status, polled every minute while enabled (the VM itself reports every 5 minutes). */
export function useVm(enabled: boolean): Polled<VmStatus> {
  return usePolled(getServerVm, enabled);
}

/** The oracle tab on its own, for the #/layout preview. */
export function ServerVmBoard() {
  return <VmBoard vm={useVm(true)} />;
}

/** #/server/oracle: the contest VM; placement in layoutConfig.ts (GRID_PAGES.serverStatusVm). */
export function VmBoard({ vm: polled }: { vm: Polled<VmStatus> }) {
  const history = usePolled(getServerVmHistory);
  const { data: vm, at, error } = polled;
  if (vm === null) {
    return (
      <Card title={VM_TITLE}>
        {error === null ? <CardState kind="loading">VM 상태를 불러오는 중입니다.</CardState> : <CardState kind="error">{error}</CardState>}
      </Card>
    );
  }
  if (!vm.enabled) {
    return <Card title={VM_TITLE}><CardState kind="empty">공모전 하네스 연동이 꺼져 있어 VM 상태를 받지 않습니다.</CardState></Card>;
  }
  const { cpu, memory, disk, container, thresholds } = vm;
  return (
    <PageLayout
      page="serverStatusVm"
      cards={{
        summary: (
          <Card title={VM_TITLE} meta={<span className="card-note">
            {vm.receivedAt === null ? '받은 적 없음' : `${formatTime(vm.receivedAt)} 수신 · ${agoText(vm.receivedAt, at)}`} · 5분마다 받음
          </span>} actions={<RefreshButton onRefresh={polled.reload} />}>
            {error !== null && <p className="card-note">새로 읽지 못했습니다: {error}</p>}
            <div className="server-status-summary">
              <StatusLevelBadge level={vm.level} />
              <span className="server-status-vm-online" data-online={vm.online}>{vm.online ? '온라인' : '응답 없음'}</span>
              {vm.reasons.length === 0 ? <span>모든 항목이 기준 안에 있습니다.</span> : <Reasons reasons={vm.reasons} />}
            </div>
            <p className="card-note">
              {vm.uptimeSeconds === null ? '켜진 시간을 읽지 못했습니다' : `켜진 지 ${formatDuration(vm.uptimeSeconds)}`}
              {vm.attemptedAt !== null && ` · 마지막 받기 ${formatTime(vm.attemptedAt)}`}
              {vm.error !== null && <> · 실패 <code>{vm.error}</code></>}
            </p>
          </Card>
        ),
        cpu: (
          <Card title="CPU" meta={cpu !== null && <span className="card-note">부하 {cpu.load.map((v) => v.toFixed(2)).join(' · ')}</span>}>
            {cpu === null ? <CardState kind="empty">읽지 못했습니다.</CardState> : (
              <>
                <StatusMeter label="전체" value={cpu.percent} limit={thresholds.cpu} detail={`${cpu.cores}코어 · 두 받기 사이 평균`} />
                {cpu.percent === null && <p className="card-note">다음 받기부터 보입니다.</p>}
              </>
            )}
          </Card>
        ),
        memory: (
          <Card title="메모리">
            {memory === null ? <CardState kind="empty">읽지 못했습니다.</CardState> : (
              <>
                <StatusMeter label="메모리" value={memory.percent} limit={thresholds.memory}
                  detail={`${formatBytes(memory.used)} / ${formatBytes(memory.total)}`} />
                {memory.swapTotal > 0 ? (
                  <StatusMeter label="스왑" value={(memory.swapUsed / memory.swapTotal) * 100}
                    detail={`${formatBytes(memory.swapUsed)} / ${formatBytes(memory.swapTotal)}`} />
                ) : <p className="card-note">스왑 없음</p>}
              </>
            )}
          </Card>
        ),
        disk: (
          <Card title="디스크">
            {disk === null ? <CardState kind="empty">읽지 못했습니다.</CardState> : (
              <StatusMeter label={disk.mount} value={disk.percent} limit={thresholds.disk}
                detail={`${formatBytes(disk.used)} / ${formatBytes(disk.total)} · ${formatBytes(disk.total - disk.used)} 남음`} />
            )}
          </Card>
        ),
        container: (
          <Card title="하네스 컨테이너">
            {container === null ? <CardState kind="empty">컨테이너 상태를 읽지 못했습니다.</CardState> : (
              <p className="server-status-vm-container" data-up={String(container.up)}>
                {container.name} <strong className="server-status-vm-state">{container.up ? '켜짐' : '꺼짐'}</strong>{' '}
                <span className="server-status-muted">{container.state}</span>
                {container.startedAt !== null && (
                  <span className="server-status-muted">
                    {' '}· {formatTime(container.startedAt)} 시작{container.up && ` (${formatDuration((at - container.startedAt) / 1000)} 째)`}
                  </span>
                )}
              </p>
            )}
          </Card>
        ),
        history: (
          <HistoryCard samples={history.data} at={history.at} error={history.error} thresholds={thresholds}
            note="약 5분 간격 · 점선은 주의 기준 · 디스크는 /" empty="아직 기록이 없습니다. 5분마다 쌓입니다." gapMs={VM_GAP_MS} />
        ),
      }}
    />
  );
}

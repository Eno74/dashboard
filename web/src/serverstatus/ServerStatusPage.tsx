import type { ReactNode } from 'react';
import { useEffect } from 'react';
import { AccessPanel } from '../dashboard/AccessPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { PageLayout } from '../layout/PageLayout.tsx';
import { type PageTab, PageTabPanel, PageTabs } from '../layout/PageTabs.tsx';
import { caches } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { type ServerTab, serverHash, serverTabOf, useShownHash } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, ErrorState, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { StatusLevelBadge, StatusMeter } from '../widgets/StatusMeter.tsx';
import { getServerHistory, getServerProcesses, STATUS_NOT_OWNER } from './api.ts';
import type { ServerBackup, ServerGpu, ServerProcess, ServerReporter, ServerSample, ServerStatus, ServerUnit, StatusLevel, StatusLimit, StatusSection } from './model.ts';
import { backupTexts, formatBytes, formatDuration, formatRate, LEVEL_NAMES, limitLevel } from './serverStatus.ts';
import { HistoryCard, type Polled, Reasons, usePolled } from './StatusParts.tsx';
import { useVm, VmBoard } from './VmBoard.tsx';

const SECTION_NAMES: Readonly<Record<StatusSection, string>> = {
  uptime: '켜진 시간', cpu: 'CPU', load: '부하', memory: '메모리', disks: '디스크', network: '네트워크', temperatures: '온도', units: '서비스', backup: '백업', processes: '프로세스',
};

function tabStatus(machine: string, level: StatusLevel | undefined): PageTab<ServerTab>['status'] {
  return level === undefined ? undefined : { level, name: `${machine} ${LEVEL_NAMES[level]}` };
}

/**
 * #/server: the machines the owner watches, one tab each: the server itself (plain #/server), the
 * dashboard's own server, and oracle (#/server/oracle), the contest VM. Each tab name carries its verdict.
 */
export function ServerStatusPage() {
  const { session, account } = useActiveAccount();
  const tab = serverTabOf(useShownHash());
  const ser8 = useCached(caches.serverStatus).data;
  const vm = useVm(account !== null);
  const hasAccount = account !== null;
  // the server's status keeps refreshing on the oracle tab too, for its tab's dot.
  useEffect(() => (hasAccount ? trackRefreshTarget('serverStatus', {}) : undefined), [hasAccount]);
  const tabs: PageTab<ServerTab>[] = [
    { id: 'ser8', label: 'ser8', hash: serverHash('ser8'), status: tabStatus('ser8', ser8?.level) },
    { id: 'oracle', label: 'oracle', hash: serverHash('oracle'), status: tabStatus('oracle', vm.data?.enabled ? vm.data.level : undefined) },
  ];
  return (
    <DivePage className="server-status" bar={account === null ? <h1>서버 상태</h1>
      : <PageTabs name="server" label="서버 상태 화면" tabs={tabs} current={tab} />}>
      {account === null ? <AccessPanel session={session} /> : (
        <PageTabPanel name="server" current={tab}>
          {tab === 'ser8' ? <ServerStatusBoard /> : <VmBoard vm={vm} />}
        </PageTabPanel>
      )}
    </DivePage>
  );
}

interface Details {
  samples: ServerSample[];
  processes: ServerProcess[];
}

async function loadDetails(): Promise<Details> {
  const [samples, processes] = await Promise.all([getServerHistory(), getServerProcesses()]);
  return { samples, processes };
}

/** the server's cards; placement in layoutConfig.ts (GRID_PAGES.serverStatus). */
function ServerStatusBoard() {
  const cached = useCached(caches.serverStatus);
  const details = usePolled(loadDetails);

  useEffect(() => {
    const stop = trackRefreshTarget('serverStatus', {});
    void requestRefresh('serverStatus');
    return stop;
  }, []);

  const notOwner = cached.error?.message === STATUS_NOT_OWNER;
  const status = notOwner ? null : cached.data;
  if (status === null) {
    return (
      <Card title="서버 상태">
        {notOwner && <CardState kind="empty">{STATUS_NOT_OWNER}</CardState>}
        {!notOwner && cached.error !== null && <ErrorState error={cached.error} />}
        {!notOwner && cached.error === null && <CardState kind="loading">서버 상태를 불러오는 중입니다.</CardState>}
      </Card>
    );
  }
  const { thresholds } = status;
  return (
    <PageLayout
      page="serverStatus"
      cards={{
        summary: <Summary status={status} cached={<CacheStatus cached={cached} label="서버 상태" />} />,
        cpu: (
          <Card title="CPU" meta={status.cpu.load && <span className="card-note">부하 {status.cpu.load.map((v) => v.toFixed(2)).join(' · ')}</span>}>
            <StatusMeter label="전체" value={status.cpu.percent} limit={thresholds.cpu} />
            {status.cpu.cores.length > 0 && (
              <ol className="server-status-cores" aria-label="코어별 사용률">
                {status.cpu.cores.map((value, index) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: a core is its position
                  <li key={index} title={`코어 ${index}: ${Math.round(value)}%`}>
                    <span className="server-status-core-bar"><span style={{ height: `${Math.min(value, 100)}%` }} /></span>
                    <span className="server-status-core-label">{index}</span>
                  </li>
                ))}
              </ol>
            )}
            {status.cpu.percent === null && <p className="card-note">방금 시작해 1분 평균을 아직 모릅니다.</p>}
          </Card>
        ),
        memory: (
          <Card title="메모리">
            {status.memory === null ? <CardState kind="empty">읽지 못했습니다.</CardState> : (
              <>
                <StatusMeter label="메모리" value={status.memory.percent} limit={thresholds.memory}
                  detail={`${formatBytes(status.memory.used)} / ${formatBytes(status.memory.total)}`} />
                {status.memory.swapTotal > 0 && (
                  <StatusMeter label="스왑" value={(status.memory.swapUsed / status.memory.swapTotal) * 100}
                    detail={`${formatBytes(status.memory.swapUsed)} / ${formatBytes(status.memory.swapTotal)}`} />
                )}
              </>
            )}
          </Card>
        ),
        gpu: status.gpu && <Gpu gpu={status.gpu} temperature={thresholds.temperature} />,
        disks: (
          <Card title="디스크">
            {status.disks.length === 0 && <CardState kind="empty">읽은 디스크가 없습니다.</CardState>}
            {status.disks.map((disk) => (
              <StatusMeter key={disk.mount} label={disk.mount} value={disk.percent} limit={thresholds.disk}
                detail={`${formatBytes(disk.used)} / ${formatBytes(disk.total)}`} />
            ))}
          </Card>
        ),
        history: (
          <HistoryCard samples={details.data?.samples ?? null} at={details.at} error={details.error} thresholds={thresholds}
            note="1분 간격 · 점선은 주의 기준, 디스크는 가장 찬 디스크" empty="아직 기록이 없습니다. 1분마다 쌓입니다." />
        ),
        services: <Services units={status.units} reporters={status.reporters} />,
        processes: <Processes details={details} />,
        backup: status.backup && <Backup backup={status.backup} stale={status.reasons.some((r) => r.metric === 'backup')} />,
        network: (
          <Card title="네트워크">
            {status.network.length === 0 ? <CardState kind="empty">트래픽이 있는 인터페이스가 없습니다.</CardState> : (
              <table className="server-status-table">
                <thead><tr><th>이름</th><th>받기</th><th>보내기</th><th>누적 받기 / 보내기</th></tr></thead>
                <tbody>
                  {status.network.map((iface) => (
                    <tr key={iface.name}>
                      <td>{iface.name}</td>
                      <td>{iface.rxRate === null ? '—' : formatRate(iface.rxRate)}</td>
                      <td>{iface.txRate === null ? '—' : formatRate(iface.txRate)}</td>
                      <td className="server-status-muted">{formatBytes(iface.rxTotal)} / {formatBytes(iface.txTotal)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </Card>
        ),
        temperatures: (
          <Card title="온도" meta={<span className="card-note">기준 {thresholds.temperature.warn}℃ · {thresholds.temperature.problem}℃</span>}>
            {status.temperatures.length === 0 ? <CardState kind="empty">읽을 수 있는 온도 센서가 없습니다.</CardState> : (
              <ul className="server-status-sensors">
                {status.temperatures.map((sensor) => (
                  <li key={sensor.name} data-level={limitLevel(sensor.celsius, thresholds.temperature)}>
                    <span>{sensor.name}</span>
                    <strong>{sensor.celsius.toFixed(1)}℃</strong>
                  </li>
                ))}
              </ul>
            )}
          </Card>
        ),
      }}
    />
  );
}

/** Only the figures that were read. Use and memory have no limits: a card that works hard or fills its memory is fine. */
function Gpu({ gpu, temperature }: { gpu: ServerGpu; temperature: StatusLimit }) {
  const { name, percent, celsius, memory } = gpu;
  return (
    <Card title="그래픽카드" meta={name !== '' && <span className="card-note">{name}</span>}>
      {percent !== null && <StatusMeter label="사용률" value={percent} />}
      {memory !== null && (
        <StatusMeter label="메모리" value={memory.percent} detail={`${formatBytes(memory.used)} / ${formatBytes(memory.total)} (전용)`} />
      )}
      {celsius !== null && (
        <ul className="server-status-sensors">
          <li data-level={limitLevel(celsius, temperature)}><span>온도</span><strong>{celsius.toFixed(1)}℃</strong></li>
        </ul>
      )}
      {memory !== null && memory.borrowed !== null && (
        <p className="card-note">전용 메모리가 모자라면 시스템 메모리를 빌립니다. 지금 {formatBytes(memory.borrowed)} (메모리 칸에 포함)</p>
      )}
    </Card>
  );
}

/** the server's nightly backup. stale: the server judged the last success too old. */
function Backup({ backup, stale }: { backup: ServerBackup; stale: boolean }) {
  const texts = backupTexts(backup, Date.now());
  return (
    <Card title="백업" meta={<span className="card-note">매일 공모전 VM으로</span>}>
      <ul className="server-status-sensors">
        <li data-level={stale ? 'warn' : 'ok'}><span>마지막 성공</span><strong>{texts.succeeded}</strong></li>
        <li data-level={backup.result === 'failed' ? 'problem' : 'ok'}><span>결과</span><strong>{texts.result}</strong></li>
        <li><span>다음 예정</span><strong>{texts.next}</strong></li>
      </ul>
    </Card>
  );
}

function Summary({ status, cached }: { status: ServerStatus; cached: ReactNode }) {
  return (
    <Card title="상태" meta={<span className="card-note">{formatTime(status.at)} 기준 · 1분마다 갱신</span>}
      actions={<RefreshButton onRefresh={() => requestRefresh('serverStatus')} />}>
      {cached}
      <div className="server-status-summary">
        <StatusLevelBadge level={status.level} />
        {status.reasons.length === 0 ? <span>모든 항목이 기준 안에 있습니다.</span> : <Reasons reasons={status.reasons} />}
      </div>
      <p className="card-note">
        {status.uptimeSeconds !== null && `켜진 지 ${formatDuration(status.uptimeSeconds)}`}
        {status.unavailable.length > 0 && ` · 읽지 못한 항목: ${status.unavailable.map((s) => SECTION_NAMES[s]).join(', ')}`}
      </p>
    </Card>
  );
}

function unitState(unit: ServerUnit): string {
  if (unit.up === null) return '확인 불가';
  return unit.up ? '켜짐' : '꺼짐';
}

function Services({ units, reporters }: { units: ServerUnit[]; reporters: ServerReporter[] }) {
  return (
    <Card title="서비스" meta={<span className="card-note">{units.filter((u) => u.up === true).length}/{units.length} 켜짐</span>}>
      {units.length === 0 ? <CardState kind="empty">감시할 서비스가 설정되지 않았습니다 (DASHBOARD_STATUS_UNITS).</CardState> : (
        <table className="server-status-table">
          <thead><tr><th>이름</th><th>상태</th><th>마지막 변화</th></tr></thead>
          <tbody>
            {units.map((unit) => (
              <tr key={unit.name} data-up={unit.up === null ? 'unknown' : String(unit.up)}>
                <td>{unit.name}</td>
                <td>
                  <strong className="server-status-unit-state">{unitState(unit)}</strong>{' '}
                  <span className="server-status-muted">{unit.state}</span>
                  {unit.lastRunFailed && <span className="server-status-unit-failed"> · 마지막 실행 실패</span>}
                </td>
                <td className="server-status-muted">{unit.changedAt === null ? '—' : formatTime(unit.changedAt)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {reporters.length > 0 && (
        <p className="card-note">
          상태 보고: {reporters.map((r) => `${r.account} ${r.answered ? '받음' : '없음'}`).join(' · ')}
        </p>
      )}
    </Card>
  );
}

function Processes({ details }: { details: Polled<Details> }) {
  const processes = details.data?.processes ?? null;
  return (
    <Card title="메모리를 많이 쓰는 프로세스" meta={<span className="card-note">사용자 · 이름만 (명령줄은 보이지 않음)</span>}>
      {processes === null && details.error === null && <CardState kind="loading">불러오는 중입니다.</CardState>}
      {processes === null && details.error !== null && <CardState kind="error">{details.error}</CardState>}
      {processes !== null && (
        <table className="server-status-table">
          <thead><tr><th>이름</th><th>사용자</th><th>메모리</th></tr></thead>
          <tbody>
            {processes.map((process, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: processes have no id worth showing; the list is replaced whole
              <tr key={index}>
                <td>{process.command}</td>
                <td className="server-status-muted">{process.user}</td>
                <td>{formatBytes(process.memoryBytes)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

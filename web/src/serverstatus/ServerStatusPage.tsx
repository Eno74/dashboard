import { type ReactNode, useCallback, useEffect, useState } from 'react';
import { LoginPanel } from '../dashboard/LoginPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { PageLayout } from '../layout/PageLayout.tsx';
import { caches } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, formatTime, RefreshButton } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { StatusLevelBadge, StatusMeter } from '../widgets/StatusMeter.tsx';
import { getServerHistory, getServerProcesses, getServerVm, STATUS_NOT_OWNER } from './api.ts';
import type {
  ServerProcess, ServerReporter, ServerSample, ServerStatus, ServerUnit, StatusLimit, StatusReason, StatusSection, StatusThresholds, VmStatus,
} from './model.ts';
import { agoText, chartPath, formatBytes, formatDuration, formatRate, limitLevel, reasonText } from './serverStatus.ts';

const DETAILS_REFRESH_MS = 60_000;
const DAY_MS = 24 * 60 * 60_000;

const SECTION_NAMES: Readonly<Record<StatusSection, string>> = {
  uptime: '켜진 시간', cpu: 'CPU', load: '부하', memory: '메모리', disks: '디스크', network: '네트워크', temperatures: '온도', units: '서비스',
};

/** #/server: the server's machine in detail, opened from the server status widget. */
export function ServerStatusPage() {
  const { session, account } = useActiveAccount();
  return (
    <DivePage className="server-status" bar={<h1>서버 상태</h1>}>
      {account === null ? <LoginPanel session={session} /> : <ServerStatusBoard />}
    </DivePage>
  );
}

interface Details {
  samples: ServerSample[] | null;
  processes: ServerProcess[] | null;
  /** When the samples were fetched: the right edge of the charts. */
  at: number;
  error: string | null;
}

/** The 24-hour samples and the biggest processes, on mount and every minute while the page is open. */
function useDetails(): Details {
  const [details, setDetails] = useState<Details>({ samples: null, processes: null, at: Date.now(), error: null });
  const load = useCallback(async () => {
    try {
      const [samples, processes] = await Promise.all([getServerHistory(), getServerProcesses()]);
      setDetails({ samples, processes, at: Date.now(), error: null });
    } catch (err) {
      setDetails((current) => ({ ...current, error: errorMessage(err) }));
    }
  }, []);
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), DETAILS_REFRESH_MS);
    return () => clearInterval(timer);
  }, [load]);
  return details;
}

interface VmState {
  vm: VmStatus | null;
  /** When vm was fetched: what its age is counted from. */
  at: number;
  error: string | null;
}

/** The contest VM, on mount and every minute while the page is open (the VM reports every 5 minutes). */
function useVm(): VmState {
  const [state, setState] = useState<VmState>({ vm: null, at: Date.now(), error: null });
  const load = useCallback(async () => {
    try {
      const vm = await getServerVm();
      setState({ vm, at: Date.now(), error: null });
    } catch (err) {
      setState((current) => ({ ...current, error: errorMessage(err) }));
    }
  }, []);
  useEffect(() => {
    void load();
    const timer = setInterval(() => void load(), DETAILS_REFRESH_MS);
    return () => clearInterval(timer);
  }, [load]);
  return state;
}

/** Every card of the page; placement in layoutConfig.ts (GRID_PAGES.serverStatus). */
export function ServerStatusBoard() {
  const cached = useCached(caches.serverStatus);
  const details = useDetails();
  const vm = useVm();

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
        {!notOwner && cached.error !== null && <CardState kind="error">{cached.error.message}</CardState>}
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
        disks: (
          <Card title="디스크">
            {status.disks.length === 0 && <CardState kind="empty">읽은 디스크가 없습니다.</CardState>}
            {status.disks.map((disk) => (
              <StatusMeter key={disk.mount} label={disk.mount} value={disk.percent} limit={thresholds.disk}
                detail={`${formatBytes(disk.used)} / ${formatBytes(disk.total)}`} />
            ))}
          </Card>
        ),
        history: <History details={details} thresholds={thresholds} />,
        services: <Services units={status.units} reporters={status.reporters} />,
        processes: <Processes details={details} />,
        vm: <VmCard state={vm} thresholds={thresholds} />,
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

function Reasons({ reasons }: { reasons: StatusReason[] }) {
  return (
    <ul className="server-status-reasons">
      {reasons.map((reason) => (
        <li key={`${reason.metric}:${reason.name}`} data-level={reason.level}>{reasonText(reason)}</li>
      ))}
    </ul>
  );
}

const VM_TITLE = '공모전 VM';

/** The contest VM: its own verdict, the figures of its latest reading and the harness container. */
function VmCard({ state, thresholds }: { state: VmState; thresholds: StatusThresholds }) {
  const { vm, at, error } = state;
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
  const { cpu, memory, disk, container } = vm;
  return (
    <Card title={VM_TITLE} meta={<span className="card-note">
      {vm.receivedAt === null ? '받은 적 없음' : `${formatTime(vm.receivedAt)} 수신 · ${agoText(vm.receivedAt, at)}`} · 5분마다
    </span>}>
      {error !== null && <p className="card-note">새로 읽지 못했습니다: {error}</p>}
      <div className="server-status-summary">
        <StatusLevelBadge level={vm.level} />
        <span className="server-status-vm-online" data-online={vm.online}>{vm.online ? '온라인' : '응답 없음'}</span>
        {vm.reasons.length > 0 && <Reasons reasons={vm.reasons} />}
      </div>
      {vm.error !== null && <p className="card-note">마지막 받기 실패: <code>{vm.error}</code></p>}
      <StatusMeter label="CPU" value={cpu?.percent ?? null} limit={thresholds.cpu}
        detail={cpu === null ? undefined : `${cpu.cores}코어 · 부하 ${cpu.load.map((v) => v.toFixed(2)).join(' · ')}`} />
      <StatusMeter label="메모리" value={memory?.percent ?? null} limit={thresholds.memory}
        detail={memory === null ? undefined : `${formatBytes(memory.used)} / ${formatBytes(memory.total)}`} />
      <StatusMeter label="디스크 /" value={disk?.percent ?? null} limit={thresholds.disk}
        detail={disk === null ? undefined : `${formatBytes(disk.used)} / ${formatBytes(disk.total)}`} />
      <p className="server-status-vm-container" data-up={container === null ? 'unknown' : String(container.up)}>
        {container === null ? '하네스 컨테이너 상태를 읽지 못했습니다.' : (
          <>
            {container.name} <strong className="server-status-vm-state">{container.state}</strong>
            {container.startedAt !== null && <span className="server-status-muted"> · {formatTime(container.startedAt)} 시작</span>}
          </>
        )}
      </p>
      <p className="card-note">
        {vm.uptimeSeconds === null ? '켜진 시간을 읽지 못했습니다.' : `켜진 지 ${formatDuration(vm.uptimeSeconds)}`}
        {cpu !== null && cpu.percent === null && ' · CPU는 다음 수신부터 보입니다.'}
      </p>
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

const CHART_W = 720;
const CHART_H = 120;

function Chart({ label, samples, metric, limit, from, to }: {
  label: string;
  samples: ServerSample[];
  metric: 'cpu' | 'memory' | 'disk';
  limit: StatusLimit;
  from: number;
  to: number;
}) {
  const latest = samples.findLast((sample) => sample[metric] !== null)?.[metric] ?? null;
  const y = (value: number) => CHART_H - (value / 100) * CHART_H;
  return (
    <figure className="server-status-chart">
      <figcaption>
        <span>{label}</span> <strong>{latest === null ? '—' : `${Math.round(latest)}%`}</strong>
      </figcaption>
      <svg viewBox={`0 0 ${CHART_W} ${CHART_H}`} preserveAspectRatio="none" role="img"
        aria-label={`${label} 지난 24시간, 지금 ${latest === null ? '모름' : `${Math.round(latest)}%`}`}>
        <line className="server-status-chart-grid" x1="0" x2={CHART_W} y1={y(50)} y2={y(50)} />
        <line className="server-status-chart-limit" x1="0" x2={CHART_W} y1={y(limit.warn)} y2={y(limit.warn)} />
        <path className="server-status-chart-line" d={chartPath(samples, metric, from, to, CHART_W, CHART_H)} />
      </svg>
      <div className="server-status-chart-axis" aria-hidden="true">
        <span>24시간 전</span><span>12시간 전</span><span>지금</span>
      </div>
    </figure>
  );
}

function History({ details, thresholds }: { details: Details; thresholds: ServerStatus['thresholds'] }) {
  const { samples } = details;
  const to = details.at;
  const from = to - DAY_MS;
  return (
    <Card title="지난 24시간" meta={<span className="card-note">1분 간격 · 점선은 주의 기준, 디스크는 가장 찬 디스크</span>}>
      {details.error !== null && <CardState kind="error">{details.error}</CardState>}
      {samples === null && details.error === null && <CardState kind="loading">기록을 불러오는 중입니다.</CardState>}
      {samples !== null && samples.length === 0 && <CardState kind="empty">아직 기록이 없습니다. 1분마다 쌓입니다.</CardState>}
      {samples !== null && samples.length > 0 && (
        <div className="server-status-charts">
          <Chart label="CPU" samples={samples} metric="cpu" limit={thresholds.cpu} from={from} to={to} />
          <Chart label="메모리" samples={samples} metric="memory" limit={thresholds.memory} from={from} to={to} />
          <Chart label="디스크" samples={samples} metric="disk" limit={thresholds.disk} from={from} to={to} />
        </div>
      )}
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

function Processes({ details }: { details: Details }) {
  const { processes } = details;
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
